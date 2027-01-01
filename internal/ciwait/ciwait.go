package ciwait

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/netretry"
)

type Options struct {
	Repo        string
	PR          int
	SHA         string
	Branch      string
	Interval    time.Duration
	Timeout     time.Duration
	NoRunsAfter time.Duration
	Net         netretry.Options
	Sleep       func(ctx context.Context, d time.Duration)
	Now         func() time.Time
	Log         func(string)
}

type Job struct {
	Name       string `json:"name"`
	Conclusion string `json:"conclusion"`
}

type Run struct {
	ID         int64   `json:"id"`
	Workflow   string  `json:"workflow"`
	Status     string  `json:"status"`
	Conclusion string  `json:"conclusion"`
	URL        string  `json:"url,omitempty"`
	Jobs       []Job   `json:"jobs,omitempty"`
	Superseded []int64 `json:"superseded,omitempty"`
}

type Report struct {
	Repo       string `json:"repo"`
	PR         int    `json:"pr,omitempty"`
	SHA        string `json:"sha"`
	Branch     string `json:"branch"`
	Conclusion string `json:"conclusion"`
	Runs       []Run  `json:"runs"`

	RateLimitedUntil *time.Time `json:"rateLimitedUntil,omitempty"`
}

const DefaultInterval = time.Minute

const (
	ExitSuccess = 0
	ExitFailure = 1
	ExitNoRuns  = 3
	ExitTimeout = 124
)

func (r Report) ExitCode() int {
	switch r.Conclusion {
	case "success":
		return ExitSuccess
	case "no_runs":
		return ExitNoRuns
	case "timeout":
		return ExitTimeout
	}
	return ExitFailure
}

