//go:build unix

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/telegram"
)

func (f *awayFixture) phoneAfk(t *testing.T, args string) string {
	t.Helper()
	return telegramAfk(context.Background(), filepath.Join(f.dir, "registry"), args)
}

func (f *awayFixture) savePhoneScope(t *testing.T, scopes ...string) {
	t.Helper()
	args := []string{"away", "phone-scope"}
	for _, s := range scopes {
		args = append(args, "--scope", s)
	}
	if code, out, errs := f.cmd(args...); code != exitOK {
		t.Fatalf("phone-scope = %d %s %s", code, out, errs)
	}
}

func (f *awayFixture) noAbsence(t *testing.T) {
	t.Helper()
	if r, err := away.Load(f.awayDir); err != nil || r != nil {
		t.Fatalf("an absence was written: %+v %v", r, err)
	}
}

func TestTelegramAfkIsRefusedWithoutASavedPhoneScope(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	pairAwayTelegram(t, f)
	if got := f.phoneAfk(t, ""); !strings.Contains(got, "Refused: no phone scope is saved") {
		t.Fatalf("no phone scope = %q", got)
	}
	f.noAbsence(t)
	if err := os.MkdirAll(f.awayDir, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(f.awayDir, away.PhoneScopeName), "{", 0o600)
	if got := f.phoneAfk(t, ""); !strings.Contains(got, "Refused: the saved phone scope could not be read") {
		t.Fatalf("unreadable phone scope = %q", got)
	}
	f.noAbsence(t)
}

func TestTelegramAfkRefusesWhatOnlyTheDeviceMayDo(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	pairAwayTelegram(t, f)
	f.savePhoneScope(t, "project:example-app")
	for args, want := range map[string]string{
		"extended":       "Extended is set only at the device",
		"unleashed 1h":   "Unleashed is set only at the device",
		"25h":            "at most 24 hours",
		"--25h":          "at most 24 hours",
		"quiet —25h":     "at most 24 hours",
		"--":             "Send /afk",
		"--24":           "Send /afk",
		"--0h":           "Send /afk",
		"--24h 3h":       "Send /afk",
		"routine sooner": "Send /afk",
		"quiet routine":  "Send /afk",
		"1m":             "at least 5 minutes",
	} {
		if got := f.phoneAfk(t, args); !strings.Contains(got, want) {
			t.Errorf("/afk %s = %q, want %q", args, got, want)
		}
	}
	f.noAbsence(t)
	awayByPerson = func() bool { return false }
	if got := f.phoneAfk(t, ""); !strings.Contains(got, "runs inside an agent's session") {
		t.Fatalf("from an agent's session = %q", got)
	}
	f.noAbsence(t)
}

func TestTelegramAfkWithoutALengthEndsWithinTwelveHours(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	tg := pairAwayTelegram(t, f)
	f.savePhoneScope(t, "project:example-app")
	got := f.phoneAfk(t, "")
	if !strings.HasPrefix(got, "Away, routine, until "+awayDayTime(12*time.Hour)+" · ") || !strings.Contains(got, " · started from Telegram ") || !strings.HasSuffix(got, " · 1 project · 1 loop") || strings.Contains(got, "example") {
		t.Fatalf("/afk = %q", got)
	}
	r := f.record(t)
	if r.By.Check != away.CheckTelegram || !r.Ceiling.Equal(awayT0.Add(12*time.Hour)) || strings.Join(r.Scope, ",") != "project:example-app" || r.Level != away.Routine {
		t.Fatalf("record = %+v", r)
	}
	if len(tg.texts()) != 1 {
		t.Fatalf("start notices = %q", tg.texts())
	}
	if got := f.phoneAfk(t, "routine 2h"); !strings.HasPrefix(got, "Still away, routine") || !strings.Contains(got, "The end did not move: it already ends then or later") {
		t.Fatalf("a shorter extend = %q", got)
	}
	awayNow = func() time.Time { return awayT0.Add(10 * time.Hour) }
	if got := f.phoneAfk(t, ""); !strings.Contains(got, "until "+awayDayTime(12*time.Hour)) || !strings.Contains(got, "The end did not move: without a length, /afk reaches at most 12 hours after the start. /afk --24h reaches at most 24 hours after it.") {
		t.Fatalf("a plain extend = %q", got)
	}
	if r2 := f.record(t); !r2.Ceiling.Equal(r.Ceiling) {
		t.Fatalf("a plain extend moved the end: %+v", r2)
	}
	if code, out, errs := f.cmd("away", "status"); code != exitOK || !strings.Contains(out, "started from Telegram: it ends at most 12 hours after it started, or 24 with a length such as /afk --24h") {
		t.Fatalf("status = %d %s %s", code, out, errs)
	}
	if code, out, errs := f.cmd("afk", "--for", "20h"); code != exitOK {
		t.Fatalf("an extend at the device = %d %s %s", code, out, errs)
	}
	if r3 := f.record(t); r3.By.Check != away.CheckSession || !r3.Until.Equal(awayT0.Add(30*time.Hour)) {
		t.Fatalf("after an extend at the device = %+v", r3)
	}
}

