package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"time"

	"github.com/looptender/looptender/internal/ciwait"
	"github.com/looptender/looptender/internal/netretry"
)

func ciWait(e env, args []string) int {
	fs := flag.NewFlagSet("ci-wait", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	repo := fs.String("repo", "", "owner/name")
	pr := fs.Int("pr", 0, "pull request number (uses its current head commit)")
	sha := fs.String("sha", "", "exact commit, with --branch")
	branch := fs.String("branch", "", "branch the commit's runs are on, with --sha")
	interval := fs.Duration("interval", ciwait.DefaultInterval, "time between checks, and the shortest wait at a GitHub API rate limit")
	timeout := fs.Duration("timeout", time.Hour, "give up after this long")
	noRuns := fs.Duration("no-runs-after", 5*time.Minute, "give up if no run appears for the commit")
	gh := fs.String("gh", "gh", "path to the gh CLI")
	asJSON := fs.Bool("json", false, "print the report as JSON")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	rep, err := ciwait.Wait(e.ctx, ciwait.ExecGH(*gh), ciwait.Options{
		Repo: *repo, PR: *pr, SHA: *sha, Branch: *branch,
		Interval: *interval, Timeout: *timeout, NoRunsAfter: *noRuns,
		Net: netretry.Options{Log: func(s string) { e.errf("net-retry: %s", s) }},
		Log: func(s string) { e.errf("ci-wait: %s", s) },
	})
	if err != nil {
		e.errf("ci-wait: %v", err)
		return exitFailed
	}
	if *asJSON {
		b, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Fprintln(e.stdout, string(b))
	} else {
		subject := fmt.Sprintf("%.7s on %s", rep.SHA, rep.Branch)
		if rep.SHA == "" {
			subject = fmt.Sprintf("pull request %d", rep.PR)
		}
		fmt.Fprintf(e.stdout, "%s %s: %s\n", rep.Repo, subject, rep.Conclusion)
		if rep.RateLimitedUntil != nil {
			fmt.Fprintf(e.stdout, "  GitHub's API rate limit was still in force, until %s\n", rep.RateLimitedUntil.Format(time.RFC3339))
		}
		for _, r := range rep.Runs {
			fmt.Fprintf(e.stdout, "  %s run %d: %s\n", r.Workflow, r.ID, r.Conclusion)
			for _, j := range r.Jobs {
				fmt.Fprintf(e.stdout, "    %s: %s\n", j.Name, j.Conclusion)
			}
		}
	}
	return rep.ExitCode()
}

func netRetry(e env, args []string) int {
	fs := flag.NewFlagSet("net-retry", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	maxWait := fs.Duration("max-wait", 2*time.Hour, "total time to wait for the network")
	attempts := fs.Int("attempts", 6, "total runs, including the first")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	argv := fs.Args()
	if len(argv) == 0 {
		e.errf("usage: looptender net-retry [--max-wait 2h] [--attempts 6] -- command [args...]")
		return exitUsage
	}
	return netretry.Command(e.ctx, netretry.Options{MaxWait: *maxWait, Attempts: *attempts, Log: func(s string) { e.errf("net-retry: %s", s) }}, argv)
}