func (o *Options) fill() {
	if o.Interval <= 0 {
		o.Interval = DefaultInterval
	}
	if o.Timeout <= 0 {
		o.Timeout = time.Hour
	}
	if o.NoRunsAfter <= 0 {
		o.NoRunsAfter = 5 * time.Minute
	}
	if o.Sleep == nil {
		o.Sleep = func(ctx context.Context, d time.Duration) {
			select {
			case <-ctx.Done():
			case <-time.After(d):
			}
		}
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log == nil {
		o.Log = func(string) {}
	}
}

func Wait(ctx context.Context, gh GH, o Options) (Report, error) {
	o.fill()
	if o.Repo == "" {
		return Report{}, errors.New("ci-wait: --repo is required")
	}
	host, repo, err := splitRepo(o.Repo)
	if err != nil {
		return Report{}, err
	}
	if o.PR <= 0 && (o.SHA == "" || o.Branch == "") {
		return Report{}, errors.New("ci-wait: give --pr, or both --sha and --branch")
	}
	start := o.Now()
	rep := Report{Repo: o.Repo, PR: o.PR, SHA: o.SHA, Branch: o.Branch}
	w := &waiter{gh: gh, o: o, host: host, deadline: start.Add(o.Timeout), rep: &rep}
	if o.PR > 0 {
		out, err := w.get(ctx, fmt.Sprintf("repos/%s/pulls/%d", repo, o.PR))
		if errors.Is(err, errTimedOut) {
			rep.Conclusion = "timeout"
			return rep, nil
		}
		if err != nil {
			return Report{}, fmt.Errorf("read pull request: %w", err)
		}
		var pr struct {
			Head struct {
				Ref string `json:"ref"`
				SHA string `json:"sha"`
			} `json:"head"`
		}
		if err := json.Unmarshal(out, &pr); err != nil || pr.Head.SHA == "" || pr.Head.Ref == "" {
			return Report{}, errors.New("read pull request: unexpected JSON")
		}
		rep.SHA, rep.Branch = pr.Head.SHA, pr.Head.Ref
	}
	listPath := fmt.Sprintf("repos/%s/actions/runs?%s", repo, url.Values{
		"branch": {rep.Branch}, "per_page": {"50"}, "exclude_pull_requests": {"true"},
	}.Encode())
	latest := map[string]*Run{}
	for {
		out, err := w.get(ctx, listPath)
		if errors.Is(err, errTimedOut) {
			rep.Conclusion, rep.Runs = "timeout", sortedRuns(latest)
			return rep, nil
		}
		if err != nil {
			return rep, fmt.Errorf("list workflow runs: %w", err)
		}
		if latest, err = newestRuns(out, rep.SHA); err != nil {
			return rep, err
		}
		elapsed := o.Now().Sub(start)
		if len(latest) == 0 && elapsed >= o.NoRunsAfter {
			rep.Conclusion = "no_runs"
			return rep, nil
		}
		done := len(latest) > 0
		for _, r := range latest {
			if r.Status != "completed" {
				done = false
			}
		}
		if done {
			rep.Runs = sortedRuns(latest)
			rep.Conclusion = "success"
			for _, r := range rep.Runs {
				if !passing(r.Conclusion) {
					rep.Conclusion = "failure"
				}
			}
			for i := range rep.Runs {
				jobs, err := w.jobs(ctx, repo, rep.Runs[i].ID)
				if errors.Is(err, errTimedOut) {
					o.Log("the result is known, but GitHub's API rate limit left out some job names")
					break
				}
				if ctx.Err() != nil {
					return rep, ctx.Err()
				}
				rep.Runs[i].Jobs = jobs
			}
			return rep, nil
		}
		if elapsed >= o.Timeout {
			rep.Conclusion, rep.Runs = "timeout", sortedRuns(latest)
			return rep, nil
		}
		o.Log(fmt.Sprintf("waiting on %d workflow run(s) for %.7s", len(latest), rep.SHA))
		o.Sleep(ctx, o.Interval)
		if ctx.Err() != nil {
			return rep, ctx.Err()
		}
	}
}

func splitRepo(name string) (host, repo string, err error) {
	parts := strings.Split(name, "/")
	for _, part := range parts {
		if part == "" || part != url.PathEscape(part) {
			return "", "", errors.New("ci-wait: --repo must be owner/name")
		}
	}
	switch len(parts) {
	case 2:
		return "", name, nil
	case 3:
		return parts[0], parts[1] + "/" + parts[2], nil
	}
	return "", "", errors.New("ci-wait: --repo must be owner/name")
}

func newestRuns(out []byte, sha string) (map[string]*Run, error) {
	var list struct {
		Runs *[]struct {
			ID         int64  `json:"id"`
			HeadSHA    string `json:"head_sha"`
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
			WorkflowID int64  `json:"workflow_id"`
			Workflow   string `json:"name"`
			URL        string `json:"html_url"`
		} `json:"workflow_runs"`
	}
	if err := json.Unmarshal(out, &list); err != nil || list.Runs == nil {
		return nil, errors.New("list workflow runs: unexpected JSON")
	}
	latest := map[string]*Run{}
	for _, r := range *list.Runs {
		if r.HeadSHA != sha {
			continue
		}
		key := r.Workflow
		if r.WorkflowID != 0 {
			key = strconv.FormatInt(r.WorkflowID, 10)
		}
		cur, ok := latest[key]
		if ok && cur.ID > r.ID {
			cur.Superseded = append(cur.Superseded, r.ID)
			continue
		}
		nr := &Run{ID: r.ID, Workflow: r.Workflow, Status: r.Status, Conclusion: r.Conclusion, URL: r.URL}
		if ok {
			nr.Superseded = append(cur.Superseded, cur.ID)
		}
		latest[key] = nr
	}
	return latest, nil
}

func sortedRuns(latest map[string]*Run) []Run {
	var runs []Run
	for _, r := range latest {
		runs = append(runs, *r)
	}
	sort.Slice(runs, func(i, j int) bool {
		if runs[i].Workflow != runs[j].Workflow {
			return runs[i].Workflow < runs[j].Workflow
		}
		return runs[i].ID < runs[j].ID
	})
	return runs
}

func (w *waiter) jobs(ctx context.Context, repo string, run int64) ([]Job, error) {
	var jobs []Job
	for page := 1; ; page++ {
		out, err := w.get(ctx, fmt.Sprintf("repos/%s/actions/runs/%d/jobs?per_page=100&page=%d", repo, run, page))
		if err != nil {
			return jobs, err
		}
		var list struct {
			Total int   `json:"total_count"`
			Jobs  []Job `json:"jobs"`
		}
		if err := json.Unmarshal(out, &list); err != nil {
			return jobs, errors.New("list jobs: unexpected JSON")
		}
		jobs = append(jobs, list.Jobs...)
		if len(list.Jobs) == 0 || len(jobs) >= list.Total {
			return jobs, nil
		}
	}
}

func passing(conclusion string) bool {
	switch conclusion {
	case "success", "skipped", "neutral":
		return true
	}
	return false
}
