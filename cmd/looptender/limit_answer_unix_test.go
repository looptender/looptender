//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

func askUnknownError(t *testing.T, dir string, drop string) control.File {
	t.Helper()
	return setControl(t, dir, func(c *control.File) {
		c.AwaitingUser, c.EpisodeHold, c.Note = true, true, "error persisted after re-prompts"
		q, err := control.NewQuestion(control.QuestionUnknownError, "v0", "primary", time.Now(), []control.Evidence{
			{Key: "route", Type: "route", Value: "primary"}, {Key: "error_code", Type: "code", Value: "example_new_code"}, {Key: "error_turn", Type: "id", Value: "0011223344556677"},
			{Key: "usage_window", Type: "text", Value: "seven_day"}, {Key: "usage_percent", Type: "percent", Value: "100"},
			{Key: "usage_resets_at", Type: "time", Value: time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)}, {Key: "looks_like_a_limit", Type: "flag", Value: "true"}}, *c)
		if err != nil {
			t.Fatal(err)
		}
		if drop != "" {
			q.Options = q.Options[1:]
		}
		c.Question = q
	})
}

func TestResumeAsLimitRecordsOneAnswerAndPlainResumeDropsIt(t *testing.T) {
	f, dir := awaitOnlyFixture(t)
	asPerson(t)
	withReplyChain(t, false)
	askUnknownError(t, dir, "")
	_, out, _ := f.run("status")
	for _, want := range []string{"does not know the error that ended the last turn on primary", "code example_new_code", "100% used in the seven_day window", "It looks like a limit", "resume --as-limit -c ", "leave it held"} {
		if !strings.Contains(out, want) {
			t.Fatalf("status lacks %q: %s", want, out)
		}
	}
	if code, out, errs := f.run("resume", "--as-limit"); code != exitOK || !strings.Contains(out, "as a usage limit, once") {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	a, err := state.LoadLimitAnswer(dir)
	if err != nil || a == nil || a.Target != "primary" || a.Turn != "0011223344556677" || !a.ResetsAt.After(time.Now()) {
		t.Fatalf("%+v %v", a, err)
	}
	if c := loadControl(t, dir); c.AwaitingUser || c.Question != nil {
		t.Fatalf("%+v", c)
	}
	if code, _, errs := f.run("resume"); code != exitOK {
		t.Fatal(errs)
	}
	if a, err := state.LoadLimitAnswer(dir); a != nil || err != nil {
		t.Fatalf("a plain resume kept the answer: %+v %v", a, err)
	}
}

func TestResumeAsLimitIsRefused(t *testing.T) {
	f, dir := awaitOnlyFixture(t)
	before := askUnknownError(t, dir, "")
	refused := func(name string) {
		t.Helper()
		code, out, errs := f.run("resume", "--as-limit")
		if code != exitFailed || strings.Contains(out, "once") {
			t.Fatalf("%s: %d %s %s", name, code, out, errs)
		}
		if a, _ := state.LoadLimitAnswer(dir); a != nil {
			t.Fatalf("%s: an answer was recorded", name)
		}
		unchanged(t, dir, before)
	}
	for _, marker := range completionMarkers {
		asPerson(t)
		withReplyChain(t, false)
		t.Setenv(marker, "thr_example_owner")
		refused(marker)
	}
	asPerson(t)
	withReplyChain(t, true)
	refused("a parent with a marker")
	withReplyChain(t, false)
	before = askUnknownError(t, dir, "as_limit")
	refused("a question that does not offer it")
	before = setControl(t, dir, func(c *control.File) { c.Question = nil })
	refused("no question")
	if code, _, _ := f.run("pause", "--as-limit"); code != exitUsage {
		t.Fatalf("pause took --as-limit: %d", code)
	}
}

func TestAgentUsageReadsTheRoutesOwnSignIn(t *testing.T) {
	const reply = `{"rateLimits":{"primary":{"usedPercent":100,"windowDurationMins":300,"resetsAt":1893456000}}}`
	var provider, dir string
	read := func(_ context.Context, p, cli string, env []string, _ string) ([]byte, error) {
		provider = p + " " + cli
		for _, pair := range env {
			if v, ok := strings.CutPrefix(pair, "CODEX_HOME="); ok {
				dir = v
			}
			if strings.HasPrefix(pair, "BB_THREAD_ID=") {
				t.Error("a supervisor marker reached the usage read")
			}
		}
		return []byte(reply), nil
	}
	t.Setenv("BB_THREAD_ID", "thr_example")
	details, reason := agentUsage(t.Context(), config.Agent{Adapter: "codex", Codex: &config.Codex{Env: map[string]string{"CODEX_HOME": "/example/codex"}}}, read)
	if reason != "" || provider != "codex codex" || dir != "/example/codex" {
		t.Fatalf("%s %s %s", reason, provider, dir)
	}
	if w := usageWindowsOf(details); len(w) != 1 || w[0].UsedPercent != 100 || w[0].ResetsAt.IsZero() {
		t.Fatalf("%+v", w)
	}
	if _, reason := agentUsage(t.Context(), config.Agent{Adapter: "process"}, read); reason != "unsupported_provider" {
		t.Fatal(reason)
	}
}

func TestUsageWindowsLeaveOutAppsAndNameModels(t *testing.T) {
	reset := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	meter := []accounts.QuotaMeter{{Name: "primary", UsedPercent: 100, ResetsAt: &reset}}
	got := usageWindowsOf(&accounts.QuotaDetails{Buckets: []accounts.QuotaBucket{{Key: "seven_day_oauth_apps", Windows: meter}, {Key: "seven_day_opus", Windows: meter}, {Key: "five_hour", Windows: []accounts.QuotaMeter{{Name: "primary", UsedPercent: 3}}}}})
	if b, _ := json.Marshal(got); len(got) != 1 || got[0].Model != "opus" {
		t.Fatalf("%s", b)
	}
}
