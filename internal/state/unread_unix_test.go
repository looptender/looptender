//go:build unix

package state

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestAWorktreeWhoseFSMonitorHangsIsUnreadAndLeavesNoChild(t *testing.T) {
	repo, run := gitRepo(t)
	slow := filepath.Join(filepath.Dir(repo), "lane-slow")
	run(repo, nil, "worktree", "add", "-q", slow)
	pids := t.TempDir()
	hook := filepath.Join(t.TempDir(), "fsmonitor.sh")
	script := "#!/bin/sh\necho $$ > " + filepath.Join(pids, "hook") + "\nsleep 60 &\necho $! > " + filepath.Join(pids, "child") + "\nwait\n"
	if err := os.WriteFile(hook, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	run(repo, nil, "config", "extensions.worktreeConfig", "true")
	run(slow, nil, "config", "--worktree", "core.fsmonitor", hook)
	swapTreeTimeout(t, time.Second)
	r, err := ReadProgress(context.Background(), []string{repo}, ReadPlan{})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Unread) != 1 || filepath.Base(r.Unread[0].Path) != "lane-slow" || r.Unread[0].Code != GitTimedOut {
		t.Fatalf("unread %+v", r.Unread)
	}
	procs := map[string]int{}
	for _, name := range []string{"hook", "child"} {
		b, err := os.ReadFile(filepath.Join(pids, name))
		if err != nil {
			t.Fatalf("the fsmonitor hook did not run: %v", err)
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
	out, err := git(context.Background(), repo, "worktree", "list", "--porcelain")
	if err != nil || !strings.Contains(out, "prunable") {
		t.Fatalf("control: git worktree list did not look at the closed worktree: %v\n%s", err, out)
	}
	r, err := ReadProgress(context.Background(), []string{repo}, ReadPlan{})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Unread) != 1 || filepath.Base(r.Unread[0].Path) != "lane-closed" || r.Unread[0].Code != GitWorktreeUnreadable {
		t.Fatalf("unread %+v", r.Unread)
	}
	if p, _ := parseFingerprint(r.Fingerprint); len(p.digests) != 2 {
		t.Fatalf("fingerprint %q, want the main worktree and the open lane", r.Fingerprint)
	}
}