func TestTelegramAfkLowersButNeverRaises(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	pairAwayTelegram(t, f)
	f.savePhoneScope(t, "project:example-app")
	if code, out, errs := f.cmd("afk", "--level", "routine", "--for", "30h", "--scope", "loop:example-loop"); code != exitOK {
		t.Fatalf("afk = %d %s %s", code, out, errs)
	}
	got := f.phoneAfk(t, "quiet")
	r := f.record(t)
	if r.Level != away.Quiet || r.By.Check != away.CheckSession || !r.Until.Equal(awayT0.Add(30*time.Hour)) || strings.Join(r.Scope, ",") != "loop:example-loop" {
		t.Fatalf("/afk quiet = %q %+v", got, r)
	}
	if !strings.Contains(got, "started at the device") || !strings.Contains(got, "The end did not move: it already ends then or later") {
		t.Fatalf("/afk quiet = %q", got)
	}
	if !r.TelegramAt.Equal(awayT0) {
		t.Fatalf("the change from Telegram left no trace: %+v", r)
	}
	if _, out, _ := f.cmd("away", "status"); !strings.Contains(out, "last started, extended or lowered from Telegram: ") || strings.Contains(out, "started from Telegram: it ends") {
		t.Fatalf("status = %s", out)
	}
	if got := f.phoneAfk(t, "routine"); !strings.Contains(got, "Refused: raising the level is done only at the device") {
		t.Fatalf("/afk routine at quiet = %q", got)
	}
	if f.record(t).Level != away.Quiet {
		t.Fatal("Telegram raised the level")
	}
}

func TestTelegramAfkLeavesAnExtendedAbsenceToTheDevice(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	pairAwayTelegram(t, f)
	f.savePhoneScope(t, "project:example-app")
	if _, err := away.Update(f.awayDir, func(cur *away.Record, _ bool) (away.Change, error) {
		next, _, err := away.Begin(cur, away.Start{Level: away.Extended, Extras: []string{away.Extras[0]}, Scope: []string{"loop:example-loop"}, By: away.By{Kind: away.ByPerson, Device: "example-device", Check: away.CheckPresence}, ID: "aw-0e01"}, awayT0)
		return away.Change{Next: &next}, err
	}); err != nil {
		t.Fatal(err)
	}
	before := f.record(t)
	for _, args := range []string{"", "quiet", "routine 1h", "--24h"} {
		if got := f.phoneAfk(t, args); !strings.Contains(got, "is changed only at the device. /back ends it") {
			t.Errorf("/afk %s at extended = %q", args, got)
		}
	}
	if f.record(t).Generation != before.Generation {
		t.Fatal("Telegram changed an Extended absence")
	}
}

