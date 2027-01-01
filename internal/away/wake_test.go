package away

import (
	"errors"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

func began(t *testing.T, s Start) Record {
	t.Helper()
	r, _, err := Begin(nil, s, t0)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestStartLevel(t *testing.T) {
	quiet, routine := began(t, start(Quiet, "project:example-app")), began(t, start(Routine, "project:example-app"))
	ended, _ := Finish(quiet, EndPerson, t0)
	for _, c := range []struct {
		name, level, want string
		cur               *Record
		at                time.Time
	}{
		{"new absence", "", Routine, nil, t0},
		{"new absence, named", Quiet, Quiet, nil, t0},
		{"extending quiet keeps quiet", "", Quiet, &quiet, t0},
		{"extending routine keeps routine", "", Routine, &routine, t0},
		{"a person raises", Routine, Routine, &quiet, t0},
		{"after an ended absence", "", Routine, &ended, t0},
		{"after a lapsed absence", "", Routine, &quiet, t0.Add(25 * time.Hour)},
	} {
		s := start(c.level, "project:example-app")
		got, _, err := Begin(c.cur, s, c.at)
		if err != nil || got.Level != c.want || StartLevel(c.cur, c.level, c.at) != c.want {
			t.Errorf("%s: level %q (%v), want %q", c.name, got.Level, err, c.want)
		}
	}
}

func TestLowerOnlyLowers(t *testing.T) {
	quiet, routine := began(t, start(Quiet, "project:example-app")), began(t, start(Routine, "project:example-app"))
	ended, _ := Finish(routine, EndPerson, t0)
	for _, c := range []struct {
		name, level string
		cur         *Record
		at          time.Time
		err         error
	}{
		{"routine to quiet", Quiet, &routine, t0.Add(time.Hour), nil},
		{"quiet to routine", Routine, &quiet, t0.Add(time.Hour), ErrNotLower},
		{"quiet to quiet", Quiet, &quiet, t0.Add(time.Hour), ErrNotLower},
		{"to an unbuilt level", Unleashed, &routine, t0.Add(time.Hour), ErrLevel},
		{"unknown level", "none", &routine, t0.Add(time.Hour), ErrLevel},
		{"ended", Quiet, &ended, t0.Add(time.Hour), ErrNotAway},
		{"lapsed", Quiet, &routine, t0.Add(25 * time.Hour), ErrNotAway},
		{"none", Quiet, nil, t0, ErrNotAway},
	} {
		got, err := Lower(c.cur, c.level, ByAgent, c.at)
		if !errors.Is(err, c.err) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.err)
		}
		if c.err != nil {
			continue
		}
		want := *c.cur
		want.Level, want.ChangedAt, want.Generation = c.level, c.at, c.cur.Generation+1
		if got.Level != want.Level || got.ID != want.ID || !got.End().Equal(want.End()) || got.Generation != want.Generation || !got.Valid() {
			t.Errorf("%s: got %+v", c.name, got)
		}
	}
}

var wakeLinePattern = regexp.MustCompile(`^\[looptender:away id=aw-[0-9a-f]{4,16} level=(quiet|routine|extended) until=[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}Z extras=(-|[a-z-]+(,[a-z-]+)*) record=away/state\.json\]\n$`)

