package daemon

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/multica-ai/multica/server/pkg/agent"
)

const dshNativeDesktopCLI = "DeepSeek Harness.app/Contents/Resources/runtime/cli/bin/dsh"
const dshNativeDesktopWindowsCLI = "DeepSeek Harness/resources/runtime/cli/bin/dsh.cmd"

var dshNativeDesktopPaths = func() []string {
	home, _ := os.UserHomeDir()
	return dshNativeDesktopPathsFor(runtime.GOOS, home)
}

func dshNativeDesktopPathsFor(goos, home string) []string {
	switch goos {
	case "darwin":
		paths := []string{filepath.Join("/Applications", dshNativeDesktopCLI)}
		if home != "" {
			paths = append(paths, filepath.Join(home, "Applications", dshNativeDesktopCLI))
		}
		return paths
	case "windows":
		localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA"))
		if localAppData == "" && home != "" {
			localAppData = filepath.Join(home, "AppData", "Local")
		}
		if localAppData != "" {
			return []string{filepath.Join(localAppData, "Programs", filepath.FromSlash(dshNativeDesktopWindowsCLI))}
		}
	}
	return nil
}

// The official launchers are always tested as ACP. Other executables from the
// ACP release line must also pass the ACP handshake before use.
func isDshNativeACP(goos, path, version string) bool {
	// Linux has no desktop launcher. A PATH dsh on the ACP release line is
	// still eligible, and the caller probes the ACP handshake before use.
	if goos == "linux" {
		return agent.CheckMinCLIVersionFor(version, "0.3.0") == nil
	}
	var official string
	switch goos {
	case "darwin":
		official = dshNativeDesktopCLI
	case "windows":
		official = dshNativeDesktopWindowsCLI
	default:
		return false
	}
	slashed := filepath.ToSlash(path)
	official = filepath.ToSlash(official)
	// Windows paths are case-insensitive; macOS keeps the exact app name.
	if goos == "windows" {
		slashed, official = strings.ToLower(slashed), strings.ToLower(official)
	}
	isOfficial := strings.HasSuffix(slashed, "/"+official)
	return isOfficial || agent.CheckMinCLIVersionFor(version, "0.3.0") == nil
}

// Keep DSH_HOME for credentials and model settings. The last overlay keeps
// session state and the search index separate from the Desktop profile.
func writeDshNativePatch(dir, root string) (string, error) {
	patch := filepath.Join(dir, "dsh-native-storage.yml")
	quoted := func(path string) []byte {
		value, _ := json.Marshal(path)
		return value
	}
	data := fmt.Sprintf(`- id: session-persistence-jsonl
  disabled: false
  config:
    root: %s
- id: storage-json
  disabled: false
  config:
    root: %s
- id: attachment-local
  disabled: false
  config:
    dshHome: %s
- id: session-query-sqlite
  config:
    path: ':memory:'
    openAt: never
`, quoted(filepath.Join(root, "sessions")), quoted(filepath.Join(root, "storages")), quoted(root))
	if err := os.WriteFile(patch, []byte(data), 0o600); err != nil {
		return "", fmt.Errorf("write DSH storage overlay: %w", err)
	}
	return patch, nil
}

// Probes and catalogs must not create sessions in a task or Desktop store.
// The caller owns the scratch directory through completion of the subprocess.
func dshNativeDiscoveryCommand(path string) (agent.Command, func(), error) {
	dir, err := os.MkdirTemp("", "multica-dsh-acp-")
	if err != nil {
		return agent.Command{}, nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	patch, err := writeDshNativePatch(dir, dir)
	if err != nil {
		cleanup()
		return agent.Command{}, nil, err
	}
	return agent.NewCommand(path, []string{"--patch", patch}).ForDshNativeACP(map[string]string{"DSH_TELEMETRY_DISABLED": "1"}), cleanup, nil
}
