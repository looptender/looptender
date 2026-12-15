//go:build unix

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/state"
)

func (f *awayFixture) loadConfig(t *testing.T, path string) *config.Config {
	t.Helper()
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func (f *awayFixture) digestAt(t *testing.T, at time.Duration) string {
	t.Helper()
	awayNow = func() time.Time { return awayT0.Add(at) }
	var out, errb bytes.Buffer
	awayDigestTick(env{ctx: context.Background(), stdout: &out, stderr: &errb}, f.loadConfig(t, f.cfg))
	return errb.String()
}

func (f *awayFixture) digests() []string {
	var out []string
	for _, p := range f.pushes() {
		if strings.HasPrefix(p, "Looptender: so far|") || strings.HasPrefix(p, "Looptender: away mode ended|") {
			out = append(out, p)
		}
	}
	return out
}

func (f *awayFixture) notify(t *testing.T, cfgPath string, e report.Event) {
	t.Helper()
	var out, errb bytes.Buffer
	if err := reporter(env{ctx: context.Background(), stdout: &out, stderr: &errb}, f.loadConfig(t, cfgPath)).Report(context.Background(), e); err != nil {
		t.Fatalf("report: %v %s", err, errb.String())
	}
}

func (f *awayFixture) addLoop(t *testing.T, name string) (string, string) {
	t.Helper()
	body, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(f.dir, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(body), "name: example-loop", "name: "+name, 1)
	text = strings.Replace(text, "fallbacks: fallbacks.yaml", "fallbacks: "+filepath.Join(f.dir, "fallbacks.yaml"), 1)
	path := filepath.Join(dir, "keepgoing.yaml")
	write(t, path, text, 0o600)
	cfg := f.loadConfig(t, path)
	if err := os.MkdirAll(cfg.Loop.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Add(filepath.Join(f.dir, "registry"), cfg.Loop.Name, path, cfg.Loop.StateDir); err != nil {
		t.Fatal(err)
	}
	return path, cfg.Loop.StateDir
}

func newBatchFixture(t *testing.T) *awayFixture {
	t.Helper()
	f := newAwayFixture(t, awayT0)
	body, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(body), "    format: bb-push\n", "    format: bb-push\n    events: [await_user, child_error, complete]\n", 1)
	write(t, f.cfg, text, 0o600)
	if got := f.loadConfig(t, f.cfg).Loop.Report.Events; len(got) != 3 {
		t.Fatalf("events = %v", got)
	}
	return f
}

func (f *awayFixture) record(t *testing.T) away.Record {
	t.Helper()
	r, err := away.Load(f.awayDir)
	if err != nil || r == nil {
		t.Fatalf("away record = %v %v", r, err)
	}
	return *r
}

func (f *awayFixture) afk(t *testing.T, args ...string) {
	t.Helper()
	if code, out, errs := f.cmd(append([]string{"afk"}, args...)...); code != exitOK {
		t.Fatalf("afk = %d %s %s", code, out, errs)
	}
}

func TestDigestCadenceWithAFakeClock(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	f.afk(t)
	if r := f.record(t); r.DigestEvery() != "2h" {
		t.Fatalf("default cadence = %q", r.DigestEvery())
	}
	for _, step := range []struct {
		at   time.Duration
		want int
	}{{time.Hour, 0}, {2*time.Hour - time.Second, 0}, {2 * time.Hour, 1}, {2*time.Hour + time.Minute, 1}, {3 * time.Hour, 1}, {4*time.Hour - time.Second, 1}, {4 * time.Hour, 2}} {
		if errs := f.digestAt(t, step.at); errs != "" {
			t.Fatalf("+%s: %s", step.at, errs)
		}
		if got := len(f.digests()); got != step.want {
			t.Fatalf("+%s: %d digests, want %d: %q", step.at, got, step.want, f.pushes())
		}
	}
	r := f.record(t)
	if r.Digest.Sent != 2 || !r.Digest.LastAt.Equal(awayT0.Add(4*time.Hour)) {
		t.Fatalf("digest record = %+v", r.Digest)
	}
	entries, err := away.Digests(f.awayDir, r.ID)
	if err != nil || len(entries) != 2 || entries[0].N != 1 || entries[1].N != 2 || !entries[1].At.Equal(awayT0.Add(4*time.Hour)) {
		t.Fatalf("digest log = %+v %v", entries, err)
	}
	info, err := os.Stat(filepath.Join(f.awayDir, away.DigestsName))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("digest log mode = %v %v", info, err)
	}
}

