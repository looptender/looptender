package factory

import (
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
)

func GrokACPCommand(c config.Cursor) []string {
	cli := c.CLI
	if cli == "" {
		cli = "grok"
	}
	cmd := []string{cli, "agent", "--no-leader"}
	if c.Model != "" {
		cmd = append(cmd, "--model", c.Model)
	}
	return append(cmd, "stdio")
}

func GrokACP(c config.Cursor, dir string) *runner.Antigravity {
	return runner.NewAntigravity(runner.AntigravityConfig{
		Command:      GrokACPCommand(c),
		Workdir:      c.Workdir,
		Env:          c.Env,
		Model:        c.Model,
		Profile:      runner.ACPProfileGrok,
		Authenticate: c.Authenticate,
	}, dir)
}