func TestTelegramAfkRefusesALoopNameUsedInTwoProjects(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	pairAwayTelegram(t, f)
	enableAwayLoop(t, f.addNamedLoopIn(t, "example-api-1", "example-coordinator", "example-api"), nil)
	f.savePhoneScope(t, "loop:example-coordinator")
	enableAwayLoop(t, f.addNamedLoopIn(t, "example-web-1", "example-coordinator", "example-web"), nil)
	if got := f.phoneAfk(t, ""); !strings.Contains(got, "used in more than one project") || strings.Contains(got, "example") {
		t.Fatalf("/afk = %q", got)
	}
	f.noAbsence(t)
}

func TestTelegramBackEndsAwayModeAndSendsTheReturnNotice(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	tg := pairAwayTelegram(t, f)
	ctx := context.Background()
	if got := telegramBack(ctx, filepath.Join(f.dir, "registry")); got != "Not away." {
		t.Fatalf("/back when not away = %q", got)
	}
	f.savePhoneScope(t, "project:example-app")
	f.phoneAfk(t, "")
	awayNow = func() time.Time { return awayT0.Add(time.Hour) }
	if got := telegramBack(ctx, filepath.Join(f.dir, "registry")); got != "" {
		t.Fatalf("/back = %q", got)
	}
	if r := f.record(t); r.Active() || r.EndedBy != away.EndPerson {
		t.Fatalf("after /back = %+v", r)
	}
	if sent := tg.texts(); len(sent) != 2 || strings.Contains(sent[1], "example") {
		t.Fatalf("sent = %q", sent)
	}
	if got := telegramBack(ctx, filepath.Join(f.dir, "registry")); !strings.HasPrefix(got, "Not away") {
		t.Fatalf("a second /back = %q", got)
	}
}

