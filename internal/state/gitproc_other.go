//go:build !unix

package state

import "os/exec"

func gitProcessGroup(*exec.Cmd) {}
