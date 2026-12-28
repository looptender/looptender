//go:build unix

package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/nativelane"
)

const awaitQuestion = "Which fictional example should the docs use?"

func (x *codexRequestFixture) controlFile() control.File {
	x.t.Helper()
	f, err := control.Load(x.stateDir)
	if err != nil {
		x.t.Fatal(err)
	}
	return f
}

func (x *codexRequestFixture) sandboxed(args ...string) (int, string, string) {
	x.t.Helper()
	return x.sandboxedWith([]string{lock.Control}, args...)
}

func (x *codexRequestFixture) sandboxedWith(locks []string, args ...string) (int, string, string) {
	x.t.Helper()
	x.t.Setenv("LOOPTENDER_SUPERVISED_LOOP", x.stateDir)
	defer os.Setenv("LOOPTENDER_SUPERVISED_LOOP", "")
	for _, name := range locks {
		path := filepath.Join(x.stateDir, name+".lock")
		file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			x.t.Fatal(err)
		}
		file.Close()
		if err := os.Chmod(path, 0o400); err != nil {
			x.t.Fatal(err)
		}
		defer os.Chmod(path, 0o600)
		if file, err := os.OpenFile(path, os.O_RDWR, 0); err == nil {
			file.Close()
			x.t.Skip("this account can write read-only files")
		} else if !errors.Is(err, os.ErrPermission) {
			x.t.Fatal(err)
		}
	}
	return x.cli(args...)
}

func (x *codexRequestFixture) requestPath() string {
	return filepath.Join(nativelane.RequestsDir(x.stateDir), nativelane.AwaitRequestName)
}

func (x *codexRequestFixture) pending() bool {
	_, err := os.Lstat(x.requestPath())
	return err == nil
}

func (x *codexRequestFixture) ask() {
	x.t.Helper()
	if code, out, errs := x.sandboxed("await-user", "-c", x.cfg, "--note", awaitQuestion); code != exitOK || !strings.Contains(out, "hold requested, not set yet") {
		x.t.Fatalf("await-user: %d %s %s", code, out, errs)
	}
}

func (x *codexRequestFixture) must(args ...string) string {
	x.t.Helper()
	code, out, errs := x.cli(args...)
	if code != exitOK {
		x.t.Fatalf("%v: %d %s %s", args, code, out, errs)
	}
	return out
}

func (x *codexRequestFixture) runsLog() string {
	b, _ := os.ReadFile(filepath.Join(x.stateDir, "runs.jsonl"))
	return string(b)
}

func (x *codexRequestFixture) awaitStatus() *awaitRequestView {
	x.t.Helper()
	var st struct {
		AwaitRequest *awaitRequestView `json:"awaitRequest"`
	}
	if err := json.Unmarshal([]byte(x.must("status", "--json", "-c", x.cfg)), &st); err != nil {
		x.t.Fatal(err)
	}
	return st.AwaitRequest
}

func TestASandboxedSessionRequestsAHoldAndTheSupervisorSetsIt(t *testing.T) {
	x := newCodexRequestFixture(t)
	before := x.controlFile()
	x.ask()
	if after := x.controlFile(); after.AwaitingUser || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatal("the request changed the control record by itself")
	}
	if v := x.awaitStatus(); v == nil || v.State != "pending" {
		t.Fatalf("status before the check: %+v", v)
	}
	if out := x.must("status", "-c", x.cfg); !strings.Contains(out, "is not set yet") {
		t.Fatalf("status before the check:\n%s", out)
	}
	if code, out, errs := x.sandboxed("await-user", "-c", x.cfg, "--note", "another"); code != exitFailed || out != "" || !strings.Contains(errs, "still pending") || !strings.Contains(errs, "not set yet") {
		t.Fatalf("second request: %d %s %s", code, out, errs)
	}

	x.must("tick", "-c", x.cfg)
	f := x.controlFile()
	if !f.AwaitingUser || f.Note != awaitQuestion || f.AwaitingOrigin != nil || x.pending() {
		t.Fatalf("hold not applied: %+v pending %t", f, x.pending())
	}
	if _, err := os.Stat(filepath.Join(x.fake, "parent-prompts")); err == nil {
		t.Fatal("the check that set the hold also woke the session")
	}
	last := lastControlChange(x.stateDir)
	if last == nil || last.ControlChange.Operation != opAwaitRequested || last.ControlChange.Caller != "unavailable" {
		t.Fatalf("history: %+v", last)
	}
	if text := describeIncident(*last); !strings.Contains(text, "from a request file") {
		t.Fatal(text)
	}
	if v := x.awaitStatus(); v == nil || v.State != "applied" || v.SetAt == nil {
		t.Fatalf("status after the check: %+v", v)
	}
	if out := x.must("status", "-c", x.cfg); !strings.Contains(out, "this hold came from a request file") {
		t.Fatalf("status after the check:\n%s", out)
	}
	if !strings.Contains(x.runsLog(), `"action":"`+opAwaitRequested+`"`) {
		t.Fatal("the run log does not name the request")
	}

	if code, out, errs := x.sandboxed("await-user", "-c", x.cfg, "--note", "replacement"); code != exitFailed || out != "" || !strings.Contains(errs, "already waiting") || x.pending() {
		t.Fatalf("a request on a held loop: %d %s %s", code, out, errs)
	}
	x.must("resume", "-c", x.cfg)
	x.must("tick", "-c", x.cfg)
	if x.controlFile().AwaitingUser {
		t.Fatal("a request was applied twice")
	}
	if v := x.awaitStatus(); v != nil {
		t.Fatalf("status after the resume: %+v", v)
	}
}

