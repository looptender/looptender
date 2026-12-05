package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A v1 end_turn response goes through the real stream gate and durable
// checkpoint. The assignment reader exposes only reservation identity.
func TestAntigravityAssignmentFromV1Checkpoint(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d := Dir(root)
	turn, key := strings.Repeat("a", 64), strings.Repeat("b", 64)
	td := d.antigravityTurnDir(turn)
	if err := os.MkdirAll(string(td), 0700); err != nil {
		t.Fatal(err)
	}
	if err := d.saveAntigravityTurn(turn); err != nil {
		t.Fatal(err)
	}
	if err := d.saveRecord(Record{PID: 42, StopKey: key, StartedAt: time.Now(), Argv0: "example", Liveness: livenessLock}); err != nil {
		t.Fatal(err)
	}
	start := `{"version":1,"turn":"` + turn + `","stopKey":"` + key + `"}`
	acpHoldWrite(t, string(td), map[string]string{antigravityPendingName: start, antigravityStartedName: start})
	stream := acpExchangeStream(false, acpResult("end_turn"))
	result, err := ExchangeAntigravityACP(context.Background(), strings.NewReader(stream), &acpExchangeWriter{}, "", root, "example", td.AntigravityACPHoldCheckpoint(turn))
	if err != nil || !result.TurnReturned {
		t.Fatal("fixture turn did not settle", err)
	}
	if err := td.saveAntigravityOutcome(antigravityOutcome{turn: turn, session: result.SessionID, returned: true}); err != nil {
		t.Fatal(err)
	}
	before := acpHoldSnapshot(t, string(td))
	observation, err := d.InspectAntigravityAssignment()
	if err != nil || observation.Session != result.SessionID || len(observation.Revision) != 64 {
		t.Fatal("missing v1 reservation", err)
	}
	if before != acpHoldSnapshot(t, string(td)) {
		t.Fatal("inspection modified checkpoint")
	}
	if _, err := os.Stat(d.path(antigravitySessionName)); !os.IsNotExist(err) {
		t.Fatal("inspection persisted a resume ID")
	}
}
