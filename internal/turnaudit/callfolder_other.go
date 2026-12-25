//go:build !windows

package turnaudit

import "os/exec"

func restrictToUser(string) error { return nil }

func runTree(cmd *exec.Cmd) error { return cmd.Run() }