func TestThePollerAnswersAfkAndBackOnlyFromThePairedUser(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	tg := pairAwayTelegram(t, f)
	f.savePhoneScope(t, "project:example-app")
	dir := filepath.Join(f.dir, "telegram-pairing")
	rec, _, err := telegram.LoadPairing(dir)
	if err != nil {
		t.Fatal(err)
	}
	client, err := telegram.NewClient(telegram.ClientConfig{Token: "123456:example-token", BaseURL: os.Getenv(telegram.APIURLEnv)})
	if err != nil {
		t.Fatal(err)
	}
	cfg := telegramPollConfig{Dir: dir, RegistryDir: filepath.Join(f.dir, "registry"), Client: client, StaleAfter: time.Hour, Now: func() time.Time { return awayT0 }}
	message := func(id, from int64, text string) telegram.Update {
		return telegram.Update{UpdateID: id, Message: &telegram.Message{MessageID: id, Date: awayT0.Unix(), From: &telegram.User{ID: from}, Chat: telegram.Chat{ID: 42}, Text: text}}
	}
	e := env{ctx: context.Background(), stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
	handleTelegramUpdate(e, cfg, rec, rec, message(1, 7, "/afk"))
	f.noAbsence(t)
	if len(tg.texts()) != 0 {
		t.Fatalf("a stranger got an answer: %q", tg.texts())
	}
	handleTelegramUpdate(e, cfg, rec, rec, message(2, 42, "/afk extended"))
	f.noAbsence(t)
	handleTelegramUpdate(e, cfg, rec, rec, message(3, 42, "/afk@example_looptender_bot routine 2h"))
	if r := f.record(t); !r.Active() || r.By.Check != away.CheckTelegram || !r.Until.Equal(awayT0.Add(2*time.Hour)) {
		t.Fatalf("after /afk = %+v", r)
	}
	handleTelegramUpdate(e, cfg, rec, rec, message(4, 7, "/back"))
	if !f.record(t).Active() {
		t.Fatal("a stranger ended away mode")
	}
	handleTelegramUpdate(e, cfg, rec, rec, message(5, 42, "/back"))
	if f.record(t).Active() {
		t.Fatal("/back did not end away mode")
	}
	sent := tg.texts()
	if len(sent) != 4 || !strings.Contains(sent[0], "Extended is set only at the device") || !strings.HasPrefix(sent[2], "Away, routine") {
		t.Fatalf("sent = %q", sent)
	}
}

func TestAwayStatusSaysWhetherTheTelegramPollerRuns(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	if _, out, _ := f.cmd("away", "status"); strings.Contains(out, "telegram poller") {
		t.Fatalf("status without a pairing = %s", out)
	}
	pairAwayTelegram(t, f)
	if _, out, _ := f.cmd("away", "status"); !strings.Contains(out, "telegram poller: not running, so /afk and /back from Telegram get no answer") {
		t.Fatalf("status = %s", out)
	}
	if _, out, _ := f.cmd("away", "status", "--json"); !strings.Contains(out, `"telegramPoller": "not_running"`) {
		t.Fatalf("status --json = %s", out)
	}
	held, err := lock.AcquireNamed(filepath.Join(f.dir, "telegram-pairing"), telegramPollLock)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	stubPollerBuild(t, "installed-digest")
	if _, out, _ := f.cmd("away", "status"); !strings.Contains(out, "telegram poller: a poller from a different or unknown build is running") || strings.Contains(out, "are answered") {
		t.Fatalf("status with a poller that recorded no build = %s", out)
	}
	if _, out, _ := f.cmd("away", "status", "--json"); !strings.Contains(out, `"telegramPoller": "different_or_unknown"`) {
		t.Fatalf("status --json with a poller that recorded no build = %s", out)
	}
	writePollerBuild(t, filepath.Join(f.dir, "telegram-pairing"), telegramPollerBuild{PID: os.Getpid(), Version: "main-0123456789ab", Digest: "installed-digest", StartedAt: awayT0})
	if _, out, _ := f.cmd("away", "status"); !strings.Contains(out, "telegram poller: running on the installed build, so /afk and /back from Telegram are answered") {
		t.Fatalf("status with a current poller = %s", out)
	}
	writePollerBuild(t, filepath.Join(f.dir, "telegram-pairing"), telegramPollerBuild{PID: os.Getpid(), Version: "main-fedcba987654", Digest: "older-digest", StartedAt: awayT0})
	if _, out, _ := f.cmd("away", "status"); !strings.Contains(out, "telegram poller: a poller from a different build from the installed one (main-fedcba987654) is running") || strings.Contains(out, "are answered") {
		t.Fatalf("status with an older poller = %s", out)
	}
}

func TestThePollerRefusesToStartInAnAgentSession(t *testing.T) {
	for _, name := range []string{"BB_THREAD_ID", control.SupervisedLoopVar, "KEEPGOING_SUPERVISED_LOOP"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "example")
			var errs bytes.Buffer
			code := telegramPollCommand(env{ctx: context.Background(), stdout: &bytes.Buffer{}, stderr: &errs}, []string{"--dir", t.TempDir()})
			if code != exitFailed || !strings.Contains(errs.String(), "telegram poll refused") {
				t.Fatalf("poll = %d %s", code, errs.String())
			}
		})
	}
}

func (f *awayFixture) change(t *testing.T, fn func(cur *away.Record) (away.Record, error)) away.Record {
	t.Helper()
	r, err := away.Update(f.awayDir, func(cur *away.Record, _ bool) (away.Change, error) {
		next, err := fn(cur)
		return away.Change{Next: &next}, err
	})
	if err != nil {
		t.Fatal(err)
	}
	return *r
}

