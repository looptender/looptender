package sharedpaths

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

type commandResult struct {
	out     []byte
	code    int
	settled bool
}

func protectedEnv(s *scratch, index string) []string {
	env := []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "TZ=UTC", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_SYSTEM=" + filepath.Join(s.path, "empty"), "GIT_CONFIG_GLOBAL=" + filepath.Join(s.path, "empty"), "GIT_ATTR_NOSYSTEM=1", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_REPLACE_OBJECTS=1", "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0", "GIT_CEILING_DIRECTORIES=" + s.path}
	if index != "" {
		env = append(env, "GIT_INDEX_FILE="+index)
	}
	return env
}
func gitArgs(s *scratch, r *repository, args ...string) []string {
	p := []string{"--no-pager", "--no-optional-locks", "-c", "core.hooksPath=" + filepath.Join(s.path, "hooks"), "-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false", "-c", "core.attributesFile=" + filepath.Join(s.path, "empty"), "-c", "diff.external=", "-c", "protocol.allow=never", "-c", "diff.autoRefreshIndex=true", "-c", "maintenance.auto=false", "-c", "gc.auto=0"}
	if r != nil {
		p = append(p, "--git-dir="+r.admin, "--work-tree="+r.work)
	} else {
		p = append(p, "--git-dir="+filepath.Join(s.path, "parser"))
	}
	return append(p, args...)
}

// runOwned keeps the child unreaped until process-group signalling is complete.
// Kqueue observes exit without Wait/reaping, so group identity cannot be reused
// between an exit observation and kill. It signals only the group it created.
// Unknown settlement withholds output and prevents scratch deletion. Escaped
// process groups/hostile helpers are not supported; helper admission is required.
func runOwned(ctx context.Context, b budget, exe, cwd string, argv, env []string) (res commandResult, err error) {
	return withCommandBudget(ctx, b, func(local budget) (commandResult, error) {
		return runOwnedCommand(ctx, local, exe, cwd, argv, env)
	})
}

// The callback returns only after its deferred pipe/kqueue closure. Settlement
// may require effort after expiry, but cannot extend the admitted result's
// deadline. Keeping this outer fence avoids checking before deferred cleanup.
func withCommandBudget(ctx context.Context, enclosing budget, run func(budget) (commandResult, error)) (commandResult, error) {
	if enclosing.check() != nil || ctx.Err() != nil {
		return commandResult{code: -1}, errUnavailable
	}
	end := enclosing.now().Add(5 * time.Second)
	if enclosing.end.Before(end) {
		end = enclosing.end
	}
	local := budget{end: end, now: enclosing.now}
	res, err := run(local)
	if err != nil || local.check() != nil || ctx.Err() != nil {
		res.out = nil
		if err == nil {
			err = errUnavailable
		}
		return res, err
	}
	return res, nil
}

