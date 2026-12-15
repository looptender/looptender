//go:build unix

package main

import (
	"context"
	"encoding/json"
	"fmt"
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
		if r, _ := away.Load(f.awayDir); code != exitFailed || !strings.Contains(errs, "Extended needs the Touch ID or password check") || strings.Contains(errs, "no channel is set up") || r != nil {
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

type spokenPresence struct {
	fakePresence
	said   *[]string
	during func()
}

func (p spokenPresence) Ask(ctx context.Context, req presenceRequest) (presenceReply, error) {
	*p.said = append(*p.said, req.Reason)
	if p.during != nil {
		p.during()
	}
	return p.fakePresence.Ask(ctx, req)
}

func TestThePresencePromptNamesTheLevelExtrasEndAndScope(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	var said []string
	awayPresence = func() presenceChecker {
		return spokenPresence{fakePresence: fakePresence{available: true, ok: true}, said: &said}
	}
	f.afk(t, "--level", "extended", "--extra", "publish-seen-drafts", "--extra", "deploy-on-merge", "--for", "3h", "--scope", "loop:example-loop")
	f.afk(t, "--scope", "loop:example-loop")
	write(t, f.pushLog+".fail", "", 0o600)
	f.afk(t, "--extra", "deploy-on-merge", "--for", "5h", "--scope", "loop:example-loop")
	at := func(d time.Duration) string { return awayT0.Add(d).Local().Format("2006-01-02 15:04") }
	want := []string{
		"looptender: go away at extended with deploy-on-merge, publish-seen-drafts until " + at(3*time.Hour) + ", for loop “example-loop”",
		"looptender: go away at extended with deploy-on-merge, publish-seen-drafts until you are back (at most " + at(24*time.Hour) + "), for loop “example-loop”",
		"looptender: go away at extended with deploy-on-merge until " + at(5*time.Hour) + ", for loop “example-loop”",
		"looptender: stay away at extended with deploy-on-merge until " + at(5*time.Hour) + ", with nobody told, for loop “example-loop”",
	}
	if !slices.Equal(said, want) {
		t.Fatalf("the prompts said\n%s\nwant\n%s", strings.Join(said, "\n"), strings.Join(want, "\n"))
	}
}

func TestThePresencePromptCountsTheScopesItCannotFit(t *testing.T) {
	r := away.Record{Level: away.Extended, Extras: []string{away.ExtraDeploy}, Since: awayT0, Until: awayT0.Add(time.Hour)}
	for i := range away.MaxScopes {
		r.Scope = append(r.Scope, "project:"+strings.Repeat(string(rune('a'+i)), 128))
	}
	text := awayPresenceText("go away", r, "with no channel to tell you")
	if len(text) > presenceReasonMax || strings.Count(text, "project “") != 2 || !strings.HasSuffix(text, fmt.Sprintf(" and %d more", away.MaxScopes-2)) {
		t.Fatalf("%d bytes: %s", len(text), text)
	}
	if !strings.Contains(text, "until "+awayEndText(r)+", with no channel to tell you, for project “aaa") {
		t.Fatalf("the end time is missing or out of place: %s", text)
	}
	ch, err := newPresenceChallenge(awayDigest("aw-7f3c"), text, awayT0)
	if err != nil || ch.req.Reason != text {
		t.Fatalf("the check shows another text: %v", err)
	}
}

func TestAPresenceCheckStartsOnlyWhatItNamed(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	var said []string
	p := spokenPresence{fakePresence: fakePresence{available: true, ok: true}, said: &said}
	awayPresence = func() presenceChecker { return p }
	f.afk(t, "--level", "extended", "--extra", "deploy-on-merge", "--for", "3h")
	p.during = func() {
		later := f.record(t)
		later.Since, later.Generation = later.Since.Add(-20*time.Hour), later.Generation+1
		if _, err := away.Update(f.awayDir, func(*away.Record, bool) (away.Change, error) { return away.Change{Next: &later}, nil }); err != nil {
			t.Fatal(err)
		}
	}
	code, _, errs := f.cmd("afk")
	if code == exitOK || !strings.Contains(errs, "changed while the check was open") || len(said) != 2 {
		t.Fatalf("started what the prompt did not name: %d %q %q", code, errs, said)
	}
	if r := f.record(t); !r.Until.Equal(awayT0.Add(3*time.Hour)) || r.Generation != 2 {
		t.Fatalf("a refused start changed the record: %+v", r)
	}
}
