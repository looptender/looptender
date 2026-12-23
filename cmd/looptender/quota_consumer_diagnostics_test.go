package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

const quotaConsumerStartLimit = time.Minute
const quotaConsumerDeadline = 5 * time.Second
const quotaDiagnosticPrefix = "LT_QUOTA_TEST_V1 "

var errQuotaStartLimit = fmt.Errorf("start limit: %w", context.DeadlineExceeded)
var errQuotaScriptLimit = fmt.Errorf("script limit: %w", context.DeadlineExceeded)

type quotaConsumerResult struct {
	Started, Settled, ZeroExit, Entry, Complete, AssertionFailed, ScriptFailed bool
	Overflow, Malformed                                                        bool
	ExitCode, Signal                                                           int
	Context, StoppedDuring, Version                                            string
	Elapsed, LaunchElapsed, EntryElapsed                                       time.Duration
}

func (r quotaConsumerResult) passed() bool {
	return r.Started && r.Settled && r.ZeroExit && r.ExitCode == 0 && r.Context == "none" && r.Entry && r.Complete && !r.AssertionFailed && !r.ScriptFailed && !r.Overflow && !r.Malformed
}

func (r quotaConsumerResult) String() string {
	return fmt.Sprintf("started=%t settled=%t zero_exit=%t exit=%d signal=%d context=%s stopped_during=%s elapsed=%s launch_elapsed=%s entry_elapsed=%s js_entry=%t assertions_completed=%t assertion_failed=%t script_failed=%t version=%s output_overflow=%t malformed_stages=%t", r.Started, r.Settled, r.ZeroExit, r.ExitCode, r.Signal, r.Context, r.StoppedDuring, r.Elapsed, r.LaunchElapsed, r.EntryElapsed, r.Entry, r.Complete, r.AssertionFailed, r.ScriptFailed, r.Version, r.Overflow, r.Malformed)
}

type quotaDiagnosticOutput struct {
	mu       sync.Mutex
	text     []byte
	overflow bool
	onEntry  func()
}

func (b *quotaDiagnosticOutput) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	available := 4096 - len(b.text)
	if len(p) > available {
		b.overflow = true
		p = p[:available]
	}
	b.text = append(b.text, p...)
	if b.onEntry != nil && bytes.Contains(b.text, []byte(quotaDiagnosticPrefix+"entry\n")) {
		b.onEntry()
		b.onEntry = nil
	}
	return n, nil
}

var quotaVersionPattern = regexp.MustCompile(`^v[0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,6}$`)

func runQuotaConsumer(parent context.Context, executable, source string, started chan<- *os.Process) quotaConsumerResult {
	return runQuotaConsumerWithin(parent, executable, source, started, quotaConsumerStartLimit, quotaConsumerDeadline)
}

func runQuotaConsumerWithin(parent context.Context, executable, source string, started chan<- *os.Process, startLimit, scriptLimit time.Duration) quotaConsumerResult {
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	start := time.Now()
	r := quotaConsumerResult{ExitCode: -1, Context: "none", StoppedDuring: "none", Version: "unknown"}
	wrapped := `require('node:fs').writeSync(2,'LT_QUOTA_TEST_V1 entry\n');
require('node:fs').writeSync(2,'LT_QUOTA_TEST_V1 version '+process.version+'\n');
try {
` + source + `
require('node:fs').writeSync(2,'LT_QUOTA_TEST_V1 complete\n');
} catch(e) {
require('node:fs').writeSync(2,e && e.code === 'ERR_ASSERTION' ? 'LT_QUOTA_TEST_V1 assertion_failed\n' : 'LT_QUOTA_TEST_V1 script_failed\n');
process.exitCode=1;
}
`
	cmd := exec.CommandContext(ctx, executable, "--input-type=commonjs", "-")
	cmd.Stdin = strings.NewReader(wrapped)
	var output, stdout quotaDiagnosticOutput
	cmd.Stdout = &stdout
	cmd.Stderr = &output
	startTimer := time.AfterFunc(startLimit, func() { cancel(errQuotaStartLimit) })
	defer startTimer.Stop()
	output.onEntry = func() {
		r.EntryElapsed = time.Since(start)
		if startTimer.Stop() {
			time.AfterFunc(scriptLimit, func() { cancel(errQuotaScriptLimit) })
		}
	}
	err := cmd.Start()
	r.LaunchElapsed = time.Since(start)
	if err == nil {
		r.Started = true
		if started != nil {
			started <- cmd.Process
		}
		err = cmd.Wait()
		r.Settled = true
	}
	r.Elapsed = time.Since(start)
	if errors.Is(context.Cause(ctx), context.DeadlineExceeded) {
		r.Context = "deadline_exceeded"
	} else if ctx.Err() != nil {
		r.Context = "canceled"
	}
	if cmd.ProcessState != nil {
		r.ExitCode = cmd.ProcessState.ExitCode()
		r.ZeroExit = err == nil && cmd.ProcessState.Success()
		if status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			r.Signal = int(status.Signal())
		}
	}
	r.Overflow = output.overflow || stdout.overflow
	stage := 0
	for _, line := range strings.Split(string(output.text), "\n") {
		if !strings.HasPrefix(line, quotaDiagnosticPrefix) {
			continue
		}
		value := strings.TrimPrefix(line, quotaDiagnosticPrefix)
		switch {
		case value == "entry" && stage == 0:
			r.Entry = true
			stage = 1
		case strings.HasPrefix(value, "version ") && stage == 1:
			version := strings.TrimPrefix(value, "version ")
			if quotaVersionPattern.MatchString(version) {
				r.Version = version
			}
			stage = 2
		case value == "complete" && stage == 2:
			r.Complete = true
			stage = 3
		case value == "assertion_failed" && stage == 2:
			r.AssertionFailed = true
			stage = 3
		case value == "script_failed" && stage == 2:
			r.ScriptFailed = true
			stage = 3
		default:
			r.Malformed = true
		}
	}
	if r.Context != "none" {
		r.StoppedDuring = "start"
		if r.Entry && !errors.Is(context.Cause(ctx), errQuotaStartLimit) {
			r.StoppedDuring = "script"
		}
	}
	return r
}
