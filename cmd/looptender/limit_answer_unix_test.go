//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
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
			{Key: "usage_resets_at", Type: "time", Value: "2099-01-01T00:00:00Z"}, {Key: "looks_like_a_limit", Type: "flag", Value: "true"}}, *c)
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
	question := askUnknownError(t, dir, "").Question.ID
	_, out, _ := f.run("status")
	for _, want := range []string{"does not recognise the error that ended the last turn on primary", "code example_new_code", "100% used in the seven_day window", "It looks like a limit", "resume --as-limit " + question + " -c ", "leave it held"} {
		if !strings.Contains(out, want) {
			t.Fatalf("status lacks %q: %s", want, out)
		}
	}
	if code, out, errs := f.run("resume", "--as-limit", question); code != exitOK || !strings.Contains(out, "as a usage limit, once") {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	a, err := state.LoadLimitAnswer(dir)
	if err != nil || a == nil || a.Target != "primary" || a.Turn != "0011223344556677" || !a.ResetsAt.After(time.Now()) || a.Error != (state.ErrorSaid{Code: "example_new_code"}) || a.Window != "seven_day" {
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
		code, out, errs := f.run("resume", "--as-limit", before.Question.ID)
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
		for _, args := range [][]string{{"resume"}, {"resume", "--keep-stop"}} {
			if code, _, errs := f.run(args...); code != exitFailed || !strings.Contains(errs, "refused") {
				t.Fatalf("%s: %v answered the question: %d %s", marker, args, code, errs)
			}
			unchanged(t, dir, before)
		}
	}
	for name, owner := range map[string]string{"no recorded owner": "", "the owner, on another route": "thr_example_owner"} {
		before = setControl(t, dir, func(c *control.File) {
			c.Ownership = nil
			if owner != "" {
				c.Ownership = &control.Ownership{ThreadID: owner, Generation: 1}
			}
		})
		asPerson(t)
		withReplyChain(t, false)
		t.Setenv("BB_THREAD_ID", "thr_example_owner")
		if code, _, errs := f.run("resume"); code != exitFailed || !strings.Contains(errs, "a person's to answer") {
			t.Fatalf("%s: %d %s", name, code, errs)
		}
		unchanged(t, dir, before)
	}
	asPerson(t)
	withReplyChain(t, true)
	refused("a parent with a marker")
	withReplyChain(t, false)
	before = askUnknownError(t, dir, "as_limit")
	refused("a question that does not offer it")
	before = askUnknownError(t, dir, "")
	if code, _, errs := f.run("resume", "--as-limit", "q_00000000000000000000000000000000"); code != exitFailed || !strings.Contains(errs, before.Question.ID) {
		t.Fatalf("an answer to another question: %d %s", code, errs)
	}
	unchanged(t, dir, before)
	if code, _, _ := f.run("resume", "--as-limit", "yes"); code != exitUsage {
		t.Fatalf("an answer without a question: %d", code)
	}
	id := before.Question.ID
	before = setControl(t, dir, func(c *control.File) { c.Question = nil })
	if code, _, _ := f.run("resume", "--as-limit", id); code != exitFailed {
		t.Fatalf("no question: %d", code)
	}
	unchanged(t, dir, before)
	if code, _, _ := f.run("pause", "--as-limit", id); code != exitUsage {
		t.Fatalf("pause took --as-limit: %d", code)
	}
}

func TestTryAgainWorksWhereParentProcessesCannotBeRead(t *testing.T) {
	old := peerChainReadable
	peerChainReadable = false
	t.Cleanup(func() { peerChainReadable = old })
	f, dir := awaitOnlyFixture(t)
	asPerson(t)
	withReplyChain(t, true)
	before := askUnknownError(t, dir, "")
	if code, _, errs := f.run("resume", "--as-limit", before.Question.ID); code != exitFailed || !strings.Contains(errs, "not available on this system") || strings.Contains(errs, "ordinary terminal") || strings.Contains(errs, "Studio") {
		t.Fatalf("%d %s", code, errs)
	}
	if _, out, _ := f.run("status"); strings.Contains(out, "--as-limit") || !strings.Contains(out, "not available on this system") {
		t.Fatalf("status offers a command that is always refused: %s", out)
	}
	unchanged(t, dir, before)
	for _, marker := range completionMarkers {
		t.Setenv(marker, "")
		if code, _, errs := f.run("resume"); code != exitFailed {
			t.Fatalf("%s: %d %s", marker, code, errs)
		}
		unchanged(t, dir, before)
		asPerson(t)
	}
	if code, _, errs := f.run("resume"); code != exitOK {
		t.Fatalf("%d %s", code, errs)
	}
	if c := loadControl(t, dir); c.AwaitingUser || c.Question != nil {
		t.Fatalf("%+v", c)
	}
}

func TestARegisteredClientInAThreadCannotAnswerTheQuestion(t *testing.T) {
	f := newResumeFixture(t)
	withReplyChain(t, false)
	before := askUnknownError(t, f.entry.StateDir, "")
	if r, code := f.call("prepare-resume", "", false, nil); code == exitOK || r.Ticket != "" || !slices.Contains(r.Issues, "supervised_session") {
		t.Fatalf("%d %+v", code, r)
	}
	before = setControl(t, f.entry.StateDir, func(c *control.File) { c.Question = nil })
	ticket := f.prepare(t).Ticket
	unchanged(t, f.entry.StateDir, before)
	before = askUnknownError(t, f.entry.StateDir, "")
	if _, code := f.call("resume", ticket, false, nil); code == exitOK {
		t.Fatal("a ticket from before the question answered it")
	}
	unchanged(t, f.entry.StateDir, before)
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
	if w := usageWindowsOf(details, "gpt-6-astra"); len(w) != 1 || !w[0].AllModels || w[0].UsedPercent != 100 || w[0].ResetsAt.IsZero() {
		t.Fatalf("%+v", w)
	}
	if _, reason := agentUsage(t.Context(), config.Agent{Adapter: "process"}, read); reason != "unsupported_provider" {
		t.Fatal(reason)
	}
}

