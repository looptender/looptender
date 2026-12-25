package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/telegram"
)

func TestClientResumeNamesWhereTheProgressLimitIsRenewed(t *testing.T) {
	for goos, want := range map[string]string{
		"windows": "the time without Git progress was not renewed: only a person's Resume renews it, and on Windows only from the paired Telegram chat",
		"darwin":  "the time without Git progress was not renewed: only a person's Resume renews it, from an ordinary terminal outside BB or in Looptender Studio",
		"linux":   "the time without Git progress was not renewed: only a person's Resume renews it, from an ordinary terminal outside BB or in Looptender Studio",
	} {
		if got := progressNotRenewed(goos); got != want {
			t.Errorf("%s: %q", goos, got)
		}
	}
}

func TestClientResumeLimitsTextPerPlatform(t *testing.T) {
	const unchanged = "Loop-wide limits are unchanged."
	const renewed = "If a person uses this ticket, the time without Git progress starts over: a fresh limit of 1 h. Other loop-wide limits are unchanged."
	const notRenewed = "This resume does not renew the time without Git progress, which has reached its limit: only a person's Resume renews it, "
	for goos, where := range map[string]string{
		"windows": "and on Windows only from the paired Telegram chat. ",
		"darwin":  "from an ordinary terminal outside BB or in Looptender Studio. ",
		"linux":   "from an ordinary terminal outside BB or in Looptender Studio. ",
	} {
		for _, tc := range []struct {
			limit  string
			person bool
			want   string
		}{
			{"", true, unchanged},
			{"", false, unchanged},
			{"1 h", true, renewed},
			{"1 h", false, notRenewed + where + unchanged},
		} {
			if got := resumeLimitsText(goos, tc.limit, tc.person); got != tc.want {
				t.Errorf("%s %+v: %q", goos, tc, got)
			}
		}
	}
}

func prepareResumeText(t *testing.T, dir, id string) (text, ticket string) {
	t.Helper()
	var out, errs bytes.Buffer
	if code := run(context.Background(), []string{"client", "prepare-resume", "--directory", dir, "--id", id}, &out, &errs); code != exitOK {
		t.Fatalf("prepare: %d %s %s", code, out.String(), errs.String())
	}
	_, after, _ := strings.Cut(out.String(), "Prepared ticket: ")
	ticket, _, _ = strings.Cut(after, " ")
	return out.String(), ticket
}

func TestClientPrepareResumeSaysWhenTheProgressLimitIsNotRenewed(t *testing.T) {
	dir, _, entry, _, now := spentLoop(t)
	t.Setenv(control.SupervisedLoopVar, "/example/other-loop")
	text, ticket := prepareResumeText(t, dir, entry.ID)
	if !strings.Contains(text, "those counts start over. "+resumeLimitsText(runtime.GOOS, "1 h", false)+" It does not enable") {
		t.Fatalf("review: %s", text)
	}
	var out, errs bytes.Buffer
	if code := run(context.Background(), []string{"client", "resume", "--directory", dir, "--id", entry.ID, "--ticket", ticket}, &out, &errs); code != exitOK {
		t.Fatalf("resume: %d %s %s", code, out.String(), errs.String())
	}
	if p, err := state.LoadProgress(entry.StateDir); err != nil || !p.Reached(now, time.Hour) {
		t.Fatalf("renewed: %+v %v", p, err)
	}
	if err := control.Save(entry.StateDir, control.File{Enabled: true, Paused: true}); err != nil {
		t.Fatal(err)
	}
	if text, _ = prepareResumeText(t, dir, entry.ID); !strings.Contains(text, "those counts start over. Loop-wide limits are unchanged. It does not enable") {
		t.Fatalf("review of a pause: %s", text)
	}
}