func TestWakeLine(t *testing.T) {
	key := keyOf("example-app")
	timed := func(level string) Start {
		s := start(level, "project:example-app")
		s.For = 3*time.Hour + 40*time.Minute
		return s
	}
	routine := began(t, timed(Routine))
	ended, _ := Finish(routine, EndPerson, t0.Add(time.Hour))
	unbuilt, invalid := routine, routine
	unbuilt.Level = Unleashed
	invalid.ID = "aw-1 extras=all"
	for _, c := range []struct {
		name      string
		r         Record
		key, loop string
		at        time.Time
		want      string
	}{
		{"routine", routine, key, "example-loop", t0, "[looptender:away id=aw-7f3c level=routine until=2030-03-04T12:40Z extras=- record=away/state.json]\n"},
		{"quiet", began(t, timed(Quiet)), key, "example-loop", t0, "[looptender:away id=aw-7f3c level=quiet until=2030-03-04T12:40Z extras=- record=away/state.json]\n"},
		{"extended", began(t, extended(ExtraPublish, ExtraAnswer)), key, "example-loop", t0, "[looptender:away id=aw-7f3c level=extended until=2030-03-05T09:00Z extras=answer-coordinators,publish-seen-drafts record=away/state.json]\n"},
		{"until back shows the ceiling", began(t, start(Routine, "project:example-app")), key, "example-loop", t0, "[looptender:away id=aw-7f3c level=routine until=2030-03-05T09:00Z extras=- record=away/state.json]\n"},
		{"loop scope", began(t, start(Routine, "loop:example-loop")), "", "example-loop", t0, "[looptender:away id=aw-7f3c level=routine until=2030-03-05T09:00Z extras=- record=away/state.json]\n"},
		{"another loop", began(t, start(Routine, "loop:example-loop")), key, "example-other", t0, ""},
		{"another project", routine, keyOf("example-other"), "example-loop", t0, ""},
		{"no project", routine, "", "example-loop", t0, ""},
		{"lapsed", routine, key, "example-loop", t0.Add(4 * time.Hour), ""},
		{"ended", ended, key, "example-loop", t0.Add(time.Hour), ""},
		{"from the future", routine, key, "example-loop", t0.Add(-time.Hour), ""},
		{"a level not built", unbuilt, key, "example-loop", t0, ""},
		{"an invalid record", invalid, key, "example-loop", t0, ""},
		{"an empty record", Record{}, key, "example-loop", t0, ""},
	} {
		got := WakeLine(c.r, c.key, c.loop, c.at)
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		if got != "" && !wakeLinePattern.MatchString(got) {
			t.Errorf("%s: %q holds more than enums, times and the fixed name", c.name, got)
		}
	}
}

func TestMeaningsAreTheSameEverywhereAndSayNothingAboutWhatAnAgentMayRefuse(t *testing.T) {
	for _, path := range []string{"../../docs/operations.md", "../../integrations/bb-plugin-keepgoing/skills/keepgoing/SKILL.md"} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Join(strings.Fields(string(b)), " ")
		for _, l := range Available {
			if Meaning(l) == "" || strings.Count(text, meanings[l]) != 1 {
				t.Errorf("%s does not carry the %s sentence once: %q", path, l, meanings[l])
			}
		}
		for _, x := range Extras {
			if strings.Count(text, extraMeanings[x]) != 1 {
				t.Errorf("%s does not carry the %s sentence once", path, x)
			}
		}
		if !strings.Contains(text, StillWaits) {
			t.Errorf("%s does not say what still waits", path)
		}
	}
	for _, l := range Levels {
		m := strings.ToLower(Meaning(l, Extras...))
		for _, word := range []string{"safe", "permission", "sandbox", "approv", "allowed to", "may refuse", "must not refuse", "ignore"} {
			if strings.Contains(m, word) {
				t.Errorf("%s speaks of %q: %s", l, word, m)
			}
		}
	}
	if Meaning(Unleashed) != "" || Meaning("full") != "" {
		t.Error("a level that is not built has a meaning")
	}
}