func TestUsageWindowsLeaveOutAppsAndNameModels(t *testing.T) {
	reset := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	meter := []accounts.QuotaMeter{{Name: "primary", UsedPercent: 100, ResetsAt: &reset}}
	got := usageWindowsOf(&accounts.QuotaDetails{Buckets: []accounts.QuotaBucket{{Key: "seven_day_oauth_apps", Windows: meter}, {Key: "seven_day_opus", Windows: meter}, {Key: "five_hour", Windows: []accounts.QuotaMeter{{Name: "primary", UsedPercent: 3}}}}}, "claude-opus-example")
	if b, _ := json.Marshal(got); len(got) != 1 || got[0].Name != "seven_day_opus" || got[0].AllModels {
		t.Fatalf("%s", b)
	}
	antigravity := &accounts.QuotaDetails{Buckets: []accounts.QuotaBucket{{Key: "gemini-weekly", Windows: []accounts.QuotaMeter{{Name: "primary", UsedPercent: 12, ResetsAt: &reset}}}, {Key: "3p-weekly", Windows: meter}}}
	for model, want := range map[string]string{"gemini-4-pro": "gemini-weekly", "claude-sonnet-example": "3p-weekly", "gpt-oss-example": "3p-weekly", "": ""} {
		got := usageWindowsOf(antigravity, model)
		if want == "" && len(got) == 0 || len(got) == 1 && got[0].Name == want && !got[0].AllModels {
			continue
		}
		t.Errorf("%q: %+v", model, got)
	}
	codex := &accounts.QuotaDetails{Buckets: []accounts.QuotaBucket{{Key: "codex", Windows: []accounts.QuotaMeter{{Name: "primary", UsedPercent: 12, ResetsAt: &reset}}}, {Key: "codex_example_small", Windows: meter}}}
	if got := usageWindowsOf(codex, "gpt-6-astra"); len(got) != 1 || got[0].UsedPercent != 12 {
		t.Errorf("another Codex model's limit was read: %+v", got)
	}
}

func TestAnAnswerAfterTheShownResetIsRefused(t *testing.T) {
	f, dir := awaitOnlyFixture(t)
	asPerson(t)
	withReplyChain(t, false)
	askUnknownError(t, dir, "")
	before := setControl(t, dir, func(c *control.File) {
		for i, e := range c.Question.Evidence {
			if e.Key == "usage_resets_at" {
				c.Question.Evidence[i].Value = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
			}
		}
	})
	if _, out, _ := f.run("status"); strings.Contains(out, "--as-limit") {
		t.Fatalf("still offered: %s", out)
	}
	if code, _, errs := f.run("resume", "--as-limit", before.Question.ID); code != exitFailed || !strings.Contains(errs, "that window has reset; resume tries again") {
		t.Fatalf("%d %s", code, errs)
	}
	unchanged(t, dir, before)
	if a, err := state.LoadLimitAnswer(dir); a != nil || err != nil {
		t.Fatalf("%+v %v", a, err)
	}
}

func TestTheAnswerNamesTheStopOrPauseItEnds(t *testing.T) {
	for ends, set := range map[string]func(*control.File){
		"the stop": func(c *control.File) { c.Stop = true }, "the pause": func(c *control.File) { c.Paused = true },
		"the stop and the pause": func(c *control.File) { c.Stop, c.Paused = true, true },
	} {
		f, dir := awaitOnlyFixture(t)
		asPerson(t)
		withReplyChain(t, false)
		q := askUnknownError(t, dir, "").Question.ID
		setControl(t, dir, func(c *control.File) { c.Stop, c.Paused = false, false; set(c) })
		code, out, errs := f.run("resume", "--as-limit", q)
		first, _, _ := strings.Cut(out, "\n")
		if code != exitOK || !strings.HasSuffix(first, "this answer also ends "+ends) {
			t.Fatalf("%s: %d %q %s", ends, code, out, errs)
		}
	}
}

type unreadableParents struct {
	env map[int][]string
}

func (u unreadableParents) parent(pid int) (int, int, error) {
	return map[int]int{40: 30, 30: 20, 20: 1}[pid], 1000, nil
}

func (u unreadableParents) environ(pid int) ([]string, error) {
	if env, ok := u.env[pid]; ok {
		return env, nil
	}
	return nil, errors.New("permission denied")
}

func TestAnUnreadableParentIsPassedOverOnlyOnLinux(t *testing.T) {
	plain, marked := []string{"HOME=/example"}, []string{"BB_THREAD_ID=thr_example"}
	for name, c := range map[string]struct {
		env          map[int][]string
		pass, marked bool
	}{
		"the top one, on Linux":            {map[int][]string{40: plain, 30: plain}, true, false},
		"the top one, elsewhere":           {map[int][]string{40: plain, 30: plain}, false, true},
		"one between, with a marker above": {map[int][]string{40: plain, 20: marked}, true, true},
	} {
		if got := peerChainMarked(unreadableParents{c.env}, 40, 1000, c.pass); got != c.marked {
			t.Errorf("%s: %v", name, got)
		}
	}
}