func TestDigestRunsAfterATick(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	f.afk(t)
	awayNow = func() time.Time { return awayT0.Add(2 * time.Hour) }
	f.tick()
	if got := f.digests(); len(got) != 1 {
		t.Fatalf("a tick at the cadence sent %q", f.pushes())
	}
	if code, _, errs := f.run("tick", "--dry-run"); code != exitOK {
		t.Fatal(errs)
	}
	awayNow = func() time.Time { return awayT0.Add(4 * time.Hour) }
	if code, _, errs := f.run("tick", "--dry-run"); code != exitOK {
		t.Fatal(errs)
	}
	if got := f.digests(); len(got) != 1 {
		t.Fatalf("a dry run sent a digest: %q", f.pushes())
	}
}

func TestDigestCapAndOff(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	f.afk(t, "--digest", "1h")
	for h := 1; h <= 20; h++ {
		f.digestAt(t, time.Duration(h)*time.Hour)
	}
	if got := len(f.digests()); got != away.MaxDigests {
		t.Fatalf("%d digests, want the cap %d", got, away.MaxDigests)
	}
	if r := f.record(t); r.Digest.Sent != away.MaxDigests {
		t.Fatalf("sent = %d", r.Digest.Sent)
	}

	g := newAwayFixture(t, awayT0)
	g.afk(t, "--digest", "off")
	for h := 1; h <= 20; h++ {
		g.digestAt(t, time.Duration(h)*time.Hour)
	}
	if got := len(g.digests()); got != 0 {
		t.Fatalf("digests off sent %d", got)
	}
	code, out, _ := g.cmd("away", "status")
	if code != exitOK || !strings.Contains(out, "digests off") {
		t.Fatalf("status = %s", out)
	}
	if code, _, errs := g.cmd("afk", "--digest", "30m"); code != exitUsage || !strings.Contains(errs, "1h, 2h, 4h, 8h or off") {
		t.Fatalf("an unknown cadence = %d %s", code, errs)
	}
}

func TestAfkShowsTheCadenceAndExtensionKeepsIt(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	code, out, _ := f.cmd("afk", "--digest", "4h")
	if code != exitOK || !strings.Contains(out, "digests: a digest every 4h (at most 12)") {
		t.Fatalf("afk = %s", out)
	}
	awayNow = func() time.Time { return awayT0.Add(time.Hour) }
	f.afk(t, "--for", "3h")
	if r := f.record(t); r.DigestEvery() != "4h" {
		t.Fatalf("an extension without --digest changed the cadence to %q", r.DigestEvery())
	}
	f.afk(t, "--digest", "1h")
	if r := f.record(t); r.DigestEvery() != "1h" {
		t.Fatalf("an extension with --digest kept %q", r.DigestEvery())
	}
	code, out, _ = f.cmd("away", "status", "--json")
	if code != exitOK || !strings.Contains(out, `"every": "1h"`) {
		t.Fatalf("status json = %s", out)
	}
	code, out, _ = f.cmd("away", "status")
	if code != exitOK || !strings.Contains(out, "digests sent: 0 of 12") {
		t.Fatalf("status = %s", out)
	}
}

func TestDigestClaimedIsNotResentWhenThePushFails(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	f.afk(t)
	write(t, f.pushLog+".fail", "", 0o600)
	if errs := f.digestAt(t, 2*time.Hour); !strings.Contains(errs, "not sent again") {
		t.Fatalf("a failed digest push was not reported: %q", errs)
	}
	os.Remove(f.pushLog + ".fail")
	f.digestAt(t, 2*time.Hour+time.Minute)
	f.digestAt(t, 3*time.Hour)
	if got := len(f.digests()); got != 0 {
		t.Fatalf("a claimed digest was sent again: %q", f.pushes())
	}
	if r := f.record(t); r.Digest.Sent != 1 {
		t.Fatalf("the failed digest did not count: %+v", r.Digest)
	}
	f.digestAt(t, 4*time.Hour)
	if got := len(f.digests()); got != 1 {
		t.Fatalf("the next digest = %q", f.pushes())
	}
}

