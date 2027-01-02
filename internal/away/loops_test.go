package away

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func loopID(n int) string { return fmt.Sprintf("loop_%032x", n) }

func readable(n int, project string) ReadableLoop {
	return ReadableLoop{ID: loopID(n), Name: fmt.Sprintf("example-%d", n), ProjectKey: keyOf(project)}
}

func startWith(loops []ReadableLoop, scope ...string) Start {
	s := start(Quiet, scope...)
	s.Loops = loops
	return s
}

func mustBegin(t *testing.T, cur *Record, s Start, now time.Time) Record {
	t.Helper()
	r, _, err := Begin(cur, s, now)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Valid() {
		t.Fatalf("not valid: %+v", r)
	}
	return r
}

func TestBeginListsTheLoopsItCanRead(t *testing.T) {
	loops := []ReadableLoop{readable(1, "example-app"), readable(2, "example-other"), {ID: loopID(3), Name: "example-3"}}
	r := mustBegin(t, nil, startWith(loops, "project:example-app"), t0)
	if want := []LoopAtStart{{loopID(1), true}, {loopID(2), false}}; !slices.Equal(r.Loops, want) || r.Version != VersionLoops {
		t.Errorf("version %d, %+v", r.Version, r.Loops)
	}
	for name, s := range map[string]Start{"a loop scope": startWith(loops, "loop:example-1"), "no readable loop": startWith(loops[2:], "project:example-app")} {
		r := mustBegin(t, nil, s, t0)
		b, err := json.Marshal(r)
		if err != nil || r.Version != Version || strings.Contains(string(b), `"loops"`) {
			t.Errorf("%s: %s %v", name, b, err)
		}
	}
}

func TestExtendingKeepsTheLoopsAlreadyListed(t *testing.T) {
	first := mustBegin(t, nil, startWith([]ReadableLoop{readable(1, "example-app"), readable(2, "example-other")}, "project:example-app"), t0)
	later := []ReadableLoop{readable(1, "example-other"), readable(3, "example-app")}
	next := mustBegin(t, &first, startWith(later, "project:example-app"), t0.Add(time.Hour))
	if want := []LoopAtStart{{loopID(1), true}, {loopID(2), false}, {loopID(3), true}}; !slices.Equal(next.Loops, want) {
		t.Errorf("same scope: %+v", next.Loops)
	}
	if len(first.Loops) != 2 {
		t.Errorf("the earlier record changed: %+v", first.Loops)
	}
	other := mustBegin(t, &first, startWith(later, "project:example-other"), t0.Add(time.Hour))
	if want := []LoopAtStart{{loopID(1), true}, {loopID(3), false}}; !slices.Equal(other.Loops, want) {
		t.Errorf("another scope: %+v", other.Loops)
	}
	named := mustBegin(t, &first, startWith(later, "loop:example-1"), t0.Add(time.Hour))
	if named.Loops != nil || named.Version != Version {
		t.Errorf("a loop scope: version %d, %+v", named.Version, named.Loops)
	}
	lapsed := mustBegin(t, &first, startWith(later, "project:example-app"), t0.Add(DefaultCeiling+time.Hour))
	if want := []LoopAtStart{{loopID(1), false}, {loopID(3), true}}; !slices.Equal(lapsed.Loops, want) {
		t.Errorf("a new absence: %+v", lapsed.Loops)
	}
}

func TestPastTheBoundNoListIsSaved(t *testing.T) {
	var loops []ReadableLoop
	for n := range MaxLoops {
		loops = append(loops, readable(n, "example-app"))
	}
	full := mustBegin(t, nil, startWith(loops, "project:example-app"), t0)
	if len(full.Loops) != MaxLoops {
		t.Fatalf("%d listed", len(full.Loops))
	}
	if b, err := json.Marshal(full); err != nil || len(b) > maxBytes/4 {
		t.Errorf("%d bytes, %v", len(b), err)
	}
	over := mustBegin(t, &full, startWith([]ReadableLoop{readable(MaxLoops, "example-app")}, "project:example-app"), t0.Add(time.Hour))
	if over.Loops != nil || over.Version != Version || !over.ReportsUncertain(loopID(1), "example-1") {
		t.Errorf("version %d, %d listed", over.Version, len(over.Loops))
	}
}

