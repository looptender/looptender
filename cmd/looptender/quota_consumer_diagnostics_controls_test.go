package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestAccountQuotaConsumerDiagnostics(t *testing.T) {
	if quotaConsumerDeadline != 5*time.Second {
		t.Fatal("consumer deadline changed")
	}
	executable, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node unavailable: subprocess diagnostic controls not executed")
	}
	for _, tc := range []struct {
		name, source                                 string
		pass, complete, assertion, script, malformed bool
		exit                                         int
	}{
		{name: "success", source: `require('node:assert/strict').equal(2+2,4);`, pass: true, complete: true, exit: 0},
		{name: "assertion", source: `require('node:assert/strict').equal(2+2,5);`, assertion: true, exit: 1},
		{name: "script", source: `throw new Error('fictional-private-error');`, script: true, exit: 1},
		{name: "completion-is-not-zero-exit", source: `process.exitCode=7;`, complete: true, exit: 7},
		{name: "zero-exit-is-not-completion", source: `process.exit(0);`, exit: 0},
		{name: "duplicate-stage", source: `process.stderr.write("LT_QUOTA_TEST_V1 entry\n");`, complete: true, malformed: true, exit: 0},
		{name: "output-overflow", source: `process.stdout.write('x'.repeat(8192));`, complete: true, exit: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := runQuotaConsumer(context.Background(), executable, tc.source, nil)
			if r.passed() != tc.pass || !r.Started || !r.Settled || !r.Entry || r.Complete != tc.complete || r.AssertionFailed != tc.assertion || r.ScriptFailed != tc.script || r.Malformed != tc.malformed || r.ExitCode != tc.exit || r.Context != "none" || r.Version == "unknown" {
				t.Fatalf("unexpected outcome: %s", r)
			}
			if (tc.name == "output-overflow") != r.Overflow {
				t.Fatalf("overflow classification: %s", r)
			}
			if strings.Contains(r.String(), "fictional-private-error") {
				t.Fatal("raw child output disclosed")
			}
			t.Log(r.String())
		})
	}
	t.Run("deadline", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		r := runQuotaConsumer(ctx, executable, `Atomics.wait(new Int32Array(new SharedArrayBuffer(4)),0,0,1000);`, nil)
		if r.passed() || !r.Started || !r.Settled || r.ZeroExit || r.Complete || r.Context != "deadline_exceeded" {
			t.Fatalf("deadline not distinguished: %s", r)
		}
		t.Log(r.String())
	})
	t.Run("slow-start", func(t *testing.T) {
		delay := 8 * time.Second
		delayNodeStart(t, delay)
		r := runQuotaConsumer(context.Background(), executable, `require('node:assert/strict').equal(2+2,4);`, nil)
		if !r.passed() || r.StoppedDuring != "none" || r.EntryElapsed < delay {
			t.Fatalf("slow start not tolerated: %s", r)
		}
		t.Log(r.String())
	})
	t.Run("start-hang", func(t *testing.T) {
		delayNodeStart(t, time.Minute)
		r := runQuotaConsumerWithin(context.Background(), executable, "", nil, 500*time.Millisecond, quotaConsumerDeadline)
		if r.passed() || !r.Started || !r.Settled || r.ZeroExit || r.Entry || r.Context != "deadline_exceeded" || r.StoppedDuring != "start" {
			t.Fatalf("start hang not distinguished: %s", r)
		}
		t.Log(r.String())
	})
	t.Run("script-hang", func(t *testing.T) {
		r := runQuotaConsumerWithin(context.Background(), executable, `Atomics.wait(new Int32Array(new SharedArrayBuffer(4)),0,0,60000);`, nil, quotaConsumerStartLimit, 500*time.Millisecond)
		if r.passed() || !r.Started || !r.Settled || r.ZeroExit || !r.Entry || r.Complete || r.Context != "deadline_exceeded" || r.StoppedDuring != "script" {
			t.Fatalf("script hang not distinguished: %s", r)
		}
		t.Log(r.String())
	})
	t.Run("pre-canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		r := runQuotaConsumer(ctx, executable, "", nil)
		if r.passed() || r.Started || r.Entry || r.Context != "canceled" {
			t.Fatalf("canceled launch: %s", r)
		}
		t.Log(r.String())
	})
	t.Run("launch", func(t *testing.T) {
		r := runQuotaConsumer(context.Background(), t.TempDir()+"/fictional-missing-executable", "", nil)
		if r.passed() || r.Started || r.Settled || r.Entry || r.Context != "none" {
			t.Fatalf("launch not distinguished: %s", r)
		}
		t.Log(r.String())
	})
	t.Run("nondeadline-signal", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX signal outcome unavailable on Windows; Windows termination is not a POSIX signal")
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		started := make(chan *os.Process, 1)
		result := make(chan quotaConsumerResult, 1)
		go func() {
			result <- runQuotaConsumer(ctx, executable, `Atomics.wait(new Int32Array(new SharedArrayBuffer(4)),0,0,2000);`, started)
		}()
		select {
		case process := <-started:
			if err := process.Kill(); err != nil {
				cancel()
				<-result
				t.Fatalf("owned child kill failed: %v", err)
			}
		case r := <-result:
			t.Fatalf("child did not start: %s", r)
		}
		r := <-result
		if r.passed() || !r.Started || !r.Settled || r.ZeroExit || r.Signal == 0 || r.Context != "none" {
			t.Fatalf("signal not distinguished: %s", r)
		}
		t.Log(r.String())
	})
}

func delayNodeStart(t *testing.T, delay time.Duration) {
	t.Helper()
	preload := filepath.Join(t.TempDir(), "delay.cjs")
	source := fmt.Sprintf("Atomics.wait(new Int32Array(new SharedArrayBuffer(4)),0,0,%d);\n", delay.Milliseconds())
	if err := os.WriteFile(preload, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NODE_OPTIONS", fmt.Sprintf("--require %q", filepath.ToSlash(preload)))
}

func TestAccountQuotaConsumerDiagnosticBounds(t *testing.T) {
	var output quotaDiagnosticOutput
	payload := []byte(strings.Repeat("x", 8192))
	for i := 0; i < 2; i++ {
		n, err := output.Write(payload)
		if err != nil || n != len(payload) || len(output.text) != 4096 || !output.overflow {
			t.Fatalf("bounded capture: consumed=%d retained=%d overflow=%t", n, len(output.text), output.overflow)
		}
	}
}