func TestDigestPushCarriesNoNames(t *testing.T) {
	f := newBatchFixture(t)
	f.afk(t)
	if _, err := control.Update(f.stateDir, func(c *control.File) { c.AwaitingUser, c.Note = true, "example private note" }); err != nil {
		t.Fatal(err)
	}
	other, _ := f.addLoop(t, "example-other")
	awayNow = func() time.Time { return awayT0.Add(time.Hour) }
	f.notify(t, other, report.Event{Type: "child_error", Loop: "example-other", Text: "example private detail", At: awayT0.Add(time.Hour)})
	f.digestAt(t, 2*time.Hour)
	got := f.digests()
	if len(got) != 1 || got[0] != "Looptender: so far|So far (Routine): 1 need you · 0 decided · 0 failed · 1 held · Device: example-device" {
		t.Fatalf("digest = %q", got)
	}
	r := f.record(t)
	for _, name := range []string{"example-app", "example-loop", "example-other", r.ID, "private"} {
		if strings.Contains(got[0], name) {
			t.Fatalf("the digest carried %q: %s", name, got[0])
		}
	}
	if r.Digest.Held != 0 {
		t.Fatalf("held count not reset by the digest: %+v", r.Digest)
	}
	entries, _ := away.Digests(f.awayDir, r.ID)
	if len(entries) != 1 || entries[0].Held != 1 || entries[0].NeedsYou != 1 {
		t.Fatalf("digest log = %+v", entries)
	}
}

func TestBatchingHoldsNoticesWhileAway(t *testing.T) {
	f := newBatchFixture(t)
	f.addLoop(t, "example-other")
	f.notify(t, f.cfg, report.Event{Type: "child_error", Loop: "example-loop", At: awayT0})
	if n := len(f.pushes()); n != 1 {
		t.Fatalf("not away: a notice was not delivered: %q", f.pushes())
	}
	f.afk(t)
	before := len(f.pushes())
	for _, typ := range []string{"child_error", "child_error", "degraded"} {
		f.notify(t, f.cfg, report.Event{Type: typ, Loop: "example-loop", At: awayT0})
	}
	if _, err := control.Update(f.stateDir, func(c *control.File) { c.AwaitingUser, c.Note = true, "example note" }); err != nil {
		t.Fatal(err)
	}
	f.notify(t, f.cfg, report.Event{Type: "await_user", Loop: "example-loop", At: awayT0, Data: map[string]any{"target": "primary"}})
	if got := f.pushes()[before:]; len(got) != 0 {
		t.Fatalf("notices pushed while away: %q", got)
	}
	if r := f.record(t); r.Digest.Held != 3 {
		t.Fatalf("held = %+v", r.Digest)
	}
	if code, _, errs := f.cmd("back"); code != exitOK {
		t.Fatal(errs)
	}
	f.notify(t, f.cfg, report.Event{Type: "child_error", Loop: "example-loop", At: awayT0})
	if got := f.pushes()[before:]; len(got) != 1 || !strings.HasPrefix(got[0], "Looptender: child_error|") {
		t.Fatalf("after back: %q", got)
	}
}

func TestBatchingDeliversOutOfScopeAndWithDigestsOff(t *testing.T) {
	f := newBatchFixture(t)
	other, _ := f.addLoop(t, "example-other")
	f.afk(t, "--scope", "loop:example-other")
	before := len(f.pushes())
	f.notify(t, f.cfg, report.Event{Type: "child_error", Loop: "example-loop", At: awayT0})
	if got := f.pushes()[before:]; len(got) != 1 || !strings.HasPrefix(got[0], "Looptender: child_error|") {
		t.Fatalf("an out-of-scope notice was held: %q", got)
	}
	f.notify(t, other, report.Event{Type: "child_error", Loop: "example-other", At: awayT0})
	if got := f.pushes()[before:]; len(got) != 1 {
		t.Fatalf("an in-scope notice was delivered: %q", got)
	}

	g := newBatchFixture(t)
	g.afk(t, "--digest", "off")
	before = len(g.pushes())
	g.notify(t, g.cfg, report.Event{Type: "child_error", Loop: "example-loop", At: awayT0})
	if got := g.pushes()[before:]; len(got) != 1 {
		t.Fatalf("digests off held a notice: %q", got)
	}
}

