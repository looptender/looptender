package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
)

const checkVersionUsage = "usage: looptender metered check-version [--list | --remove VERSION]"

const checkVersionPersonOnly = "only a person from an ordinary terminal outside BB, with no BB thread or supervised loop among its parent processes, can check a Claude Code version or change this device's record; --list is allowed for any caller"

const versionRecordRepair = "Repair or remove it. Removing it also removes any failure in it, so run looptender metered check-version again afterwards."

type claudeVersionCheck struct {
	available func() error
	find      func() (string, error)
	check     func(ctx context.Context, program string, say func(string)) (runner.ClaudeCheck, error)
	unchanged func(ctx context.Context, c runner.ClaudeCheck) error
	answer    io.Reader
	now       func() time.Time
}

var installedClaudeCheck = claudeVersionCheck{
	available: runner.ClaudeCheckAvailable,
	find:      func() (string, error) { return exec.LookPath("claude") },
	check:     runner.CheckClaude,
	unchanged: func(ctx context.Context, c runner.ClaudeCheck) error { return c.Unchanged(ctx) },
	answer:    os.Stdin,
	now:       time.Now,
}

func meteredCheckVersion(e env, args []string, lookup func(string) (string, bool), with claudeVersionCheck) int {
	fs := flag.NewFlagSet("metered check-version", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	list := fs.Bool("list", false, "show the release's versions and this device's")
	remove := fs.String("remove", "", "forget a pass recorded on this device")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || (*list && *remove != "") {
		e.errf("%s", checkVersionUsage)
		return exitUsage
	}
	removing := false
	fs.Visit(func(f *flag.Flag) { removing = removing || f.Name == "remove" })
	if removing && *remove == "" {
		e.errf("%s", checkVersionUsage)
		return exitUsage
	}
	if !*list {
		if _, person := timingCaller(lookup); !person || ceilingChainAgent() {
			e.errf("metered check-version: refused, nothing changed: %s", checkVersionPersonOnly)
			return exitUsage
		}
	}
	path, err := config.ClaudeVersionsPath()
	if err != nil {
		e.errf("metered check-version: the user configuration directory is unavailable; nothing changed")
		return exitFailed
	}
	known, err := config.LoadClaudeVersions(path)
	if *list {
		return listClaudeVersions(e.stdout, known, err)
	}
	if err != nil {
		e.errf("metered check-version: %v, so every version counts in full here; nothing changed. %s", err, versionRecordRepair)
		return exitFailed
	}
	if removing {
		return removeClaudeVersion(e, path, *remove)
	}
	return checkInstalledClaude(e, path, with)
}

func checkInstalledClaude(e env, path string, with claudeVersionCheck) int {
	nothing := func(err error) int {
		e.errf("metered check-version: %v; nothing recorded", err)
		return exitFailed
	}
	if err := with.available(); err != nil {
		return nothing(err)
	}
	program, err := with.find()
	if err != nil {
		return nothing(errors.New("no claude was found on this terminal's PATH"))
	}
	fmt.Fprintln(e.stdout, "Checking the installed Claude Code against a fake endpoint on this device, with a fictional key, in a sandbox that refuses every other connection. It reaches no provider and costs nothing.")
	checked, err := with.check(e.ctx, program, func(what string) { fmt.Fprintf(e.stdout, "  checking: %s\n", what) })
	if err != nil {
		return nothing(err)
	}
	result := config.ClaudeVersion{Version: checked.Version, SHA256: checked.SHA256, At: with.now().UTC(), Looptender: version, Revision: config.ClaudeCheckRevision, Passed: checked.FailedCase == "", FailedCase: checked.FailedCase}
	if result.Passed {
		fmt.Fprintf(e.stdout, "Claude Code %s passed. This device's check runs fewer cases than a release does. If it is wrong, a resumed turn can count too little and a loop can spend past its ceiling, up to the provider's own cap.\nRecord it, so resumed metered turns on this program count only their own cost here? [y/N] ", checked.Version)
		if !confirmed(e.ctx, with.answer) {
			fmt.Fprintln(e.stdout, "\nNothing recorded.")
			return exitFailed
		}
	}
	if err := with.unchanged(e.ctx, checked); err != nil {
		return nothing(err)
	}
	if err := config.RecordClaudeVersion(path, result); err != nil {
		return nothing(err)
	}
	if !result.Passed {
		e.errf("Claude Code %s failed the check: %s (%s). Recorded: this program counts in full on this device, even if a release lists its version, until a later check passes.", checked.Version, claudeCaseText(checked.FailedCase), checked.Why)
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "Recorded for this device only. looptender metered check-version --remove %s forgets it.\n", checked.Version)
	return exitOK
}

func confirmed(ctx context.Context, answer io.Reader) bool {
	line := make(chan string, 1)
	go func() {
		text, _ := bufio.NewReader(io.LimitReader(answer, 64)).ReadString('\n')
		line <- strings.ToLower(strings.TrimSpace(text))
	}()
	select {
	case <-ctx.Done():
		return false
	case text := <-line:
		return ctx.Err() == nil && (text == "y" || text == "yes")
	}
}

func removeClaudeVersion(e env, path, version string) int {
	removed, failures, err := config.RemoveClaudeVersion(path, version)
	if err != nil {
		e.errf("metered check-version: %v; nothing changed", err)
		return exitFailed
	}
	if removed > 0 {
		fmt.Fprintf(e.stdout, "Removed this device's pass for Claude Code %s.\n", version)
	}
	if failures > 0 {
		e.errf("metered check-version: Claude Code %s failed the check on this device, and --remove does not clear a failure; only a later check that passes does", version)
		return exitFailed
	}
	if removed == 0 {
		e.errf("metered check-version: this device has no pass for that version; nothing changed")
		return exitUsage
	}
	return exitOK
}

func releaseClaudeVersions() []string {
	spec, _ := runner.SpecFor("claude")
	return spec.SessionTotalVersions
}

func listClaudeVersions(w io.Writer, known config.ClaudeVersions, err error) int {
	fmt.Fprintf(w, "This Looptender release lists: %s\n", strings.Join(releaseClaudeVersions(), ", "))
	if err != nil {
		fmt.Fprintf(w, "This device: %v, so every version counts in full here, listed ones too. %s\n", err, versionRecordRepair)
		return exitFailed
	}
	if len(known.Programs) == 0 {
		fmt.Fprintln(w, "This device has checked none itself.")
		return exitOK
	}
	fmt.Fprintln(w, "This device's own checks, each for one program:")
	for _, p := range known.Programs {
		what := "passed"
		switch {
		case !p.Passed:
			what = "failed, " + claudeCaseText(p.FailedCase) + "; counted in full"
		case !p.Counts():
			what = "passed another revision of the check, so it does not count; check it again"
		case slices.Contains(releaseClaudeVersions(), p.Version):
			what = "passed; the release lists it too"
		}
		fmt.Fprintf(w, "  %s (program %s), %s: %s\n", p.Version, p.SHA256[:12], p.At.UTC().Format(time.DateOnly), what)
	}
	return exitOK
}

func claudeCaseText(name string) string {
	switch name {
	case runner.CaseResumedSession:
		return "a resumed session's turns"
	case runner.CaseCap:
		return "the cap on a turn"
	case runner.CaseUnpricedModel:
		return "a model without a known price"
	}
	return "case " + name
}

type claudeVersionProblem struct{ text, fix, failed string }

func claudeVersionProblems() []claudeVersionProblem {
	path, err := config.ClaudeVersionsPath()
	if err != nil {
		return []claudeVersionProblem{{"This device's record of checked Claude Code versions cannot be located, so every resumed metered turn counts in full.", "Make the user configuration directory available.", ""}}
	}
	known, err := config.LoadClaudeVersions(path)
	if err != nil {
		return []claudeVersionProblem{{fmt.Sprintf("%v, so every Claude Code version counts in full on this device.", err), versionRecordRepair, ""}}
	}
	var out []claudeVersionProblem
	for _, p := range known.Programs {
		if !p.Passed {
			out = append(out, claudeVersionProblem{fmt.Sprintf("Claude Code %s (program %s) failed this device's check on %s: %s. That program counts in full here, even if the release lists its version.", p.Version, p.SHA256[:12], p.At.UTC().Format(time.DateOnly), claudeCaseText(p.FailedCase)), "Run looptender metered check-version again from an ordinary terminal; only a check that passes clears it.", p.SHA256})
		}
	}
	return out
}
