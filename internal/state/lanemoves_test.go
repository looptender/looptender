package state

import (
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
	in := &LaneMoves{Seen: map[string]time.Time{key: at}, DayStart: at, DayMoves: 2, Lanes: map[string]LaneMove{key: {
		Phase: LaneMoveMoved, Step: "small", From: "example-large[1m]", To: "example-small", On: "example-small", Was: "example-large[1m]", Effort: "high", Permission: "accept-edits", At: at, ResetsAt: at.Add(time.Hour),
		Tried: map[string]time.Time{"small": at}, Stays: decide.LaneStayQueued, LookedAt: at}}}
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

func TestALaneMoveIsNotASendToTheAgent(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	seq, err := Reserve(dir, 10, 0, SendIntent{At: at, Action: LaneMoveAction, Target: Primary, Key: "example"})
	if err != nil {
		t.Fatal(err)
	}
	f := &File{}
	if err := SettleIntoEpisode(dir, f); err != nil {
		t.Fatal(err)
	}
	if !f.LastSendAttemptAt.IsZero() || f.SendsRecorded != seq {
		t.Fatalf("%+v", f)
	}
	if used, err := LoadSends(dir); err != nil || used != 1 {
		t.Fatalf("%d %v", used, err)
	}
}
