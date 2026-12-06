package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/looptender/looptender/internal/outcome"
	"github.com/looptender/looptender/internal/prready"
)

// outcomeDeps are the command's only reads, replaceable in tests.
type outcomeDeps struct {
	gh       prready.Query
	ancestor func(ctx context.Context, gitDir, merge, installed string) string
}

// outcomeCommand reports, for one pull request, which delivery stages its
// evidence supports. It only reads: one GitHub query, an install directory,
// one git ancestry check and a verification file, each only when given.
func outcomeCommand(e env, args []string, d outcomeDeps) int {
	fs := flag.NewFlagSet("outcome", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	repo := fs.String("repo", "", "explicit github.com OWNER/NAME")
	pr := fs.Int("pr", 0, "pull request number")
	ghPath := fs.String("gh", "gh", "path to gh CLI")
	installDir := fs.String("install-dir", "", "directory holding a `current` build pointer (link or current.txt) and optionally switch-log.md")
	gitDir := fs.String("git-dir", "", "local clone used to check that the installed build contains the merge")
	verifyFile := fs.String("verification", "", "JSON file of recorded checks of installed builds")
	asJSON := fs.Bool("json", false, "print the stages as JSON, with scope and caveats")
	if fs.Parse(args) != nil || fs.NArg() != 0 || !prready.Valid(*repo, *pr) {
		e.errf("usage: looptender outcome --repo OWNER/NAME --pr NUMBER [--install-dir DIR [--git-dir DIR]] [--verification FILE] [--json]")
		return exitUsage
	}
	if d.gh == nil {
		d.gh = prready.ExecGH(*ghPath)
	}
	if d.ancestor == nil {
		d.ancestor = gitAncestor
	}
	ev := outcome.Evidence{Repo: *repo, Number: *pr}
	ctx, cancel := context.WithTimeout(e.ctx, prready.Timeout)
	defer cancel()
	parts := strings.SplitN(*repo, "/", 2)
	raw, err := d.gh(ctx, "api", "graphql", "--hostname", "github.com", "-f", "query="+outcome.Query, "-f", "owner="+parts[0], "-f", "name="+parts[1], "-F", fmt.Sprintf("number=%d", *pr))
	if err != nil {
		ev.PRProblem = "github unavailable"
	} else if ev.PR, err = outcome.DecodePR(raw, *pr); err != nil {
		ev.PRProblem = "github response unusable"
	}
	if *installDir != "" {
		in := readInstall(*installDir)
		if in.Problem == "" && *gitDir != "" && ev.PR != nil && outcome.Commit(ev.PR.MergeCommit) {
			in.ContainsMerge = d.ancestor(ctx, *gitDir, ev.PR.MergeCommit, in.Commit)
		}
		ev.Install = &in
	}
	if *verifyFile != "" {
		ev.VerificationGiven = true
		if b, err := readBounded(*verifyFile); err != nil {
			ev.VerificationProblem = "verification file unreadable"
		} else if ev.Verifications, err = outcome.DecodeVerifications(b); err != nil {
			ev.VerificationProblem = "verification file invalid"
		}
	}
	r := outcome.Assess(ev)
	if *asJSON {
		if json.NewEncoder(e.stdout).Encode(r) != nil {
			return exitFailed
		}
	} else if writeOutcome(e.stdout, r) != nil {
		return exitFailed
	}
	if ev.PR == nil {
		return exitFailed
	}
	return exitOK
}

func writeOutcome(w io.Writer, r outcome.Report) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw, "%s #%d\n", r.Repo, r.PR)
	for _, s := range r.Stages {
		scope := s.Scope
		if outcome.Commit(scope) {
			scope = scope[:12]
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", s.Stage, s.State, s.Label, scope)
	}
	return tw.Flush()
}

// readInstall reads an install directory: the `current` link's target, or
// else current.txt, and switch-log.md when present. Nothing is written.
func readInstall(dir string) outcome.Install {
	pointer, err := os.Readlink(filepath.Join(dir, "current"))
	if err != nil {
		b, err := readBounded(filepath.Join(dir, "current.txt"))
		if err != nil {
			return outcome.Install{Problem: "install pointer unreadable"}
		}
		pointer = string(b)
	}
	log, err := readBounded(filepath.Join(dir, "switch-log.md"))
	if err != nil {
		log = nil
	}
	return outcome.ParseInstall(pointer, log)
}

var errTooLarge = errors.New("file too large")

func readBounded(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, outcome.MaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > outcome.MaxBytes {
		return nil, errTooLarge
	}
	return b, nil
}

// gitAncestor asks git whether merge is an ancestor of (or is) installed.
// Exit 0 is yes and exit 1 is no; anything else, including a commit missing
// from the clone, is not checked.
func gitAncestor(ctx context.Context, gitDir, merge, installed string) string {
	if !outcome.Commit(merge) || !outcome.CommitPrefix(installed) {
		return outcome.NotChecked
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", gitDir, "merge-base", "--is-ancestor", merge, installed)
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return outcome.Contains
	case errors.As(err, &ee) && ee.ExitCode() == 1:
		return outcome.NotContains
	}
	return outcome.NotChecked
}
