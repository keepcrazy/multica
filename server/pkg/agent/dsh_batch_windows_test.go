//go:build windows

package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDshNativeBatchInvocationPreservesSpacedAndAmpersandArguments(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "space & dir")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	batch := filepath.Join(dir, "fake dsh.cmd")
	script := "@echo off\r\necho \"%~1\" \"%~2\"\r\n"
	if err := os.WriteFile(batch, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	patch := filepath.Join(dir, "patch with spaces.yml")
	cmd := Command{Path: batch, dshNativeACP: true}.exec(t.Context(), "--patch", patch)
	out, err := outputOwned(cmd, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(out)); got != `"--patch" "`+patch+`"` {
		t.Fatalf("batch launcher received %q", got)
	}
}