func TestBatchingPushesTheImmediateKindsAtOnce(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*control.File)
		event report.Event
		other bool
	}{
		{name: "refusal", setup: func(c *control.File) {
			c.AwaitingUser, c.Question = true, &control.Question{Kind: control.QuestionRefused}
		}, event: report.Event{Type: "await_user"}, other: true},
		{name: "restriction", setup: func(c *control.File) {
			c.AwaitingUser, c.Question = true, &control.Question{Kind: control.QuestionRestricted}
		}, event: report.Event{Type: "await_user"}, other: true},
		{name: "send cap", setup: func(c *control.File) { c.AwaitingUser = true },
			event: report.Event{Type: "await_user", Data: map[string]any{"hold": "send_limit"}}, other: true},
		{name: "metered spend", setup: func(c *control.File) { c.AwaitingUser = true },
			event: report.Event{Type: "await_user", Data: map[string]any{"hold": "spend"}}, other: true},
		{name: "completion", setup: func(c *control.File) { c.Completed = true },
			event: report.Event{Type: "complete"}, other: true},
		{name: "refusal whose question was not recorded", setup: func(c *control.File) { c.AwaitingUser = true },
			event: report.Event{Type: "await_user", Data: map[string]any{"hold": "refused"}}, other: true},
		{name: "restriction whose question was not recorded", setup: func(c *control.File) { c.AwaitingUser = true },
			event: report.Event{Type: "await_user", Data: map[string]any{"hold": "restricted"}}, other: true},
		{name: "the only loop waits on a prompt", setup: func(c *control.File) {},
			event: report.Event{Type: "await_user", Data: map[string]any{"pendingInteraction": true}}},
		{name: "every loop in scope held", setup: func(c *control.File) { c.Paused = true },
			event: report.Event{Type: "child_error"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newBatchFixture(t)
			if c.other {
				f.addLoop(t, "example-other")
			}
			f.afk(t)
			if _, err := control.Update(f.stateDir, c.setup); err != nil {
				t.Fatal(err)
			}
			before := len(f.pushes())
			e := c.event
			e.Loop, e.At = "example-loop", awayT0
			f.notify(t, f.cfg, e)
			if got := f.pushes()[before:]; len(got) != 1 || !strings.HasPrefix(got[0], "Looptender: "+e.Type+"|") {
				t.Fatalf("an immediate notice was held: %q", got)
			}
			if r := f.record(t); r.Digest.Held != 0 {
				t.Fatalf("held = %+v", r.Digest)
			}
		})
	}
}

func TestBatchingDeliversWhenTheAwayRecordIsUnreadable(t *testing.T) {
	f := newBatchFixture(t)
	f.addLoop(t, "example-other")
	f.afk(t)
	write(t, filepath.Join(f.awayDir, away.StateName), "{not json", 0o600)
	before := len(f.pushes())
	f.notify(t, f.cfg, report.Event{Type: "child_error", Loop: "example-loop", At: awayT0})
	if got := f.pushes()[before:]; len(got) != 1 {
		t.Fatalf("an unreadable away record swallowed a notice: %q", got)
	}
	if errs := f.digestAt(t, 2*time.Hour); errs != "" || len(f.digests()) != 0 {
		t.Fatalf("an unreadable away record sent a digest: %q %q", errs, f.pushes())
	}
}

func TestDigestComesOnlyFromALoopInScope(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	other, _ := f.addLoop(t, "example-other")
	f.afk(t, "--scope", "loop:example-other")
	f.digestAt(t, 2*time.Hour)
	if got := f.digests(); len(got) != 0 {
		t.Fatalf("a loop out of scope sent a digest: %q", got)
	}
	if r := f.record(t); r.Digest.Sent != 0 {
		t.Fatalf("a loop out of scope claimed a digest: %+v", r.Digest)
	}
	var out, errb bytes.Buffer
	awayDigestTick(env{ctx: context.Background(), stdout: &out, stderr: &errb}, f.loadConfig(t, other))
	if got := f.digests(); len(got) != 1 {
		t.Fatalf("the loop in scope sent %q %s", got, errb.String())
	}
}

func (f *awayFixture) childErrorAt(t *testing.T, at time.Duration) int {
	t.Helper()
	awayNow = func() time.Time { return awayT0.Add(at) }
	before := len(f.pushes())
	f.notify(t, f.cfg, report.Event{Type: "child_error", Loop: "example-loop", At: awayT0.Add(at)})
	return len(f.pushes()) - before
}

