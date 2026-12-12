//go:build darwin

package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

type lostKills struct {
	lose     atomic.Int32
	attempts atomic.Int32
	pid      atomic.Int32
}

func (l *lostKills) install(t *testing.T) {
	kill := killTracedPresenceHelper
	killTracedPresenceHelper = func(cmd *exec.Cmd) {
		l.pid.Store(int32(cmd.Process.Pid))
		if l.attempts.Add(1) > l.lose.Load() {
			kill(cmd)
		}
	}
	screen := presenceScreen
	presenceScreen = func(context.Context, string, []string) error { return nil }
	t.Cleanup(func() {
		l.lose.Store(0)
		killTracedPresenceHelper = kill
		presenceScreen = screen
		pid := int(l.pid.Load())
		if pid == 0 {
			return
		}
		deadline := time.Now().Add(10 * time.Second)
		for syscall.Kill(pid, 0) == nil {
			if time.Now().After(deadline) {
				t.Errorf("the refused helper %d was never reaped", pid)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
}

func askUnpinnedTestBinary(t *testing.T, timeout time.Duration) (presenceReply, error, time.Duration) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	type result struct {
		reply presenceReply
		err   error
	}
	got := make(chan result, 1)
	begun := time.Now()
	go func() {
		reply, err := runPresenceHelper(ctx, os.Args[0], []string{strings.Repeat("0", 40)}, presenceRequest{V: 2})
		got <- result{reply, err}
	}()
	select {
	case r := <-got:
		return r.reply, r.err, time.Since(begun)
	case <-time.After(timeout + 5*time.Second):
		t.Fatalf("Ask outlived its %v context by more than 5s: the refused helper was never reaped", timeout)
		return presenceReply{}, nil, 0
	}
}

func TestPresenceHelperStopRetriesALostKill(t *testing.T) {
	var l lostKills
	l.lose.Store(1)
	l.install(t)
	reply, err, took := askUnpinnedTestBinary(t, 10*time.Second)
	if !errors.Is(err, errPresenceHelperUntrusted) || reply.Outcome != "" {
		t.Fatalf("want untrusted and no outcome, got %+v %v", reply, err)
	}
	if n := l.attempts.Load(); n < 2 {
		t.Fatalf("kill attempts = %d, want a retry after the lost one", n)
	}
	if took >= 5*time.Second {
		t.Fatalf("a retried kill should reap the helper well inside the context, took %v", took)
	}
}

func TestPresenceHelperAskReturnsWithinItsContextWhenKillsAreLost(t *testing.T) {
	var l lostKills
	l.lose.Store(1 << 30)
	l.install(t)
	reply, err, took := askUnpinnedTestBinary(t, 500*time.Millisecond)
	if !errors.Is(err, errPresenceHelperUntrusted) || reply.Outcome != "" {
		t.Fatalf("want untrusted and no outcome, got %+v %v", reply, err)
	}
	if took > 2*time.Second {
		t.Fatalf("Ask returned %v after a 500ms context", took)
	}
}

func TestPresenceHelperOutputBoundHoldsForReaderFrom(t *testing.T) {
	out := &boundedBuffer{max: 4096}
	_, err := io.Copy(out, struct{ io.Reader }{strings.NewReader(strings.Repeat("x", 8192))})
	if err == nil || !out.over || len(out.Bytes()) > 4096 {
		t.Fatalf("copy past the bound: err=%v over=%v len=%d", err, out.over, len(out.Bytes()))
	}
}
