//go:build windows

package agent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func newWindowsDshBatchCommand(ctx context.Context, path string, args []string) *exec.Cmd {
	comspec := os.Getenv("COMSPEC")
	if comspec == "" {
		root := os.Getenv("SystemRoot")
		if root == "" {
			root = `C:\Windows`
		}
		comspec = filepath.Join(root, "System32", "cmd.exe")
	}
	cmd := exec.CommandContext(ctx, comspec)
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: windowsBatchCommandLine(comspec, path, args)}
	return cmd
}