func TestTelegramAfkRefusesWhenAwayModeChangedAfterItWasChecked(t *testing.T) {
	registry := func(f *awayFixture) string { return filepath.Join(f.dir, "registry") }
	t.Run("lowered to quiet", func(t *testing.T) {
		f := newAwayFixture(t, awayT0)
		pairAwayTelegram(t, f)
		f.savePhoneScope(t, "project:example-app")
		if code, out, errs := f.cmd("afk", "--level", "routine", "--for", "3h"); code != exitOK {
			t.Fatalf("afk = %d %s %s", code, out, errs)
		}
		s, reply := telegramAfkPlan(registry(f), "")
		if reply != "" {
			t.Fatal(reply)
		}
		lowered := f.change(t, func(cur *away.Record) (away.Record, error) {
			return away.Lower(cur, away.Quiet, away.ByAgent, awayT0)
		})
		if got := telegramAfkRun(context.Background(), s); !strings.Contains(got, "away mode changed while this was being checked") {
			t.Fatalf("/afk = %q", got)
		}
		if r := f.record(t); r.Level != away.Quiet || r.Generation != lowered.Generation || !r.TelegramAt.IsZero() {
			t.Fatalf("record = %+v", r)
		}
	})
	t.Run("started at the device", func(t *testing.T) {
		f := newAwayFixture(t, awayT0)
		pairAwayTelegram(t, f)
		f.savePhoneScope(t, "project:example-app")
		s, reply := telegramAfkPlan(registry(f), "")
		if reply != "" {
			t.Fatal(reply)
		}
		if code, out, errs := f.cmd("afk", "--level", "routine", "--for", "3h", "--scope", "loop:example-loop"); code != exitOK {
			t.Fatalf("afk = %d %s %s", code, out, errs)
		}
		before := f.record(t)
		if got := telegramAfkRun(context.Background(), s); !strings.Contains(got, "away mode changed while this was being checked") {
			t.Fatalf("/afk = %q", got)
		}
		if r := f.record(t); strings.Join(r.Scope, ",") != "loop:example-loop" || r.Generation != before.Generation || r.By.Check != away.CheckSession {
			t.Fatalf("record = %+v", r)
		}
	})
	t.Run("rescoped at the device", func(t *testing.T) {
		f := newAwayFixture(t, awayT0)
		pairAwayTelegram(t, f)
		f.savePhoneScope(t, "project:example-app")
		if code, out, errs := f.cmd("afk", "--level", "routine", "--for", "3h"); code != exitOK {
			t.Fatalf("afk = %d %s %s", code, out, errs)
		}
		s, reply := telegramAfkPlan(registry(f), "")
		if reply != "" {
			t.Fatal(reply)
		}
		checked := f.record(t)
		if code, out, errs := f.cmd("afk", "--level", "routine", "--for", "3h", "--scope", "loop:example-loop"); code != exitOK {
			t.Fatalf("afk --scope = %d %s %s", code, out, errs)
		}
		rescoped := f.record(t)
		if rescoped.ID != checked.ID || rescoped.Level != checked.Level {
			t.Fatalf("the device extend started a new absence: %+v", rescoped)
		}
		if got := telegramAfkRun(context.Background(), s); !strings.Contains(got, "away mode changed while this was being checked") {
			t.Fatalf("/afk = %q", got)
		}
		if r := f.record(t); strings.Join(r.Scope, ",") != "loop:example-loop" || r.Generation != rescoped.Generation {
			t.Fatalf("record = %+v", r)
		}
	})
	t.Run("raised to extended", func(t *testing.T) {
		f := newAwayFixture(t, awayT0)
		pairAwayTelegram(t, f)
		f.savePhoneScope(t, "project:example-app")
		if code, out, errs := f.cmd("afk", "--level", "routine", "--for", "3h"); code != exitOK {
			t.Fatalf("afk = %d %s %s", code, out, errs)
		}
		s, reply := telegramAfkPlan(registry(f), "")
		if reply != "" {
			t.Fatal(reply)
		}
		raised := f.change(t, func(cur *away.Record) (away.Record, error) {
			next, _, err := away.Begin(cur, away.Start{Level: away.Extended, Extras: []string{away.Extras[0]}, Scope: cur.Scope, Projects: cur.Projects, For: 3 * time.Hour, By: away.By{Kind: away.ByPerson, Device: "example-device", Check: away.CheckPresence}}, awayT0)
			return next, err
		})
		if got := telegramAfkRun(context.Background(), s); !strings.Contains(got, "away mode changed while this was being checked") {
			t.Fatalf("/afk = %q", got)
		}
		if r := f.record(t); r.Level != away.Extended || r.Generation != raised.Generation {
			t.Fatalf("record = %+v", r)
		}
	})
}

