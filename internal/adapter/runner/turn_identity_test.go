package runner

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
)

func TestStoppedTurnReadAdmission(t *testing.T) {
	for _, phase := range []Phase{NeverRun, Running, Finished, Crashed} {
		for _, recoverCrash := range []bool{false, true} {
			calls := 0
			spec := &Spec{ReadCrashed: recoverCrash, Read: func(Status) Reading {
				calls++
				return Reading{Session: "opaque-session", Completed: true}
			}}
			r, read := readStoppedTurn(spec, Status{Phase: phase})
			wantRead := phase == Finished || phase == Crashed && recoverCrash
			if read != wantRead || (calls == 1) != wantRead || r.Completed != (phase == Finished) || (wantRead && r.Session != "opaque-session") {
				t.Fatalf("phase=%s crash=%t: %+v read=%t calls=%d", phase, recoverCrash, r, read, calls)
			}
		}
	}
}

func TestTurnIdentityAdmissionPolicies(t *testing.T) {
	// A non-directory parent proves nil policy does not inspect metadata or impose
	// Cursor's UUID rules on custom identifiers. Admission also never publishes.
	parent := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(parent, nil, 0600); err != nil {
		t.Fatal(err)
	}
	id, err := admitTurnIdentity(&Spec{}, Dir(filepath.Join(parent, "target")), Reading{Session: "custom/opaque café"})
	if err != nil || id.session != "custom/opaque café" {
		t.Fatalf("legacy: %+v %v", id, err)
	}
	inspected, admitted := false, false
	spec := &Spec{identity: &identityPolicy{
		inspect: func(Dir) (string, error) { inspected = true; return "old", nil },
		admit:   func(string, Reading) (string, error) { admitted = true; return "new", nil },
	}}
	if _, err := admitTurnIdentity(spec, "", Reading{UnsafeSession: true}); !errors.Is(err, errUnsafeSession) || inspected || admitted {
		t.Fatalf("unsafe admission reached metadata/policy: %v %t %t", err, inspected, admitted)
	}
	for _, policy := range []*identityPolicy{{}, {inspect: spec.identity.inspect}, {admit: spec.identity.admit}} {
		if _, err := admitTurnIdentity(&Spec{identity: policy}, "", Reading{}); err == nil {
			t.Fatal("incomplete policy accepted")
		}
	}
	if inspected || admitted {
		t.Fatal("incomplete policy invoked a callback")
	}
	inspectFailure := errors.New("metadata unavailable")
	spec.identity.inspect = func(Dir) (string, error) { return "", inspectFailure }
	if _, err := admitTurnIdentity(spec, "", Reading{}); !errors.Is(err, inspectFailure) || admitted {
		t.Fatalf("inspection failure: %v", err)
	}
}