func TestStopPauseAndExistingHoldsWinOverARequest(t *testing.T) {
	t.Run("stop", func(t *testing.T) {
		x := newCodexRequestFixture(t)
		x.ask()
		x.must("stop", "-c", x.cfg)
		x.cli("tick", "-c", x.cfg)
		if f := x.controlFile(); !f.Stop || f.AwaitingUser || f.Note != "" || x.pending() {
			t.Fatalf("%+v pending %t", f, x.pending())
		}
		if !strings.Contains(x.runsLog(), opAwaitRefused) {
			t.Fatal("refusal not recorded")
		}
		if code, _, errs := x.sandboxed("await-user", "-c", x.cfg); code != exitFailed || !strings.Contains(errs, "nothing requested") {
			t.Fatal(code, errs)
		}
	})
	t.Run("pause", func(t *testing.T) {
		x := newCodexRequestFixture(t)
		x.must("pause", "-c", x.cfg, "--note", "fictional pause")
		if code, out, errs := x.sandboxed("await-user", "-c", x.cfg, "--note", awaitQuestion); code != exitOK || !strings.Contains(out, "The loop is paused, so the request waits") {
			t.Fatal(code, out, errs)
		}
		x.must("tick", "-c", x.cfg)
		if f := x.controlFile(); !f.Paused || f.AwaitingUser || f.Note != "fictional pause" || !x.pending() {
			t.Fatalf("%+v pending %t", f, x.pending())
		}
		x.must("resume", "-c", x.cfg)
		x.must("tick", "-c", x.cfg)
		if f := x.controlFile(); !f.AwaitingUser || f.Note != awaitQuestion || x.pending() {
			t.Fatalf("%+v pending %t", f, x.pending())
		}
	})
	t.Run("existing hold", func(t *testing.T) {
		x := newCodexRequestFixture(t)
		x.ask()
		x.must("await-user", "-c", x.cfg, "--note", "the person's hold")
		before := x.controlFile()
		x.must("tick", "-c", x.cfg)
		if f := x.controlFile(); f.Note != before.Note || !f.UpdatedAt.Equal(before.UpdatedAt) || x.pending() {
			t.Fatalf("%+v pending %t", f, x.pending())
		}
		if v := x.awaitStatus(); v != nil {
			t.Fatalf("another hold was attributed to the request: %+v", v)
		}
	})
}

func TestAnUnusableAwaitRequestSetsNoHold(t *testing.T) {
	valid := func(loop string, at time.Time) []byte {
		b, _ := json.Marshal(nativelane.AwaitRequest{Version: 1, Loop: loop, RequestedAt: at, Note: awaitQuestion})
		return b
	}
	now := time.Now().UTC()
	for name, body := range map[string][]byte{
		"another loop": valid("example-other", now),
		"expired":      valid("example-coordinator", now.Add(-25*time.Hour)),
		"future":       valid("example-coordinator", now.Add(time.Hour)),
		"extra field":  []byte(strings.Replace(string(valid("example-coordinator", now)), "{", `{"resume":true,`, 1)),
		"empty":        {},
	} {
		t.Run(name, func(t *testing.T) {
			x := newCodexRequestFixture(t)
			if err := os.WriteFile(x.requestPath(), body, 0o600); err != nil {
				t.Fatal(err)
			}
			before := x.controlFile()
			_, _, errs := x.cli("tick", "-c", x.cfg)
			if f := x.controlFile(); f.AwaitingUser || !f.UpdatedAt.Equal(before.UpdatedAt) || x.pending() {
				t.Fatalf("%+v pending %t", f, x.pending())
			}
			if !strings.Contains(errs, "a request for a person was refused") || !strings.Contains(x.runsLog(), opAwaitRefused) {
				t.Fatal(errs)
			}
		})
	}
	t.Run("link", func(t *testing.T) {
		x := newCodexRequestFixture(t)
		target := filepath.Join(t.TempDir(), "example.json")
		if err := os.WriteFile(target, valid("example-coordinator", now), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, x.requestPath()); err != nil {
			t.Fatal(err)
		}
		if v := x.awaitStatus(); v == nil || v.State != "unreadable" {
			t.Fatalf("status: %+v", v)
		}
		x.cli("tick", "-c", x.cfg)
		if x.controlFile().AwaitingUser || x.pending() {
			t.Fatal("a link was followed or kept")
		}
		if _, err := os.Stat(target); err != nil {
			t.Fatal("the link's target was removed", err)
		}
	})
	t.Run("not removable", func(t *testing.T) {
		x := newCodexRequestFixture(t)
		x.ask()
		dir := nativelane.RequestsDir(x.stateDir)
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(dir, 0o700)
		cfg, err := config.Load(x.cfg)
		if err != nil {
			t.Fatal(err)
		}
		settleAwaitRequest(env{ctx: t.Context(), stdout: io.Discard, stderr: io.Discard}, cfg, time.Now())
		if x.controlFile().AwaitingUser {
			t.Fatal("a request that cannot be removed was applied")
		}
	})
}

