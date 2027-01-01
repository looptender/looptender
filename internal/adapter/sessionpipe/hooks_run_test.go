package sessionpipe

import (
	"strings"
	"testing"
	"time"
)

func codexLine(id, typ string, seq int) string {
	data := map[string]any(nil)
	if typ == "turn.ended" {
		data = map[string]any{"reason": "stop"}
	}
	return otherHarness("codex", lineFor(id, 0, typ, seq, t0.Add(time.Duration(seq)*time.Minute), data))
}

func TestHookEvidenceTellsTurnEndsAloneFromHooksThatRun(t *testing.T) {
	const id, other = "fictional-example", "fictional-other"
	for _, c := range []struct {
		name  string
		lines []string
		want  HookEvidence
	}{
		{"no event of the session", []string{codexLine(other, "session.started", 0), codexLine(other, "turn.started", 1)}, HooksNotSeen},
		{"one turn end may follow a sink added during the turn", []string{codexLine(id, "turn.ended", 0)}, HooksNotSeen},
		{"two turn ends with nothing between them", []string{codexLine(id, "turn.ended", 0), codexLine(id, "turn.ended", 1)}, HooksSilent},
		{"another session's start between them does not count", []string{codexLine(id, "turn.ended", 0), codexLine(other, "turn.started", 0), codexLine(id, "turn.ended", 1)}, HooksSilent},
		{"ordinary turns", []string{codexLine(id, "session.started", 0), codexLine(id, "turn.started", 1), codexLine(id, "turn.ended", 2), codexLine(id, "turn.started", 3), codexLine(id, "turn.ended", 4)}, HooksRun},
		{"trusted after two bare ends", []string{codexLine(id, "turn.ended", 0), codexLine(id, "turn.ended", 1), codexLine(id, "turn.started", 2), codexLine(id, "turn.ended", 3)}, HooksRun},
		{"trust lost after ordinary turns", []string{codexLine(id, "turn.started", 0), codexLine(id, "turn.ended", 1), codexLine(id, "turn.ended", 2)}, HooksSilent},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := ReadHookEvidence(listFile(t, c.lines...), "codex:"+id)
			if err != nil || got != c.want {
				t.Fatalf("evidence %v, %v; want %v", got, err, c.want)
			}
		})
	}
}

func TestHookEvidenceRefusesALineAboveTierZero(t *testing.T) {
	line := strings.Replace(codexLine("fictional-example", "turn.ended", 0), `"tier":0`, `"tier":1`, 1)
	if got, err := ReadHookEvidence(listFile(t, line), "codex:fictional-example"); err != ErrNotTierZero || got != HooksNotSeen {
		t.Fatalf("evidence %v, %v", got, err)
	}
}
