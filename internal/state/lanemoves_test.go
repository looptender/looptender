package state

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

func TestLaneMovesRoundTripAndDamageIsNotAbsence(t *testing.T) {
	dir := t.TempDir()
	if f, err := LoadLaneMoves(dir); f != nil || err != nil {
		t.Fatalf("%+v %v", f, err)
	}
	at := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	key := strings.Repeat("ab", 12)
	moved := func() *LaneMoves {
		return &LaneMoves{Seen: map[string]time.Time{key: at}, DayStart: at, DayMoves: 2, Lanes: map[string]LaneMove{key: {
			Phase: LaneMoveMoved, Turn: decide.FailedTurn{Request: "example", Start: 2, Error: 4}, Seq: 3, Step: "small", From: "example-large[1m]", To: "example-small", On: "example-small", Was: "example-large[1m]",
			Provider: "example", Effort: "high", Ceiling: "medium", Asked: "medium", Permission: "accept-edits", At: at, ResetsAt: at.Add(time.Hour),
			Shown: LaneOptions{Model: "example-small", Effort: "medium"}, Tried: map[string]time.Time{"small": at}, Stays: decide.LaneStayQueued, LookedAt: at}}}
	}
	in := moved()
	if err := SaveLaneMoves(dir, in); err != nil {
		t.Fatal(err)
	}
	out, err := LoadLaneMoves(dir)
	if err != nil || !reflect.DeepEqual(in, out) {
		t.Fatalf("%+v %v", out, err)
	}
	for name, raw := range map[string]string{
		"cut short":         `{`,
		"an unknown field":  `{"version":1,"example":true}`,
		"another version":   `{"version":2}`,
		"an unhashed lane":  `{"version":1,"lanes":{"thr_example":{}}}`,
		"an unknown phase":  `{"version":1,"lanes":{"` + key + `":{"phase":"example"}}}`,
		"a phase alone":     `{"version":1,"lanes":{"` + key + `":{"phase":"sending"}}}`,
		"a sentence as one": `{"version":1,"lanes":{"` + key + `":{"from":"private example text"}}}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, LaneMovesName), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if f, err := LoadLaneMoves(dir); f != nil || err == nil {
			t.Errorf("%s: %+v %v", name, f, err)
		}
	}
}

func TestALaneMovesRecordThatContradictsItselfIsNotWrittenOrRead(t *testing.T) {
	at := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	key := strings.Repeat("ab", 12)
	lane := func(edit func(*LaneMove)) func(*LaneMoves) {
		return func(f *LaneMoves) {
			m := f.Lanes[key]
			edit(&m)
			f.Lanes[key] = m
		}
	}
	back := []LaneBack{{Model: "example-large", Effort: "high", Step: "small", At: at}}
	open := LaneReturn{Open: true, Model: "example-large", Effort: "high", Before: LaneOptions{Model: "example-small", Effort: "medium"}, Tries: 1}
	for name, edit := range map[string]func(*LaneMoves){
		"moves on no day":             func(f *LaneMoves) { f.DayStart = time.Time{} },
		"a day with no moves":         func(f *LaneMoves) { f.DayMoves = 0 },
		"seen at no time":             func(f *LaneMoves) { f.Seen[key] = time.Time{} },
		"a step tried at no time":     lane(func(m *LaneMove) { m.Tried["small"] = time.Time{} }),
		"no failed turn":              lane(func(m *LaneMove) { m.Turn.Error = 0 }),
		"no charge":                   lane(func(m *LaneMove) { m.Seq = 0 }),
		"no time":                     lane(func(m *LaneMove) { m.At = time.Time{} }),
		"no provider":                 lane(func(m *LaneMove) { m.Provider = "" }),
		"no effort":                   lane(func(m *LaneMove) { m.Effort = "" }),
		"a ceiling above it":          lane(func(m *LaneMove) { m.Effort, m.Ceiling = "low", "high" }),
		"asked above the ceiling":     lane(func(m *LaneMove) { m.Asked = "high" }),
		"moved to another model":      lane(func(m *LaneMove) { m.On = "example-other" }),
		"told before it moved":        lane(func(m *LaneMove) { m.Phase, m.Told = LaneMoveChanging, true }),
		"no phase but a step":         lane(func(m *LaneMove) { m.Phase = "" }),
		"works again but moved":       lane(func(m *LaneMove) { m.WorkedAt = at }),
		"no options read":             lane(func(m *LaneMove) { m.Shown = LaneOptions{} }),
		"options of a third model":    lane(func(m *LaneMove) { m.Shown.Model = "example-other" }),
		"a change open once it moved": lane(func(m *LaneMove) { m.Updating = true }),
		"options but no phase": func(f *LaneMoves) {
			f.Lanes[key] = LaneMove{Shown: LaneOptions{Model: "example-small", Effort: "medium"}}
		},
		"a way back from no model": lane(func(m *LaneMove) {
			m.Back = []LaneBack{{Model: "example-other", Effort: "high", Step: "small", At: at}}
		}),
		"a way back with no effort":       lane(func(m *LaneMove) { m.Back = []LaneBack{{Model: "example-large", Step: "small", At: at}} }),
		"going back to nowhere":           lane(func(m *LaneMove) { m.Return = open }),
		"going back to a higher effort":   lane(func(m *LaneMove) { m.Back, m.Return = back, open; m.Return.Effort = "xhigh" }),
		"asked for a higher effort there": lane(func(m *LaneMove) { m.Back, m.Return = back, open; m.Return.Asked = "xhigh" }),
		"going back while it moves":       lane(func(m *LaneMove) { m.Back, m.Return, m.Phase = back, open, LaneMoveChanging }),
		"a closed return with a model":    lane(func(m *LaneMove) { m.Return = LaneReturn{Model: "example-large"} }),
		"up to where it is":               lane(func(m *LaneMove) { m.Phase, m.Up, m.To, m.On = LaneMoveChanging, true, m.From, "" }),
		"up and still moved":              lane(func(m *LaneMove) { m.Up = true }),
		"continued on another one":        lane(func(m *LaneMove) { m.Phase = LaneMoveContinued }),
		"goes on after no return":         lane(func(m *LaneMove) { m.Return = LaneReturn{GoesOn: true} }),
		"told of no return":               lane(func(m *LaneMove) { m.Return = LaneReturn{Told: true} }),
		"returns on no day":               lane(func(m *LaneMove) { m.Return = LaneReturn{InDay: 1} }),
		"an unknown reason":               lane(func(m *LaneMove) { m.Stays = "example" }),
		"too many steps tried": lane(func(m *LaneMove) {
			for i := range maxLaneMoveTried {
				m.Tried[fmt.Sprintf("step-%d", i)] = at
			}
			if m.CanTry() {
				t.Error("one more step may be tried")
			}
		}),
	} {
		f := &LaneMoves{Version: LaneMovesVersion, Seen: map[string]time.Time{key: at}, DayStart: at, DayMoves: 1, Lanes: map[string]LaneMove{key: {
			Phase: LaneMoveMoved, Turn: decide.FailedTurn{Request: "example", Start: 2, Error: 4}, Seq: 3, Step: "small", From: "example-large", To: "example-small", On: "example-small", Was: "example-large",
			Provider: "example", Effort: "high", Ceiling: "medium", Asked: "medium", Shown: LaneOptions{Model: "example-small", Effort: "medium"}, At: at, Tried: map[string]time.Time{"small": at}}}}
		dir := t.TempDir()
		if err := SaveLaneMoves(dir, f); err != nil {
			t.Fatal(err)
		}
		edit(f)
		if SaveLaneMoves(dir, f) == nil {
			t.Errorf("%s: written", name)
		}
		if kept, err := LoadLaneMoves(dir); err != nil || kept == nil {
			t.Errorf("%s: the earlier record was lost: %v", name, err)
		}
		raw, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, LaneMovesName), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := LoadLaneMoves(dir); got != nil || err == nil {
			t.Errorf("%s: read", name)
		}
	}
}

func TestALimitOnAWholeLoginIsKeptUntilItEndsOrTheLoginWorks(t *testing.T) {
	at := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	lane := strings.Repeat("ab", 12)
	five := LoginLimit{Provider: "example", Window: decide.LimitWindow{Key: "five_hour"}, ResetsAt: at.Add(2 * time.Hour), SeenAt: at, Lane: lane}
	week := LoginLimit{Provider: "example", Window: decide.LimitWindow{Key: "seven_day"}, SeenAt: at, Lane: lane}
	kept := func(f *LaneMoves, after time.Duration) int {
		return len(f.LoginLimits("example", at.Add(after), 30*time.Minute))
	}
	f := &LaneMoves{}
	f.NoteLoginLimit(five)
	f.NoteLoginLimit(week)
	f.NoteLoginLimit(five)
	if kept(f, 0) != 2 || kept(f, 29*time.Minute) != 2 || kept(f, 30*time.Minute) != 1 || kept(f, 2*time.Hour) != 0 || len(f.LoginLimits("other", at, time.Hour)) != 0 {
		t.Fatalf("%+v", f)
	}
	dir := t.TempDir()
	if err := SaveLaneMoves(dir, f); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadLaneMoves(dir); err != nil || !reflect.DeepEqual(got, f) {
		t.Fatalf("%+v %v", got, err)
	}
	f.NoteLoginWorks("other", at.Add(time.Minute))
	f.NoteLoginWorks("example", at.Add(-time.Minute))
	if kept(f, 0) != 2 {
		t.Fatalf("ended by another provider or an older turn: %+v", f)
	}
	f.NoteLoginWorks("example", at.Add(time.Minute))
	f.NoteLoginLimit(five)
	if kept(f, 0) != 0 {
		t.Fatalf("kept although the login works: %+v", f)
	}
	again := five
	again.SeenAt = at.Add(2 * time.Minute)
	f.NoteLoginLimit(again)
	if kept(f, 0) != 1 {
		t.Fatalf("a newer limit was dropped: %+v", f)
	}
	f.EndLoginLimits(at.Add(3*time.Hour), 30*time.Minute)
	if len(f.Logins) != 0 {
		t.Fatalf("%+v", f)
	}
	for name, edit := range map[string]func(*LoginLimit){
		"no provider":        func(l *LoginLimit) { l.Provider = "" },
		"one model's window": func(l *LoginLimit) { l.Window.Key = "seven_day_opus" },
		"seen at no time":    func(l *LoginLimit) { l.SeenAt = time.Time{} },
		"no lane":            func(l *LoginLimit) { l.Lane = "thr_example" },
	} {
		bad := five
		edit(&bad)
		if SaveLaneMoves(t.TempDir(), &LaneMoves{Logins: []LoginLimit{bad}}) == nil {
			t.Errorf("%s: written", name)
		}
	}
	if SaveLaneMoves(t.TempDir(), &LaneMoves{Works: LoginWorks{Provider: "example"}}) == nil {
		t.Error("worked at no time: written")
	}
}

func TestALaneMoveIsNotASendToTheAgent(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	seq, err := Reserve(dir, 10, 0, SendIntent{At: at, Action: LaneMoveAction, Target: Primary, Key: "example"})
	if err != nil {
		t.Fatal(err)
	}
	if !SendReserved(dir, seq, 0) || SendReserved(dir, seq+1, 0) || SendReserved(dir, 0, 0) || SendReserved(t.TempDir(), seq, 0) {
		t.Fatal("a charge is known by its number")
	}
	f := &File{}
	if err := SettleIntoEpisode(dir, f); err != nil {
		t.Fatal(err)
	}
	if !f.LastSendAttemptAt.IsZero() || f.SendsRecorded != seq {
		t.Fatalf("%+v", f)
	}
	if !SendReserved(dir, seq, f.SendsRecorded) {
		t.Fatal("a settled charge was forgotten")
	}
	if used, err := LoadSends(dir); err != nil || used != 1 {
		t.Fatalf("%d %v", used, err)
	}
}

func TestALaneKeepsItsWayBackThroughEveryMove(t *testing.T) {
	at := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	key := strings.Repeat("ab", 12)
	m := LaneMove{Phase: LaneMoveSending, Turn: decide.FailedTurn{Request: "example", Start: 2, Error: 4}, Seq: 3, Step: "small", From: "example-large", To: "example-small", Provider: "example", Effort: "high", Ceiling: "medium",
		Shown: LaneOptions{Model: "example-small", Effort: "medium"}, At: at, Tried: map[string]time.Time{"small": at, "other": at}}
	m = m.Landed(LaneMoveMoved, at)
	m.Step, m.From, m.To, m.Effort, m.Ceiling, m.At, m.Shown = "tiny", "example-small", "example-tiny", "medium", "low", at.Add(time.Hour), LaneOptions{Model: "example-tiny", Effort: "low"}
	m.Tried["tiny"] = at
	m = m.Landed(LaneMoveMoved, at)
	saved := func(m LaneMove) {
		t.Helper()
		dir := t.TempDir()
		in := &LaneMoves{DayStart: at, DayMoves: 2, Lanes: map[string]LaneMove{key: m}}
		if err := SaveLaneMoves(dir, in); err != nil {
			t.Fatalf("%v: %+v", err, m)
		}
		if out, err := LoadLaneMoves(dir); err != nil || !reflect.DeepEqual(in, out) {
			t.Fatalf("%v: %+v", err, out)
		}
	}
	saved(m)
	if len(m.Back) != 2 || !m.MayReturn(at) {
		t.Fatalf("%+v", m)
	}
	opened := func(model, effort string) LaneMove {
		o := m
		o.Return = LaneReturn{Open: true, Model: model, Effort: effort, Before: m.Shown, Tries: 1}
		saved(o)
		if o.MayReturn(at) {
			t.Fatal("a second return may start")
		}
		return o
	}
	now := at.Add(2 * time.Hour)
	one := opened("example-small", "medium").CameBack(LaneOptions{Model: "example-small", Effort: "medium"}, now)
	saved(one)
	if one.On != "example-small" || one.Was != "example-large" || len(one.Back) != 1 || len(one.Tried) != 2 || one.Return.InDay != 1 || !one.MayReturn(now) {
		t.Fatalf("%+v", one)
	}
	both := opened("example-large", "high").CameBack(LaneOptions{Model: "example-large", Effort: "high"}, now)
	saved(both)
	if both.On != "" || both.Back != nil || len(both.Tried) != 1 || both.Return.From != "example-tiny" || both.Return.To != "example-large" || both.MayReturn(now) {
		t.Fatalf("%+v", both)
	}
	if both.Return.Today(now.Add(23*time.Hour)) != 1 || both.Return.Today(now.Add(24*time.Hour)) != 0 || len(m.Tried) != 3 {
		t.Fatalf("%+v", both)
	}
	up := m
	up.Phase, up.Up, up.Step, up.From, up.To, up.Effort, up.Ceiling, up.Asked, up.Shown, up.ResetsAt = LaneMoveSending, true, "small", "example-tiny", "example-large", "low", "high", "high", LaneOptions{Model: "example-large", Effort: "high"}, now
	saved(up)
	for phase, want := range map[LaneMovePhase]LaneMovePhase{LaneMoveMoved: LaneMoveReturned, LaneMoveUnknown: LaneMoveUnknown} {
		landed := up.Landed(phase, now)
		saved(landed)
		if landed.Phase != want || landed.On != "" || landed.Back != nil || !landed.Return.GoesOn || landed.Return.From != "example-tiny" || landed.Return.To != "example-large" {
			t.Fatalf("%+v", landed)
		}
	}
	up.To, up.Ceiling, up.Asked, up.Shown = "example-small", "medium", "medium", LaneOptions{Model: "example-small", Effort: "medium"}
	half := up.Landed(LaneMoveMoved, now)
	saved(half)
	half.Return = LaneReturn{Open: true, Model: "example-large", Effort: "high", Before: half.Shown, Tries: 1}
	again := half.CameBack(LaneOptions{Model: "example-large", Effort: "high"}, now)
	saved(again)
	if again.Return.GoesOn || again.Back != nil {
		t.Fatalf("a quiet return after a way up: %+v", again)
	}
	here := m
	here.Phase, here.Step, here.From, here.To, here.Effort, here.Ceiling, here.ResetsAt = LaneMoveSending, "tiny", "example-tiny", "example-tiny", "low", "low", now
	saved(here)
	for phase, want := range map[LaneMovePhase]LaneMovePhase{LaneMoveMoved: LaneMoveContinued, LaneMoveUnknown: LaneMoveUnknown} {
		landed := here.Landed(phase, now)
		saved(landed)
		if landed.Phase != want || len(landed.Back) != 2 || landed.On != "example-tiny" || landed.Return.InDay != 0 {
			t.Fatalf("%+v", landed)
		}
	}
	if here.ResetsAt = (time.Time{}); here.Landed(LaneMoveMoved, now).Return.InDay != 1 {
		t.Fatal("going on with no reset reported is not counted")
	}
	theirs := m.LeftToPerson(decide.LaneStayPersonChose)
	saved(theirs)
	if theirs.MayReturn(now) || theirs.Return.Stays != decide.LaneStayPersonChose {
		t.Fatalf("%+v", theirs)
	}
	unknown := m
	unknown.Phase = LaneMoveUnknown
	if unknown.MayReturn(now) {
		t.Fatal("while a person is asked to look at it")
	}
	if unknown.WorkedAt = now; unknown.MayReturn(now.Add(23*time.Hour)) || !unknown.MayReturn(now.Add(24*time.Hour)) {
		t.Fatal("a day after it worked again")
	}
}
