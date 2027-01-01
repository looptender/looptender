package factory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/adapter/process"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/userdir"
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
	case "acp":
		if a.ACP == nil {
			return nil, fmt.Errorf("the acp adapter needs its acp settings, and the agent definition has none")
		}
		return runner.NewGenericACP(GenericACPConfig(*a.ACP), dir), nil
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
			Command:      cmd,
			Workdir:      a.Antigravity.Workdir,
			Env:          a.Antigravity.Env,
			Model:        a.Antigravity.Model,
			Effort:       a.Antigravity.Effort,
			Mode:         a.Antigravity.Mode,
			ReadUsage:    AntigravityUsage(cli, a.Antigravity.Env, a.Antigravity.Workdir),
			PolledUsage:  AntigravityPolledUsage(a.Antigravity.Env, ""),
			UsageBinding: AntigravityUsageBinding(cli, a.Antigravity.Env, a.Antigravity.Workdir, ""),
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
			out = append(out, runner.AntigravityUsageBucket{ID: r.ID, Remaining: r.Remaining, Resets: r.ResetsAt})
		}
		return out, nil
	}
}

func AntigravityUsageBinding(cli string, extra map[string]string, workdir, dir string) func() string {
	return func() string {
		env := envvar.WithoutSupervisorSession(os.Environ())
		names := make([]string, 0, len(extra))
		for k, v := range extra {
			env = append(env, k+"="+v)
			names = append(names, k)
		}
		sort.Strings(names)
		program := ""
		if path, err := exec.LookPath(cli); err == nil {
			if id, ok := accounts.ProgramIdentity(path); ok {
				program = path + "\n" + id
			}
		}
		d := dir
		if d == "" {
			d, _ = userdir.Config("accounts")
		}
		var catalog accounts.File
		if d != "" {
			if f, err := accounts.Load(d); err == nil {
				catalog = f
			}
		}
		login := accounts.Context(catalog, accounts.Entry{Provider: "antigravity", Mode: "inherited", CLI: cli, Workdir: workdir}, env)
		h := sha256.New()
		_ = json.NewEncoder(h).Encode([]any{cli, program, names, login})
		return hex.EncodeToString(h.Sum(nil))
	}
}

func AntigravityPolledUsage(extra map[string]string, dir string) func() (time.Time, []runner.AntigravityUsageBucket, bool) {
	if len(extra) != 0 {
		return nil
	}
	return func() (time.Time, []runner.AntigravityUsageBucket, bool) {
		d := dir
		if d == "" {
			var err error
			if d, err = userdir.Config("accounts"); err != nil {
				return time.Time{}, nil, false
			}
		}
		catalog, err := accounts.Load(d)
		if err != nil {
			return time.Time{}, nil, false
		}
		quota, err := accounts.LoadAntigravityQuota(d)
		if err != nil {
			return time.Time{}, nil, false
		}
		return PolledAntigravityBuckets(catalog, quota)
	}
}

func PolledAntigravityBuckets(catalog accounts.File, quota accounts.QuotaFile) (time.Time, []runner.AntigravityUsageBucket, bool) {
	var at time.Time
	var details *accounts.QuotaDetails
	for _, q := range quota.Entries {
		s := q.Success
		if s == nil || s.Reason != "" || s.Details == nil || s.Details.Partial || !s.At.After(at) {
			continue
		}
		for _, e := range catalog.Entries {
			if e.ID == q.ID && e.Provider == "antigravity" && e.Mode == "inherited" && e.Revision == q.Revision && e.Context == q.Context {
				at, details = s.At, s.Details
			}
		}
	}
	if details == nil {
		return time.Time{}, nil, false
	}
	out := make([]runner.AntigravityUsageBucket, 0, len(details.Buckets))
	for _, b := range details.Buckets {
		if len(b.Windows) != 1 {
			return time.Time{}, nil, false
		}
		w := b.Windows[0]
		if w.UsedPercent >= 100 {
			return time.Time{}, nil, false
		}
		bucket := runner.AntigravityUsageBucket{ID: b.Key, Remaining: (100 - w.UsedPercent) / 100}
		if w.ResetsAt != nil {
			bucket.Resets = *w.ResetsAt
		}
		out = append(out, bucket)
	}
	return at, out, true
}

func GenericACPConfig(a config.ACPConfig) runner.AntigravityConfig {
	return runner.AntigravityConfig{
		Command: append([]string(nil), a.Command...),
		Workdir: a.Workdir,
		Env:     a.Env,
		Model:   a.Model,
		Effort:  a.Effort,
	}
}