func TestLevelChangesSayWhoAndWhen(t *testing.T) {
	r := began(t, start(Routine, "project:example-app"))
	lowered, err := Lower(&r, Quiet, ByAgent, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Changes) != 0 || len(lowered.Changes) != 1 || !reflect.DeepEqual(lowered.Changes[0], LevelChange{At: t0.Add(time.Hour), From: Routine, To: Quiet, By: ByAgent}) || !lowered.Valid() {
		t.Fatalf("lowered = %+v", lowered.Changes)
	}
	same, _, err := Begin(&lowered, start("", "project:example-app"), t0.Add(2*time.Hour))
	if err != nil || len(same.Changes) != 1 {
		t.Fatalf("staying away without a level = %+v %v", same.Changes, err)
	}
	raised, _, err := Begin(&same, start(Routine, "project:example-app"), t0.Add(3*time.Hour))
	if err != nil || len(raised.Changes) != 2 || !reflect.DeepEqual(raised.Changes[1], LevelChange{At: t0.Add(3 * time.Hour), From: Quiet, To: Routine, By: ByPerson}) || !raised.Valid() {
		t.Fatalf("raised = %+v %v", raised.Changes, err)
	}
	if s := Build(raised, nil, 0, t0.Add(4*time.Hour)); len(s.LevelChanges) != 2 {
		t.Fatalf("summary = %+v", s.LevelChanges)
	}
	ended, _ := Finish(raised, EndPerson, t0.Add(4*time.Hour))
	if next, _, err := Begin(&ended, start(Quiet, "project:example-app"), t0.Add(5*time.Hour)); err != nil || len(next.Changes) != 0 {
		t.Fatalf("a new absence keeps the old changes: %+v %v", next.Changes, err)
	}
	cur := raised
	for i := range 3 * MaxChanges {
		at := t0.Add(4*time.Hour + time.Duration(i)*time.Minute)
		if cur.Level == Routine {
			cur, err = Lower(&cur, Quiet, ByAgent, at)
		} else {
			cur, _, err = Begin(&cur, start(Routine, "project:example-app"), at)
		}
		if err != nil || !cur.Valid() || len(cur.Changes) > MaxChanges {
			t.Fatalf("change %d: %d kept, %v", i, len(cur.Changes), err)
		}
	}
	for name, bad := range map[string][]LevelChange{
		"unknown level":         {{At: t0, From: "all", To: Quiet, By: ByAgent}},
		"unknown actor":         {{At: t0, From: Routine, To: Quiet, By: "someone"}},
		"no time":               {{From: Routine, To: Quiet, By: ByAgent}},
		"not the current level": {{At: t0, From: Quiet, To: Routine, By: ByPerson}},
		"a gap between changes": {{At: t0, From: Extended, To: Routine, By: ByPerson}, {At: t0, From: Unleashed, To: Quiet, By: ByPerson}},
	} {
		r := lowered
		r.Changes = bad
		if r.Valid() {
			t.Errorf("%s: the record is valid", name)
		}
	}
}

func TestTurnTextSeparatesOffFromUnknown(t *testing.T) {
	key := keyOf("example-app")
	project, loop := began(t, start(Routine, "project:example-app")), began(t, start(Routine, "loop:example-loop"))
	unbuilt := project
	unbuilt.Level = Unleashed
	unknown := TurnUnknown + TurnUnknownMeans + "\n"
	matched, unmatched := TurnLoop{Name: "example-loop", ProjectKey: key}, TurnLoop{Name: "example-loop", ProjectUnknown: true}
	for _, c := range []struct {
		name       string
		r          *Record
		unreadable bool
		about      TurnLoop
		want       string
	}{
		{"no record", nil, false, matched, TurnNone},
		{"unreadable", nil, true, matched, unknown},
		{"on", &project, false, matched, WakeLine(project, key, "example-loop", t0) + TurnPersonWrote + "\n"},
		{"project not matched", &project, false, unmatched, unknown},
		{"loop scope needs no project", &loop, false, unmatched, WakeLine(loop, "", "example-loop", t0) + TurnPersonWrote + "\n"},
		{"another loop", &loop, false, TurnLoop{Name: "example-other", ProjectUnknown: true}, TurnNone},
		{"a level not built", &unbuilt, false, matched, unknown},
	} {
		if got := TurnText(c.r, c.unreadable, c.about, FromPerson, t0); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
