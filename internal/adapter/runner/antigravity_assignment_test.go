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

func TestAntigravityAssignmentIsNotShownForAConversationAResetDiscarded(t *testing.T) {
	d, td, turn, _ := inspectionFixture(t)
	stream := acpExchangeStream(false, acpPermission(`1`, acpFixtureSession), acpResult("cancelled"))
	result, err := ExchangeAntigravityACP(context.Background(), strings.NewReader(stream), &acpExchangeWriter{}, "", string(d), "example", td.AntigravityACPHoldCheckpoint(turn))
	if err != nil || !result.NeedsUser {
		t.Fatal("fixture turn did not hold", err)
	}
	if err := td.saveAntigravityOutcome(antigravityOutcome{turn: turn, session: result.SessionID, needsUser: true}); err != nil {
		t.Fatal(err)
	}
	if got, err := d.InspectAntigravityAssignment(); err != nil || got.Session != result.SessionID {
		t.Fatalf("before a reset: %+v %v", got, err)
	}
	if err := d.saveAntigravityReset(strings.Repeat("c", 64)); err != nil {
		t.Fatal(err)
	}
	if got, err := d.InspectAntigravityAssignment(); err != nil || got.Session != result.SessionID {
		t.Fatalf("a reset of an earlier turn hid the conversation: %+v %v", got, err)
	}
	if err := d.saveAntigravityReset(turn); err != nil {
		t.Fatal(err)
	}
	if got, err := d.InspectAntigravityAssignment(); err == nil || got.Session != "" {
		t.Fatalf("a discarded conversation is still shown: %+v %v", got, err)
	}
	if observed, err := d.InspectAntigravityPermission(result.SessionID); err != nil || !observed {
		t.Fatalf("permission history changed with the reset: %v %v", observed, err)
	}
	if err := d.rememberAntigravitySession(result.SessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.InspectAntigravityPermission(result.SessionID); err == nil {
		t.Fatal("a reset that left the saved conversation behind was read as consistent")
	}
	if err := os.WriteFile(d.path(antigravityResetName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := d.InspectAntigravityAssignment(); err == nil {
		t.Fatal("an unreadable reset record was ignored")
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
			inspectionBeforeRecheck = original
			if observed, err := d.InspectAntigravityPermission(""); err != nil || !observed {
				t.Fatal("settled records not observed", err)
			}
		})
	}
}

func TestHistoricalPermissionRecheckWithoutConfirmedStart(t *testing.T) {
	for _, state := range []string{"no_current_turn", "start_unconfirmed", "never_started"} {
		t.Run(state, func(t *testing.T) {
			d, td, turn, key := inspectionFixture(t)
			start := `{"version":1,"turn":"` + turn + `","stopKey":"` + key + `"}`
			id := `{"version":1,"turn":"` + turn + `","sessionId":"example-session"}`
			switch state {
			case "no_current_turn":
				if err := os.Remove(d.path(antigravityTurnName)); err != nil {
					t.Fatal(err)
				}
				if err := os.RemoveAll(string(td)); err != nil {
					t.Fatal(err)
				}
			case "never_started":
				acpHoldWrite(t, string(td), map[string]string{antigravityNotStartedName: `{"version":1,"turn":"` + turn + `"}`})
				fallthrough
			case "start_unconfirmed":
				removeStarted(t, td)
			}
			if observed, err := d.InspectAntigravityPermission(""); err != nil || observed {
				t.Fatalf("before the change: observed=%t err=%v, want a valid absence", observed, err)
			}
			original := inspectionBeforeRecheck
			t.Cleanup(func() { inspectionBeforeRecheck = original })
			inspectionBeforeRecheck = func() {
				if state == "no_current_turn" {
					if err := os.MkdirAll(string(td), 0700); err != nil {
						t.Fatal(err)
					}
					acpHoldWrite(t, string(td), map[string]string{antigravityPendingName: start})
					if err := d.saveAntigravityTurn(turn); err != nil {
						t.Fatal(err)
					}
				}
				if state == "never_started" {
					if err := os.Remove(td.path(antigravityNotStartedName)); err != nil {
						t.Fatal(err)
					}
				}
				acpHoldWrite(t, string(td), map[string]string{antigravityStartedName: start, antigravityACPReservedName: id, antigravityACPNeedsUserName: id})
			}
			if observed, err := d.InspectAntigravityPermission(""); err == nil || observed {
				t.Fatalf("change during read accepted: observed=%t err=%v", observed, err)
			}
			inspectionBeforeRecheck = original
			if observed, err := d.InspectAntigravityPermission(""); err != nil || !observed {
				t.Fatal("settled records not observed", err)
			}
		})
	}
}

func TestHistoricalPermissionStartStates(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(t *testing.T, d, td Dir, turn, key string)
		valid bool
	}{
		{"never_started", func(t *testing.T, d, td Dir, turn, key string) {
			removeStarted(t, td)
			acpHoldWrite(t, string(td), map[string]string{antigravityNotStartedName: `{"version":1,"turn":"` + turn + `"}`})
		}, true},
		{"start_unconfirmed", func(t *testing.T, d, td Dir, turn, key string) { removeStarted(t, td) }, true},
		{"start_unconfirmed_with_reservation", func(t *testing.T, d, td Dir, turn, key string) {
			removeStarted(t, td)
			acpHoldWrite(t, string(td), map[string]string{antigravityACPReservedName: `{"version":1,"turn":"` + turn + `","sessionId":"example-session"}`})
		}, false},
		{"start_unconfirmed_with_outcome", func(t *testing.T, d, td Dir, turn, key string) {
			removeStarted(t, td)
			acpHoldWrite(t, string(td), map[string]string{antigravityOutcomeName: `{"version":1,"turn":"` + turn + `","sessionId":"","returned":false,"needsUser":false,"failed":true}`})
		}, false},
		{"never_started_with_reservation", func(t *testing.T, d, td Dir, turn, key string) {
			removeStarted(t, td)
			acpHoldWrite(t, string(td), map[string]string{
				antigravityNotStartedName:  `{"version":1,"turn":"` + turn + `"}`,
				antigravityACPReservedName: `{"version":1,"turn":"` + turn + `","sessionId":"example-session"}`,
			})
		}, false},
		{"cleared", func(t *testing.T, d, td Dir, turn, key string) {
			removeStarted(t, td)
			acpHoldWrite(t, string(td), map[string]string{antigravityClearedName: `{"version":1,"turn":"` + turn + `"}`})
		}, false},
		{"older_run_record", func(t *testing.T, d, td Dir, turn, key string) {
			acpHoldWrite(t, string(d), map[string]string{"run.json": `{"pid":42,"startedAt":"2030-01-01T00:00:00Z","argv0":"example","stopKey":"` + key + `"}`})
		}, false},
		{"abandoned_run", func(t *testing.T, d, td Dir, turn, key string) {
			acpHoldWrite(t, string(d), map[string]string{"run.json": `{"pid":42,"startedAt":"2030-01-01T00:00:00Z","argv0":"example","liveness":"lock","abandoned":true,"stopKey":"` + key + `"}`})
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, td, turn, key := inspectionFixture(t)
			c.setup(t, d, td, turn, key)
			observed, err := d.InspectAntigravityPermission("")
			if observed || (err == nil) != c.valid {
				t.Fatalf("observed=%t err=%v, want valid absence %t", observed, err, c.valid)
			}
			if !c.valid {
				return
			}
			if err := os.Remove(td.path(antigravityNotStartedName)); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			id := `{"version":1,"turn":"` + turn + `","sessionId":"example-session"}`
			acpHoldWrite(t, string(td), map[string]string{
				antigravityStartedName:      `{"version":1,"turn":"` + turn + `","stopKey":"` + key + `"}`,
				antigravityACPReservedName:  id,
				antigravityACPNeedsUserName: id,
			})
			if observed, err := d.InspectAntigravityPermission("example-session"); err != nil || !observed {
				t.Fatal("confirmed start's interruption not observed", err)
			}
			if got, err := d.InspectAntigravityAssignment(); err != nil || got.Session != "example-session" {
				t.Fatalf("confirmed start's assignment = %+v, %v", got, err)
			}
		})
	}
}

func removeStarted(t *testing.T, td Dir) {
	t.Helper()
	if err := os.Remove(td.path(antigravityStartedName)); err != nil {
		t.Fatal(err)
	}
}
