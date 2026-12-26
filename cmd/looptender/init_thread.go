package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/winbatch"
)

type initThreadOutcome int

const (
	initThreadUnclear initThreadOutcome = iota
	initThreadUnknown
	initThreadCannotRun
	initThreadNoAnswer
)

type initThreadFailure struct {
	outcome initThreadOutcome
	exit    int
	exited  bool
}

func (f initThreadFailure) Error() string { return f.describe("the thread") }

func (f initThreadFailure) describe(thread string) string {
	code := ""
	if f.exited {
		code = fmt.Sprintf(" (bb exit code %d)", f.exit)
	}
	switch f.outcome {
	case initThreadUnknown:
		return fmt.Sprintf("BB has no thread %s; check the ID with bb status in that thread", thread)
	case initThreadCannotRun:
		return fmt.Sprintf("the bb program could not run%s, so %s was not checked and its ID may be right; make bb status work in this terminal first (bb, or a program it needs such as node, may be missing from PATH)", code, thread)
	case initThreadNoAnswer:
		return fmt.Sprintf("bb did not answer, so %s was not checked and its ID may be right; check that BB is running and that bb status answers in this terminal", thread)
	}
	return fmt.Sprintf("BB could not confirm thread %s%s; check that BB is running, and check the ID with bb status in that thread", thread, code)
}

func classifyInitThreadFailure(out []byte, err error) initThreadFailure {
	var answer struct {
		OK    *bool `json:"ok"`
		Error *struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(out, &answer) == nil && answer.OK != nil && !*answer.OK && answer.Error != nil && answer.Error.Code == "thread_not_found" {
		return initThreadFailure{outcome: initThreadUnknown}
	}
	var start *exec.Error
	var path *fs.PathError
	var exit *exec.ExitError
	switch {
	case err == nil:
		return initThreadFailure{exited: true}
	case errors.Is(err, context.DeadlineExceeded):
		return initThreadFailure{outcome: initThreadNoAnswer}
	case errors.As(err, &start), errors.As(err, &path), errors.Is(err, exec.ErrNotFound), errors.Is(err, winbatch.ErrUnsafe):
		return initThreadFailure{outcome: initThreadCannotRun}
	case errors.As(err, &exit) && !exit.Exited():
		return initThreadFailure{outcome: initThreadNoAnswer}
	case errors.As(err, &exit):
		return initExitFailure(exit.ExitCode())
	}
	return initThreadFailure{}
}

func initExitFailure(code int) initThreadFailure {
	f := initThreadFailure{exit: code, exited: true}
	const unixNotExecutable, unixNotFound, windowsNotFound = 126, 127, 9009
	if code == unixNotExecutable || code == unixNotFound || code == windowsNotFound {
		f.outcome = initThreadCannotRun
	}
	return f
}

var initThreadProvider = func(ctx context.Context, lookPath func(string) (string, error), thread string) (string, error) {
	cli, err := lookPath("bb")
	if err != nil {
		return "", initThreadFailure{outcome: initThreadCannotRun}
	}
	var out []byte
	var runErr error
	run := func(ctx context.Context, cli string, args []string, env map[string]string, dir string) ([]byte, error) {
		out, runErr = doctorExecBounded(ctx, cli, args, env, dir, 64*1024)
		return out, runErr
	}
	target, _, err := inspectTransferTarget(ctx, cli, thread, 10*time.Second, run)
	if err != nil {
		return "", classifyInitThreadFailure(out, runErr)
	}
	return target.Provider, nil
}

const initProviderNeeded = "enter the thread's provider label, for example claude-code or codex"

func initLooksLikeThread(s string) bool { return transferThreadID.MatchString(s) }

func initKnownProvider(label string) bool {
	return slices.Contains(newThreadProviders, label) || label == "pi" || strings.HasPrefix(label, "acp-")
}

func initThreadAsProvider(s string) error {
	return fmt.Errorf("%s is a BB thread ID, not a provider label such as claude-code or codex", s)
}

func (p initPrompter) providerLabel(question string, blankAllowed bool) (string, error) {
	unknown := ""
	label, err := p.valid(question, "", false, func(s string) error {
		switch {
		case s == "" && !blankAllowed:
			return errors.New(initProviderNeeded)
		case s == "" || initKnownProvider(s) || s == unknown:
			return nil
		case initLooksLikeThread(s) && p.terminal:
			return nil
		case initLooksLikeThread(s):
			return initThreadAsProvider(s)
		case p.terminal && p.canSeeTypedAhead():
			unknown = s
			return fmt.Errorf("looptender does not know the provider label %s; enter it again to use it, or enter another", s)
		}
		return nil
	})
	if err != nil || !initLooksLikeThread(label) {
		return label, err
	}
	problem := initThreadAsProvider(label)
	if err := p.cannotAskAgain(problem); err != nil {
		return "", err
	}
	fmt.Fprintf(p.e.stdout, "  ! %v; asking BB about that thread.\n", problem)
	return label, nil
}

func (p initPrompter) threadID() (string, error) {
	return p.valid("Existing BB thread ID (bb status in that thread shows it)", "", false, initRequired("enter the thread ID; bb status in that thread shows it"))
}

func collectShortThread(e env, o *initOptions, p initPrompter, lookPath func(string) (string, error), visited map[string]bool) error {
	if !visited["thread"] {
		thread, err := p.threadID()
		if err != nil {
			return err
		}
		o.thread = thread
	}
	if visited["provider"] {
		return nil
	}
	return confirmInitThread(e, o, p, lookPath, visited)
}

func confirmInitThread(e env, o *initOptions, p initPrompter, lookPath func(string) (string, error), visited map[string]bool) error {
	for {
		provider, err := initThreadProvider(e.ctx, lookPath, o.thread)
		if err == nil {
			o.provider = provider
			fmt.Fprintf(e.stdout, "  BB found thread %s on %s.\n", o.thread, provider)
			return nil
		}
		if e.ctx.Err() != nil {
			return e.ctx.Err()
		}
		var failure initThreadFailure
		errors.As(err, &failure)
		problem := failure.describe(o.thread)
		fmt.Fprintf(e.stdout, "  ! %s.\n", problem)
		label, err := p.providerLabel("Its provider label, to continue without confirming (for example claude-code or codex; blank to enter the thread ID again)", true)
		if err != nil {
			return err
		}
		if initLooksLikeThread(label) {
			o.thread = label
			continue
		}
		if label != "" {
			o.provider = label
			return nil
		}
		if visited["thread"] {
			return fmt.Errorf("%s; no provider label was given; no setup written", problem)
		}
		if o.thread, err = p.threadID(); err != nil {
			return err
		}
	}
}

func collectFullProvider(e env, o *initOptions, p initPrompter, lookPath func(string) (string, error), visited map[string]bool) error {
	if visited["provider"] {
		return nil
	}
	label, err := p.providerLabel("Existing thread provider label (for example claude-code or codex)", false)
	if err != nil {
		return err
	}
	if initLooksLikeThread(label) {
		o.thread = label
		return confirmInitThread(e, o, p, lookPath, visited)
	}
	o.provider = label
	return nil
}
