//go:build unix

package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/away"
)

func TestExtendedAlwaysAsksForPresenceAndFailsClosed(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	asked := 0
	for _, p := range []fakePresence{{available: false, asked: &asked}, {available: true, ok: false, asked: &asked}} {
		awayPresence = func() presenceChecker { return p }
		code, _, errs := f.cmd("afk", "--level", "extended", "--extra", "deploy-on-merge")
		if r, _ := away.Load(f.awayDir); code != exitFailed || !strings.Contains(errs, "Extended needs the Touch ID or password check") || strings.Contains(errs, "no BB push channel") || r != nil {
			t.Fatalf("presence %+v: %d %s %+v", p, code, errs, r)
		}
	}
	if len(f.pushes()) != 0 {
		t.Fatalf("a refused start sent a notice: %q", f.pushes())
	}
	asked = 0
	awayPresence = func() presenceChecker { return fakePresence{available: true, ok: true, asked: &asked} }
	code, out, errs := f.cmd("afk", "--level", "extended", "--extra", "publish-seen-drafts", "--extra", "deploy-on-merge")
	r := f.record(t)
	if code != exitOK || asked != 1 || r.Level != away.Extended || r.By.Check != away.CheckPresence || !slices.Equal(r.Extras, []string{away.ExtraDeploy, away.ExtraPublish}) {
		t.Fatalf("confirmed = %d asked %d %+v %s", code, asked, r, errs)
	}
	if !strings.Contains(out, "extended (deploy-on-merge, publish-seen-drafts)") || !strings.Contains(out, away.Meaning(away.Extended, r.Extras...)) || strings.Contains(out, "answer-coordinators:") {
		t.Fatalf("afk said %s", out)
	}
	if line := awayWakeLine(f.loadConfig(t, f.cfg).Loop); !strings.Contains(line, " level=extended ") || !strings.Contains(line, " extras=deploy-on-merge,publish-seen-drafts ") {
		t.Fatalf("line = %q", line)
	}
	f.afk(t, "--for", "3h")
	if r := f.record(t); asked != 2 || !slices.Equal(r.Extras, []string{away.ExtraDeploy, away.ExtraPublish}) {
		t.Fatalf("moving the end asked %d times: %+v", asked, r)
	}
}

func TestExtendedAsksNothingForARequestItWouldRefuse(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	asked := 0
	awayPresence = func() presenceChecker { return fakePresence{available: true, ok: true, asked: &asked} }
	for _, args := range [][]string{
		{"--level", "extended"},
		{"--level", "extended", "--extra", "everything"},
		{"--extra", "deploy-on-merge"},
		{"--level", "extended", "--extra", "deploy-on-merge", "--for", "25h"},
		{"--level", "unleashed", "--extra", "deploy-on-merge"},
	} {
		if code, _, errs := f.cmd(append([]string{"afk"}, args...)...); code != exitUsage || !strings.Contains(errs, "nothing changed") {
			t.Errorf("%v = %d %s", args, code, errs)
		}
	}
	f.afk(t, "--level", "quiet", "--for", "40h")
	awayNow = func() time.Time { return awayT0.Add(30 * time.Hour) }
	if code, _, errs := f.cmd("afk", "--level", "extended", "--extra", "deploy-on-merge"); code != exitUsage || f.record(t).Level != away.Quiet {
		t.Errorf("raised past its 24 hours = %d %s", code, errs)
	}
	awayNow = func() time.Time { return awayT0 }
	awayByPerson = func() bool { return false }
	if code, _, _ := f.cmd("afk", "--level", "extended", "--extra", "deploy-on-merge"); code != exitFailed {
		t.Error("an agent raised to extended")
	}
	if asked != 0 {
		t.Fatalf("presence was asked %d times", asked)
	}
}

func TestAnyoneMayTakeBackAnExtra(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	asked := 0
	awayPresence = func() presenceChecker { return fakePresence{available: true, ok: true, asked: &asked} }
	f.afk(t, "--level", "extended", "--extra", "deploy-on-merge", "--extra", "answer-coordinators")
	awayByPerson = func() bool { return false }
	pushes := len(f.pushes())
	if code, out, errs := f.cmd("away", "lower", "--drop-extra", "deploy-on-merge"); code != exitOK || !strings.Contains(out, "extended (answer-coordinators)") {
		t.Fatalf("drop = %d %s %s", code, out, errs)
	}
	if _, out, _ := f.cmd("away", "history"); !strings.Contains(out, "extended (answer-coordinators, deploy-on-merge), changed to extended (answer-coordinators) at ") {
		t.Fatalf("the history hides the dropped extra: %s", out)
	}
	if code, _, _ := f.cmd("away", "lower", "--drop-extra", "deploy-on-merge"); code != exitFailed {
		t.Fatal("dropped one twice")
	}
	if code, _, _ := f.cmd("away", "lower", "--drop-extra", "answer-coordinators", "--level", "quiet"); code != exitUsage {
		t.Fatal("took both a level and an extra")
	}
	if code, _, _ := f.cmd("away", "lower", "--drop-extra", "answer-coordinators"); code != exitOK || f.record(t).Level != away.Routine || f.record(t).Extras != nil {
		t.Fatalf("dropping the last = %d %+v", code, f.record(t))
	}
	if asked != 1 || len(f.pushes()) != pushes {
		t.Fatalf("lowering asked or pushed: %d %q", asked, f.pushes())
	}
}

func TestStudioShowsAnExtendedAbsenceWithinItsContract(t *testing.T) {
	s := newStudioAwayWorld(t, true, true, studioFakePresence{})
	awayPresence = func() presenceChecker { return fakePresence{available: true, ok: true, asked: new(int)} }
	s.afk(t, "--level", "extended", "--extra", "deploy-on-merge")
	if full := s.summary(t); !slices.Equal(full.Extras, []string{away.ExtraDeploy}) {
		t.Fatalf("local summary = %+v", full)
	}
	raw := s.w.request(http.MethodGet, studioAwayPath, "", nil).Body.Bytes()
	var doc struct {
		Summary json.RawMessage `json:"summary"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || !strings.Contains(string(doc.Summary), `"level":"extended"`) {
		t.Fatalf("summary in %s", raw)
	}
	studioValidateServed(t, "awayDoc", raw)
}
