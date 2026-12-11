package probe

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/envvar"
)

const KindGrok = "grok"

func runGrok(ctx context.Context, c config.Candidate, res Result) Result {
	fail := func(class decide.ErrorClass, detail string) Result {
		res.ErrorClass, res.Detail = string(class), detail
		return res
	}
	if c.Cursor == nil || !c.Cursor.ACP() {
		return fail(decide.ErrUnknown, "not a Grok Build ACP agent")
	}
	model := c.Cursor.Model
	res.Model = model
	cli := c.ProbeCLI()
	if cli == "" {
		cli = "grok"
	}
	envMap := c.ProbeEnv()
	env := envvar.WithoutSupervisorSession(os.Environ())
	for k, v := range envMap {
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
	cmd := exec.CommandContext(ctx, cli, "agent", "--no-leader", "stdio")
	cmd.Dir, cmd.Env, cmd.WaitDelay = workdir, env, 2*time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fail(decide.ErrUnknown, "not runnable")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fail(decide.ErrUnknown, "not runnable")
	}
	if err := cmd.Start(); err != nil {
		return fail(decide.ErrUnknown, "not runnable")
	}
	out, err := runner.ProbeGrokACP(ctx, stdout, stdin, runner.GrokACPSettings{Model: model, Authenticate: c.Cursor.Authenticate && runner.GrokStoredLogin(envMap)})
	_ = stdin.Close()
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		res.TimedOut = true
		return fail(decide.ErrUnknown, "timeout")
	case out.SignInNeeded:
		return fail(decide.ErrAuth, "grok agent: sign-in needed")
	case err != nil || !out.Ready:
		return fail(decide.ErrUnknown, "grok agent: handshake failed")
	case !out.ModelListed:
		return fail(decide.ErrUnknown, "grok agent: model not listed")
	}
	res.OK, res.Detail = true, "handshake complete; model listed; no model request"
	return res
}