func TestADeniedAwaitUserWithoutARequestFolderStillFails(t *testing.T) {
	x := newCodexRequestFixture(t)
	if err := os.RemoveAll(nativelane.RequestsDir(x.stateDir)); err != nil {
		t.Fatal(err)
	}
	if code, out, errs := x.sandboxed("await-user", "-c", x.cfg); code != exitFailed || out != "" || !strings.Contains(errs, "await-user request failed") {
		t.Fatal(code, out, errs)
	}
}

func TestOnlyTheLoopsOwnSessionRequestsAHold(t *testing.T) {
	x := newCodexRequestFixture(t)
	path := filepath.Join(x.stateDir, lock.Control+".lock")
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(path, 0o600)
	if file, err := os.OpenFile(path, os.O_RDWR, 0); err == nil {
		file.Close()
		t.Skip("this account can write read-only files")
	}
	for _, marker := range []string{"", t.TempDir()} {
		t.Setenv("LOOPTENDER_SUPERVISED_LOOP", marker)
		if code, _, errs := x.cli("await-user", "-c", x.cfg); code != exitFailed || !strings.Contains(errs, "await-user request failed") || x.pending() {
			t.Fatal(marker, code, errs)
		}
	}
	t.Setenv("LOOPTENDER_SUPERVISED_LOOP", x.stateDir)
	t.Setenv(nativelane.EnvLaneID, "docs")
	if code, _, _ := x.cli("await-user", "-c", x.cfg); code != exitFailed || x.pending() {
		t.Fatal("a lane requested a hold", code)
	}
}

func TestAnAssignmentLoopRequestKeepsTheAssignmentGuard(t *testing.T) {
	x := newCodexRequestFixture(t)
	x.ask()
	cfg, err := config.Load(x.cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Loop.AssignmentLifecycle = true
	settleAwaitRequest(env{ctx: t.Context(), stdout: io.Discard, stderr: io.Discard}, cfg, time.Now())
	if x.controlFile().AwaitingUser || x.pending() || !strings.Contains(x.runsLog(), opAwaitRefused) {
		t.Fatal("a request passed a guard the direct command would have refused")
	}
}

func TestARequestedHoldIsNotAttributedToALaterOne(t *testing.T) {
	held, open := &incident.Controls{Enabled: true, AwaitingUser: true}, &incident.Controls{Enabled: true}
	at := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	change := func(op string, before, after *incident.Controls) incident.Record {
		return incident.Record{Kind: "control", CheckStartedAt: at, ControlBefore: before, ControlAfter: after, ControlChange: &incident.ControlChange{Operation: op, SaveObservedAt: at, Caller: "unavailable"}}
	}
	paused := &incident.Controls{Enabled: true, AwaitingUser: true, Paused: true}
	for _, tc := range []struct {
		name    string
		records []incident.Record
		want    bool
	}{
		{"requested", []incident.Record{change(opAwaitRequested, open, held)}, true},
		{"then paused", []incident.Record{change(opAwaitRequested, open, held), change("pause", held, paused)}, true},
		{"then marked again", []incident.Record{change(opAwaitRequested, open, held), change("await-user", held, held)}, false},
		{"then another hold", []incident.Record{change(opAwaitRequested, open, held), {Kind: "tick", CheckStartedAt: at, ControlBefore: open, ControlAfter: held}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, r := range tc.records {
				if err := incident.Append(dir, r); err != nil {
					t.Fatal(err)
				}
			}
			if at, _ := requestedHoldAt(dir, control.File{Enabled: true, AwaitingUser: true}); (at != nil) != tc.want {
				t.Fatalf("got %v", at)
			}
		})
	}
}
