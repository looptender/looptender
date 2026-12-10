//go:build unix && !linux

package main

import (
	"context"
	"os"
	"os/exec"
)

func adoptCommand(ctx context.Context, c *adoptCandidate, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, c.path, args...)
}

func execAdoptCandidate(c *adoptCandidate, argv, env []string, _ []*os.File) error {
	return execImage(c.path, argv, env)
}

func adoptRunnable() string { return "" }
