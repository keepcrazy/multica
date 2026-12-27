package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	dshFixtureModelOne = `["provider-one","model:one/with\"quote"]`
	dshFixtureModelTwo = `["another/provider","second:model"]`
	dshFixtureSecret   = "opaque-credential-never-log"
)

// A portable fake ACP CLI. The parent invokes this test binary explicitly;
// neither probe nor model discovery ever resolves an installed DSH CLI.
func TestDshACPFixture(t *testing.T) {
	mode := os.Getenv("MULTICA_DSH_TEST_MODE")
	if mode == "" {
		return
	}
	if mode == "hold" {
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	assert := func(ok bool) {
		if !ok {
			panic("fake DSH protocol assertion failed")
		}
	}
	args := os.Args[len(os.Args)-4:]
	assert(args[0] == "--patch" && args[2] == "--profile" && args[3] == "acp")
	_, err := os.Stat(args[1])
	assert(err == nil)
	store := os.Getenv("MULTICA_DSH_TEST_STORE")
	trace, err := os.OpenFile(filepath.Join(store, "trace"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	assert(err == nil)
	defer trace.Close()
	reader := bufio.NewScanner(os.Stdin)
	writer := json.NewEncoder(os.Stdout)
	read := func() map[string]any {
		if !reader.Scan() {
			return nil
		}
		var frame map[string]any
		assert(json.Unmarshal(reader.Bytes(), &frame) == nil)
		return frame
	}
	write := func(frame any) { assert(writer.Encode(frame) == nil) }
	reply := func(id, result any) { write(map[string]any{"jsonrpc": "2.0", "id": id, "result": result}) }
	fail := func(id any, code int, detail string) {
		write(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": "Internal error", "data": detail}})
	}
	var sessionID, model, effort string
	model = dshFixtureModelOne
	state := func(fresh bool) map[string]any {
		levels := []map[string]string{{"value": "", "name": "Provider default"}, {"value": "high", "name": "High"}}
		if model == dshFixtureModelTwo {
			levels = []map[string]string{{"value": "low", "name": "Low"}, {"value": "max", "name": "Max"}}
		}
		res := map[string]any{"configOptions": []any{
			map[string]any{"id": "model", "category": "model", "currentValue": model, "options": []any{
				map[string]any{"group": "provider-one", "name": "Provider One", "options": []map[string]string{{"value": dshFixtureModelOne, "name": "One"}}},
				map[string]any{"group": "another/provider", "name": "Provider Two", "options": []map[string]string{{"value": dshFixtureModelTwo, "name": "Two"}}},
			}},
			map[string]any{"id": "reasoning_effort", "category": "thought_level", "currentValue": effort, "options": levels},
		}}
		if fresh {
			res["sessionId"] = sessionID
		}
		return res
	}
	update := func(id string, data any) {
		write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": id, "update": data}})
	}
	permission := func(id, sid string, options []map[string]string, want string) {
		write(map[string]any{"jsonrpc": "2.0", "id": id, "method": "session/request_permission", "params": map[string]any{
			"sessionId": sid, "toolCall": map[string]string{"toolCallId": "call"}, "options": options,
		}})
		answer := read()
		assert(answer["id"] == id)
		assert(answer["result"].(map[string]any)["outcome"].(map[string]any)["optionId"] == want)
	}
	for frame := read(); frame != nil; frame = read() {
		method := frame["method"].(string)
		_, _ = fmt.Fprintln(trace, method)
		params := frame["params"].(map[string]any)
		switch method {
		case "initialize":
			if mode == "bad-init" {
				reply(frame["id"], map[string]any{"protocolVersion": 2})
				continue
			}
			reply(frame["id"], map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{
				"mcpCapabilities": map[string]bool{"http": true}, "sessionCapabilities": map[string]any{"resume": map[string]any{}, "close": map[string]any{}},
			}})
		case "session/new", "session/resume":
			cwd, _ := params["cwd"].(string)
			ours, _ := os.Stat(".")
			requested, _ := os.Stat(cwd)
			assert(filepath.IsAbs(cwd) && requested != nil && os.SameFile(ours, requested))
			servers := params["mcpServers"].([]any)
			if os.Getenv("MULTICA_DSH_TEST_MCP") == "1" {
				assert(len(servers) == 2)
				stdio, http := servers[0].(map[string]any), servers[1].(map[string]any)
				assert(filepath.IsAbs(stdio["command"].(string)))
				assert(http["type"] == "http" && http["headers"].([]any)[0].(map[string]any)["value"] == dshFixtureSecret)
			} else {
				assert(len(servers) == 0)
			}
			if method == "session/new" {
				file, err := os.CreateTemp(store, "session-")
				assert(err == nil)
				sessionID = filepath.Base(file.Name())
				_ = file.Close()
			} else {
				sessionID = params["sessionId"].(string)
				_, err := os.Stat(filepath.Join(store, sessionID))
				if err != nil {
					fail(frame["id"], -32602, "session is not resumable: "+sessionID)
					continue
				}
				// A runtime that emits replay during setup must not duplicate
				// previous history in the current task transcript.
				update(sessionID, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": "old history"}})
			}
			reply(frame["id"], state(method == "session/new"))
		case "session/set_config_option":
			assert(params["sessionId"] == sessionID)
			value := params["value"].(string)
			switch params["configId"] {
			case "model":
				assert(value == dshFixtureModelOne || value == dshFixtureModelTwo)
				model, effort = value, ""
				if model == dshFixtureModelTwo {
					effort = "low"
				}
			case "reasoning_effort":
				assert(model == dshFixtureModelTwo && value == "max")
				effort = value
			default:
				panic("unexpected config option")
			}
			reply(frame["id"], state(false))
		case "session/prompt":
			assert(params["sessionId"] == sessionID)
			assert(mode != "discovery" && mode != "probe")
			text := params["prompt"].([]any)[0].(map[string]any)["text"]
			assert(text == os.Getenv("MULTICA_DSH_TEST_PROMPT"))
			if os.Getenv("MULTICA_DSH_TEST_MCP") == "1" {
				assert(model == dshFixtureModelTwo && effort == "max")
			}
			switch mode {
			case "crash":
				os.Exit(7)
			case "auth":
				_, _ = fmt.Fprintln(os.Stderr, dshFixtureSecret)
				fail(frame["id"], -32603, "turn failed: HTTP 401 Unauthorized api_key="+dshFixtureSecret)
				continue
			case "wait", "wait-child":
				if mode == "wait-child" {
					exe, _ := os.Executable()
					child := exec.Command(exe, "-test.run=^TestDshACPFixture$")
					child.Env = append(os.Environ(), "MULTICA_DSH_TEST_MODE=hold")
					assert(child.Start() == nil)
					assert(os.WriteFile(filepath.Join(store, "child"), []byte(fmt.Sprint(child.Process.Pid)), 0o600) == nil)
				}
				assert(os.WriteFile(filepath.Join(store, "prompt-ready"), nil, 0o600) == nil)
				cancel := read()
				assert(cancel["method"] == "session/cancel" && cancel["id"] == nil)
				_, _ = fmt.Fprintln(trace, "session/cancel")
				if mode == "wait-child" {
					// Both the CLI and its tool ignore cancellation. The
					// adapter must force cleanup after the protocol grace.
					time.Sleep(time.Minute)
					os.Exit(9)
				}
				reply(frame["id"], map[string]string{"stopReason": "cancelled"})
				continue
			}
			update(sessionID, map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]string{"type": "text", "text": "thinking"}})
			update(sessionID, map[string]any{"sessionUpdate": "tool_call", "toolCallId": "call", "title": "mcp:actual-tool", "kind": "other", "status": "in_progress", "rawInput": `{"broken"`})
			options := []map[string]string{{"optionId": "allow-once", "kind": "allow_once"}, {"optionId": "reject-once", "kind": "reject_once"}}
			permission("allow", sessionID, options, "allow-once")
			permission("denied", sessionID, []map[string]string{{"optionId": "allow-always", "kind": "allow_always"}, options[1]}, "reject-once")
			permission("foreign", "foreign-session", options, "reject-once")
			update(sessionID, map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "call", "status": "completed", "content": []any{map[string]any{"type": "content", "content": map[string]string{"type": "text", "text": "tool output"}}}})
			update("foreign-session", map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": "foreign history"}})
			update(sessionID, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": "task complete"}})
			update(sessionID, map[string]any{"sessionUpdate": "usage_update", "used": 83, "size": 1000, "usage": map[string]int{"inputTokens": 83}})
			reply(frame["id"], map[string]string{"stopReason": "end_turn"})
		case "session/close":
			assert(params["sessionId"] == sessionID)
			reply(frame["id"], map[string]any{})
		default:
			panic("unexpected ACP method")
		}
	}
	os.Exit(0)
}

func dshACPFixtureConfig(t *testing.T, mode string) Config {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	store := t.TempDir()
	patch := filepath.Join(store, "storage patch.yml")
	if err := os.WriteFile(patch, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return Config{ExecutablePath: exe, LaunchPrefix: []string{"-test.run=^TestDshACPFixture$", "--", "--patch", patch}, DshNativeACP: true,
		Env: map[string]string{"MULTICA_DSH_TEST_MODE": mode, "MULTICA_DSH_TEST_STORE": store, "MULTICA_DSH_TEST_PROMPT": "say done"}}
}

func dshACPTrace(t *testing.T, cfg Config) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(cfg.Env["MULTICA_DSH_TEST_STORE"], "trace"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func dshACPTestRun(t *testing.T, ctx context.Context, cfg Config, opts ExecOptions) (*Session, Result, []Message) {
	t.Helper()
	b, err := New("dsh", cfg)
	if err != nil {
		t.Fatal(err)
	}
	session, err := b.Execute(ctx, cfg.Env["MULTICA_DSH_TEST_PROMPT"], opts)
	if err != nil {
		t.Fatal(err)
	}
	var messages []Message
	for message := range session.Messages {
		messages = append(messages, message)
	}
	return session, <-session.Result, messages
}

func TestDshACPNativeProbeAndModels(t *testing.T) {
	cfg := dshACPFixtureConfig(t, "probe")
	cmd := NewCommand(cfg.ExecutablePath, cfg.LaunchPrefix).ForDshNativeACP(cfg.Env)
	if err := ProbeDshNativeACP(t.Context(), cmd); err != nil {
		t.Fatal(err)
	}
	if got := dshACPTrace(t, cfg); got != "initialize\n" {
		t.Fatalf("probe performed more than a handshake: %s", got)
	}
	cfg = dshACPFixtureConfig(t, "discovery")
	cmd = NewCommand(cfg.ExecutablePath, cfg.LaunchPrefix).ForDshNativeACP(cfg.Env)
	catalog, err := ListModels(t.Context(), "dsh", cmd)
	if err != nil || len(catalog.Models) != 2 || catalog.Fallback {
		t.Fatalf("catalog = %+v, err = %v", catalog, err)
	}
	first, second := catalog.Models[0], catalog.Models[1]
	if first.ID != dshFixtureModelOne || first.Provider != "provider-one" || !first.Default || first.Thinking == nil || len(first.Thinking.SupportedLevels) != 1 ||
		second.ID != dshFixtureModelTwo || second.Provider != "another/provider" || second.Thinking == nil || second.Thinking.DefaultLevel != "low" || len(second.Thinking.SupportedLevels) != 2 {
		t.Fatalf("wrong native options: %+v %+v", first, second)
	}
	if got := dshACPTrace(t, cfg); got != "initialize\nsession/new\nsession/set_config_option\nsession/close\n" {
		t.Fatalf("discovery performed a prompt or failed to close: %s", got)
	}
	bad := dshACPFixtureConfig(t, "bad-init")
	if err := ProbeDshNativeACP(t.Context(), NewCommand(bad.ExecutablePath, bad.LaunchPrefix).ForDshNativeACP(bad.Env)); err == nil || !strings.Contains(err.Error(), "incompatible") {
		t.Fatalf("incompatible handshake = %v", err)
	}
}

func TestDshACPNativeExecuteResumeAndUsage(t *testing.T) {
	cfg := dshACPFixtureConfig(t, "run")
	cfg.Env["MULTICA_DSH_TEST_MCP"] = "1"
	var usageCalls atomic.Int32
	config, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{
		"local":  map[string]string{"command": cfg.ExecutablePath},
		"remote": map[string]any{"type": "http", "url": "https://example.invalid/mcp", "headers": map[string]string{"Authorization": dshFixtureSecret}},
	}})
	opts := ExecOptions{Cwd: t.TempDir(), Model: dshFixtureModelTwo, ThinkingLevel: "max", McpConfig: config, OnUsage: func(map[string]TokenUsage) { usageCalls.Add(1) }}
	_, first, events := dshACPTestRun(t, t.Context(), cfg, opts)
	if first.Status != "completed" || first.Output != "task complete" || !strings.HasPrefix(first.SessionID, dshACPSessionPrefix) || first.Usage != nil || usageCalls.Load() != 0 {
		t.Fatalf("first native turn: %+v", first)
	}
	if len(events) != 5 || events[0].SessionID != first.SessionID || events[1].Type != MessageThinking || events[2].Tool != "mcp:actual-tool" || events[2].Input["raw"] != `{"broken"` || events[3].Output != "tool output" || events[4].Content != "task complete" {
		t.Fatalf("native events: %+v", events)
	}
	opts.ResumeSessionID = first.SessionID
	cfg.Env["MULTICA_DSH_TEST_PROMPT"] = "continue board task"
	_, resumed, _ := dshACPTestRun(t, t.Context(), cfg, opts)
	if resumed.Status != "completed" || resumed.SessionID != first.SessionID || resumed.Output != first.Output {
		t.Fatalf("resumed turn: %+v", resumed)
	}
	opts.ResumeSessionID = ""
	_, other, _ := dshACPTestRun(t, t.Context(), cfg, opts)
	if other.Status != "completed" || other.SessionID == first.SessionID {
		t.Fatalf("independent conversation: %+v", other)
	}
	// Same protocol, but a different isolated store must not be able to
	// resume the previous device/agent's session ID.
	foreign := dshACPFixtureConfig(t, "run")
	opts = ExecOptions{Cwd: t.TempDir(), ResumeSessionID: first.SessionID}
	_, refused, _ := dshACPTestRun(t, t.Context(), foreign, opts)
	if refused.Status != "failed" || !refused.ResumeRejected || strings.Contains(dshACPTrace(t, foreign), "session/prompt") {
		t.Fatalf("foreign store resume: %+v", refused)
	}
}

func TestDshACPProtocolMismatchBeforeLaunch(t *testing.T) {
	for _, tc := range []struct {
		native bool
		id     string
	}{{true, "legacy-id"}, {true, dshACPSessionPrefix}, {false, dshACPSessionPrefix + "native-id"}} {
		cfg := Config{ExecutablePath: missingAgentExecutable(t, "dsh"), DshNativeACP: tc.native, Env: map[string]string{}}
		_, result, _ := dshACPTestRun(t, t.Context(), cfg, ExecOptions{ResumeSessionID: tc.id})
		if !result.ResumeRejected || result.Status != "failed" {
			t.Fatalf("mismatch accepted: %+v", result)
		}
	}
}

func TestDshACPProviderAuthFailureAndCrash(t *testing.T) {
	for _, mode := range []string{"auth", "crash"} {
		t.Run(mode, func(t *testing.T) {
			cfg := dshACPFixtureConfig(t, mode)
			var logs bytes.Buffer
			cfg.Logger = slog.New(slog.NewTextHandler(&logs, nil))
			_, result, _ := dshACPTestRun(t, t.Context(), cfg, ExecOptions{Cwd: t.TempDir()})
			if result.Status != "failed" || result.ResumeRejected || strings.Count(dshACPTrace(t, cfg), "session/prompt") != 1 {
				t.Fatalf("%s result: %+v", mode, result)
			}
			if mode == "auth" && (!strings.Contains(result.Error, "unauthorized") || strings.Contains(result.Error+logs.String(), dshFixtureSecret)) {
				t.Fatalf("auth failure misclassified or leaked: %+v / %s", result, logs.String())
			}
		})
	}
}

func TestDshACPCancellationAndTimeout(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		cfg := dshACPFixtureConfig(t, "wait")
		var ctx context.Context
		var stop func()
		if timeout {
			expiring := newExpirableContext()
			ctx, stop = expiring, expiring.expire
		} else {
			ctx, stop = context.WithCancel(t.Context())
		}
		b, _ := New("dsh", cfg)
		session, err := b.Execute(ctx, cfg.Env["MULTICA_DSH_TEST_PROMPT"], ExecOptions{Cwd: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		waitForTestFile(t, filepath.Join(cfg.Env["MULTICA_DSH_TEST_STORE"], "prompt-ready"))
		stop()
		for range session.Messages {
		}
		result := <-session.Result
		want := "cancelled"
		if timeout {
			want = "timeout"
		}
		if result.Status != want || result.ResumeRejected || !session.CleanupRequired || session.TerminalObserved() || !strings.Contains(dshACPTrace(t, cfg), "session/cancel\nsession/close") {
			t.Fatalf("cancel/timeout: %+v, trace=%s", result, dshACPTrace(t, cfg))
		}
	}
}