func TestEachTelegramRefusalHasItsOwnReason(t *testing.T) {
	seen := map[string]error{}
	for _, err := range []error{
		fmt.Errorf("%w: example", away.ErrTooLong),
		fmt.Errorf("%w: example", away.ErrUntil),
		fmt.Errorf("%w, example", errAwayLoopNameShared),
		fmt.Errorf("%w example", errAwayNoLoopMatches),
		errors.New("more than one project; no registered loop matches"),
	} {
		reason := telegramAwayReason(err)
		if other, ok := seen[reason]; ok {
			t.Fatalf("%v and %v both give %q", err, other, reason)
		}
		seen[reason] = err
	}
	if got := telegramAwayReason(errors.New("more than one project")); got != "the start was not accepted" {
		t.Fatalf("an untyped error = %q", got)
	}
}

func TestTelegramBackRepliesWhenTheReturnNoticeDidNotReachTelegram(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	tg := pairAwayTelegram(t, f)
	f.savePhoneScope(t, "project:example-app")
	f.phoneAfk(t, "")
	tg.mu.Lock()
	tg.fail = true
	tg.mu.Unlock()
	got := telegramBack(context.Background(), filepath.Join(f.dir, "registry"))
	if !strings.HasPrefix(got, "Back: away mode ended at ") || !strings.Contains(got, "need you") || strings.Contains(got, "example") {
		t.Fatalf("/back = %q", got)
	}
}

func awayDayTime(after time.Duration) string {
	return awayT0.Add(after).Local().Format("Mon 2 Jan 15:04")
}

func TestTelegramAfkTakesALengthInEverySpelling(t *testing.T) {
	for args, want := range map[string]struct {
		level  string
		length time.Duration
	}{
		"24h":           {away.Routine, 24 * time.Hour},
		"--24h":         {away.Routine, 24 * time.Hour},
		"-24h":          {away.Routine, 24 * time.Hour},
		"—24h":          {away.Routine, 24 * time.Hour},
		"–24h":          {away.Routine, 24 * time.Hour},
		"--24H":         {away.Routine, 24 * time.Hour},
		"quiet --24h":   {away.Quiet, 24 * time.Hour},
		"--24h quiet":   {away.Quiet, 24 * time.Hour},
		"quiet —24h":    {away.Quiet, 24 * time.Hour},
		"routine --18h": {away.Routine, 18 * time.Hour},
		"3h":            {away.Routine, 3 * time.Hour},
		"--1h30m":       {away.Routine, 90 * time.Minute},
	} {
		t.Run(args, func(t *testing.T) {
			f := newAwayFixture(t, awayT0)
			tg := pairAwayTelegram(t, f)
			f.savePhoneScope(t, "project:example-app")
			got := f.phoneAfk(t, args)
			if got != fmt.Sprintf("Away, %s, until %s · started from Telegram %s · 1 project · 1 loop", want.level, awayDayTime(want.length), awayT0.Local().Format("15:04")) {
				t.Fatalf("/afk %s = %q", args, got)
			}
			if r := f.record(t); r.Level != want.level || !r.Until.Equal(awayT0.Add(want.length)) || r.By.Check != away.CheckTelegram {
				t.Fatalf("record = %+v", r)
			}
			if len(tg.texts()) != 1 {
				t.Fatalf("start notices = %q", tg.texts())
			}
		})
	}
}

