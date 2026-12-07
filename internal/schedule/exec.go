package schedule

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/envvar"
)

// maxOutputBytes bounds the output kept to read the structured result.
const maxOutputBytes = 8 << 20

// ProcessExecutor runs a route's provider in headless mode, one fresh
// session per attempt, through the runner's provider specification.
type ProcessExecutor struct {
	// Dir holds private prompt files for providers that read the prompt
	// from a file.
	Dir string
	// cli overrides a provider's executable, for tests.
	cli map[string]string
}

// command is what one attempt runs.
type command struct {
	argv  []string
	env   []string
	stdin []byte
	spec  *runner.Spec
}

// buildCommand turns a job into a command. promptFile is the private file
// holding the prompt, for providers that read one.
func (p ProcessExecutor) buildCommand(job Job, promptFile string, base []string) (command, error) {
	spec, ok := runner.SpecForProvider(job.Route.Provider)
	if !ok || !supportedProviders[job.Route.Provider] {
		return command{}, errors.New("provider is not supported")
	}
	set := runner.Settings{CLI: spec.DefaultCLI, Workdir: job.Workdir, Model: job.Route.Model, Options: map[string]string{}}
	if cli := p.cli[job.Route.Provider]; cli != "" {
		set.CLI = cli
	}
	if job.Route.Effort != "" && job.Route.Provider == "claude-code" {
		set.Options["effort"] = job.Route.Effort
	}
	c := command{argv: spec.Argv(set, "", promptFile), env: envvar.WithoutSupervisorSession(base), spec: spec}
	if spec.AccountEnv != "" && job.Route.AccountDir != "" {
		c.env = append(c.env, spec.AccountEnv+"="+job.Route.AccountDir)
	}
	if spec.Prompt == runner.PromptStdin {
		c.stdin = job.Prompt
	}
	return c, nil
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

// Run runs one attempt.
func (p ProcessExecutor) Run(ctx context.Context, job Job, started func(pid int) error) Result {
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
	runCtx, cancel := context.WithTimeout(ctx, job.Timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, c.argv[0], c.argv[1:]...)
	cmd.Dir = filepath.Clean(job.Workdir)
	cmd.Env = c.env
	if c.stdin != nil {
		cmd.Stdin = bytes.NewReader(c.stdin)
	}
	var out boundedBuffer
	cmd.Stdout = &out
	cmd.Stderr = nil // never read: it may hold prose
	ownProcessGroup(cmd)
	cmd.WaitDelay = 10 * time.Second
	if err := cmd.Start(); err != nil {
		return Result{}
	}
	res := Result{Started: true}
	if err := started(cmd.Process.Pid); err != nil {
		cancel()
		_ = cmd.Wait()
		res.Stopped = true
		return res
	}
	waitErr := cmd.Wait()
	switch {
	case errors.Is(runCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil:
		res.TimedOut = true
		return res
	case ctx.Err() != nil:
		res.Stopped = true
		return res
	}
	code := 0
	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) {
		code = exitErr.ExitCode()
	} else if waitErr != nil {
		return res
	}
	res.ExitCode = &code
	if out.over {
		return res // too much output: nothing is read from it
	}
	reading := c.spec.Read(runner.Status{ExitCodeKnown: true, Phase: runner.Finished, ExitCode: code, Stdout: out.buf.Bytes()})
	res.Completed = reading.Completed && code == 0
	if !res.Completed && reading.Class != decide.ErrNone && reading.Class != "" {
		res.Class = string(reading.Class)
	}
	res.Declined = decide.Declined(reading.Class)
	return res
}
