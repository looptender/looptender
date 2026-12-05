package runner

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A v1 end_turn response goes through the real stream gate and durable
// checkpoint. The assignment reader exposes only reservation identity.
func TestAntigravityAssignmentFromV1Checkpoint(t *testing.T) {
	d, td, turn, key := inspectionFixture(t)
	root := string(d)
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
	if err != nil || observation.Session != result.SessionID || observation.Revision != fmt.Sprintf("%x", sha256.Sum256([]byte(turn+key))) {
		t.Fatal("missing v1 reservation", err)
	}
	if before != acpHoldSnapshot(t, string(td)) {
		t.Fatal("inspection modified checkpoint")
	}
	if _, err := os.Stat(d.path(antigravitySessionName)); !os.IsNotExist(err) {
		t.Fatal("inspection persisted a resume ID")
	}
}

func inspectionFixture(t *testing.T) (Dir, Dir, string, string) {
	t.Helper()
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
	return d, td, turn, key
}

func TestPermissionHistoryAfterFailedCancellationWrite(t *testing.T) {
	d, td, turn, _ := inspectionFixture(t)
	input := acpExchangeStream(false, acpPermission(`42`, acpFixtureSession), acpResult("end_turn"))
	w := &acpExchangeWriter{failAt: 4, short: true}
	result, err := ExchangeAntigravityACP(context.Background(), strings.NewReader(input), w, "", string(d), "example", td.AntigravityACPHoldCheckpoint(turn))
	if err == nil || !result.NeedsUser || result.TurnReturned || len(w.frames) != 4 {
		t.Fatal("expected checkpoint followed by failed cancellation write")
	}
	first, err := d.InspectAntigravityAssignment()
	if err != nil {
		t.Fatal(err)
	}
	for _, adopted := range []bool{false, true} {
		if adopted {
			if err := td.AdoptAntigravityACPHold(turn); err != nil {
				t.Fatal(err)
			}
		}
		before := acpHoldSnapshot(t, string(td))
		if observed, err := d.InspectAntigravityPermission(""); err != nil || !observed {
			t.Fatal(observed, err)
		}
		next, err := d.InspectAntigravityAssignment()
		if err != nil || first != next || before != acpHoldSnapshot(t, string(td)) {
			t.Fatal("inspection altered reservation, revision or files")
		}
	}
}

func TestPermissionHistoryDetectsChangedCapture(t *testing.T) {
	for _, change := range []string{"newly_present", "changed_bytes", "replaced_inode", "symlink"} {
		t.Run(change, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "example.json")
			if change != "newly_present" {
				if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var r inspectionRecords
			if _, err := r.read(path); err != nil {
				t.Fatal(err)
			}
			switch change {
			case "replaced_inode", "symlink":
				if err := os.Rename(path, path+".before"); err != nil {
					t.Fatal(err)
				}
			}
			if change == "symlink" {
				if err := os.Symlink(path+".before", path); err != nil {
					t.Skip(err)
				}
			} else {
				data := "original"
				if change == "changed_bytes" {
					data = "modified"
				}
				if err := os.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if r.unchanged() {
				t.Fatal("changed capture accepted")
			}
		})
	}
}
