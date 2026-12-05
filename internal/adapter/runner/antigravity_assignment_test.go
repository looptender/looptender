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

func permissionRecordsFixture(t *testing.T) (Dir, Dir, string) {
	t.Helper()
	d, td, turn, _ := inspectionFixture(t)
	id := `{"version":1,"turn":"` + turn + `","sessionId":"example-session"}`
	acpHoldWrite(t, string(td), map[string]string{antigravityACPReservedName: id, antigravityACPNeedsUserName: id})
	return d, td, turn
}

// A record published or replaced while the inspection reads, after its first
// pass, makes that read unavailable. Each change except the turn directory
// leaves records that would read as an observed permission on their own.
func TestHistoricalPermissionChangeDuringRead(t *testing.T) {
	for _, change := range []string{"none", "outcome_published", "adoption_published", "session_published", "run_replaced", "turn_dir_replaced"} {
		t.Run(change, func(t *testing.T) {
			d, td, turn := permissionRecordsFixture(t)
			id := `{"version":1,"turn":"` + turn + `","sessionId":"example-session"}`
			original := inspectionBeforeRecheck
			t.Cleanup(func() { inspectionBeforeRecheck = original })
			inspectionBeforeRecheck = func() {
				switch change {
				case "outcome_published":
					acpHoldWrite(t, string(td), map[string]string{antigravityOutcomeName: `{"version":1,"turn":"` + turn + `","sessionId":"example-session","returned":false,"needsUser":true,"failed":false}`})
				case "adoption_published":
					acpHoldWrite(t, string(td), map[string]string{antigravityACPAdoptedName: id})
				case "session_published":
					acpHoldWrite(t, string(d), map[string]string{antigravitySessionName: `{"version":1,"sessionId":"example-session"}`})
				case "run_replaced":
					b, err := os.ReadFile(d.path("run.json"))
					if err != nil {
						t.Fatal(err)
					}
					if err := os.Rename(d.path("run.json"), d.path("run.json.old")); err != nil {
						t.Fatal(err)
					}
					acpHoldWrite(t, string(d), map[string]string{"run.json": string(b)})
				case "turn_dir_replaced":
					if err := os.Rename(string(td), string(td)+".old"); err != nil {
						t.Fatal(err)
					}
					if err := os.Mkdir(string(td), 0700); err != nil {
						t.Fatal(err)
					}
					entries, err := os.ReadDir(string(td) + ".old")
					if err != nil {
						t.Fatal(err)
					}
					for _, e := range entries {
						b, err := os.ReadFile(filepath.Join(string(td)+".old", e.Name()))
						if err != nil {
							t.Fatal(err)
						}
						acpHoldWrite(t, string(td), map[string]string{e.Name(): string(b)})
					}
				}
			}
			observed, err := d.InspectAntigravityPermission("")
			if change == "none" {
				if err != nil || !observed {
					t.Fatal("unchanged records not observed", err)
				}
				return
			}
			if err == nil || observed {
				t.Fatalf("change during read accepted: observed=%t", observed)
			}
			// The same records, read again without a change, are observed.
			inspectionBeforeRecheck = original
			if observed, err := d.InspectAntigravityPermission(""); err != nil || !observed {
				t.Fatal("settled records not observed", err)
			}
		})
	}
}