func TestClientProgressRenewalWordsPerPlatform(t *testing.T) {
	person := progressRenewalWords{
		need:   "See why, then resume, which continues it with a fresh limit of 24 h, or mark it finished.",
		effect: "a check holds the loop for a person and sends nothing. It stays held until a person resumes it. Resume then continues it with a fresh limit of 24 h.",
		status: "once a check holds the loop for this limit, a person's Resume continues it with a fresh limit of 24 h",
		review: "The time limit without Git progress was reached. Resume continues with a fresh limit of 24 h.",
	}
	for goos, want := range map[string]progressRenewalWords{
		"darwin": person,
		"linux":  person,
		"windows": {
			need:   "See why, then resume from the paired Telegram chat, which continues it with a fresh limit of 24 h, or mark it finished. No other resume on Windows renews the limit: without Telegram, raise loop.limits.no_progress_timeout before you resume.",
			effect: "a check holds the loop for a person and sends nothing. It stays held until a person resumes it. On Windows, only Resume from the paired Telegram chat then continues it with a fresh limit of 24 h.",
			status: "once a check holds the loop for this limit, only Resume from the paired Telegram chat continues it with a fresh limit of 24 h on Windows",
			review: "The time limit without Git progress was reached. This resume does not renew it: on Windows, only Resume from the paired Telegram chat continues with a fresh limit of 24 h.",
		},
	} {
		if got := progressRenewal(goos, "24 h"); got != want {
			t.Errorf("%s: %+v", goos, got)
		}
	}
	for goos, want := range map[string]string{
		"darwin":  "See why, then resume, which continues it with a fresh time limit, or mark it finished.",
		"linux":   "See why, then resume, which continues it with a fresh time limit, or mark it finished.",
		"windows": "See why, then resume from the paired Telegram chat, which continues it with a fresh time limit, or mark it finished. No other resume on Windows renews the limit: without Telegram, raise loop.limits.no_progress_timeout before you resume.",
	} {
		if got := progressRenewal(goos, "").need; got != want {
			t.Errorf("%s: %q", goos, got)
		}
	}
}

func TestClientDockUsesTheProgressRenewalWords(t *testing.T) {
	want := progressRenewal(runtime.GOOS, "24 h")
	changed := dockNow.Add(-54 * time.Hour)
	st := statusOut{ProgressAllowance: &progressAllowanceStatus{Timeout: "24h0m0s", ChangedAt: &changed, Due: true}}
	if n := dockHoldNeed(&st, &dockHold{Cause: "git_limit"}, false); n.Action != want.need {
		t.Errorf("needs you: %q", n.Action)
	}
	if n := dockHoldNeed(nil, &dockHold{Cause: "git_limit"}, false); n.Action != progressRenewal(runtime.GOOS, "").need {
		t.Errorf("needs you without a status: %q", n.Action)
	}
	if limits := dockLimits(&st, dockNow); len(limits) != 1 || limits[0].Effect != want.effect {
		t.Errorf("limits: %+v", limits)
	}
}

func spentLoop(t *testing.T) (dir, cfgPath string, entry registry.Entry, held control.File, now time.Time) {
	t.Helper()
	for _, name := range completionMarkers {
		t.Setenv(name, "unset-by-test")
		os.Unsetenv(name)
	}
	cfgPath = registryConfig(t)
	body, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	repository := t.TempDir()
	body = append(body, fmt.Sprintf("  progress: {repositories: [%q]}\n  limits: {no_progress_timeout: 1h}\n", repository)...)
	if err := os.WriteFile(cfgPath, body, 0600); err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(t.TempDir(), "registry")
	if code, out, errs := registryRun(t, dir, "add", "-c", cfgPath); code != exitOK {
		t.Fatal(out, errs)
	}
	f, err := registry.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	entry, now = f.Entries[0], time.Now().UTC()
	held = control.File{Enabled: true, AwaitingUser: true}
	if err := control.Save(entry.StateDir, held); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	sources := state.ProgressSources(loaded.Loop.Progress.Repositories)
	first, err := state.ObserveProgress(entry.StateDir, nil, sources, "example-fingerprint", now.Add(-2*time.Hour), false)
	if err != nil {
		t.Fatal(err)
	}
	spent, err := state.ObserveProgress(entry.StateDir, &first, sources, "example-fingerprint", now.Add(-time.Minute), false)
	if err != nil || !spent.Reached(now, time.Hour) {
		t.Fatalf("%+v %v", spent, err)
	}
	return dir, cfgPath, entry, held, now
}

func TestClientStatusAndResumeReviewUseTheProgressRenewalWords(t *testing.T) {
	dir, cfgPath, entry, _, now := spentLoop(t)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	want := progressRenewal(runtime.GOOS, "1 h")
	var out, errs bytes.Buffer
	if status(env{ctx: context.Background(), stdout: &out, stderr: &errs}, cfg, now, false, defaultStaleAfter); !strings.Contains(out.String(), want.status+"\n") {
		t.Errorf("status: %s %s", out.String(), errs.String())
	}
	reply, code := clientReview(context.Background(), dir, dockKey(entry.ID), "resume", now, time.UTC)
	if code != exitOK || reply.Preview == nil || !slices.Contains(reply.Preview.Lines, want.review) {
		t.Errorf("review: %d %+v", code, reply)
	}
}

