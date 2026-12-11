package factory

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/adapter/process"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/envvar"
)

func New(a config.Agent, stateDir, target string) (adapter.Adapter, error) {
	dir := filepath.Join(stateDir, "targets", target)
	switch a.Adapter {
	case "bb":
		return bb.New(*a.BB).WithStateDir(dir), nil
	case "process":
		return process.New(*a.Process), nil
	case "cursor":
		if a.Cursor.ACP() {
			return GrokACP(*a.Cursor, dir), nil
		}
		return runner.NewCursor(*a.Cursor, dir), nil
	case "sessionpipe":
		if a.Sessionpipe == nil {
			return nil, fmt.Errorf("the sessionpipe adapter needs its sessionpipe settings, and the agent definition has none")
		}
		return sessionpipe.New(*a.Sessionpipe, dir), nil
	case "antigravity":
		cli := a.Antigravity.CLI
		if cli == "" {
			cli = "agy"
		}
		cmd := []string{cli, "acp", "--stdio"}
		if a.Antigravity.Sandbox {
			cmd = append(cmd, "--sandbox")
		}
		if a.Antigravity.Agent != "" {
			cmd = append(cmd, "--agent", a.Antigravity.Agent)
		}
		for _, addDir := range a.Antigravity.AddDirs {
			cmd = append(cmd, "--add-dir", addDir)
		}
		return runner.NewAntigravity(runner.AntigravityConfig{
			Command:   cmd,
			Workdir:   a.Antigravity.Workdir,
			Env:       a.Antigravity.Env,
			Model:     a.Antigravity.Model,
			Effort:    a.Antigravity.Effort,
			ReadUsage: AntigravityUsage(cli, a.Antigravity.Env, a.Antigravity.Workdir),
		}, dir), nil
	}
	if h, ok := runner.New(a, dir); ok {
		return h, nil
	}
	if _, registered := runner.SpecFor(a.Adapter); registered || a.Adapter == config.CustomAdapter {
		return nil, fmt.Errorf("the %s adapter needs its %s settings, and the agent definition has none", a.Adapter, a.Adapter)
	}
	return nil, fmt.Errorf("unknown adapter %q", a.Adapter)
}

type Func func(a config.Agent, stateDir, target string) (adapter.Adapter, error)

func AntigravityUsage(cli string, extra map[string]string, workdir string) func(context.Context) ([]runner.AntigravityUsageBucket, error) {
	return func(ctx context.Context) ([]runner.AntigravityUsageBucket, error) {
		env := envvar.WithoutSupervisorSession(os.Environ())
		for k, v := range extra {
			env = append(env, k+"="+v)
		}
		raw, err := accounts.ReadAntigravityUsage(ctx, cli, env, workdir)
		if err != nil {
			return nil, err
		}
		rows, ok := accounts.AntigravityUsageRemaining(raw)
		if !ok {
			return nil, fmt.Errorf("antigravity usage reading was not in the expected form")
		}
		out := make([]runner.AntigravityUsageBucket, 0, len(rows))
		for _, r := range rows {
			out = append(out, runner.AntigravityUsageBucket{ID: r.ID, Remaining: r.Remaining, ResetsAt: r.ResetsAt})
		}
		return out, nil
	}
}