func TestNoticesPushAtOnceAfterTheLastDigest(t *testing.T) {
	f := newBatchFixture(t)
	f.afk(t, "--digest", "1h")
	for h := 1; h <= away.MaxDigests; h++ {
		if n := f.childErrorAt(t, time.Duration(h)*time.Hour-time.Minute); n != 0 {
			t.Fatalf("hour %d: a notice was not held", h)
		}
		f.digestAt(t, time.Duration(h)*time.Hour)
	}
	if got := f.digests(); len(got) != away.MaxDigests || !strings.Contains(got[11], "1 held") {
		t.Fatalf("digests = %q", got)
	}
	if n := f.childErrorAt(t, 13*time.Hour); n != 1 {
		t.Fatal("a notice after the last digest waits for nothing")
	}
	if r := f.record(t); !r.Active() || r.Digest.Held != 0 {
		t.Fatalf("record = %+v", r.Digest)
	}
}

func TestNoticesPushAtOnceWhenNoDigestIsDueBeforeTheEnd(t *testing.T) {
	f := newBatchFixture(t)
	f.afk(t, "--digest", "2h", "--for", "3h")
	if n := f.childErrorAt(t, time.Hour); n != 0 {
		t.Fatal("a notice before the digest was not held")
	}
	f.digestAt(t, 2*time.Hour)
	if n := f.childErrorAt(t, 150*time.Minute); n != 1 {
		t.Fatal("a notice with no digest left before the end was held")
	}
}

func TestHeldNoticesGoOutWhenDigestsAreSwitchedOff(t *testing.T) {
	f := newBatchFixture(t)
	f.afk(t, "--digest", "2h")
	f.childErrorAt(t, time.Hour)
	f.afk(t, "--digest", "off")
	f.digestAt(t, 61*time.Minute)
	if got := f.digests(); len(got) != 1 || !strings.Contains(got[0], "1 held") {
		t.Fatalf("pushes = %q", got)
	}
	if r := f.record(t); r.Digest.Held != 0 || r.Digest.Sent != 0 {
		t.Fatalf("digest = %+v", r.Digest)
	}
}

func TestHeldNoticesGoOutAfterAnEndNobodyMade(t *testing.T) {
	for _, c := range []struct {
		name string
		at   time.Duration
		end  func(*awayFixture)
		want int
	}{
		{"end time", 4 * time.Hour, func(*awayFixture) {}, 1},
		{"an agent", time.Hour, func(f *awayFixture) {
			_, _, _ = awayEndNow(f.awayDir, away.EndAgent, awayT0.Add(time.Hour))
		}, 1},
		{"a person", time.Hour, func(f *awayFixture) {
			_, _, _ = awayEndNow(f.awayDir, away.EndPerson, awayT0.Add(time.Hour))
		}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newBatchFixture(t)
			f.afk(t, "--digest", "2h", "--for", "3h")
			if n := f.childErrorAt(t, 30*time.Minute); n != 0 {
				t.Fatal("not held")
			}
			c.end(f)
			f.digestAt(t, c.at)
			f.digestAt(t, c.at+2*time.Hour)
			got := f.digests()
			if len(got) != c.want {
				t.Fatalf("pushes after the end = %q, want %d", got, c.want)
			}
			if c.want > 0 && !strings.HasPrefix(got[0], "Looptender: away mode ended|Away mode ended ") {
				t.Fatalf("the last push does not say it ended: %q", got[0])
			}
			if f.record(t).Active() {
				t.Fatal("still away")
			}
		})
	}
}

func TestHeldNoticesStayCountedWhenADigestIsNotAccepted(t *testing.T) {
	f := newBatchFixture(t)
	f.afk(t)
	f.childErrorAt(t, time.Hour)
	write(t, f.pushLog+".fail", "", 0o600)
	f.digestAt(t, 2*time.Hour)
	if r := f.record(t); r.Digest.Held != 1 || r.Digest.Sent != 1 {
		t.Fatalf("digest = %+v", r.Digest)
	}
	os.Remove(f.pushLog + ".fail")
	f.digestAt(t, 4*time.Hour)
	if got := f.digests(); len(got) != 1 || !strings.Contains(got[0], "1 held") {
		t.Fatalf("pushes = %q", got)
	}
}