// No provider program is needed for stopped-turn observations/refused sends.
func identityStoppedFixture(t *testing.T, output string, finished bool) Dir {
	t.Helper()
	dir := Dir(t.TempDir())
	b, err := json.Marshal(Record{PID: -1, StartedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Liveness: livenessLock})
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"run.json": b, "stdout": []byte(output)}
	if finished {
		files["exit"] = []byte("0\n")
	}
	for name, b := range files {
		if err := os.WriteFile(dir.path(name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestCursorNeverRunObservationDoesNotInspectSession(t *testing.T) {
	dir := Dir(t.TempDir())
	if err := os.Mkdir(dir.path("session"), 0700); err != nil {
		t.Fatal(err)
	}
	c := NewCursor(config.Cursor{CLI: "must-not-run"}, string(dir))
	obs, err := c.Observe(context.Background())
	if err != nil || obs.State != decide.Idle || obs.SessionLost {
		t.Fatalf("never-run Observe: %+v %v", obs, err)
	}
	if err := c.Send(context.Background(), "fictional prompt", adapter.ModeAuto); err == nil || err.Error() != "cursor: saved session identity is unavailable" {
		t.Fatalf("never-run Send did not inspect first: %v", err)
	}
	if _, err := os.Stat(dir.path("run.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refused send wrote a turn: %v", err)
	}
}

func TestCursorIdentityProductionRefusalEvidence(t *testing.T) {
	for _, kind := range []string{"unsafe before metadata", "conflict", "directory", "malformed", "oversized", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			output := cursorSuccess
			if kind == "unsafe before metadata" {
				output = `{"type":"system","subtype":"init","session_id":"invalid"}`
			}
			dir := identityStoppedFixture(t, output, true)
			wantErr := "cursor: saved session identity is unavailable"
			switch kind {
			case "unsafe before metadata", "directory":
				if err := os.Mkdir(dir.path("session"), 0700); err != nil {
					t.Fatal(err)
				}
				if kind == "unsafe before metadata" {
					wantErr = "cursor: conflicting or invalid session identity; inspect the private turn records"
				}
			case "conflict":
				wantErr = "cursor: returned session differs from the saved session"
				if err := dir.SaveSession("00000000-0000-4000-8000-0000000000c2"); err != nil {
					t.Fatal(err)
				}
			case "malformed":
				if err := os.WriteFile(dir.path("session"), []byte("opaque-custom-id\n"), 0600); err != nil {
					t.Fatal(err)
				}
			case "oversized":
				if err := os.WriteFile(dir.path("session"), make([]byte, 129), 0600); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				target := filepath.Join(t.TempDir(), "identity")
				if err := os.WriteFile(target, []byte(cursorSession+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, dir.path("session")); err != nil {
					t.Skipf("fixture symlink unavailable: %v", err)
				}
			}
			before, _ := os.ReadFile(dir.path("session"))
			record, _ := os.ReadFile(dir.path("run.json"))
			st, err := dir.Status()
			if err != nil {
				t.Fatal(err)
			}
			c := NewCursor(config.Cursor{CLI: "must-not-run"}, string(dir))
			obs, err := c.Observe(context.Background())
			want := decide.Observation{State: decide.Unknown, ErrorClass: decide.ErrUnknown, Evidence: runnerEvidence(st)}
			if err == nil || err.Error() != wantErr || !reflect.DeepEqual(obs, want) {
				t.Fatalf("Observe: %+v %v; want %+v / %s", obs, err, want, wantErr)
			}
			if err := c.Send(context.Background(), "fictional retry", adapter.ModeAuto); err == nil || err.Error() != wantErr {
				t.Fatalf("Send: %v; want %s", err, wantErr)
			}
			after, _ := os.ReadFile(dir.path("session"))
			afterRecord, _ := os.ReadFile(dir.path("run.json"))
			if string(before) != string(after) || string(record) != string(afterRecord) {
				t.Fatal("refusal changed identity or turn")
			}
		})
	}
}

func TestCursorStoppedIdentityEvidenceAndNoRewrite(t *testing.T) {
	for _, finished := range []bool{true, false} {
		dir := identityStoppedFixture(t, cursorSuccess, finished)
		c := NewCursor(config.Cursor{}, string(dir))
		obs, err := c.Observe(context.Background())
		st, statusErr := dir.Status()
		if statusErr != nil {
			t.Fatal(statusErr)
		}
		detail := runnerEvidence(st)
		detail.Source = "cursor_events"
		detail = evidence.Clean(detail)
		want := decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown, Evidence: detail}
		if finished {
			want.State, want.ErrorClass = decide.Idle, decide.ErrNone
		}
		if err != nil || !reflect.DeepEqual(obs, want) || dir.Session() != cursorSession {
			t.Fatalf("finished=%t: %+v %v, saved=%q", finished, obs, err, dir.Session())
		}
		before, err := os.Stat(dir.path("session"))
		if err != nil {
			t.Fatal(err)
		}
		// Reconstruction and repeated reads retain the exact identity and do not
		// replace a matching session file, including terminal output after a crash.
		again := NewCursor(config.Cursor{}, string(dir))
		if got, err := again.Observe(context.Background()); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("reconstructed: %+v %v", got, err)
		}
		after, err := os.Stat(dir.path("session"))
		if err != nil || !os.SameFile(before, after) {
			t.Fatalf("matching identity rewritten: %v", err)
		}
	}
}

func TestHeadlessNilIdentityPolicyKeepsReplacement(t *testing.T) {
	for _, reported := range []string{"custom/opaque café", ""} {
		dir := identityStoppedFixture(t, "{}", true)
		if err := dir.SaveSession("old-opaque-id"); err != nil {
			t.Fatal(err)
		}
		spec := &Spec{Read: func(Status) Reading { return Reading{Session: reported, Completed: true} }}
		h := &Headless{spec: spec, dir: dir}
		if obs, err := h.Observe(context.Background()); err != nil || obs.State != decide.Idle {
			t.Fatalf("legacy Observe: %+v %v", obs, err)
		}
		want := reported
		if want == "" {
			want = "old-opaque-id"
		}
		if dir.Session() != want {
			t.Fatalf("legacy saved %q, want %q", dir.Session(), want)
		}
	}
}

func TestHeadlessNilIdentityPolicySendKeepsOpaqueResume(t *testing.T) {
	c, capture, _ := cursorFixture(t, cursorSuccess, "0", false)
	dir := identityStoppedFixture(t, "{}", true)
	if err := dir.SaveSession("old-opaque-id"); err != nil {
		t.Fatal(err)
	}
	h := &Headless{dir: dir, set: Settings{Workdir: c.cfg.Workdir, Env: c.cfg.Env}, spec: &Spec{
		Name: "fictional-runner", Prompt: PromptStdin, Capabilities: Capabilities{Stoppable: true},
		Read: func(Status) Reading { return Reading{Session: "custom/opaque café", Completed: true} },
		Argv: func(_ Settings, session, _ string) []string { return c.args(session) },
	}}
	t.Cleanup(func() { _ = h.Stop(context.Background()) })
	if err := h.Send(context.Background(), "fictional private prompt", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	waitFor(t, dir, Finished)
	got := readCursorCapture(t, capture)
	found := false
	for _, arg := range got.Args {
		if arg == "--resume=custom/opaque café" {
			found = true
		}
	}
	if !found || got.Prompt != "fictional private prompt" || dir.Session() != "custom/opaque café" {
		t.Fatalf("legacy Send changed identity/prompt: %+v, session %q", got, dir.Session())
	}
}
