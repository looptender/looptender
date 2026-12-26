//go:build !unix

package live

import "os/exec"

func detach(*exec.Cmd) {}