func TestTelegramAfkLengthExtendsATelegramAbsenceUpToADayFromItsStart(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	pairAwayTelegram(t, f)
	f.savePhoneScope(t, "project:example-app")
	f.phoneAfk(t, "")
	awayNow = func() time.Time { return awayT0.Add(2 * time.Hour) }
	got := f.phoneAfk(t, "--18h")
	if r := f.record(t); !r.Until.Equal(awayT0.Add(20*time.Hour)) || !strings.Contains(got, "until "+awayDayTime(20*time.Hour)+" · ") || strings.Contains(got, "\n") {
		t.Fatalf("/afk --18h = %q %+v", got, r)
	}
	got = f.phoneAfk(t, "--24h")
	if r := f.record(t); !r.Until.Equal(awayT0.Add(24*time.Hour)) || !strings.Contains(got, "until "+awayDayTime(24*time.Hour)+" · ") || !strings.Contains(got, "Cut short: an absence started from Telegram ends at most 24 hours after its start. For longer, send /back, then /afk --24h, or extend it at the device.") || strings.Contains(got, "did not move") {
		t.Fatalf("/afk --24h = %q %+v", got, r)
	}
	awayNow = func() time.Time { return awayT0.Add(15 * time.Hour) }
	got = f.phoneAfk(t, "--24h")
	if !strings.Contains(got, "The end did not move: an absence started from Telegram ends at most 24 hours after its start. For longer, send /back, then /afk --24h, or extend it at the device.") {
		t.Fatalf("a second /afk --24h = %q", got)
	}
	got = f.phoneAfk(t, "")
	if !strings.Contains(got, "The end did not move: an absence started from Telegram ends at most 24 hours after its start.") {
		t.Fatalf("/afk after 15 hours = %q", got)
	}
	got = f.phoneAfk(t, "quiet")
	if r := f.record(t); r.Level != away.Quiet || !r.End().Equal(awayT0.Add(24*time.Hour)) || !strings.HasPrefix(got, "Still away, quiet") {
		t.Fatalf("/afk quiet after 15 hours = %q %+v", got, r)
	}
}

func TestTelegramAfkSaysWhenItCutAPlainExtendShort(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	pairAwayTelegram(t, f)
	f.savePhoneScope(t, "project:example-app")
	f.phoneAfk(t, "3h")
	awayNow = func() time.Time { return awayT0.Add(2 * time.Hour) }
	got := f.phoneAfk(t, "")
	if r := f.record(t); !r.End().Equal(awayT0.Add(12*time.Hour)) || !strings.Contains(got, "until "+awayDayTime(12*time.Hour)+" · ") || !strings.Contains(got, "Cut short: without a length, /afk reaches at most 12 hours after the start. /afk --24h reaches at most 24 hours after it.") {
		t.Fatalf("/afk = %q %+v", got, r)
	}
}

func TestTelegramAfkLengthExtendsADeviceAbsenceWithinTheDeviceLimit(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	pairAwayTelegram(t, f)
	if code, out, errs := f.cmd("afk", "--level", "routine", "--for", "3h", "--scope", "loop:example-loop"); code != exitOK {
		t.Fatalf("afk = %d %s %s", code, out, errs)
	}
	got := f.phoneAfk(t, "--24h")
	if r := f.record(t); !r.Until.Equal(awayT0.Add(24*time.Hour)) || r.By.Check != away.CheckSession || !strings.Contains(got, "started at the device") || strings.Contains(got, "\n") {
		t.Fatalf("/afk --24h = %q %+v", got, r)
	}
	if code, out, errs := f.cmd("afk", "--for", "70h", "--scope", "loop:example-loop"); code != exitOK {
		t.Fatalf("afk = %d %s %s", code, out, errs)
	}
	awayNow = func() time.Time { return awayT0.Add(65 * time.Hour) }
	got = f.phoneAfk(t, "--24h")
	if r := f.record(t); !r.Until.Equal(awayT0.Add(72*time.Hour)) || !strings.Contains(got, "until "+awayDayTime(72*time.Hour)+" · ") || !strings.Contains(got, "Cut short: this absence ends at most 72 hours after its start. For longer, send /back, then /afk --24h.") {
		t.Fatalf("/afk --24h near the device limit = %q %+v", got, r)
	}
	got = f.phoneAfk(t, "")
	if !strings.Contains(got, "The end did not move: this absence ends at most 72 hours after its start.") {
		t.Fatalf("/afk at the device limit = %q", got)
	}
}
