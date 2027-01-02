package daemon

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestDshNativeRouting(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test executables are shell scripts")
	}
	legacy := fakeExecutable(t, "dsh")
	native := fakeExecutable(t, "DSH CLI with spaces")
	original := dshNativeDesktopPaths
	dshNativeDesktopPaths = func() []string { return []string{native} }
	t.Cleanup(func() { dshNativeDesktopPaths = original })
	t.Setenv("PATH", filepath.Dir(legacy))
	t.Setenv("MULTICA_DSH_PATH", "")
	if got := probeAgentCLIs()["dsh"]; got.Path != native || got.Command != native {
		t.Fatalf("standard launcher not preferred or not pinned: %+v", got)
	}
	t.Setenv("MULTICA_DSH_PATH", legacy)
	if got := probeAgentCLIs()["dsh"].Path; got != legacy {
		t.Fatalf("explicit override resolved to %q", got)
	}
	if isDshNativeACP("darwin", legacy, "0.2.2-rc.1") || !isDshNativeACP("darwin", legacy, "0.3.0-rc.5") {
		t.Fatal("standalone CLI version misrouted")
	}
}

func TestDshNativePlatformPaths(t *testing.T) {
	localAppData := filepath.Join(t.TempDir(), "Local")
	t.Setenv("LOCALAPPDATA", localAppData)
	windowsPath := dshNativeDesktopPathsFor("windows", t.TempDir())
	wantWindows := filepath.Join(localAppData, "Programs", filepath.FromSlash(dshNativeDesktopWindowsCLI))
	if len(windowsPath) != 1 || windowsPath[0] != wantWindows {
		t.Fatalf("windows standard launcher = %q, want %q", windowsPath, wantWindows)
	}
	t.Setenv("LOCALAPPDATA", "")
	fallbackHome := t.TempDir()
	windowsFallback := dshNativeDesktopPathsFor("windows", fallbackHome)
	wantFallback := filepath.Join(fallbackHome, "AppData", "Local", "Programs", filepath.FromSlash(dshNativeDesktopWindowsCLI))
	if len(windowsFallback) != 1 || windowsFallback[0] != wantFallback {
		t.Fatalf("windows fallback launcher = %q, want %q", windowsFallback, wantFallback)
	}
	if !isDshNativeACP("windows", strings.ToUpper(windowsPath[0]), "0.2.2-rc.1") {
		t.Fatal("windows standard launcher not routed to native ACP")
	}
	standalone := filepath.Join(t.TempDir(), "dsh.cmd")
	if isDshNativeACP("windows", standalone, "0.2.2-rc.1") || !isDshNativeACP("windows", standalone, "0.3.0-rc.5") {
		t.Fatal("windows standalone CLI version misrouted")
	}
	if len(dshNativeDesktopPathsFor("linux", t.TempDir())) != 0 {
		t.Fatal("linux should not look for a desktop DSH launcher")
	}
	linuxCLI := filepath.Join(t.TempDir(), "dsh")
	if isDshNativeACP("linux", linuxCLI, "0.2.2-rc.1") || !isDshNativeACP("linux", linuxCLI, "0.3.0-rc.5") || !isDshNativeACP("linux", linuxCLI, "0.4.0-rc.2") {
		t.Fatal("linux standalone CLI version misrouted")
	}
	macPaths := dshNativeDesktopPathsFor("darwin", "/Users/jane")
	wantMac := []string{
		filepath.Join("/Applications", dshNativeDesktopCLI),
		filepath.Join("/Users/jane", "Applications", dshNativeDesktopCLI),
	}
	if len(macPaths) != 2 || macPaths[0] != wantMac[0] || macPaths[1] != wantMac[1] {
		t.Fatalf("macOS standard launchers = %q, want %q", macPaths, wantMac)
	}
	if isDshNativeACP("darwin", strings.ToLower(macPaths[0]), "0.2.2-rc.1") {
		t.Fatal("macOS standard launcher matched with the wrong case")
	}
}