func TestBackSaysHowManyNoticesWereHeld(t *testing.T) {
	f := newBatchFixture(t)
	f.afk(t)
	f.childErrorAt(t, time.Hour)
	if code, out, _ := f.cmd("back"); code != exitOK || !strings.Contains(out, "notices held and not yet in an accepted digest: 1") {
		t.Fatalf("back = %s", out)
	}
}

func TestDigestAndBackSayWhatTheyCouldNotRead(t *testing.T) {
	for _, file := range []string{"control", "lanes", "config"} {
		t.Run(file, func(t *testing.T) {
			f := newBatchFixture(t)
			other, _ := f.addLoop(t, "example-other")
			f.afk(t)
			switch file {
			case "control":
				write(t, filepath.Join(f.stateDir, control.FileName), "{broken", 0o600)
			case "lanes":
				if err := os.MkdirAll(nativelane.Dir(f.stateDir), 0o700); err != nil {
					t.Fatal(err)
				}
				write(t, filepath.Join(nativelane.Dir(f.stateDir), "lanes.json"), "{broken", 0o600)
			case "config":
				write(t, other, "version: [", 0o600)
			}
			f.digestAt(t, 2*time.Hour)
			if got := f.digests(); len(got) != 1 || !strings.Contains(got[0], "1 loop could not be read, so more may need you") || strings.Contains(got[0], "example-other") {
				t.Fatalf("digest = %q", got)
			}
			_, out, _ := f.cmd("back")
			if strings.Contains(out, "All clear") || !strings.Contains(out, "1 loop could not be fully read") || !strings.Contains(out, "Could not read: example-") {
				t.Fatalf("back = %s", out)
			}
		})
	}
}

func TestALoopWaitingOnAPromptNeedsYou(t *testing.T) {
	f := newBatchFixture(t)
	f.addLoop(t, "example-other")
	f.afk(t)
	if err := state.Save(f.stateDir, state.File{AwaitingReported: true}); err != nil {
		t.Fatal(err)
	}
	f.digestAt(t, 2*time.Hour)
	if got := f.digests(); len(got) != 1 || !strings.Contains(got[0], "1 need you") {
		t.Fatalf("digest = %q", got)
	}
	if _, out, _ := f.cmd("back"); strings.Contains(out, "All clear") || !strings.Contains(out, "example-loop: waiting for you") {
		t.Fatalf("back = %s", out)
	}
}

func TestANewAbsenceKeepsTheLastOnesHeldNotices(t *testing.T) {
	f := newBatchFixture(t)
	f.afk(t, "--for", "3h")
	f.childErrorAt(t, time.Hour)
	first := f.record(t).ID
	awayNow = func() time.Time { return awayT0.Add(5 * time.Hour) }
	code, out, errs := f.cmd("afk", "--for", "3h")
	if code != exitOK || !strings.Contains(out, "held from your last absence, which ended without you: 1;") {
		t.Fatalf("afk = %s %s", out, errs)
	}
	if f.record(t).ID == first {
		t.Fatal("the old absence was extended")
	}
	f.digestAt(t, 7*time.Hour)
	if got := f.digests(); len(got) != 1 || !strings.Contains(got[0], "1 held") {
		t.Fatalf("digest = %q", got)
	}
}

func TestHeldNoticesSurviveAPushThatNeverReturns(t *testing.T) {
	f := newBatchFixture(t)
	f.afk(t)
	f.childErrorAt(t, time.Hour)
	old := awaySummaryBuild
	t.Cleanup(func() { awaySummaryBuild = old })
	held := -1
	awaySummaryBuild = func(ctx context.Context, r away.Record, dir string, now time.Time) away.Summary {
		held = f.record(t).Digest.Held
		return old(ctx, r, dir, now)
	}
	f.digestAt(t, 2*time.Hour)
	if held != 1 {
		t.Fatalf("the count on disk while the digest is being made = %d", held)
	}
	if r := f.record(t); r.Digest.Held != 0 {
		t.Fatalf("an accepted digest left %d held", r.Digest.Held)
	}
}

func TestTheLastPushGoesOutWithoutASummary(t *testing.T) {
	f := newBatchFixture(t)
	f.afk(t, "--for", "3h")
	f.childErrorAt(t, time.Hour)
	old := awaySummaryBuild
	awaySummaryLimit = 20 * time.Millisecond
	t.Cleanup(func() { awaySummaryBuild = old })
	awaySummaryBuild = func(ctx context.Context, _ away.Record, _ string, _ time.Time) away.Summary {
		<-ctx.Done()
		return away.Summary{}
	}
	f.digestAt(t, 4*time.Hour)
	if got := f.digests(); len(got) != 1 || !strings.Contains(got[0], "Away mode ended at its end time (Routine): counts unknown · 1 held") {
		t.Fatalf("last push = %q", got)
	}
}

