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
		"an unknown reason": lane(func(m *LaneMove) { m.Stays = "example" }),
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