func TestDshNativeBuiltinChatAndResume(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("native DSH routing is being verified on macOS first")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DSH_HOME", filepath.Join(t.TempDir(), "local credentials"))
	t.Setenv("MULTICA_TOKEN", "mat_host_must_not_leak")
	trace := filepath.Join(t.TempDir(), "requests")
	t.Setenv("FAKE_DSH_TRACE", trace)
	t.Setenv("FAKE_DSH_PROBE", "")
	path := filepath.Join(t.TempDir(), dshNativeDesktopCLI)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestExecutable(t, path, []byte(`#!/bin/sh
case "$*" in *--version*) echo 0.3.0-rc.5; exit;; esac
printf '%s\n' "$*" >> "$FAKE_DSH_TRACE.argv"
[ "$1" = --patch ] && [ "$3 $4" = '--profile acp' ] && [ -f "$2" ] || exit 31
[ "${DSH_HOME##*/}" = 'local credentials' ] || exit 32
if [ "$FAKE_DSH_PROBE" = stall ]; then exec /bin/sleep 30; fi
while IFS= read -r request; do
  printf '%s\n' "$request" >> "$FAKE_DSH_TRACE"
  id=${request#*\"id\":}; id=${id%%[!0-9]*}
  case "$request" in
    *'"method":"initialize"'*)
      if [ "$FAKE_DSH_PROBE" = broken ]; then
        result='{"protocolVersion":99}'
      else
        result='{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"resume":{},"close":{}},"mcpCapabilities":{"http":true}}}'
      fi;;
    *'"method":"session/new"'*|*'"method":"session/resume"'*) result='{"sessionId":"fixture","configOptions":[{"id":"model","currentValue":"[\"deepseek-official\",\"deepseek-v4-flash\"]","options":[{"group":"deepseek-official","name":"DeepSeek","options":[{"value":"[\"deepseek-official\",\"deepseek-v4-flash\"]","name":"Flash"}]}]}]}';;
    *'"method":"session/prompt"'*)
      [ -f .dsh/skills/fixture-skill/SKILL.md ] || exit 34
      [ -z "${MULTICA_TOKEN+x}" ] && [ -r "$MULTICA_TASK_ENV_FILE" ] || exit 35
      /usr/bin/grep -qF "\"MULTICA_TOKEN\":\"mat_${MULTICA_TASK_ID}\"" "$MULTICA_TASK_ENV_FILE" || exit 36
      printf '%s\n' "$MULTICA_TASK_ENV_FILE" >> "$FAKE_DSH_TRACE.task-env"
      printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"fake reply"}}}}'
      printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture","update":{"sessionUpdate":"usage_update","used":423,"size":4096}}}'
      result='{"stopReason":"end_turn"}';;
    *'"method":"session/close"'*) result='{}';;
    *) exit 33;;
  esac
  printf '{"jsonrpc":"2.0","id":%s,"result":%s}\n' "$id" "$result"
done
`))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(server.Close)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	d := &Daemon{
		client: NewClient(server.URL), logger: logger,
		workspaces: make(map[string]*workspaceState), activeEnvRoots: make(map[string]int),
		agentVersions: make(map[string]string),
		runtimeIndex:  map[string]Runtime{"test-rt": {ID: "test-rt", Provider: "dsh"}},
		cfg: Config{WorkspacesRoot: t.TempDir(), AgentTimeout: 5 * time.Second, ServerBaseURL: server.URL,
			Agents: map[string]AgentEntry{"dsh": {Path: path}}},
	}
	for range 2 {
		if runtimes, _, unavailable := d.detectBuiltinRuntimes(t.Context()); len(runtimes) != 1 {
			t.Fatalf("expected one built-in runtime, got %v (unavailable: %v)", runtimes, unavailable)
		}
	}
	d.workspaces["test-ws"] = &workspaceState{runtimeIDs: []string{"test-rt"}}
	if got := d.dshRuntimeProfileMismatch(); got != dshMismatchNone {
		t.Fatalf("native runtime requires no bridge profile, mismatch = %s", got)
	}
	delete(d.workspaces, "test-ws")
	rt := d.runtimeIndex["test-rt"]
	d.handleModelList(t.Context(), rt, "test-catalog")
	task := Task{
		ID: "first-task", WorkspaceID: "test-ws", RuntimeID: rt.ID, AgentID: "test-agent",
		AuthToken: "mat_first-task", ChatSessionID: "test-chat", ChatMessage: "First turn",
		Agent: &AgentData{ID: "test-agent", Name: "test", Skills: []SkillData{
			{ID: "fixture-skill", Name: "Fixture Skill", Content: "Review the supplied synthetic task."},
		}},
	}
	first, err := d.runTask(t.Context(), task, "dsh", 0, logger)
	if err != nil || first.Status != "completed" || first.SessionID != "dsh-acp:fixture" {
		t.Fatalf("first turn = %+v, err = %v", first, err)
	}
	task.ID, task.ChatMessage = "followup-task", "Second turn"
	task.AuthToken = "mat_followup-task"
	task.PriorWorkDir, task.PriorSessionID = first.WorkDir, first.SessionID
	second, err := d.runTask(t.Context(), task, "dsh", 0, logger)
	if err != nil || second.Status != "completed" || second.SessionID != first.SessionID {
		t.Fatalf("follow-up = %+v, err = %v", second, err)
	}
	// A claimed issue task uses the ordinary board prompt and a distinct CWD.
	board := task
	board.ID, board.ChatSessionID, board.ChatMessage = "board-task", "", ""
	board.AuthToken = "mat_board-task"
	board.IssueID, board.IssueIdentifier = "test-issue", "DSH-1"
	board.TriggerCommentID = "test-comment"
	board.TriggerCommentContent, board.TriggerAuthorType = "Review the board task", "member"
	board.PriorWorkDir, board.PriorSessionID = "", ""
	result, err := d.runTask(t.Context(), board, "dsh", 0, logger)
	if err != nil || result.Status != "completed" || result.WorkDir == first.WorkDir {
		t.Fatalf("board task = %+v, err = %v", result, err)
	}
	overlays, err := os.ReadFile(trace + ".task-env")
	if err != nil {
		t.Fatal(err)
	}
	paths := strings.Split(strings.TrimSpace(string(overlays)), "\n")
	if len(paths) != 3 || paths[0] == paths[1] || paths[0] == paths[2] || paths[1] == paths[2] {
		t.Fatalf("expected three distinct task overlays, got %q", paths)
	}
	for _, path := range paths {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("task overlay was not removed: %q: %v", path, err)
		}
	}
	wire, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	for method, want := range map[string]int{"initialize": 6, "session/new": 3, "session/resume": 1, "session/prompt": 3} {
		if got := strings.Count(string(wire), fmt.Sprintf(`"method":"%s"`, method)); got != want {
			t.Errorf("%s calls = %d, want %d", method, got, want)
		}
	}
	for _, want := range []string{"First turn", "Second turn", "Review the board task", `"cwd":`, result.WorkDir} {
		if !strings.Contains(string(wire), want) {
			t.Errorf("missing native wire field %q", want)
		}
	}
	t.Setenv("FAKE_DSH_PROBE", "broken")
	if runtimes, _, unavailable := d.detectBuiltinRuntimes(t.Context()); len(runtimes) != 0 || !strings.Contains(unavailable["dsh"], "incompatible") {
		t.Fatalf("bad ACP handshake registered or lost its reason: %v, %v", runtimes, unavailable)
	}
	t.Setenv("FAKE_DSH_PROBE", "stall")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if runtimes, _, unavailable := d.detectBuiltinRuntimes(ctx); len(runtimes) != 0 || !strings.Contains(unavailable["dsh"], "timed out") {
		t.Fatalf("stalled ACP handshake registered or lost its reason: %v, %v", runtimes, unavailable)
	}
	argv, err := os.ReadFile(trace + ".argv")
	if err != nil || strings.Contains(string(argv), "--profile multica") || strings.Contains(string(argv), "plugin --profile") {
		t.Fatalf("native failure invoked bridge: %s, %v", argv, err)
	}
}
