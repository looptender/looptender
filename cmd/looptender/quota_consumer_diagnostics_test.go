package main

import (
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

const quotaConsumerDeadline = 5 * time.Second
const quotaDiagnosticPrefix = "LT_QUOTA_TEST_V1 "

// Diagnostics are deliberately a fixed vocabulary: never print child output,
// executable paths, environment values or assertion messages in a failure.
// These tags describe our trusted fixture, not an attestation by an external CLI.
type quotaConsumerResult struct {
	Started, Settled, ZeroExit, Entry, Complete, AssertionFailed, ScriptFailed bool
	Overflow, Malformed                                                        bool
	ExitCode, Signal                                                           int
	Context, Version                                                           string
	Elapsed                                                                    time.Duration
}

func (r quotaConsumerResult) passed() bool {
	return r.Started && r.Settled && r.ZeroExit && r.ExitCode == 0 && r.Context == "none" && r.Entry && r.Complete && !r.AssertionFailed && !r.ScriptFailed && !r.Overflow && !r.Malformed
}

func (r quotaConsumerResult) String() string {
	return fmt.Sprintf("started=%t settled=%t zero_exit=%t exit=%d signal=%d context=%s elapsed=%s js_entry=%t assertions_completed=%t assertion_failed=%t script_failed=%t version=%s output_overflow=%t malformed_stages=%t", r.Started, r.Settled, r.ZeroExit, r.ExitCode, r.Signal, r.Context, r.Elapsed, r.Entry, r.Complete, r.AssertionFailed, r.ScriptFailed, r.Version, r.Overflow, r.Malformed)
}

type quotaDiagnosticOutput struct {
	mu       sync.Mutex
	text     []byte
	overflow bool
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
	return n, nil
}

var quotaVersionPattern = regexp.MustCompile(`^v[0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,6}$`)

// started is only a test control, transferring the owned process handle after
// Start. Real consumers pass nil. No worker or process is retried.
func runQuotaConsumer(parent context.Context, executable, source string, started chan<- *os.Process) quotaConsumerResult {
	ctx, cancel := context.WithTimeout(parent, quotaConsumerDeadline)
	defer cancel()
	start := time.Now()
	r := quotaConsumerResult{ExitCode: -1, Context: "none", Version: "unknown"}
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
	err := cmd.Start()
	if err == nil {
		r.Started = true
		if started != nil {
			started <- cmd.Process
		}
		err = cmd.Wait()
		r.Settled = true
	}
	r.Elapsed = time.Since(start)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		r.Context = "deadline_exceeded"
	} else if errors.Is(ctx.Err(), context.Canceled) {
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
	return r
}
