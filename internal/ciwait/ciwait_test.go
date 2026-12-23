package ciwait

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/netretry"
)

const sha = "0123456789abcdef0123456789abcdef01234567"

type fakeGH struct {
	lists []string
	n     int
	jobs  map[string]string
	first map[string][]string
	calls []string
}

func ok(body string) string {
	return "HTTP/2.0 200 OK\nContent-Type: application/json\r\nX-Ratelimit-Remaining: 0\r\n\r\n" + body
}

func refused(status string, headers ...string) string {
	return "HTTP/2.0 " + status + "\n" + strings.Join(append(headers, "\r\n"), "\r\n") + `{"message":"example"}`
}

func (f *fakeGH) gh(_ context.Context, args ...string) ([]byte, error) {
	if len(args) != 3 || args[0] != "api" || args[1] != "-i" {
		return nil, fmt.Errorf("unexpected gh %v", args)
	}
	path := args[2]
	kind := "list"
	switch {
	case path == "repos/example-org/example-app/pulls/7":
		kind = "pr"
	case strings.Contains(path, "/jobs?"):
		kind = "jobs"
	case path != "repos/example-org/example-app/actions/runs?branch=cb%2Fexample&exclude_pull_requests=true&per_page=50":
		return nil, fmt.Errorf("unexpected path %s", path)
	}
	f.calls = append(f.calls, kind)
	if queued := f.first[kind]; len(queued) > 0 {
		f.first[kind] = queued[1:]
		return []byte(queued[0]), errors.New("exit status 1")
	}
	switch kind {
	case "pr":
		return []byte(ok(`{"head":{"ref":"cb/example","sha":"` + sha + `"}}`)), nil
	case "jobs":
		return []byte(ok(f.jobs[strings.Split(path, "/")[5]])), nil
	}
	i := min(f.n, len(f.lists)-1)
	f.n++
	return []byte(ok(`{"workflow_runs":` + f.lists[i] + `}`)), nil
}

func run(id int, workflow, status, conclusion, head string) string {
	return fmt.Sprintf(`{"id":%d,"head_sha":%q,"status":%q,"conclusion":%q,"name":%q,"html_url":"https://example.com/runs/%d"}`, id, head, status, conclusion, workflow, id)
}

func opts() Options {
	clock := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	return Options{
		Repo: "example-org/example-app", PR: 7, Interval: time.Minute, Timeout: 30 * time.Minute, NoRunsAfter: 3 * time.Minute,
		Net:   netretry.Options{Online: func(context.Context) bool { return true }},
		Sleep: func(_ context.Context, d time.Duration) { clock = clock.Add(d) },
		Now:   func() time.Time { return clock },
	}
}

func TestFollowsNewerRunAfterCancellationAndWaitsForAllWorkflows(t *testing.T) {
	other := strings.Repeat("f", 40)
	f := &fakeGH{
		lists: []string{
			"[" + run(10, "Checks", "in_progress", "", sha) + "," + run(9, "Checks", "completed", "success", other) + "]",
			"[" + run(11, "Checks", "queued", "", sha) + "," + run(10, "Checks", "completed", "cancelled", sha) + "," + run(12, "Lint", "in_progress", "", sha) + "]",
			"[" + run(11, "Checks", "completed", "success", sha) + "," + run(10, "Checks", "completed", "cancelled", sha) + "," + run(12, "Lint", "completed", "success", sha) + "]",
		},
		jobs: map[string]string{"11": `{"jobs":[{"name":"Build and test","conclusion":"success"}]}`, "12": `{"jobs":[{"name":"gofmt","conclusion":"success"}]}`},
	}
	rep, err := Wait(context.Background(), f.gh, opts())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Conclusion != "success" || len(rep.Runs) != 2 || rep.Runs[0].ID != 11 || rep.Runs[0].Superseded[0] != 10 || rep.Runs[0].Jobs[0].Name != "Build and test" {
		t.Fatalf("%+v", rep)
	}
	if rep.ExitCode() != 0 || rep.Branch != "cb/example" {
		t.Errorf("exit=%d branch=%s", rep.ExitCode(), rep.Branch)
	}
}

func TestFailureAndNoRunsAndTimeout(t *testing.T) {
	f := &fakeGH{lists: []string{"[" + run(5, "Checks", "completed", "failure", sha) + "]"}, jobs: map[string]string{"5": `{"jobs":[{"name":"Build","conclusion":"failure"}]}`}}
	if rep, _ := Wait(context.Background(), f.gh, opts()); rep.Conclusion != "failure" || rep.ExitCode() != 1 {
		t.Errorf("failure: %+v", rep)
	}
	f = &fakeGH{lists: []string{"[]"}}
	if rep, _ := Wait(context.Background(), f.gh, opts()); rep.Conclusion != "no_runs" || rep.ExitCode() != ExitNoRuns {
		t.Errorf("no runs: %+v", rep)
	}
	f = &fakeGH{lists: []string{"[" + run(5, "Checks", "in_progress", "", sha) + "]"}}
	if rep, _ := Wait(context.Background(), f.gh, opts()); rep.Conclusion != "timeout" || rep.ExitCode() != ExitTimeout {
		t.Errorf("timeout: %+v", rep)
	}
}