func TestClientTelegramSaysItsResumeRenewsTheProgressLimit(t *testing.T) {
	const tok = "123456789:EXAMPLE_RENEWAL_TOKEN"
	dir, _, entry, _, now := spentLoop(t)
	tgDir := setupPairedTelegramDir(t, tok, now.Truncate(time.Second))
	var queued []telegram.Update
	var sent []tgSentRecord
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch strings.TrimPrefix(r.URL.Path, "/bot"+tok+"/") {
		case "getUpdates":
			body, _ := json.Marshal(map[string]any{"ok": true, "result": queued})
			queued = nil
			_, _ = w.Write(body)
		case "sendMessage":
			var msg tgSentRecord
			_ = json.NewDecoder(r.Body).Decode(&msg)
			sent = append(sent, msg)
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":200,"date":1795000200}}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		}
	}))
	defer srv.Close()
	update := int64(20)
	tap := func(data string) tgSentRecord {
		t.Helper()
		update++
		before := len(sent)
		queued = []telegram.Update{{UpdateID: update, CallbackQuery: &telegram.CallbackQuery{
			ID: fmt.Sprintf("cb-%d", update), From: telegram.User{ID: 7001},
			Message: &telegram.Message{MessageID: 200, Date: now.Unix(), Chat: telegram.Chat{ID: 7001, Type: "private"}}, Data: data}}}
		var out, errs bytes.Buffer
		if code := telegramCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, []string{
			"poll", "--once", "--offline", "--dir", tgDir, "--registry", dir, "--api-url", srv.URL, "--poll-wait", "1s"}); code != exitOK {
			t.Fatalf("poll: %d %s %s", code, out.String(), errs.String())
		}
		if len(sent) != before+1 {
			t.Fatalf("sent %d messages", len(sent)-before)
		}
		return sent[before]
	}
	prepare := func() string {
		t.Helper()
		c, err := control.Load(entry.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		data, err := telegram.EncodeControlCallback(telegram.ControlCallback{Action: telegram.ActionPrepareResume, RegistrationID: entry.ID,
			ExpectPrefix: controlDigest(c)[:telegram.ExpectDigestPrefixLen]})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	review := tap(prepare())
	if !strings.Contains(review.Text, "the time without Git progress starts over: a fresh limit of 1 h. Other loop-wide limits are unchanged") {
		t.Fatalf("review: %s", review.Text)
	}
	done := tap(review.ReplyMarkup.InlineKeyboard[0][0].CallbackData)
	if !strings.Contains(done.Text, "the time without Git progress starts over: a fresh limit of 1 h. Other loop-wide limits are unchanged") {
		t.Fatalf("outcome: %s", done.Text)
	}
	if err := control.Save(entry.StateDir, control.File{Enabled: true, Paused: true}); err != nil {
		t.Fatal(err)
	}
	review = tap(prepare())
	if strings.Contains(review.Text, "fresh limit") || !strings.Contains(review.Text, "Loop-wide limits are unchanged") {
		t.Fatalf("review of a pause: %s", review.Text)
	}
	done = tap(review.ReplyMarkup.InlineKeyboard[0][0].CallbackData)
	if strings.Contains(done.Text, "fresh limit") || !strings.Contains(done.Text, "Loop-wide limits are unchanged") {
		t.Fatalf("outcome of a pause: %s", done.Text)
	}
}

func TestClientResumeFromTelegramRenewsTheProgressLimit(t *testing.T) {
	dir, cfgPath, entry, held, now := spentLoop(t)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		said, err := renewProgressLimit(cfg, held, replyByPerson, now)
		if err != nil || !strings.Contains(said, "only from the paired Telegram chat") {
			t.Fatalf("terminal resume: %q %v", said, err)
		}
		if p, err := state.LoadProgress(entry.StateDir); err != nil || !p.Reached(now, time.Hour) {
			t.Fatalf("a terminal resume renewed the limit: %+v %v", p, err)
		}
	}
	resume := func(op, ticket string) clientResumeReport {
		r, code := clientResume(context.Background(), dir, entry.ID, op, ticket, false, "", "telegram", "", time.Now, nil, false)
		if code != exitOK {
			t.Fatalf("%s: %d %+v", op, code, r)
		}
		return r
	}
	resume("resume", resume("prepare-resume", "").Ticket)
	p, err := state.LoadProgress(entry.StateDir)
	if err != nil || p.Reached(time.Now(), time.Hour) || p.TimeoutStart().Before(now) {
		t.Fatalf("not renewed: %+v %v", p, err)
	}
	if ctl, err := control.Load(entry.StateDir); err != nil || ctl.AwaitingUser {
		t.Fatalf("still held: %+v %v", ctl, err)
	}
}
