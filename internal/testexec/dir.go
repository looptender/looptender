package testexec

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

const maxLaunches = 20

const EnvironmentFailure = "ENVIRONMENT FAILURE"

type RefusedError struct {
	Path     string
	Launches int
	Err      error
}

func (e *RefusedError) Error() string {
	return fmt.Sprintf("%s: the host ended %s by a signal on each of %d launches (%v). Nothing in the tests does that; on macOS look for it with: /usr/bin/log show --last 1h --predicate 'eventMessage CONTAINS \"Security policy would not allow process\"'. Run the tests again.",
		EnvironmentFailure, e.Path, e.Launches, e.Err)
}

func (e *RefusedError) Unwrap() error { return e.Err }

var busyFor = 10 * time.Second

const busyWait = 10 * time.Millisecond

func RunOnce(path string, env []string, args ...string) error {
	return runOnce(path, env, false, args...)
}

func runOnce(path string, env []string, mustSucceed bool, args ...string) error {
	var last error
	busyUntil := time.Now().Add(busyFor)
	for n := 1; n <= maxLaunches; {
		last = launch(path, env, args)
		var exit *exec.ExitError
		switch {
		case last == nil:
			return nil
		case errors.Is(last, syscall.ETXTBSY) && time.Now().Before(busyUntil):
			time.Sleep(busyWait)
			continue
		case !errors.As(last, &exit):
			return fmt.Errorf("testexec: %s could not be started: %w", path, last)
		case exit.Exited() && mustSucceed:
			return fmt.Errorf("testexec: %s exited %d on its first run", path, exit.ExitCode())
		case exit.Exited():
			return nil
		}
		n++
	}
	return &RefusedError{Path: path, Launches: maxLaunches, Err: last}
}

var launch = func(path string, env, args []string) error {
	cmd := exec.Command(path, args...)
	cmd.Env = env
	return cmd.Run()
}

var buildTimeout = 5 * time.Minute

type Dir struct {
	Path string
}

func NewDir(path string) (*Dir, error) {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return nil, err
	}
	return &Dir{Path: path}, nil
}

func (d *Dir) File(name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(d.Path, name)
}

func (d *Dir) Build(name, pkg string, env []string, args ...string) (string, error) {
	out := d.File(name)
	gobin, err := exec.LookPath("go")
	if err != nil {
		gobin = (&Dir{Path: filepath.Join(runtime.GOROOT(), "bin")}).File("go")
	}
	ctx, cancel := context.WithTimeout(context.Background(), buildTimeout)
	defer cancel()
	if b, err := exec.CommandContext(ctx, gobin, "build", "-o", out, pkg).CombinedOutput(); err != nil {
		if ctx.Err() != nil {
			err = fmt.Errorf("no result after %s: %w", buildTimeout, ctx.Err())
		}
		return "", fmt.Errorf("testexec: go build %s: %v\n%s", pkg, err, b)
	}
	return out, RunOnce(out, env, args...)
}

func (d *Dir) Alias(existing, name string, env []string, args ...string) (string, error) {
	src, dst := d.File(existing), d.File(name)
	if err := os.Link(src, dst); err != nil {
		body, err := os.ReadFile(src)
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(dst, body, 0o700); err != nil {
			return "", err
		}
	}
	return dst, RunOnce(dst, env, args...)
}

func (d *Dir) Host(name string) error {
	found, err := exec.LookPath(name)
	if err != nil {
		return fmt.Errorf("testexec: the tests need %s: %w", name, err)
	}
	return os.Symlink(found, d.File(name))
}
