//go:build unix

package schedule

import (
	"os/exec"
	"syscall"
)

// ownProcessGroup starts the agent in its own process group and ends the
// whole group when the attempt is stopped or times out.
func ownProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
