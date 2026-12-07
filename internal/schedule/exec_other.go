//go:build !unix

package schedule

import "os/exec"

func ownProcessGroup(*exec.Cmd) {}

func processAlive(int) bool { return false }
