package turnaudit

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/testhome"
	"github.com/looptender/looptender/internal/turncheck"
)

type auditFixtureTurn struct {
	Person     string `json:"person"`
	Assistant  string `json:"assistant"`
	Commitment bool   `json:"commitment"`
	Correction bool   `json:"correction"`
}

func TestLiveModelOnFixtureDay(t *testing.T) {
	if os.Getenv("LOOPTENDER_TURN_AUDIT_LIVE") != "1" {
		t.Skip("set LOOPTENDER_TURN_AUDIT_LIVE=1 to call the model on the fictional fixture day")
	}
	testhome.UseDevice(t)
	b, err := os.ReadFile(filepath.Join("testdata", "turn_audit_day.json"))
	if err != nil {
		t.Fatal(err)
	}
	var day []auditFixtureTurn
	if err := json.Unmarshal(b, &day); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2030, 1, 2, 8, 0, 0, 0, time.UTC)
	turns := make([]turncheck.RecordedTurn, len(day))
	truth := map[string]auditFixtureTurn{}
	for i, d := range day {
		at := start.Add(time.Duration(i) * 20 * time.Minute)
		turns[i] = turncheck.RecordedTurn{SessionID: "example-session", Start: at, End: at.Add(time.Minute), Person: d.Person, Assistant: d.Assistant}
		truth[TurnID(turns[i])] = d
	}
	sel := Select(turns, start, nil, nil)
	model := os.Getenv("LOOPTENDER_TURN_AUDIT_MODEL")
	if model == "" {
		model = "claude-haiku-5-5"
	}
	out := Run(context.Background(), ClaudeCLI{Model: model}, sel.Candidates, DefaultMaxCostUSD)
	found := map[string]bool{}
	oneOff := 0
	for _, f := range out.Findings {
		if !f.Standing {
			oneOff++
			continue
		}
		found[f.TurnID+f.Kind] = true
	}
	t.Logf("one-off findings: %d", oneOff)
	for _, kind := range []string{KindCommitment, KindCorrection} {
		tp, fp, fn := 0, 0, 0
		for id, d := range truth {
			want := d.Commitment
			if kind == KindCorrection {
				want = d.Correction
			}
			got := found[id+kind]
			switch {
			case got && want:
				tp++
			case got && !want:
				fp++
				t.Logf("false %s: %q / %q", kind, d.Person, d.Assistant)
			case !got && want:
				fn++
				t.Logf("missed %s: %q / %q", kind, d.Person, d.Assistant)
			}
		}
		t.Logf("%s: true %d, false %d, missed %d", kind, tp, fp, fn)
	}
	s := Summarize(start, start, sel, out, DefaultMaxCostUSD)
	t.Logf("%s", s.Line())
}
