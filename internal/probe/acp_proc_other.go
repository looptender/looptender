//go:build !unix

package probe

import "os/exec"

func configureACPProbeProcess(*exec.Cmd) {}

func killACPProbeProcess(cmd *exec.Cmd) {
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}