func TestRequiresCommit(t *testing.T) {
	o := opts()
	o.PR = 0
	if _, err := Wait(context.Background(), (&fakeGH{}).gh, o); err == nil {
		t.Error("expected an error without --pr or --sha/--branch")
	}
}

func finished(conclusion string) *fakeGH {
	return &fakeGH{
		lists: []string{"[" + run(5, "Checks", "completed", conclusion, sha) + "]"},
		jobs:  map[string]string{"5": `{"total_count":1,"jobs":[{"name":"Build","conclusion":"` + conclusion + `"}]}`},
		first: map[string][]string{},
	}
}

func observed(o Options) (Options, *[]time.Duration, *[]string) {
	var sleeps []time.Duration
	var logs []string
	sleep := o.Sleep
	o.Sleep = func(ctx context.Context, d time.Duration) {
		sleeps = append(sleeps, d)
		sleep(ctx, d)
	}
	o.Log = func(s string) { logs = append(logs, s) }
	return o, &sleeps, &logs
}

func TestRateLimitWaitsForTheStatedTime(t *testing.T) {
	const date = "Date: Mon, 09 Nov 2026 12:00:00 GMT"
	reset := func(after time.Duration) string {
		return fmt.Sprintf("X-Ratelimit-Reset: %d", time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC).Add(after).Unix())
	}
	for name, c := range map[string]struct {
		answer string
		want   time.Duration
	}{
		"429 retry-after seconds":       {refused("429 Too Many Requests", "Retry-After: 300"), 5 * time.Minute},
		"403 retry-after seconds":       {refused("403 Forbidden", "Retry-After: 120", "X-Ratelimit-Remaining: 4000"), 2 * time.Minute},
		"403 retry-after date":          {refused("403 Forbidden", date, "Retry-After: Mon, 09 Nov 2026 12:03:00 GMT"), 3 * time.Minute},
		"403 none remaining":            {refused("403 Forbidden", date, "X-Ratelimit-Remaining: 0", reset(10*time.Minute)), 10*time.Minute + time.Second},
		"server clock ahead":            {refused("403 Forbidden", "Date: Mon, 09 Nov 2026 12:05:00 GMT", "X-Ratelimit-Remaining: 0", reset(10*time.Minute)), 5*time.Minute + time.Second},
		"the longer of the two":         {refused("429 Too Many Requests", date, "Retry-After: 60", "X-Ratelimit-Remaining: 0", reset(4*time.Minute)), 4*time.Minute + time.Second},
		"reset already past":            {refused("403 Forbidden", date, "X-Ratelimit-Remaining: 0", reset(-time.Hour)), time.Minute},
		"shorter than the interval":     {refused("429 Too Many Requests", "Retry-After: 1"), time.Minute},
		"429 without any stated time":   {refused("429 Too Many Requests"), time.Minute},
		"none remaining, reset missing": {refused("403 Forbidden", "X-Ratelimit-Remaining: 0"), time.Minute},
	} {
		for _, kind := range []string{"pr", "list", "jobs"} {
			f := finished("success")
			f.first[kind] = []string{c.answer}
			o, sleeps, logs := observed(opts())
			o.Net.Online = func(context.Context) bool {
				t.Errorf("%s/%s: a rate limit asked for a network probe", name, kind)
				return true
			}
			rep, err := Wait(context.Background(), f.gh, o)
			if err != nil || rep.ExitCode() != ExitSuccess || len(rep.Runs) != 1 || len(rep.Runs[0].Jobs) != 1 || rep.RateLimitedUntil != nil {
				t.Errorf("%s/%s: %+v %v", name, kind, rep, err)
			}
			if len(*sleeps) != 1 || (*sleeps)[0] != c.want {
				t.Errorf("%s/%s: slept %v, want %s", name, kind, *sleeps, c.want)
			}
			if len(*logs) != 1 || !strings.HasPrefix((*logs)[0], "GitHub's API rate limit was reached; waiting until 2026-11-09T12:") {
				t.Errorf("%s/%s: logs %q", name, kind, *logs)
			}
		}
	}
}

