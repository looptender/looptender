//go:build !unix && !windows

package sessionpipe

import "os/exec"

func detach(*exec.Cmd) {}

func alive(int) bool { return false }
