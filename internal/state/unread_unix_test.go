//go:build unix

package state

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/testexec"
)

func TestAWorktreeWhoseGitHangsIsUnreadAndLeavesNoChild(t *testing.T) {
	repo, run := gitRepo(t)
	slow := filepath.Join(filepath.Dir(repo), "lane-slow")
	run(repo, nil, "worktree", "add", "-q", slow)
	pids := t.TempDir()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	testexec.Script(t, filepath.Join(bin, "git"), "#!/bin/sh\ncase \"$PWD $*\" in\n*lane-slow*' status '*)\n\techo $$ > '"+filepath.Join(pids, "hook")+"'\n\tsleep 60 &\n\techo $! > '"+filepath.Join(pids, "child")+"'\n\twait\n\t;;\n*)\n\texec '"+realGit+"' \"$@\"\n\t;;\nesac\n")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	main, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	swapTreeDigest(t, 1, func(ctx context.Context, tree string) (string, error) {
		order = append(order, filepath.Base(tree))
		return treeDigest(ctx, tree)
	})
	limit := limitAfterHookStarts(t, pids, time.Second)
	r, err := ReadProgress(limit, []string{repo}, ReadPlan{StartAt: treeKey(main)})
	if err != nil {
		t.Fatal(err)
	}
	if len(order) != 2 || order[0] != filepath.Base(repo) || order[1] != "lane-slow" {
		t.Fatalf("read order %v, want the main worktree before lane-slow", order)
	}
	if !limit.started() {
		t.Fatal("the hanging git did not start before the read ended")
	}
	if len(r.Unread) != 1 || filepath.Base(r.Unread[0].Path) != "lane-slow" || r.Unread[0].Code != GitTimedOut {
		t.Fatalf("unread %+v", r.Unread)
	}
	procs := map[string]int{}
	for _, name := range []string{"hook", "child"} {
		b, err := os.ReadFile(filepath.Join(pids, name))
		if err != nil {
			t.Fatalf("the hanging git did not run: %v", err)
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
		if err != nil {
			t.Fatal(err)
		}
		procs[name] = pid
	}
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		for _, pid := range procs {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	deadline := time.Now().Add(3 * time.Second)
	for name, pid := range procs {
		for !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			if time.Now().After(deadline) {
				t.Fatalf("the %s process %d outlived the timed-out read", name, pid)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
}

func TestAWorktreeBehindAClosedDirectoryIsUnreadAndTheRestAreRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a closed directory")
	}
	repo, run := gitRepo(t)
	parent := t.TempDir()
	closed := filepath.Join(parent, "lane-closed")
	run(repo, nil, "worktree", "add", "-q", closed)
	run(repo, nil, "worktree", "add", "-q", filepath.Join(filepath.Dir(repo), "lane-open"))
	if err := os.Chmod(parent, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(parent, 0o755) })
	r, err := ReadProgress(context.Background(), []string{repo}, ReadPlan{})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Unread) != 1 || filepath.Base(r.Unread[0].Path) != "lane-closed" || r.Unread[0].Code != GitWorktreePrunablePresent {
		t.Fatalf("unread %+v", r.Unread)
	}
	if p, _ := parseFingerprint(r.Fingerprint); len(p.digests) != 2 {
		t.Fatalf("fingerprint %q, want the main worktree and the open lane", r.Fingerprint)
	}
}

func TestAGitdirThatNeverEndsCannotHangTheCheckOrGrowItsMemory(t *testing.T) {
	for _, kind := range []string{"fifo", "dev-zero"} {
		t.Run(kind, func(t *testing.T) {
			repo, run := gitRepo(t)
			lane := filepath.Join(filepath.Dir(repo), "lane-odd")
			run(repo, nil, "worktree", "add", "-q", lane)
			gitdir := filepath.Join(repo, ".git", "worktrees", "lane-odd", "gitdir")
			if err := os.Remove(gitdir); err != nil {
				t.Fatal(err)
			}
			if kind == "fifo" {
				if err := syscall.Mkfifo(gitdir, 0o600); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Symlink("/dev/zero", gitdir); err != nil {
				t.Fatal(err)
			}
			old := listTimeout
			listTimeout = time.Second
			t.Cleanup(func() { listTimeout = old })
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			started := time.Now()
			_, err := ReadProgress(context.Background(), []string{repo}, ReadPlan{})
			took := time.Since(started)
			runtime.GC()
			runtime.ReadMemStats(&after)
			var g *GitProgressError
			if !errors.As(err, &g) || g.Code != GitListingTimedOut {
				t.Fatalf("got %v, want the listing timed out with no recorded list", err)
			}
			if took > listTimeout+gitWaitDelay+2*time.Second {
				t.Fatalf("the check took %v", took)
			}
			if grew := int64(after.HeapAlloc) - int64(before.HeapAlloc); grew > 32<<20 {
				t.Fatalf("the check's heap grew by %d bytes", grew)
			}
		})
	}
}

type hookLimit struct {
	context.Context
	done  chan struct{}
	mu    sync.Mutex
	err   error
	begun bool
}

func (c *hookLimit) Deadline() (time.Time, bool) { return time.Time{}, false }
func (c *hookLimit) Done() <-chan struct{}       { return c.done }

func (c *hookLimit) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *hookLimit) started() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.begun
}

func (c *hookLimit) end(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err == nil {
		c.err = err
		close(c.done)
	}
}

func limitAfterHookStarts(t *testing.T, pids string, limit time.Duration) *hookLimit {
	t.Helper()
	c := &hookLimit{Context: context.Background(), done: make(chan struct{})}
	stop := make(chan struct{})
	t.Cleanup(func() {
		close(stop)
		c.end(context.Canceled)
	})
	go func() {
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-c.done:
				return
			case <-tick.C:
			}
			ready := true
			for _, name := range []string{"hook", "child"} {
				if b, err := os.ReadFile(filepath.Join(pids, name)); err != nil || !strings.HasSuffix(string(b), "\n") {
					ready = false
				}
			}
			if ready {
				c.mu.Lock()
				c.begun = true
				c.mu.Unlock()
				select {
				case <-stop:
				case <-time.After(limit):
					c.end(context.DeadlineExceeded)
				}
				return
			}
		}
	}()
	return c
}