func runOwnedCommand(ctx context.Context, b budget, exe, cwd string, argv, env []string) (res commandResult, err error) {
	res.code = -1
	if b.check() != nil || ctx.Err() != nil {
		return res, errUnavailable
	}
	end := b.end
	outR, outW, e := os.Pipe()
	if e != nil {
		return res, errUnavailable
	}
	errR, errW, e := os.Pipe()
	if e != nil {
		_ = outR.Close()
		_ = outW.Close()
		return res, errUnavailable
	}
	files := []*os.File{outR, outW, errR, errW}
	closed := map[*os.File]bool{}
	closeFile := func(f *os.File) error {
		if closed[f] {
			return nil
		}
		closed[f] = true
		return f.Close()
	}
	defer func() {
		for _, f := range files {
			if e := closeFile(f); e != nil {
				err = fmt.Errorf("pipe close: %w", e)
			}
		}
	}()
	kq, e := unix.Kqueue()
	if e != nil {
		return res, errUnavailable
	}
	defer func() {
		if e := unix.Close(kq); e != nil {
			err = fmt.Errorf("kqueue close: %w", e)
		}
	}()
	cmd := exec.Command(exe, argv...)
	cmd.Dir = cwd
	cmd.Env = env
	cmd.Stdout = outW
	cmd.Stderr = errW
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = time.Second
	if cmd.Start() != nil {
		res.settled = true
		return res, errUnavailable
	}
	pid := cmd.Process.Pid
	// No Wait may occur before this group's last signal. A zombie still reserves
	// the leader's PID, including when event registration itself fails.
	killed := false
	var killError error
	kill := func() error {
		if killed {
			return nil
		}
		killed = true
		e := unix.Kill(-pid, unix.SIGKILL)
		if e != nil && !errors.Is(e, unix.ESRCH) {
			killError = e
			return errUnavailable
		}
		return nil
	}
	failed := false
	reason := 0
	if closeFile(outW) != nil || closeFile(errW) != nil {
		failed = true
		reason = 117
	}
	ofd, efd := int(outR.Fd()), int(errR.Fd())
	if unix.SetNonblock(ofd, true) != nil || unix.SetNonblock(efd, true) != nil {
		failed = true
		reason = 121
	}
	changes := []unix.Kevent_t{{Ident: uint64(pid), Filter: unix.EVFILT_PROC, Flags: unix.EV_ADD | unix.EV_ONESHOT, Fflags: unix.NOTE_EXIT}, {Ident: uint64(ofd), Filter: unix.EVFILT_READ, Flags: unix.EV_ADD}, {Ident: uint64(efd), Filter: unix.EVFILT_READ, Flags: unix.EV_ADD}}
	if _, e = unix.Kevent(kq, changes, nil, nil); e != nil {
		failed = true
		reason = 125
	}
	exitSeen := false
	open := map[int]bool{ofd: true, efd: true}
	stderrBytes := 0
	var events [3]unix.Kevent_t
	var chunk [8192]byte
	for !failed && (!exitSeen || len(open) > 0) {
		if !b.now().Before(end) || ctx.Err() != nil {
			failed = true
			reason = 134
			break
		}
		remaining := end.Sub(b.now())
		if remaining > 50*time.Millisecond {
			remaining = 50 * time.Millisecond
		}
		ts := unix.NsecToTimespec(remaining.Nanoseconds())
		n, e := unix.Kevent(kq, nil, events[:], &ts)
		if e == unix.EINTR {
			continue
		}
		if e != nil {
			failed = true
			reason = 147
			break
		}
		for _, event := range events[:n] {
			if event.Flags&unix.EV_ERROR != 0 {
				failed = true
				reason = 152
				break
			}
			if event.Filter == unix.EVFILT_PROC {
				exitSeen = true
				if kill() != nil {
					failed = true
					reason = 158
				}
				continue
			}
			fd := int(event.Ident)
			if !open[fd] {
				continue
			}
			for {
				n, e := unix.Read(fd, chunk[:])
				if n > 0 {
					if fd == ofd {
						if len(res.out)+n > maxOutput {
							failed = true
							reason = 171
							break
						}
						res.out = append(res.out, chunk[:n]...)
					} else {
						stderrBytes += n
						if stderrBytes > maxStderr {
							failed = true
							reason = 178
							break
						}
					}
				}
				if e == unix.EAGAIN {
					break
				}
				if e == unix.EINTR {
					continue
				}
				if e != nil {
					failed = true
					reason = 190
					break
				}
				if n == 0 {
					delete(open, fd)
					f := outR
					if fd == efd {
						f = errR
					}
					if closeFile(f) != nil {
						failed = true
						reason = 200
					}
					break
				}
			}
		}
	}
	if kill() != nil {
		failed = true
		reason = 208
	}
	// Reaping starts only after the final owned-group signal. A bounded failed
	// wait is unknown; never delete scratch or report available on that path.
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case e := <-waited:
		res.code = cmd.ProcessState.ExitCode()
		if e != nil {
			var exit *exec.ExitError
			if !errors.As(e, &exit) {
				failed = true
				reason = 222
			}
		}
		res.settled = errors.Is(unix.Kill(-pid, 0), unix.ESRCH)
	case <-timer.C:
		res.settled = false
	}
	if failed || !res.settled || !exitSeen || b.check() != nil || ctx.Err() != nil {
		return res, fmt.Errorf("%w: kill=%v reason=%d failed=%t settled=%t exit=%t budget=%v ctx=%v", errUnavailable, killError, reason, failed, res.settled, exitSeen, b.check(), ctx.Err())
	}
	return res, nil
}

type gitSession struct {
	s       *scratch
	b       budget
	ctx     context.Context
	settled bool
}

func (g *gitSession) run(r *repository, index string, args ...string) (commandResult, error) {
	if !g.settled || g.b.check() != nil || g.s.empty("hooks") != nil || g.s.empty("parser") != nil || g.s.verify("empty", nil) != nil {
		return commandResult{}, errUnavailable
	}
	if index != "" && g.s.verifyIndex(index) != nil {
		return commandResult{}, errUnavailable
	}
	res, e := runOwned(g.ctx, g.b, "/usr/bin/git", g.s.path, gitArgs(g.s, r, args...), protectedEnv(g.s, index))
	g.settled = res.settled
	if index != "" && g.s.verifyIndex(index) != nil {
		res.out = nil
		return res, errUnavailable
	}
	if g.s.empty("hooks") != nil || g.s.empty("parser") != nil || g.s.verify("empty", nil) != nil {
		res.out = nil
		return res, errUnavailable
	}
	return res, e
}
