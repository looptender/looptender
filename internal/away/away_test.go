package away

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
)

var t0 = time.Date(2030, 3, 4, 9, 0, 0, 0, time.UTC)

var person = By{Kind: ByPerson, Device: "example-mac", Check: CheckSession}

func keyOf(name string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(name)))
	return hex.EncodeToString(sum[:8])
}

func start(level string, scope ...string) Start {
	s := Start{Level: level, Scope: scope, By: person, ID: "aw-7f3c"}
	for _, v := range scope {
		if kind, name, err := ParseScope(v); err == nil && kind == ScopeProject {
			s.Projects = append(s.Projects, Project{Name: name, Key: keyOf(name)})
		}
	}
	return s
}

func TestBegin(t *testing.T) {
	active := Record{Version: Version, ID: "aw-1111", Scope: []string{"project:example-app"}, Projects: []Project{{Name: "example-app", Key: keyOf("example-app")}}, Level: Quiet, Since: t0.Add(-time.Hour), Ceiling: t0.Add(23 * time.Hour), By: person, ChangedAt: t0.Add(-time.Hour), Generation: 3}
	lapsed := active
	lapsed.Until, lapsed.Ceiling = t0.Add(-time.Minute), t0.Add(-time.Minute)
	ended, _ := Finish(active, EndPerson, t0.Add(-time.Minute))
	old := active
	old.Since, old.Until, old.Ceiling = t0.Add(-30*time.Hour), t0.Add(30*time.Hour), t0.Add(30*time.Hour)
	cases := []struct {
		name       string
		cur        *Record
		s          Start
		err        error
		id         string
		since      time.Time
		until      time.Time
		ceiling    time.Time
		generation int64
		extending  bool
	}{
		{name: "quiet until back", s: start(Quiet, "project:example-app"), id: "aw-7f3c", since: t0, ceiling: t0.Add(DefaultCeiling), generation: 1},
		{name: "quiet for two hours", s: func() Start { s := start(Quiet, "project:example-app"); s.For = 2 * time.Hour; return s }(), id: "aw-7f3c", since: t0, until: t0.Add(2 * time.Hour), ceiling: t0.Add(2 * time.Hour), generation: 1},
		{name: "quiet until a time", s: func() Start { s := start(Quiet, "loop:example-api"); s.Until = t0.Add(30 * time.Hour); return s }(), id: "aw-7f3c", since: t0, until: t0.Add(30 * time.Hour), ceiling: t0.Add(30 * time.Hour), generation: 1},
		{name: "quiet past 72 hours", s: func() Start { s := start(Quiet, "project:example-app"); s.For = 73 * time.Hour; return s }(), err: ErrTooLong},
		{name: "end in the past", s: func() Start { s := start(Quiet, "project:example-app"); s.Until = t0.Add(-time.Hour); return s }(), err: ErrUntil},
		{name: "end too soon", s: func() Start { s := start(Quiet, "project:example-app"); s.For = time.Minute; return s }(), err: ErrUntil},
		{name: "routine until back", s: start(Routine, "project:example-app"), id: "aw-7f3c", since: t0, ceiling: t0.Add(DefaultCeiling), generation: 1},
		{name: "routine past 72 hours", s: func() Start { s := start(Routine, "project:example-app"); s.For = 73 * time.Hour; return s }(), err: ErrTooLong},
		{name: "extended with no extra", s: start(Extended, "project:example-app"), err: ErrNoExtra},
		{name: "extended without the presence check", s: func() Start { s := extended(ExtraDeploy); s.By.Check = CheckSession; return s }(), err: ErrPresence},
		{name: "extended", s: extended(ExtraDeploy), id: "aw-7f3c", since: t0, ceiling: t0.Add(24 * time.Hour), generation: 1},
		{name: "extended past 24 hours", s: func() Start { s := extended(ExtraDeploy); s.For = 25 * time.Hour; return s }(), err: ErrTooLong},
		{name: "an unknown extra", s: extended("everything"), err: ErrExtra},
		{name: "an extra at routine", s: func() Start { s := start(Routine, "project:example-app"); s.Extras = []string{ExtraDeploy}; return s }(), err: ErrExtraLevel},
		{name: "raised to extended after its 24 hours", cur: &old, s: extended(ExtraDeploy), err: ErrTooLong},
		{name: "unleashed not yet", s: start(Unleashed, "project:example-app"), err: ErrLevel},
		{name: "unknown level", s: start("full", "project:example-app"), err: ErrLevel},
		{name: "no scope", s: start(Quiet), err: ErrScope},
		{name: "device scope", s: start(Quiet, "device:example-mac"), err: ErrScope},
		{name: "bad name", s: start(Quiet, "project:../x"), err: ErrScope},
		{name: "agent", s: func() Start { s := start(Quiet, "project:example-app"); s.By.Kind = ByAgent; return s }(), err: ErrNotPerson},
		{name: "extends an active state", cur: &active, s: func() Start { s := start(Quiet, "project:example-app"); s.For = 3 * time.Hour; return s }(), id: "aw-1111", since: t0.Add(-time.Hour), until: t0.Add(3 * time.Hour), ceiling: t0.Add(3 * time.Hour), generation: 4, extending: true},
		{name: "extension keeps the 72 hour bound from the start", cur: &active, s: func() Start { s := start(Quiet, "project:example-app"); s.For = 72 * time.Hour; return s }(), err: ErrTooLong},
		{name: "a lapsed state starts afresh", cur: &lapsed, s: start(Quiet, "project:example-app"), id: "aw-7f3c", since: t0, ceiling: t0.Add(DefaultCeiling), generation: 1},
		{name: "an ended state starts afresh", cur: &ended, s: start(Quiet, "project:example-app"), id: "aw-7f3c", since: t0, ceiling: t0.Add(DefaultCeiling), generation: 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, extending, err := Begin(c.cur, c.s, t0)
			if c.err != nil {
				if !errors.Is(err, c.err) {
					t.Fatalf("err = %v, want %v", err, c.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.ID != c.id || !got.Since.Equal(c.since) || !got.Until.Equal(c.until) || !got.Ceiling.Equal(c.ceiling) || got.Generation != c.generation || extending != c.extending {
				t.Fatalf("got %+v extending=%v", got, extending)
			}
			if !got.Valid() {
				t.Fatalf("invalid record %+v", got)
			}
		})
	}
}

func TestBeginSortsAndDedupesScope(t *testing.T) {
	got, _, err := Begin(nil, start(Quiet, "project:zeta", "loop:alpha", "project:zeta"), t0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Scope) != 2 || got.Scope[0] != "loop:alpha" || got.Scope[1] != "project:zeta" {
		t.Fatalf("scope = %v", got.Scope)
	}
}

func TestLapse(t *testing.T) {
	r, _, err := Begin(nil, func() Start { s := start(Quiet, "project:example-app"); s.For = time.Hour; return s }(), t0)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, lapsed := r.Lapse(t0.Add(59 * time.Minute)); lapsed {
		t.Fatal("lapsed before its end")
	}
	why, at, lapsed := r.Lapse(t0.Add(2 * time.Hour))
	if !lapsed || why != EndTime || !at.Equal(t0.Add(time.Hour)) {
		t.Fatalf("lapse = %q %v %v", why, at, lapsed)
	}
	open, _, _ := Begin(nil, start(Quiet, "project:example-app"), t0)
	why, at, lapsed = open.Lapse(t0.Add(25 * time.Hour))
	if !lapsed || why != EndCeiling || !at.Equal(t0.Add(DefaultCeiling)) {
		t.Fatalf("ceiling lapse = %q %v %v", why, at, lapsed)
	}
	why, _, lapsed = open.Lapse(t0.Add(-time.Hour))
	if !lapsed || why != EndUnreadable {
		t.Fatalf("a record from the future must end: %q %v", why, lapsed)
	}
	ended, ok := Finish(open, EndPerson, t0.Add(time.Hour))
	if !ok {
		t.Fatal("finish refused")
	}
	if _, _, lapsed := ended.Lapse(t0.Add(48 * time.Hour)); lapsed {
		t.Fatal("an ended state lapsed again")
	}
	if _, ok := Finish(ended, EndPerson, t0.Add(2*time.Hour)); ok {
		t.Fatal("finished twice")
	}
	if _, ok := Finish(open, "someone", t0); ok {
		t.Fatal("finished with an unknown reason")
	}
}

func TestValidRefusesTampering(t *testing.T) {
	good, _, _ := Begin(nil, start(Quiet, "project:example-app"), t0)
	for name, mut := range map[string]func(*Record){
		"agent author":         func(r *Record) { r.By.Kind = ByAgent },
		"no check":             func(r *Record) { r.By.Check = "" },
		"ceiling past 72h":     func(r *Record) { r.Ceiling = r.Since.Add(80 * time.Hour) },
		"until after ceiling":  func(r *Record) { r.Until = r.Ceiling.Add(time.Hour) },
		"ended with no reason": func(r *Record) { r.EndedAt = t0 },
		"unknown end reason":   func(r *Record) { r.EndedAt, r.EndedBy = t0, "x" },
		"bad id":               func(r *Record) { r.ID = "x" },
		"bad scope":            func(r *Record) { r.Scope = []string{"all"} },
		"project with no key":  func(r *Record) { r.Projects = nil },
		"project with bad key": func(r *Record) { r.Projects = []Project{{Name: "example-app", Key: "x"}} },
		"extra project":        func(r *Record) { r.Projects = append(r.Projects, Project{Name: "other", Key: keyOf("other")}) },
		"unknown notice":       func(r *Record) { r.Notice = "sent" },
		"no generation":        func(r *Record) { r.Generation = 0 },
		"unleashed too long":   func(r *Record) { r.Level = Unleashed },
	} {
		r := good
		r.Scope = append([]string(nil), good.Scope...)
		mut(&r)
		if r.Valid() {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestInScope(t *testing.T) {
	r := Record{Scope: []string{"project:Example-App", "loop:example-docs"}, Projects: []Project{{Name: "Example-App", Key: keyOf("example-app")}}}
	for _, c := range []struct {
		key, loop string
		want      bool
	}{{keyOf("example-app"), "x", true}, {keyOf("other"), "example-docs", true}, {keyOf("other"), "example-api", false}, {"", "", false}} {
		if got := r.InScope(c.key, c.loop); got != c.want {
			t.Errorf("InScope(%q,%q) = %v", c.key, c.loop, got)
		}
	}
}

func TestBeginNeedsARepositoryIdentityForEachProject(t *testing.T) {
	s := start(Quiet, "project:example-app")
	s.Projects = nil
	if _, _, err := Begin(nil, s, t0); !errors.Is(err, ErrProject) {
		t.Fatalf("err = %v", err)
	}
	s = start(Quiet, "project:example-app")
	r, _, err := Begin(nil, s, t0)
	if err != nil || len(r.Projects) != 1 || r.Projects[0].Key != keyOf("example-app") || !r.Valid() {
		t.Fatalf("r = %+v err = %v", r, err)
	}
	if r.InScope(keyOf("another-example-app"), "x") {
		t.Fatal("a different repository with the same folder name matched")
	}
}

func TestHoldOf(t *testing.T) {
	for _, c := range []struct {
		f    control.File
		want string
	}{
		{control.File{}, ""},
		{control.File{Stop: true, Paused: true}, HoldStop},
		{control.File{Paused: true, AwaitingUser: true}, HoldPaused},
		{control.File{AwaitingUser: true, Question: &control.Question{}}, HoldQuestion},
		{control.File{AwaitingUser: true}, HoldAwaitUser},
		{control.File{EpisodeHold: true}, HoldEpisode},
		{control.File{BriefHold: []control.Brief{{Action: "wake"}}}, HoldBrief},
		{control.File{Completed: true, AwaitingUser: true}, ""},
	} {
		if got, _ := HoldOf(c.f); got != c.want {
			t.Errorf("HoldOf(%+v) = %q, want %q", c.f, got, c.want)
		}
	}
}

func TestStore(t *testing.T) {
	dir := filepath.Join(t.TempDir(), DirName)
	if r, err := Load(dir); r != nil || err != nil {
		t.Fatalf("empty load = %v %v", r, err)
	}
	r, err := Update(dir, func(cur *Record, _ bool) (Change, error) {
		next, _, err := Begin(cur, func() Start { s := start(Quiet, "project:example-app"); s.For = time.Hour; return s }(), t0)
		return Change{Next: &next}, err
	})
	if err != nil || r == nil || r.Generation != 1 {
		t.Fatalf("start = %+v %v", r, err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, StateName))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("state file mode = %v %v", info, err)
		}
	}
	if r, err := Current(dir, t0.Add(30*time.Minute)); err != nil || !r.Active() {
		t.Fatalf("current before end = %+v %v", r, err)
	}
	r, err = Current(dir, t0.Add(2*time.Hour))
	if err != nil || r.Active() || r.EndedBy != EndTime || !r.EndedAt.Equal(t0.Add(time.Hour)) || r.Generation != 2 {
		t.Fatalf("current after end = %+v %v", r, err)
	}
	h, err := History(dir, 0)
	if err != nil || len(h) != 1 || h[0].Generation != 2 {
		t.Fatalf("history = %+v %v", h, err)
	}
	_, err = Update(dir, func(cur *Record, _ bool) (Change, error) {
		next := *cur
		next.Generation = 1
		next.EndedAt, next.EndedBy = time.Time{}, ""
		return Change{Next: &next}, nil
	})
	if err == nil {
		t.Fatal("an older generation was written")
	}
	if err := os.WriteFile(filepath.Join(dir, StateName), []byte(`{"version":1,"id":"aw-7f3c","level":"unleashed"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("tampered load err = %v", err)
	}
	if _, err := Current(dir, t0); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("tampered current err = %v", err)
	}
}

func TestStoreRefusesOpenDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission bits are not used on Windows")
	}
	dir := filepath.Join(t.TempDir(), DirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("err = %v", err)
	}
}

func TestHistoryKeepsNewestFirst(t *testing.T) {
	dir := filepath.Join(t.TempDir(), DirName)
	for i, id := range []string{"aw-0001", "aw-0002"} {
		at := t0.Add(time.Duration(i) * 3 * time.Hour)
		_, err := Update(dir, func(cur *Record, _ bool) (Change, error) {
			s := start(Quiet, "project:example-app")
			s.ID, s.For = id, time.Hour
			next, _, err := Begin(cur, s, at)
			return Change{Next: &next}, err
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Update(dir, func(cur *Record, _ bool) (Change, error) {
			next, _ := Finish(*cur, EndPerson, at.Add(30*time.Minute))
			return Change{Next: &next}, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	h, err := History(dir, 0)
	if err != nil || len(h) != 2 || h[0].ID != "aw-0002" || h[1].ID != "aw-0001" || h[0].Active() || h[1].Active() {
		t.Fatalf("history = %+v %v", h, err)
	}
	if r, err := Find(dir, "aw-0001"); err != nil || r == nil || r.EndedBy != EndPerson {
		t.Fatalf("find = %+v %v", r, err)
	}
	if h, _ := History(dir, 1); len(h) != 1 || h[0].ID != "aw-0002" {
		t.Fatalf("limited history = %+v", h)
	}
}