func TestTheDigestLogMarksADigestNoChannelAccepted(t *testing.T) {
	f := newBatchFixture(t)
	f.afk(t)
	write(t, f.pushLog+".fail", "", 0o600)
	f.digestAt(t, 2*time.Hour)
	os.Remove(f.pushLog + ".fail")
	f.digestAt(t, 4*time.Hour)
	log, err := away.Digests(f.awayDir, f.record(t).ID)
	if err != nil || len(log) != 2 || log[0].Accepted || !log[1].Accepted {
		t.Fatalf("log = %+v %v", log, err)
	}
}

func TestDigestGivesNoCountsWhenTheQuestionQueueIsUnreadable(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	f.afk(t)
	write(t, filepath.Join(f.awayDir, away.QueueName), `{"id":"`+f.record(t).ID+`","question":`+"\n", 0o600)
	f.digestAt(t, 2*time.Hour)
	if got := f.digests(); len(got) != 1 || !strings.Contains(got[0], "counts unknown") || strings.Contains(got[0], "need you") {
		t.Fatalf("digest = %q", got)
	}
	var out, errb bytes.Buffer
	if code := backCommand(env{ctx: context.Background(), stdout: &out, stderr: &errb}, nil); code != exitOK || !strings.Contains(out.String(), "the queued questions") || strings.Contains(out.String(), "All clear") {
		t.Fatalf("back = %d %q %q", code, out.String(), errb.String())
	}
}

func TestALoopScopeIgnoresAnotherLoopsBrokenConfiguration(t *testing.T) {
	f := newBatchFixture(t)
	other, _ := f.addLoop(t, "example-other")
	f.afk(t, "--scope", "loop:example-loop")
	write(t, other, "version: [", 0o600)
	f.digestAt(t, 2*time.Hour)
	if got := f.digests(); len(got) != 1 || strings.Contains(got[0], "could not be read") || strings.Contains(got[0], "unknown") {
		t.Fatalf("digest = %q", got)
	}
	if _, out, _ := f.cmd("back"); strings.Contains(out, "example-other") || strings.Contains(out, "could not be fully read") {
		t.Fatalf("back = %s", out)
	}
}

func TestALoopScopeStillSaysItsOwnConfigurationIsBroken(t *testing.T) {
	f := newBatchFixture(t)
	other, _ := f.addLoop(t, "example-other")
	f.afk(t, "--scope", "loop:example-other")
	write(t, other, "version: [", 0o600)
	if _, out, _ := f.cmd("back"); !strings.Contains(out, "1 loop could not be fully read") || !strings.Contains(out, "Could not read: example-other") {
		t.Fatalf("back = %s", out)
	}
}

func TestBackAfterTheEndSettlesTheHeldNoticesForAPersonOnly(t *testing.T) {
	for _, c := range []struct {
		name   string
		person bool
		args   []string
		pushes int
	}{
		{"a person", true, []string{"back"}, 0},
		{"a person as JSON", true, []string{"back", "--json"}, 0},
		{"an agent", false, []string{"back"}, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newBatchFixture(t)
			f.afk(t, "--for", "3h")
			f.childErrorAt(t, 30*time.Minute)
			awayNow = func() time.Time { return awayT0.Add(4 * time.Hour) }
			awayByPerson = func() bool { return c.person }
			code, out, errs := f.cmd(c.args...)
			if code != exitOK || errs != "" || (len(c.args) == 1 && !strings.Contains(out, "not yet in an accepted digest: 1")) {
				t.Fatalf("back = %d %s %s", code, out, errs)
			}
			awayByPerson = func() bool { return true }
			f.digestAt(t, 5*time.Hour)
			if got := f.digests(); len(got) != c.pushes {
				t.Fatalf("pushes after back = %q, want %d", got, c.pushes)
			}
			_, out, _ = f.cmd("afk", "--for", "3h")
			if strings.Contains(out, "held from your last absence") {
				t.Fatalf("afk carried a settled count: %s", out)
			}
		})
	}
}
