package schedule

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/billingenv"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/winbatch"
)

const (
	maxOutputBytes          = 8 << 20
	legacySupervisedLoopVar = "KEEPGOING_SUPERVISED_LOOP"
	claudeFolderVar         = "CLAUDE_CONFIG_DIR"
)

type ProcessExecutor struct {
	Dir  string
	cli  map[string]string
	self string
}

type command struct {
	argv  []string
	env   []string
	stdin []byte
	spec  *runner.Spec
}

func (p ProcessExecutor) buildCommand(job Job, promptFile string, base []string) (command, error) {
	spec, ok := runner.SpecForProvider(job.Route.Provider)
	if !ok || !supportedProviders[job.Route.Provider] {
		return command{}, errors.New("provider is not supported")
	}
	set := runner.Settings{CLI: spec.DefaultCLI, Workdir: job.Workdir, Model: job.Route.Model, Options: map[string]string{}}
	if cli := p.cli[job.Route.Provider]; cli != "" {
		set.CLI = cli
	}
	if job.Route.Effort != "" {
		set.Options["effort"] = job.Route.Effort
	}
	c := command{argv: spec.Argv(set, "", promptFile), env: envvar.WithoutSupervisorSession(base), spec: spec}
	switch job.Route.Provider {
	case "claude-code":
		c.env = billingenv.WithoutBilling(billingenv.Claude, c.env)
	case "codex":
		c.env = billingenv.WithoutBilling(billingenv.Codex, c.env)
	}
	if spec.AccountEnv != "" && job.Route.AccountDir != "" {
		c.env = append(c.env, spec.AccountEnv+"="+job.Route.AccountDir)
	}
	if spec.Prompt == runner.PromptStdin {
		c.stdin = job.Prompt
	}
	return c, nil
}

func DefaultClaudeFolder() (dir string, fromVariable bool, err error) {
	dir, fromVariable = os.LookupEnv(claudeFolderVar)
	if !fromVariable {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", false, err
		}
		dir = accounts.ClaudeDefaultDirectory(home)
	}
	if !filepath.IsAbs(dir) {
		return "", fromVariable, errors.New("the default Claude Code folder is not an absolute path")
	}
	return dir, fromVariable, nil
}

type boundedBuffer struct {
	buf  bytes.Buffer
	over bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if room := maxOutputBytes - b.buf.Len(); room < len(p) {
		b.over = true
		if room > 0 {
			b.buf.Write(p[:room])
		}
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (p ProcessExecutor) Run(ctx context.Context, job Job, started func(pid int) error) Result {
	if job.Command != nil {
		return p.runCommand(ctx, job, started)
	}
	var promptFile string
	if spec, ok := runner.SpecForProvider(job.Route.Provider); ok && spec.Prompt == runner.PromptFile {
		if err := os.MkdirAll(p.Dir, 0o700); err != nil {
			return Result{}
		}
		f, err := os.CreateTemp(p.Dir, "prompt-*.txt")
		if err != nil {
			return Result{}
		}
		promptFile = f.Name()
		defer os.Remove(promptFile)
		_, werr := f.Write(job.Prompt)
		if cerr := f.Close(); werr != nil || cerr != nil {
			return Result{}
		}
	}
	c, err := p.buildCommand(job, promptFile, os.Environ())
	if err != nil {
		return Result{}
	}
	res, out := runProcess(ctx, job.Timeout, c.argv, job.Workdir, c.env, c.stdin, started)
	if res.ExitCode == nil || out.over {
		return res
	}
	code := *res.ExitCode
	reading := c.spec.Read(runner.Status{ExitCodeKnown: true, Phase: runner.Finished, ExitCode: code, Stdout: out.buf.Bytes()})
	res.Completed = reading.Completed && code == 0
	if !res.Completed && reading.Class != decide.ErrNone && reading.Class != "" {
		res.Class = string(reading.Class)
	}
	res.Declined = decide.Declined(reading.Class)
	return res
}

func (p ProcessExecutor) runCommand(ctx context.Context, job Job, started func(pid int) error) Result {
	self := p.self
	if self == "" {
		exe, err := os.Executable()
		if err != nil {
			return Result{}
		}
		self = exe
	}
	if err := os.MkdirAll(p.Dir, 0o700); err != nil {
		return Result{}
	}
	argv := append([]string{self}, job.Command...)
	env := slices.DeleteFunc(envvar.WithoutSupervisorSession(os.Environ()), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return name == control.SupervisedLoopVar || name == legacySupervisedLoopVar
	})
	res, out := runProcess(ctx, job.Timeout, argv, p.Dir, env, nil, started)
	if res.ExitCode == nil || out.over {
		return res
	}
	res.Completed, res.Partial = readCommandResult(*res.ExitCode, out.buf.Bytes())
	return res
}

func runProcess(ctx context.Context, timeout time.Duration, argv []string, dir string, env []string, stdin []byte, started func(pid int) error) (Result, *boundedBuffer) {
	out := &boundedBuffer{}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, argv[0], argv[1:]...)
	cmd.Dir = filepath.Clean(dir)
	cmd.Env = env
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	cmd.Stdout = out
	cmd.Stderr = nil
	ownProcessGroup(cmd)
	cmd.WaitDelay = 10 * time.Second
	winbatch.Quote(cmd)
	if err := cmd.Start(); err != nil {
		return Result{Unsafe: errors.Is(err, winbatch.ErrUnsafe)}, out
	}
	res := Result{Started: true}
	if err := started(cmd.Process.Pid); err != nil {
		cancel()
		_ = cmd.Wait()
		res.Stopped = true
		return res, out
	}
	waitErr := cmd.Wait()
	switch {
	case errors.Is(runCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil:
		res.TimedOut = true
		return res, out
	case ctx.Err() != nil:
		res.Stopped = true
		return res, out
	}
	code := 0
	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) {
		code = exitErr.ExitCode()
	} else if waitErr != nil {
		return res, out
	}
	res.ExitCode = &code
	return res, out
}
