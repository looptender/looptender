package control

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestGoalRecordParserPreservesLoadSemantics(t *testing.T) {
	g := Goal{Version: 1, ID: "goal_" + strings.Repeat("a", 32), OwningLoop: "example-loop", State: "recorded", Revisions: []GoalRevision{{Revision: 1, RecordedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Spec: GoalSpec{Title: "Fictional", ObjectiveRefs: []string{"opaque"}, AcceptanceRefs: []string{"opaque"}}}}}
	raw, _ := json.Marshal(g)
	for _, kind := range []string{"ordinary", "case-alias", "duplicate", "trailing", "invalid", "oversize"} {
		t.Run(kind, func(t *testing.T) {
			b := append([]byte{}, raw...)
			switch kind {
			case "case-alias":
				b = []byte(strings.Replace(string(b), `"version":1`, `"Version":1`, 1))
			case "duplicate":
				b = append([]byte(`{"version":0,`), b[1:]...)
			case "trailing":
				b = append(b, []byte(` {}`)...)
			case "invalid":
				b = []byte(`{`)
			case "oversize":
				b = append(b, []byte(strings.Repeat(" ", GoalRecordLimit))...)
			}
			dir := t.TempDir()
			if e := os.WriteFile(filepath.Join(dir, GoalName), b, 0600); e != nil {
				t.Fatal(e)
			}
			loaded, le := LoadGoal(dir)
			parsed, pe := ParseGoalRecord(b)
			if (le == nil) != (pe == nil) || !reflect.DeepEqual(loaded, parsed) {
				t.Fatal("parser changed LoadGoal semantics", le, pe)
			}
			good := kind == "ordinary" || kind == "case-alias" || kind == "duplicate"
			if (pe == nil) != good {
				t.Fatal("legacy decoder policy changed")
			}
		})
	}
}
