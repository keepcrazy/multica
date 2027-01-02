package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/multica-ai/multica/server/pkg/taskfailure"
)

const dshACPSessionPrefix = "dsh-acp:"

type dshACPBackend struct{ cfg Config }

// Protocol provenance travels with the existing session pointer. Never let
// either DSH protocol try to interpret the other protocol's session ID.
func dshIncompatibleResume(ctx context.Context) *Session {
	msgCh := make(chan Message)
	resCh := make(chan Result, 1)
	result := Result{Status: "failed", Error: "DSH session belongs to another execution protocol", ResumeRejected: true}
	if ctx.Err() != nil {
		result = dshACPFailure(ctx, "resume", ctx.Err())
	}
	close(msgCh)
	resCh <- result
	close(resCh)
	return &Session{Messages: msgCh, Result: resCh}
}

type dshACPProcess struct {
	cmd        *exec.Cmd
	client     *hermesClient
	stdin      io.WriteCloser
	stdout     io.ReadCloser
	readerDone chan struct{}
	ctx        context.Context
	cancel     context.CancelFunc
}

func startDshACP(command Command, env map[string]string, cwd string, client *hermesClient) (*dshACPProcess, error) {
	if command.Path == "" {
		command.Path = "dsh"
	}
	command.dshNativeACP = true
	// The protocol gets a short grace to handle session/cancel before the
	// owned process tree is terminated. Do not bind it directly to task ctx.
	ctx, cancel := context.WithCancel(context.Background())
	cmd := command.exec(ctx, "--profile", "acp")
	hideAgentWindow(cmd)
	cmd.Dir = cwd
	cmd.Env = buildEnv(env)
	cmd.WaitDelay = 2 * time.Second
	// Native diagnostics can include local provider configuration. Do not
	// forward arbitrary stderr or protocol error data into daemon/task logs.
	cmd.Stderr = io.Discard
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		_ = stdout.Close()
		cancel()
		return nil, err
	}
	if err := startOwnedProcessTree(cmd, client.cfg.Logger); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		cancel()
		return nil, err
	}
	client.stdin = stdin
	client.pending = make(map[int]*pendingRPC)
	p := &dshACPProcess{cmd: cmd, client: client, stdin: stdin, stdout: stdout, readerDone: make(chan struct{}), ctx: ctx, cancel: cancel}
	go func() {
		defer close(p.readerDone)
		scanner := newAgentStreamScanner(stdout)
		for scanner.Scan() {
			p.handleLine(scanner.Bytes())
		}
		client.closeAllPending(errors.New("DSH ACP process exited or closed its event stream"))
		_ = stdin.Close()
	}()
	return p, nil
}

func (p *dshACPProcess) abort() {
	p.cancel()
	// Also unblock a request writer when the child stops reading (including
	// a permission reply competing for the shared write lock).
	_ = p.stdin.Close()
}

func (p *dshACPProcess) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, p.abort)
	defer stop()
	return p.client.request(p.ctx, method, params)
}

// DSH publishes a durable tool call before execution, including malformed
// model-generated arguments as opaque text. Preserve such calls rather than
// letting the shared object's rawInput decoder drop the entire event.
func (p *dshACPProcess) handleLine(line []byte) {
	var envelope map[string]json.RawMessage
	if json.Unmarshal(line, &envelope) != nil {
		return
	}
	if string(envelope["method"]) == `"session/update"` {
		var params, update map[string]json.RawMessage
		if json.Unmarshal(envelope["params"], &params) == nil && json.Unmarshal(params["update"], &update) == nil && string(update["sessionUpdate"]) == `"tool_call"` {
			var input map[string]any
			if raw := update["rawInput"]; len(raw) != 0 && json.Unmarshal(raw, &input) != nil {
				update["rawInput"], _ = json.Marshal(map[string]string{"raw": acpRawText(raw)})
				params["update"], _ = json.Marshal(update)
				envelope["params"], _ = json.Marshal(params)
			}
		}
	}
	p.client.handleEnvelope(envelope)
}

