package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/gitexec"
)

const (
	initPRBacklogIntro     = "Optional: a limit on open pull requests for this loop. Every open one counts, drafts too. GitHub is read only at an ordinary wake, and at the limit the agent is asked to finish existing work first."
	initPRBacklogLimitText = "Limit on open pull requests (a number; blank for no limit)"
	initPRBacklogRepoText  = "GitHub repository to count, as OWNER/NAME"
	initRemoteTimeout      = 5 * time.Second
)

type initPRBacklog struct {
	policy  config.PRBacklog
	carried bool
}

func initPRBacklogAdmission(o initOptions, visited map[string]bool) error {
	repo, limit := visited["pr-backlog-repo"], visited["pr-backlog-max-open"]
	if repo != limit {
		return errors.New("--pr-backlog-repo and --pr-backlog-max-open are needed together")
	}
	if !repo {
		return nil
	}
	if _, err := config.NewPRBacklog(o.prBacklogRepo, o.prBacklogMaxOpen); err != nil {
		return fmt.Errorf("--pr-backlog-repo and --pr-backlog-max-open: %w", err)
	}
	return nil
}

func planInitPRBacklog(o initOptions) (*initPRBacklog, error) {
	carried := predecessorPRBacklog(o.succeeds)
	if o.prBacklogRepo == "" {
		if carried == nil {
			return nil, nil
		}
		return &initPRBacklog{policy: *carried, carried: true}, nil
	}
	chosen, err := config.NewPRBacklog(o.prBacklogRepo, o.prBacklogMaxOpen)
	if err != nil {
		return nil, err
	}
	if carried != nil && strings.EqualFold(carried.Repo, chosen.Repo) {
		kept := *carried
		kept.Repo, kept.MaxOpen = chosen.Repo, chosen.MaxOpen
		chosen = &kept
	}
	return &initPRBacklog{policy: *chosen}, nil
}

func predecessorPRBacklog(succeeds string) *config.PRBacklog {
	if succeeds == "" {
		return nil
	}
	pred, err := config.Load(succeeds)
	if err != nil {
		return nil
	}
	return pred.Loop.PRBacklog
}

func initPRBacklogWarning(o initOptions) string {
	if o.succeeds == "" || o.prBacklog != nil {
		return ""
	}
	if _, err := config.Load(o.succeeds); err == nil {
		return ""
	}
	return "the configuration of the loop this one continues could not be loaded, so any limit it has on open pull requests is not carried; set one with --pr-backlog-repo and --pr-backlog-max-open"
}

func askInitPRBacklog(e env, o *initOptions, p initPrompter, visited map[string]bool) error {
	if !o.terminal || visited["pr-backlog-repo"] || predecessorPRBacklog(o.succeeds) != nil {
		return nil
	}
	onGitHub, proposed := checkoutGitHubRepo(e.ctx, o.project)
	if !onGitHub {
		return nil
	}
	fmt.Fprintln(e.stdout, initPRBacklogIntro)
	answer, err := p.valid(initPRBacklogLimitText, "", false, initPRBacklogLimitProblem)
	if err != nil || answer == "" {
		return err
	}
	limit, err := strconv.Atoi(answer)
	if err != nil {
		return err
	}
	repo, err := p.valid(initPRBacklogRepoText, proposed, false, func(s string) error {
		_, err := config.NewPRBacklog(s, limit)
		return err
	})
	if err != nil {
		return err
	}
	o.prBacklogRepo, o.prBacklogMaxOpen = repo, limit
	return nil
}

func initPRBacklogLimitProblem(s string) error {
	if s == "" {
		return nil
	}
	limit, err := strconv.Atoi(s)
	if err != nil {
		return errors.New("enter a whole number, or leave it blank for no limit")
	}
	_, err = config.NewPRBacklog("example/project", limit)
	return err
}

func printInitPRBacklog(w io.Writer, b *initPRBacklog) {
	if b == nil {
		return
	}
	from := ""
	if b.carried {
		from = " (carried from the loop this one continues)"
	}
	fmt.Fprintf(w, "Open pull request limit: %d in %s%s; every open one counts, drafts too. GitHub is read only at an ordinary wake, and at the limit the agent is asked to finish existing work first. Nothing is blocked.\n", b.policy.MaxOpen, b.policy.Repo, from)
}

func checkoutGitHubRepo(ctx context.Context, project string) (bool, string) {
	ctx, cancel := context.WithTimeout(ctx, initRemoteTimeout)
	defer cancel()
	cmd := gitexec.Command(ctx, envvar.WithoutSupervisorSession(os.Environ()), "config", "--local", "-z", "--get-regexp", `^remote\..*\.url$`)
	cmd.Dir = project
	out, err := cmd.Output()
	if err != nil {
		return false, ""
	}
	onGitHub, plain, proposed := false, true, ""
	for _, entry := range strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		_, remote, _ := strings.Cut(entry, "\n")
		repo, ok := gitHubRemoteRepo(remote)
		onGitHub = onGitHub || ok
		if !ok || (proposed != "" && !strings.EqualFold(proposed, repo)) {
			plain = false
			continue
		}
		proposed = repo
	}
	if !plain {
		proposed = ""
	}
	return onGitHub, proposed
}

func gitHubRemoteRepo(remote string) (string, bool) {
	path, ok := strings.CutPrefix(remote, "git@github.com:")
	if !ok {
		u, err := url.Parse(remote)
		if err != nil || !strings.EqualFold(u.Hostname(), "github.com") {
			return "", false
		}
		switch u.Scheme {
		case "https", "http", "ssh", "git":
		default:
			return "", false
		}
		path = u.Path
	}
	repo := strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	if _, err := config.NewPRBacklog(repo, 1); err != nil {
		return "", false
	}
	return repo, true
}
