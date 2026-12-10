package probe

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/envvar"
)

const KindAntigravity = "antigravity"

var antigravityLevels = []string{"none", "low", "medium", "high", "xhigh", "max"}

var readAntigravityUsage = func(ctx context.Context, cli string, env []string, workdir string) ([]runner.AntigravityUsageBucket, error) {
	raw, err := accounts.ReadAntigravityUsage(ctx, cli, env, workdir)
	if err != nil {
		return nil, err
	}
	rows, ok := accounts.AntigravityUsageRemaining(raw)
	if !ok {
		return nil, errors.New("antigravity usage reading was not in the expected form")
	}
	out := make([]runner.AntigravityUsageBucket, 0, len(rows))
	for _, r := range rows {
		out = append(out, runner.AntigravityUsageBucket{ID: r.ID, Remaining: r.Remaining, ResetsAt: r.ResetsAt})
	}
	return out, nil
}

func runAntigravity(ctx context.Context, c config.Candidate, res Result) Result {
	fail := func(class decide.ErrorClass, detail string) Result {
		res.ErrorClass, res.Detail = string(class), detail
		return res
	}
	if c.Antigravity == nil {
		return fail(decide.ErrUnknown, "not an antigravity agent")
	}
	model, effort := c.Antigravity.Model, c.Antigravity.Effort
	res.Model = model
	switch {
	case !config.ValidAntigravityOption(model):
		return fail(decide.ErrUnknown, "no model named")
	case config.AntigravityOpusModel(model):
		return fail(decide.ErrUnknown, "opus refused")
	}
	family := config.AntigravityModelFamily(model)
	if family == "" {
		return fail(decide.ErrUnknown, "model family unknown")
	}
	cli := c.ProbeCLI()
	if cli == "" {
		cli = "agy"
	}
	var env []string
	for k, v := range c.ProbeEnv() {
		env = append(env, k+"="+v)
	}
	workdir := c.ProbeWorkdir()
	if workdir == "" {
		dir, err := os.MkdirTemp("", "keepgoing-probe-*")
		if err == nil {
			defer os.RemoveAll(dir)
			workdir = dir
		}
	}
	start := time.Now()
	defer func() { res.LatencyMs = time.Since(start).Milliseconds() }()
	timedOut := func() bool { return errors.Is(ctx.Err(), context.DeadlineExceeded) }
	_, code, err := run(ctx, []string{cli, "login", "--status"}, workdir, env, "", 4096)
	res.ExitCode = code
	switch {
	case timedOut():
		res.TimedOut = true
		return fail(decide.ErrUnknown, "timeout")
	case errors.Is(err, exec.ErrNotFound) || code == -1:
		return fail(decide.ErrUnknown, "not runnable")
	case code == 1:
		return fail(decide.ErrAuth, "agy login --status: signed out")
	case code != 0:
		return fail(decide.ErrUnknown, "agy login --status: unexpected exit")
	}
	listed, code, _ := run(ctx, []string{cli, "models"}, workdir, env, "", 64<<10)
	res.ExitCode = code
	switch {
	case timedOut():
		res.TimedOut = true
		return fail(decide.ErrUnknown, "timeout")
	case code != 0:
		return fail(decide.ErrUnknown, "agy models: unexpected exit")
	case !AntigravityModelListed(listed, model, effort):
		return fail(decide.ErrUnknown, "agy models: model not listed")
	}
	buckets, err := readAntigravityUsage(ctx, cli, append(envvar.WithoutSupervisorSession(os.Environ()), env...), workdir)
	switch {
	case timedOut():
		res.TimedOut = true
		return fail(decide.ErrUnknown, "timeout")
	case err != nil:
		return fail(decide.ErrUnknown, "agy /usage: unavailable")
	}
	limits, window := runner.AntigravityFamilyLimit(buckets, family, time.Now())
	if limits.Blocked {
		t := limits.ResetsAt
		res.ResetsAt = &t
		return fail(decide.ErrRateLimit, "agy /usage: "+window.Key+" spent")
	}
	seen := false
	for _, b := range buckets {
		seen = seen || strings.HasPrefix(b.ID, family+"-")
	}
	if !seen {
		return fail(decide.ErrUnknown, "agy /usage: no "+family+" windows")
	}
	res.OK, res.Detail = true, "signed in; model listed; "+family+" windows have room"
	return res
}

func AntigravityModelListed(stdout []byte, model, effort string) bool {
	ids := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(stdout))
	for sc.Scan() {
		id, _, ok := strings.Cut(sc.Text(), "\t")
		if ok && config.ValidAntigravityOption(id) {
			ids[id] = true
		}
	}
	if ids[model] && effort == "" {
		return true
	}
	levelled := false
	for _, level := range antigravityLevels {
		if ids[model+"-"+level] {
			levelled = true
			if effort == "" || level == effort {
				return true
			}
		}
	}
	return ids[model] && !levelled
}