func (p *dshACPProcess) initialize(ctx context.Context) (json.RawMessage, error) {
	result, err := p.request(ctx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientInfo":         map[string]string{"name": "multica", "version": "0.2.0"},
		"clientCapabilities": map[string]any{},
	})
	if err != nil {
		return nil, err
	}
	var init struct {
		ProtocolVersion   int `json:"protocolVersion"`
		AgentCapabilities struct {
			SessionCapabilities struct {
				Resume *struct{} `json:"resume"`
				Close  *struct{} `json:"close"`
			} `json:"sessionCapabilities"`
		} `json:"agentCapabilities"`
	}
	if json.Unmarshal(result, &init) != nil || init.ProtocolVersion != 1 ||
		init.AgentCapabilities.SessionCapabilities.Resume == nil || init.AgentCapabilities.SessionCapabilities.Close == nil {
		return nil, errors.New("incompatible DSH ACP protocol or session capabilities")
	}
	return result, nil
}

func (p *dshACPProcess) closeSession(id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), dshCancelGrace)
	defer cancel()
	_, err := p.request(ctx, "session/close", map[string]string{"sessionId": id})
	return err
}

func (p *dshACPProcess) finish() (bool, error) {
	_ = p.stdin.Close()
	// A process that won't exit on EOF (or a descendant holding stdout)
	// must not hold the daemon's cleanup acknowledgement forever.
	timer := time.AfterFunc(dshTerminateGrace, p.abort)
	defer timer.Stop()
	type processExit struct {
		confirmed bool
		err       error
	}
	done := make(chan processExit, 1)
	go func() {
		err := waitOwnedProcessLeader(p.cmd)
		confirmed := ownedProcessTreeCleanupConfirmed(p.cmd)
		releaseProcessGroup(p.cmd)
		done <- processExit{confirmed, err}
	}()
	var exit processExit
	select {
	case exit = <-done:
	case <-time.After(15 * time.Second):
		// The kernel may not reap a process stuck in uninterruptible I/O.
		// Keep the reaper alive; report that cleanup could not be confirmed.
	}
	forced := p.ctx.Err() != nil
	p.abort()
	_ = p.stdout.Close()
	<-p.readerDone
	if forced {
		exit.err = nil
	}
	return exit.confirmed, exit.err
}

func newDshACPClient(logger *slog.Logger) *hermesClient {
	if logger == nil {
		logger = slog.Default()
	}
	return &hermesClient{
		cfg: Config{Logger: logger}, toolStartCarriesFinalInput: true,
		selectPermission: dshDenyPermission,
		toolName: func(name, title, kind string) string {
			// DSH title is the full tool identifier, not a formatted label.
			if title != "" {
				return title
			}
			return name
		},
	}
}

