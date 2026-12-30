//go:build !windows

package agent

import (
	"context"
	"os/exec"
)

func newWindowsDshBatchCommand(context.Context, string, []string) *exec.Cmd {
	return nil
}