func TestReportsUncertain(t *testing.T) {
	loops := []ReadableLoop{readable(1, "example-app"), readable(2, "example-other")}
	project := mustBegin(t, nil, startWith(loops, "project:example-app"), t0)
	both := mustBegin(t, nil, startWith(loops, "project:example-app", "loop:example-9"), t0)
	unlisted := mustBegin(t, nil, startWith(nil, "project:example-app"), t0)
	named := mustBegin(t, nil, startWith(loops, "loop:example-1"), t0)
	for _, c := range []struct {
		name string
		r    Record
		id   int
		loop string
		want bool
	}{
		{"covered at the start", project, 1, "example-1", true},
		{"not covered at the start", project, 2, "example-2", false},
		{"added later", project, 3, "example-3", true},
		{"no list", unlisted, 2, "example-2", true},
		{"named by the scope", both, 2, "example-9", true},
		{"a loop scope, named", named, 1, "example-1", true},
		{"a loop scope, not named", named, 2, "example-2", false},
	} {
		if got := c.r.ReportsUncertain(loopID(c.id), c.loop); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestBuildUsesTheListOnlyForAnUncertainLoop(t *testing.T) {
	r := mustBegin(t, nil, startWith([]ReadableLoop{readable(1, "example-app"), readable(2, "example-other")}, "project:example-app"), t0)
	for _, c := range []struct {
		name            string
		id              int
		project         string
		unread, changed bool
		loops           int
		says            string
	}{
		{"readable, in scope now, listed out", 2, "example-app", false, false, 1, ""},
		{"readable, out of scope now, listed in", 1, "example-other", false, false, 0, ""},
		{"changed, listed in", 1, "example-other", false, true, 1, "configuration, which changed, so its decisions were not read"},
		{"changed, listed out", 2, "example-app", false, true, 0, ""},
		{"changed, unlisted", 3, "example-other", false, true, 1, "configuration, which changed, so its project may be another and its decisions were not read"},
		{"unread, listed in", 1, "", true, false, 1, "configuration"},
		{"unread, listed out", 2, "", true, false, 0, ""},
		{"unread, unlisted", 3, "", true, false, 1, "configuration, so its project is unknown"},
	} {
		l := Loop{ID: loopID(c.id), Name: "example-loop", ConfigUnread: c.unread, ConfigChanged: c.changed, EventsRead: true, SendsRead: true}
		if c.project != "" {
			l.ProjectKey = keyOf(c.project)
		}
		s := Build(r, []Loop{l}, 0, t0.Add(time.Hour))
		var want []string
		if c.says != "" {
			want = []string{"example-loop: " + c.says}
		}
		if s.Loops != c.loops || !slices.Equal(s.Unread, want) {
			t.Errorf("%s: %d loops, unread %q", c.name, s.Loops, s.Unread)
		}
	}
}

func TestTheListIsStoredEndedAndChecked(t *testing.T) {
	dir := filepath.Join(t.TempDir(), DirName)
	r := mustBegin(t, nil, startWith([]ReadableLoop{readable(1, "example-app")}, "project:example-app"), t0)
	if _, err := Update(dir, func(*Record, bool) (Change, error) { return Change{Next: &r}, nil }); err != nil {
		t.Fatal(err)
	}
	ended, err := Current(dir, t0.Add(DefaultCeiling+time.Hour))
	if err != nil || ended.Active() || ended.Version != VersionLoops || !slices.Equal(ended.Loops, r.Loops) {
		t.Fatalf("%+v %v", ended, err)
	}
	if h, err := History(dir, 0); err != nil || len(h) != 1 || h[0].Generation != 2 || !slices.Equal(h[0].Loops, r.Loops) {
		t.Fatalf("%+v %v", h, err)
	}
	for name, change := range map[string]func(*Record){
		"version 1 with a list":    func(r *Record) { r.Version = Version },
		"version 2 without a list": func(r *Record) { r.Loops = nil },
		"a later version":          func(r *Record) { r.Version = VersionLoops + 1 },
		"another id":               func(r *Record) { r.Loops = []LoopAtStart{{ID: "example-loop"}} },
		"an id twice":              func(r *Record) { r.Loops = []LoopAtStart{{loopID(1), true}, {loopID(1), false}} },
		"a list without a project": func(r *Record) { r.Scope, r.Projects = []string{"loop:example-1"}, nil },
	} {
		bad := r
		change(&bad)
		b, err := json.Marshal(bad)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, StateName), b, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(dir); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