func TestOtherErrorsAreNotRateLimits(t *testing.T) {
	for name, answer := range map[string]string{
		"403 with requests left":      refused("403 Forbidden", "X-Ratelimit-Remaining: 4000", "X-Ratelimit-Reset: 1794225600"),
		"403 that only says so":       "HTTP/2.0 403 Forbidden\nX-Ratelimit-Remaining: 4000\r\n\r\n" + `{"message":"You have exceeded a secondary rate limit"}`,
		"403 unreadable retry-after":  refused("403 Forbidden", "Retry-After: soon"),
		"404 with none remaining":     refused("404 Not Found", "X-Ratelimit-Remaining: 0"),
		"503 with retry-after":        refused("503 Service Unavailable", "Retry-After: 60"),
		"no HTTP response, only text": "API rate limit exceeded",
	} {
		f := finished("success")
		f.first["list"] = []string{answer}
		o, sleeps, _ := observed(opts())
		if rep, err := Wait(context.Background(), f.gh, o); err == nil || rep.Conclusion != "" || len(*sleeps) != 0 {
			t.Errorf("%s: %+v err=%v sleeps=%v", name, rep, err, *sleeps)
		}
	}
}

func TestRateLimitKeepsTheOverallTimeout(t *testing.T) {
	limit := refused("429 Too Many Requests", "Retry-After: 7200")
	for kind, want := range map[string]int{"pr": ExitTimeout, "list": ExitTimeout, "jobs": ExitFailure} {
		f := finished("failure")
		f.first[kind] = []string{limit}
		o, sleeps, logs := observed(opts())
		rep, err := Wait(context.Background(), f.gh, o)
		if err != nil || rep.ExitCode() != want || rep.RateLimitedUntil == nil {
			t.Errorf("%s: %+v %v", kind, rep, err)
		}
		if len(*sleeps) != 1 || (*sleeps)[0] != 30*time.Minute || f.calls[len(f.calls)-1] != kind {
			t.Errorf("%s: slept %v, calls %v", kind, *sleeps, f.calls)
		}
		if !strings.HasSuffix((*logs)[0], "past this command's timeout") {
			t.Errorf("%s: logs %q", kind, *logs)
		}
	}
}

func TestRateLimitTimeoutKeepsTheLastKnownRuns(t *testing.T) {
	f := &fakeGH{lists: []string{"[" + run(5, "Checks", "in_progress", "", sha) + "]"}}
	o, _, _ := observed(opts())
	refusals := 0
	gh := func(ctx context.Context, args ...string) ([]byte, error) {
		if f.n == 1 && refusals < 3 {
			refusals++
			return []byte(refused("429 Too Many Requests", "Retry-After: 7200")), errors.New("exit status 1")
		}
		return f.gh(ctx, args...)
	}
	rep, err := Wait(context.Background(), gh, o)
	if err != nil || rep.Conclusion != "timeout" || len(rep.Runs) != 1 || rep.Runs[0].Status != "in_progress" || refusals != 1 {
		t.Errorf("%+v %v", rep, err)
	}
}

func TestDefaultIntervalIsOneMinute(t *testing.T) {
	f := &fakeGH{
		lists: []string{"[" + run(5, "Checks", "queued", "", sha) + "]", "[" + run(5, "Checks", "completed", "success", sha) + "]"},
		jobs:  map[string]string{"5": `{"jobs":[]}`},
	}
	o, sleeps, _ := observed(opts())
	o.Interval = 0
	if _, err := Wait(context.Background(), f.gh, o); err != nil || len(*sleeps) != 1 || (*sleeps)[0] != time.Minute {
		t.Errorf("slept %v, err %v", *sleeps, err)
	}
}

func TestReadsEveryPageOfJobsOnTheNamedHost(t *testing.T) {
	var paths []string
	gh := func(_ context.Context, args ...string) ([]byte, error) {
		if len(args) != 5 || args[2] != "--hostname" || args[3] != "github.example.com" {
			return nil, fmt.Errorf("unexpected gh %v", args)
		}
		paths = append(paths, args[4])
		switch {
		case strings.HasSuffix(args[4], "&page=1"):
			return []byte(ok(`{"total_count":2,"jobs":[{"name":"Build"}]}`)), nil
		case strings.HasSuffix(args[4], "&page=2"):
			return []byte(ok(`{"total_count":2,"jobs":[{"name":"Lint"}]}`)), nil
		}
		return []byte(ok(`{"workflow_runs":[` + run(5, "Checks", "completed", "success", sha) + `]}`)), nil
	}
	o := opts()
	o.Repo, o.PR, o.SHA, o.Branch = "github.example.com/example-org/example-app", 0, sha, "cb/example"
	rep, err := Wait(context.Background(), gh, o)
	if err != nil || len(paths) != 3 || len(rep.Runs[0].Jobs) != 2 {
		t.Errorf("%+v %v %v", rep, paths, err)
	}
}

func TestRefusesAnUnusableRepositoryName(t *testing.T) {
	for _, name := range []string{"example-app", "example-org/", "https://example.com/example-org/example-app", "example-org/example-app?x=1"} {
		o := opts()
		o.Repo = name
		f := &fakeGH{}
		if _, err := Wait(context.Background(), f.gh, o); err == nil || len(f.calls) != 0 {
			t.Errorf("%s: err=%v calls=%v", name, err, f.calls)
		}
	}
}