// ProbeDshNativeACP validates only the protocol capabilities. It does not
// create a session or contact a model provider.
func ProbeDshNativeACP(ctx context.Context, command Command) (err error) {
	ctx, cancel := context.WithTimeout(ctx, acpDiscoveryDefaultTimeout)
	defer cancel()
	cwd, err := os.MkdirTemp("", "multica-dsh-acp-probe-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(cwd)
	p, err := startDshACP(command, command.dshEnv, cwd, newDshACPClient(command.logger))
	if err != nil {
		return fmt.Errorf("start DSH ACP: %w", err)
	}
	defer func() {
		if confirmed, exitErr := p.finish(); !confirmed {
			err = errors.New("DSH ACP probe process cleanup unconfirmed")
		} else if err == nil && exitErr != nil {
			err = fmt.Errorf("DSH ACP probe process exited: %w", exitErr)
		}
	}()
	_, err = p.initialize(ctx)
	if err != nil {
		return errors.New(dshACPFailure(ctx, "initialize", err).Error)
	}
	return nil
}

// DSH's native model option groups opaque model IDs under provider names.
// Neither the bridge's provider/model encoding nor Hermes' colon heuristic
// applies to these strings.
type dshACPChoice struct {
	Value   string         `json:"value"`
	Name    string         `json:"name"`
	Group   string         `json:"group"`
	Options []dshACPChoice `json:"options"`
}

func dshACPModels(raw json.RawMessage) []Model {
	var result struct {
		ConfigOptions []struct {
			ID, CurrentValue string
			Options          []dshACPChoice
		} `json:"configOptions"`
	}
	if json.Unmarshal(raw, &result) != nil {
		return nil
	}
	for _, option := range result.ConfigOptions {
		if option.ID != "model" {
			continue
		}
		var models []Model
		seen := map[string]bool{}
		add := func(choice dshACPChoice, provider string) {
			if choice.Value == "" || seen[choice.Value] {
				return
			}
			seen[choice.Value] = true
			models = append(models, Model{ID: choice.Value, Label: acpModelLabel(choice.Name, choice.Value), Provider: provider, Default: choice.Value == option.CurrentValue})
		}
		for _, choice := range option.Options {
			if len(choice.Options) == 0 {
				add(choice, "")
				continue
			}
			for _, model := range choice.Options {
				add(model, choice.Group)
			}
		}
		annotateACPThinkingForSessionModel(models, raw)
		return models
	}
	return nil
}

func dshSetACPOption(ctx context.Context, p *dshACPProcess, id, option, value string) (json.RawMessage, error) {
	state, err := p.request(ctx, "session/set_config_option", map[string]string{"sessionId": id, "configId": option, "value": value})
	if err != nil {
		return nil, err
	}
	confirmed, ok := acpConfigOptionCurrentValue(state, option)
	if !ok || confirmed != value {
		return nil, fmt.Errorf("DSH did not confirm the selected %s option", option)
	}
	return state, nil
}

func discoverDshACPModels(ctx context.Context, command Command) (models []Model, err error) {
	ctx, cancel := context.WithTimeout(ctx, acpDiscoveryDefaultTimeout)
	defer cancel()
	cwd, err := os.MkdirTemp("", "multica-dsh-acp-discovery-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(cwd)
	client := newDshACPClient(command.logger)
	p, err := startDshACP(command, command.dshEnv, cwd, client)
	if err != nil {
		return nil, err
	}
	defer func() {
		if confirmed, exitErr := p.finish(); !confirmed {
			models, err = nil, errors.New("DSH ACP discovery cleanup unconfirmed")
		} else if err == nil && exitErr != nil {
			models, err = nil, fmt.Errorf("DSH ACP discovery process exited: %w", exitErr)
		}
	}()
	if _, err := p.initialize(ctx); err != nil {
		return nil, errors.New(dshACPFailure(ctx, "initialize", err).Error)
	}
	state, err := p.request(ctx, "session/new", map[string]any{"cwd": cwd, "mcpServers": []any{}})
	if err != nil {
		return nil, errors.New(dshACPFailure(ctx, "session/new", err).Error)
	}
	id := extractACPSessionID(state)
	if id == "" {
		return nil, errors.New("DSH ACP discovery returned no session ID")
	}
	defer func() {
		if closeErr := p.closeSession(id); err == nil && closeErr != nil {
			models, err = nil, errors.New("DSH ACP discovery session close failed")
		}
	}()
	models = dshACPModels(state)
	if len(models) == 0 {
		return nil, errors.New("DSH ACP returned no model catalog")
	}
	for i := range models {
		if models[i].Default {
			continue
		}
		state, err := dshSetACPOption(ctx, p, id, "model", models[i].ID)
		if err != nil {
			return models, errACPEffortDiscoveryIncomplete
		}
		models[i].Thinking = acpModelThinking(state)
	}
	return models, nil
}

func dshDenyPermission(raw json.RawMessage) (string, bool, bool) {
	var p struct{ Options []acpPermissionOption }
	_ = json.Unmarshal(raw, &p)
	for _, option := range p.Options {
		if option.Kind == acpKindRejectOnce && option.OptionID != "" {
			return option.OptionID, false, true
		}
	}
	return "", false, false
}

func dshACPResumeRejected(err error) bool {
	if isACPResumeRejected(err) {
		return true
	}
	var rpcErr *acpRPCError
	if errors.As(err, &rpcErr) && rpcErr.Code == -32602 {
		text := rpcErr.Message + " " + rpcErr.Data
		return strings.Contains(text, "session is not resumable:") || strings.Contains(text, "session cwd does not match:")
	}
	return false
}

func dshACPFailure(ctx context.Context, stage string, err error) Result {
	result := Result{Status: "failed"}
	switch ctx.Err() {
	case context.DeadlineExceeded:
		result.Status, result.Error = "timeout", "DSH ACP timed out during "+stage
	case context.Canceled:
		result.Status, result.Error = "cancelled", "DSH ACP execution cancelled"
	default:
		// Provider RPC errors can include arbitrary credential material. Keep
		// only known failure categories, never copy upstream text or data.
		var rpcErr *acpRPCError
		if errors.As(err, &rpcErr) {
			result.Error = fmt.Sprintf("DSH ACP %s failed (RPC code %d)", stage, rpcErr.Code)
			switch taskfailure.Classify(rpcErr.Error()) {
			case taskfailure.ReasonAgentProviderAuthOrAccess:
				result.Error += ": provider authentication failed (unauthorized)"
			case taskfailure.ReasonAgentMissingConfig:
				result.Error += ": API key required or no provider configured"
			}
		} else {
			result.Error = "DSH ACP " + stage + " failed: " + sanitizeAgentDiagnostic(err.Error())
		}
	}
	return result
}

// Native ACP requires absolute stdio MCP commands. Resolve bare commands
// against the task environment's PATH on the execution device, without
// running them or copying the environment into logs.
func resolveDshACPMcpCommands(servers []any, cwd string, env []string) error {
	var path string
	for _, entry := range env {
		key, value, ok := strings.Cut(entry, "=")
		if ok && envKeyEqual(key, "PATH") {
			path = value
		}
	}
	for _, raw := range servers {
		server := raw.(map[string]any)
		command, _ := server["command"].(string)
		if command == "" || filepath.IsAbs(command) {
			continue
		}
		if filepath.Base(command) != command {
			server["command"] = filepath.Join(cwd, command)
			continue
		}
		for _, dir := range filepath.SplitList(path) {
			if !filepath.IsAbs(dir) {
				continue // Do not implicitly execute a command from the task directory.
			}
			if resolved, err := exec.LookPath(filepath.Join(dir, command)); err == nil {
				server["command"] = resolved
				break
			}
		}
		if !filepath.IsAbs(server["command"].(string)) {
			return errors.New("DSH ACP could not resolve a configured stdio MCP executable")
		}
	}
	return nil
}

func (b *dshACPBackend) Execute(ctx context.Context, prompt string, opts ExecOptions) (*Session, error) {
	resumeID, tagged := strings.CutPrefix(opts.ResumeSessionID, dshACPSessionPrefix)
	if opts.ResumeSessionID != "" && (!tagged || resumeID == "") {
		return dshIncompatibleResume(ctx), nil
	}
	cwd := opts.Cwd
	if cwd == "" {
		cwd = "."
	}
	cwd, err := filepath.Abs(cwd)
	if err != nil {
		return nil, err
	}
	mcpServers, err := buildACPMcpServers(opts.McpConfig, nil)
	if err != nil {
		return nil, errors.New("DSH ACP invalid MCP configuration")
	}
	if err := resolveDshACPMcpCommands(mcpServers, cwd, buildEnv(b.cfg.Env)); err != nil {
		return nil, err
	}
	runCtx, cancel := runContext(ctx, opts.Timeout)
	msgCh, resCh := make(chan Message, 256), make(chan Result, 1)
	var streaming, terminal atomic.Bool
	var activeSession atomic.Pointer[string]
	var tracker acpDeliverableTracker
	client := newDshACPClient(b.cfg.Logger)
	client.acceptNotification = func(kind string) bool {
		return streaming.Load() && kind != "usage_update"
	}
	client.acceptSession = func(id string) bool {
		active := activeSession.Load()
		return active != nil && id == *active
	}
	client.onMessage = func(msg Message) {
		tracker.observe(msg)
		trySend(msgCh, msg)
	}
	client.selectPermission = func(raw json.RawMessage) (string, bool, bool) {
		var request struct{ SessionID string }
		_ = json.Unmarshal(raw, &request)
		if !streaming.Load() || runCtx.Err() != nil || !client.acceptSession(request.SessionID) {
			return dshDenyPermission(raw)
		}
		id, grant, ok := selectACPPermissionOption(raw)
		// DSH's supported grants are one-shot only; never persist a new
		// permission merely because the task has no interactive human.
		if grant && id != "allow-once" {
			return dshDenyPermission(raw)
		}
		return id, grant, ok
	}
	p, err := startDshACP(b.cfg.commandAt(b.cfg.ExecutablePath), b.cfg.Env, cwd, client)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("start DSH ACP: %w", err)
	}
	go func() {
		defer cancel()
		defer close(resCh)
		started := time.Now()
		result := b.executeTurn(runCtx, p, opts, resumeID, cwd, prompt, mcpServers, msgCh, &streaming, &terminal, &activeSession)
		if runCtx.Err() == nil {
			terminal.Store(true)
		}
		if confirmed, exitErr := p.finish(); !confirmed {
			result.Status = "cleanup_unconfirmed"
			result.Error = "DSH ACP process cleanup unconfirmed; background processes may still be running. Check before manually rerunning. " + result.Error
			result.ResumeRejected = false
			terminal.Store(true)
		} else if result.Status == "completed" && exitErr != nil {
			result.Status = "failed"
			result.Error = fmt.Sprintf("DSH ACP process exited: %v", exitErr)
		}
		result.Output, _ = tracker.result()
		result.DurationMs = time.Since(started).Milliseconds()
		close(msgCh)
		resCh <- result
	}()
	return &Session{Messages: msgCh, Result: resCh, CleanupRequired: true, TerminalObserved: terminal.Load}, nil
}

func (b *dshACPBackend) executeTurn(runCtx context.Context, p *dshACPProcess, opts ExecOptions, resumeID, cwd, prompt string, servers []any, msgCh chan<- Message, streaming, terminal *atomic.Bool, activeSession *atomic.Pointer[string]) (result Result) {
	setupTimeout := opts.HandshakeTimeout
	if setupTimeout <= 0 {
		setupTimeout = acpDiscoveryDefaultTimeout
	}
	setupCtx, cancelSetup := context.WithTimeout(runCtx, setupTimeout)
	defer cancelSetup()
	init, err := p.initialize(setupCtx)
	if err != nil {
		return dshACPFailure(setupCtx, "initialize", err)
	}
	servers, notice := filterACPMcpServersForTurn(servers, extractACPMcpCapabilities(init), "dsh", b.cfg)
	params := map[string]any{"cwd": cwd, "mcpServers": servers}
	method := "session/new"
	if resumeID != "" {
		params["sessionId"] = resumeID
		method = "session/resume"
	}
	state, err := p.request(setupCtx, method, params)
	if err != nil {
		result := dshACPFailure(setupCtx, method, err)
		result.ResumeRejected = resumeID != "" && setupCtx.Err() == nil && dshACPResumeRejected(err)
		return result
	}
	id := extractACPSessionID(state)
	if resumeID != "" {
		if id != "" && id != resumeID {
			_ = p.closeSession(id)
			return Result{Status: "failed", Error: "DSH ACP returned a different session on resume", ResumeRejected: true}
		}
		id = resumeID
	}
	if id == "" {
		return Result{Status: "failed", Error: "DSH ACP session/new returned no session ID"}
	}
	defer func() {
		if err := p.closeSession(id); err != nil && result.Status == "completed" {
			result.Status = "failed"
			result.Error = "DSH ACP session close/persistence failed after prompt completion"
		}
	}()
	if opts.Model != "" {
		current, _ := acpConfigOptionCurrentValue(state, "model")
		if opts.Model != current {
			state, err = dshSetACPOption(setupCtx, p, id, "model", opts.Model)
			if err != nil {
				return dshACPFailure(setupCtx, "model selection", err)
			}
		}
	}
	if opts.ThinkingLevel != "" {
		option, ok := parseACPEffortOption(state)
		if !ok || !option.supports(opts.ThinkingLevel) {
			return Result{Status: "failed", Error: "DSH ACP does not advertise the selected reasoning option for this model"}
		}
		if option.CurrentValue != opts.ThinkingLevel {
			if _, err := dshSetACPOption(setupCtx, p, id, option.ConfigID, opts.ThinkingLevel); err != nil {
				return dshACPFailure(setupCtx, "reasoning selection", err)
			}
		}
	}
	if setupCtx.Err() != nil {
		return dshACPFailure(setupCtx, "setup", setupCtx.Err())
	}
	cancelSetup()
	publicID := dshACPSessionPrefix + id
	activeSession.Store(&id)
	trySend(msgCh, Message{Type: MessageStatus, Status: "running", SessionID: publicID})
	streaming.Store(true)
	turnDone := make(chan struct{})
	promptSent := make(chan struct{})
	go func() {
		select {
		case <-turnDone:
			return
		case <-runCtx.Done():
		}
		// Never send cancel ahead of prompt. The timer must be independent
		// of both writes, either of which might block on a stalled process.
		timer := time.NewTimer(dshCancelGrace)
		defer timer.Stop()
		select {
		case <-promptSent:
		case <-turnDone:
			return
		case <-timer.C:
			p.abort()
			return
		}
		// ACP cancel is a notification, not another outstanding request.
		go func() {
			frame, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "session/cancel", "params": map[string]string{"sessionId": id}})
			_ = p.client.writeLine(append(frame, '\n'))
		}()
		select {
		case <-turnDone:
		case <-timer.C:
			p.abort()
		}
	}()
	// v0.19.2 turned FreshFallbackPrompt into a lazy renderer (MUL-11498).
	// Use the same selection Hermes uses: the full fallback prompt only when a
	// resume was expected but did not land, with the continuity notice once.
	turnPrompt, _ := opts.promptForSession(prompt, resumeID != "")
	response, err := p.client.requestAndNotifySent(p.ctx, "session/prompt", map[string]any{
		"sessionId": id,
		"prompt":    []map[string]string{{"type": "text", "text": opts.turnText(turnPrompt, resumeID != "") + notice}},
	}, func() { close(promptSent) })
	close(turnDone)
	streaming.Store(false)
	if runCtx.Err() == nil {
		terminal.Store(true)
	}
	result = Result{Status: "completed", SessionID: publicID}
	if err != nil || runCtx.Err() != nil {
		result = dshACPFailure(runCtx, "session/prompt", err)
		result.SessionID = publicID
		// A transport failure does not prove the prompt was rejected; never
		// re-submit a possibly accepted request as a fresh session.
		return result
	}
	var outcome struct{ StopReason string }
	if json.Unmarshal(response, &outcome) != nil || outcome.StopReason == "" {
		result.Status, result.Error = "failed", "DSH ACP returned no prompt stop reason"
	} else if outcome.StopReason == "cancelled" {
		result.Status, result.Error = "cancelled", "DSH ACP cancelled the prompt"
	} else {
		result.Status, result.Error = failACPRunOnStopReason("DSH ACP", result.Status, result.Error, outcome.StopReason)
	}
	return result
}
