//go:build !windows

package winbatch

import "os/exec"

func Quote(*exec.Cmd) {}
