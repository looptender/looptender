package prbacklog

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPRBacklogSubprocess(t *testing.T) {
	if len(os.Args) < 3 || os.Args[len(os.Args)-2] != "--backlog-fixture" {
		return
	}
	switch os.Args[len(os.Args)-1] {
	case "count":
		fmt.Print(`{"data":{"repository":{"nameWithOwner":"example/project","pullRequests":{"totalCount":300}}}}`)
	case "page":
		fmt.Print(string(response(300, true, "second", pr(1))))
	case "fail":
		os.Exit(1)
	case "small":
		fmt.Print(`{"fictional":true}`)
	case "large":
		fmt.Print(strings.Repeat("x", MaxBytes+1))
	case "wait":
		time.Sleep(time.Minute)
	}
	os.Exit(0)
}
func TestExecGHBoundsAndCancellation(t *testing.T) {
	run := ExecGH(os.Args[0])
	args := []string{"-test.run=^TestPRBacklogSubprocess$", "--", "--backlog-fixture"}
	b, err := run(context.Background(), append(args, "small")...)
	if err != nil || string(b) != `{"fictional":true}` {
		t.Fatalf("%s %v", b, err)
	}
	if _, err = run(context.Background(), append(args, "large")...); err == nil {
		t.Fatal("unbounded stdout")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err = run(ctx, append(args, "wait")...); err == nil {
		t.Fatal("ignored cancellation")
	}
}

func TestBacklogCountBeforeDetails(t *testing.T) {
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	for _, tc := range []struct {
		name, failure, status string
		calls                 int
	}{
		{"slow-count", "timeout", "unknown", 1},
		{"slow-page", "timeout", "integration_first", 2},
		{"failed-page", "query_failed", "integration_first", 3},
		{"below", "query_failed", "below_threshold", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := policy()
			p.MaxOpen = 300
			if tc.name == "below" {
				p.MaxOpen++
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			calls := 0
			run := ExecGH(os.Args[0])
			r := Collect(ctx, func(ctx context.Context, args ...string) ([]byte, error) {
				calls++
				mode := "count"
				if strings.Contains(strings.Join(args, " "), "pageInfo") {
					mode = "page"
					if strings.Contains(strings.Join(args, " "), "cursor=second") {
						mode = "fail"
					}
				}
				if tc.name == "slow-"+mode {
					mode = "wait"
				}
				return run(ctx, "-test.run=^TestPRBacklogSubprocess$", "--", "--backlog-fixture", mode)
			}, p, func() time.Time { return at })
			c := Update(nil, p, r, at)
			b, _ := json.Marshal(c)
			var saved Cache
			if err := json.Unmarshal(b, &saved); err != nil {
				t.Fatal(err)
			}
			text, _ := Notice(p, &saved, at)
			if calls != tc.calls || r.Complete || r.Summary != nil || saved.Failure != tc.failure || saved.Due(p, at) || !strings.Contains(text, "status="+tc.status) {
				t.Fatalf("calls=%d failure=%s %s", calls, saved.Failure, text)
			}
			if tc.calls > 1 && (!strings.Contains(text, "300 open PRs") || strings.Contains(text, "0 draft") || !strings.Contains(string(b), `"countOnly":300`)) {
				t.Fatal(text, string(b))
			}
		})
	}
}
