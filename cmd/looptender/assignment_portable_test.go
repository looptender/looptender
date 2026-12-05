//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

// Mirror the records published by Antigravity.Send and its ACP prompt
// checkpoint. Neither the provider nor its worker is launched by the fixture.
func portableRunnerFixture(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	cfg := filepath.Join(root, "loop.yaml")
	state := filepath.Join(root, "private runtime")
	write(t, cfg, "version: 1\nloop:\n  name: example-worker\n  state_dir: "+state+"\n  adapter: antigravity\n  antigravity:\n    workdir: "+root+"\n  prompt: Fictional task.\n", 0600)
	target := filepath.Join(state, "targets", "primary")
	portableTurnFixture(t, target, "a")
	return cfg, target
}

func portableTurnFixture(t *testing.T, target, digit string) {
	t.Helper()
	turn, key := strings.Repeat(digit, 64), strings.Repeat("c", 64)
	dir := filepath.Join(target, "acp-turns", turn)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(target, "acp-turn.json"), `{"version":1,"turn":"`+turn+`"}`, 0600)
	write(t, filepath.Join(target, "run.json"), `{"pid":42,"startedAt":"2030-01-01T00:00:00Z","argv0":"example","liveness":"lock","stopKey":"`+key+`"}`, 0600)
	start := `{"version":1,"turn":"` + turn + `","stopKey":"` + key + `"}`
	write(t, filepath.Join(dir, "acp-pending.json"), start, 0600)
	write(t, filepath.Join(dir, "acp-started.json"), start, 0600)
	write(t, filepath.Join(target, "acp-session.json"), `{"version":1,"sessionId":"example-session"}`, 0600)
	write(t, filepath.Join(dir, "acp-prompt-reserved.json"), `{"version":1,"turn":"`+turn+`","sessionId":"example-session"}`, 0600)
}

func TestPortableAssignmentJourney(t *testing.T) {
	f, coord, plan := completionFixture(t, true)
	worker, target := portableRunnerFixture(t)
	record := func() *control.AssignmentRecord {
		t.Helper()
		r, err := control.LoadAssignments(coord.Loop.StateDir)
		if err != nil || r == nil {
			t.Fatal("record unavailable", err)
		}
		return r
	}
	inventory := func() control.AssignmentSelection {
		t.Helper()
		code, out, errs := f.run("assignment", "inventory", "--runner-config", worker, "--json")
		var inv control.AssignmentInventory
		if code != exitFailed || json.Unmarshal([]byte(out), &inv) != nil || inv.Coverage != "partial" || inv.Domains == nil || inv.Domains.BB != "observed_direct_children" || inv.Domains.Selected == nil || len(inv.Lanes) != 1 || inv.Lanes[0].Thread != "thr_example_docs" || inv.Lanes[0].Execution != "idle" {
			t.Fatalf("mixed inventory: code=%d out=%s err=%s", code, out, errs)
		}
		return *inv.Domains.Selected
	}
	save := func(path string, x any) {
		t.Helper()
		raw, err := json.Marshal(x)
		if err != nil {
			t.Fatal(err)
		}
		write(t, path, string(raw), 0600)
	}
	mutate := func(wantOK bool, cmd, path, source string) {
		t.Helper()
		before := record()
		args := []string{"assignment", cmd, "--file", path, "--id", before.ID, "--revision", strconv.Itoa(len(before.Revisions)), "--json"}
		if source != "" {
			args = append(args, "--runner-config", source)
		}
		code, out, errs := f.run(args...)
		if (code == exitOK) != wantOK || strings.Contains(out+errs, "example-session") {
			t.Fatalf("%s code=%d out=%s err=%s", cmd, code, out, errs)
		}
		if !wantOK && !reflect.DeepEqual(before, record()) {
			t.Fatal("refusal changed history")
		}
	}
	controlBytes := func() string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(coord.Loop.StateDir, control.FileName))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	before := controlBytes()
	legacy := record()
	if legacy.Version != 1 || legacy.Revisions[0].Rows[0].Spec.SessionBinding().Backend != "bb" {
		t.Fatal("unexpected initial BB binding")
	}
	selected := inventory()
	if selected.Session == nil || selected.Session.Reference != "example-session" || selected.State != "observed" {
		t.Fatal(selected)
	}
	rawBB := legacy.Revisions[0].Rows[0].Spec
	portable := control.AssignmentSpec{ID: "worker", Lane: selected.Lane, Session: selected.Session, ScopeRefs: []string{"example:scope"}, AuthorizationRefs: []string{"example:authorization"}}
	savePlan := func() { save(plan, map[string]any{"assignments": []control.AssignmentSpec{rawBB, portable}}) }
	savePlan()
	mutate(false, "review", plan, "")
	mutate(true, "review", plan, worker)
	current := func() control.AssignmentRevision { r := record(); return r.Revisions[len(r.Revisions)-1] }
	if record().Version != 3 || !reflect.DeepEqual(legacy.Revisions[0], record().Revisions[0]) {
		t.Fatal("migration rewrote history")
	}
	handoff := filepath.Join(t.TempDir(), "handoff.json")
	ack := filepath.Join(t.TempDir(), "ack.json")
	h := control.AssignmentHandoff{Assignment: "worker", AssignmentRevision: 1, DeclaredBy: portable.Lane, DeclaredAt: time.Now().UTC(), Outcome: "unfinished", Availability: "available", Blocker: "none", EvidenceRefs: []string{"example:review"}, RemainingRefs: []string{"example:fix"}, NextOwner: "coordinator"}
	save(handoff, h)
	save(ack, map[string]any{"assignment": "worker", "assignmentRevision": 1, "handoffRevision": 1})
	mutate(false, "handoff", handoff, "")
	other, _ := portableRunnerFixture(t)
	mutate(false, "handoff", handoff, other)
	mutate(true, "handoff", handoff, worker)
	if current().Rows[1].Acknowledged != 0 {
		t.Fatal("import self-acknowledged")
	}
	t.Setenv("BB_THREAD_ID", "thr_other")
	mutate(false, "acknowledge", ack, worker)
	t.Setenv("BB_THREAD_ID", "thr_example_owner")
	mutate(true, "acknowledge", ack, worker)
	// Returning from a later turn with the same session ID is not a handoff.
	portableTurnFixture(t, target, "b")
	later := inventory()
	if later.Lane != selected.Lane || later.Session == nil || later.Session.Reference != selected.Session.Reference || later.Session.Evidence == selected.Session.Evidence {
		t.Fatal("turn and lane identities conflated")
	}
	mutate(false, "acknowledge", ack, worker)
	mutate(false, "review", plan, worker)
	portable.Session = later.Session
	savePlan()
	mutate(true, "review", plan, worker)
	row := current().Rows[1]
	if row.Revision != 2 || row.Handoff != nil || row.Acknowledged != 0 {
		t.Fatal("old declaration survived rebind", row)
	}
	mutate(false, "handoff", handoff, worker)
	h.AssignmentRevision = 2
	save(handoff, h)
	mutate(true, "handoff", handoff, worker)
	mutate(false, "acknowledge", ack, worker)
	// Loss of the source permits a partial review retaining the old obligation.
	if err := os.Rename(worker, worker+".held"); err != nil {
		t.Fatal(err)
	}
	missing := inventory()
	if missing.Lane != later.Lane || missing.State != "unavailable" || missing.Session != nil {
		t.Fatal(missing)
	}
	mutate(true, "review", plan, worker)
	mutate(true, "review", plan, "")
	if current().Inventory.Coverage != "partial" || current().Rows[1].Revision != 2 {
		t.Fatal("BB-only review promoted coverage or rebound worker")
	}
	save(plan, map[string]any{"assignments": []control.AssignmentSpec{rawBB}})
	mutate(false, "review", plan, "")
	save(ack, map[string]any{"assignment": "worker", "assignmentRevision": 2, "handoffRevision": 1})
	mutate(false, "acknowledge", ack, worker)
	if err := os.Rename(worker+".held", worker); err != nil {
		t.Fatal(err)
	}
	mutate(true, "acknowledge", ack, worker)
	if current().Rows[1].Acknowledged != 1 || controlBytes() != before || f.read("probes") != "" {
		t.Fatal("reentry lost ack or changed controls/probed")
	}
	// All obligations now have current declarations. Coverage alone must still
	// keep each opt-in gate closed.
	completionHandoff(t, f, coord, "complete", true)
	h.Outcome = "waiting"
	h.Blocker = "person"
	h.DependencyRefs = []string{"example:approval"}
	save(handoff, h)
	mutate(true, "handoff", handoff, worker)
	save(ack, map[string]any{"assignment": "worker", "assignmentRevision": 2, "handoffRevision": 2})
	mutate(true, "acknowledge", ack, worker)
	if c, _, _ := f.run("await-user"); c == exitOK {
		t.Fatal("mixed review authorized person wait")
	}
	h.Outcome = "complete"
	h.Blocker = "none"
	h.DependencyRefs = nil
	h.RemainingRefs = nil
	save(handoff, h)
	mutate(true, "handoff", handoff, worker)
	save(ack, map[string]any{"assignment": "worker", "assignmentRevision": 2, "handoffRevision": 3})
	mutate(true, "acknowledge", ack, worker)
	completionRefused(t, f, coord, completionInput(t, coord))
	// Corrupt private files remain unavailable even when their summary would
	// otherwise look actionable. Each edit starts from the same valid history.
	file := filepath.Join(coord.Loop.StateDir, control.AssignmentName)
	original, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		corrupt func(*control.AssignmentRecord)
	}{
		{"older reader version", func(r *control.AssignmentRecord) { r.Version = 2 }},
		{"aggregate promoted", func(r *control.AssignmentRecord) { r.Revisions[1].Inventory.Coverage = "observed_direct_children" }},
		{"unavailable with identity", func(r *control.AssignmentRecord) { r.Revisions[1].Inventory.Domains.Selected.State = "unavailable" }},
		{"invented authority", func(r *control.AssignmentRecord) { r.Revisions[1].Rows[1].Spec.Session.ExecutionOwner = "coordinator" }},
		{"unknown backend", func(r *control.AssignmentRecord) { r.Revisions[1].Rows[1].Spec.Session.Backend = "acp_v2" }},
		{"unobserved first binding", func(r *control.AssignmentRecord) { r.Revisions[1].Inventory.Domains.Selected = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var r control.AssignmentRecord
			if err := json.Unmarshal(original, &r); err != nil {
				t.Fatal(err)
			}
			tc.corrupt(&r)
			save(file, r)
			if got, err := control.LoadAssignments(coord.Loop.StateDir); err == nil || got != nil {
				t.Fatal("corrupt history accepted")
			}
		})
	}
	write(t, file, string(original), 0600)

}

func TestPortableAssignmentRunnerEvidence(t *testing.T) {
	cfg, target := portableRunnerFixture(t)
	alias := filepath.Join(t.TempDir(), "selected.yaml")
	if err := os.Symlink(cfg, alias); err != nil {
		t.Fatal(err)
	}
	first := assignmentRunner(alias)
	if first.Session == nil {
		t.Fatal("missing fixture evidence")
	}
	// Retarget a config alias to identical bytes. Selection and provider session
	// stay the same, while the canonical configuration identity has changed.
	raw, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	replacement := filepath.Join(t.TempDir(), "another.yaml")
	write(t, replacement, string(raw), 0600)
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(replacement, alias); err != nil {
		t.Fatal(err)
	}
	next := assignmentRunner(alias)
	if next.Lane != first.Lane || next.Session == nil || next.Session.Reference != first.Session.Reference || next.Session.Evidence == first.Session.Evidence {
		t.Fatal("canonical retarget adopted old evidence")
	}
	// An absent target-level session is possible immediately after the prompt
	// reservation. Inspect consumes the matching checkpoint without repairing it.
	saved := filepath.Join(target, "acp-session.json")
	if err := os.Remove(saved); err != nil {
		t.Fatal(err)
	}
	if got := assignmentRunner(alias); !reflect.DeepEqual(got, next) {
		t.Fatal("lost checkpoint", got)
	}
	if _, err := os.Stat(saved); !os.IsNotExist(err) {
		t.Fatal("inspection published a session")
	}
	turn := strings.Repeat("a", 64)
	edits := []struct{ name, path, value string }{
		{"saved session mismatch", saved, `{"version":1,"sessionId":"other"}`},
		{"wrong worker", filepath.Join(target, "run.json"), `{"stopKey":"other"}`},
		{"duplicate key", filepath.Join(target, "run.json"), `{"stopKey":"different","stopKey":"` + strings.Repeat("c", 64) + `","startedAt":"2030-01-01T00:00:00Z","liveness":"lock"}`},
		{"oversize", filepath.Join(target, "run.json"), strings.Repeat(" ", 8192)},
		{"wrong reservation turn", filepath.Join(target, "acp-turns", turn, "acp-prompt-reserved.json"), `{"version":1,"turn":"other","sessionId":"example-session"}`},
		{"contradictory result", filepath.Join(target, "acp-turns", turn, "acp-outcome.json"), `{"version":1,"turn":"` + turn + `","sessionId":"example-session","returned":true,"needsUser":false,"failed":true}`},
	}
	for _, edit := range edits {
		t.Run(edit.name, func(t *testing.T) {
			original, err := os.ReadFile(edit.path)
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			write(t, edit.path, edit.value, 0600)
			if got := assignmentRunner(alias); got.State != "unavailable" || got.Session != nil || got.Lane != first.Lane {
				t.Fatal("mismatch established a binding", got)
			}
			if original != nil {
				write(t, edit.path, string(original), 0600)
			} else if err := os.Remove(edit.path); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHistoricalPermissionStatus(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	path, target := portableRunnerFixture(t)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	history := func(want string) {
		t.Helper()
		if got := historicalPermission(cfg, ""); got != want {
			t.Fatalf("permissionHistory = %q, want %q", got, want)
		}
	}
	history("")
	turn := strings.Repeat("a", 64)
	td := filepath.Join(target, "acp-turns", turn)
	reserved := filepath.Join(td, "acp-prompt-reserved.json")
	data, err := os.ReadFile(reserved)
	if err != nil {
		t.Fatal(err)
	}
	needs := filepath.Join(td, "acp-needs-user.json")
	write(t, needs, string(data), 0600)
	history("permission_observed")
	if got := historicalPermission(cfg, "different-session"); got != "unavailable" {
		t.Fatal("earlier displayed session accepted")
	}
	for _, arg := range [][]string{{"status", "-c", path}, {"status", "-c", path, "--json"}} {
		var out, stderr bytes.Buffer
		if code := run(context.Background(), arg, &out, &stderr); code != 0 {
			t.Fatal(code, stderr.String())
		}
		if len(arg) == 3 {
			if !strings.Contains(out.String(), permissionHistoryText("permission_observed")) {
				t.Fatal("CLI explanation missing")
			}
		} else {
			var j statusOut
			if json.Unmarshal(out.Bytes(), &j) != nil || j.TargetSession == nil || j.TargetSession.PermissionHistory != "permission_observed" {
				t.Fatal("CLI JSON history missing")
			}
		}
	}
	now := time.Now()
	// Exercise the status acquisition used by both CLI and panel, with a fictional daemon query.
	st, err := readStatusWithOptions(context.Background(), cfg, now, time.Minute, func(context.Context, string, string, bool) daemonStatus { return daemonStatus{} }, statusReadOptions{skipDelivery: true})
	if err != nil || st.TargetSession == nil || st.TargetSession.PermissionHistory != "permission_observed" {
		t.Fatal("missing historical status", err)
	}
	st.TargetSession.Message = "private-permission-canary"
	l, _ := projectDockLoop(dockInput{Status: &st}, now, time.Minute, false)
	raw, err := json.Marshal(l)
	if err != nil || l.PermissionHistory != "permission_observed" || strings.Contains(string(raw), "private-permission-canary") {
		t.Fatal("panel lost history or exposed session detail")
	}
	write(t, filepath.Join(td, "acp-hold-adopted.json"), string(data), 0600)
	history("permission_observed")
	if err := os.Rename(reserved, reserved+".saved"); err != nil {
		t.Fatal(err)
	}
	history("unavailable")
	if err := os.Symlink(reserved+".saved", reserved); err != nil {
		t.Fatal(err)
	}
	history("unavailable")
	portableTurnFixture(t, target, "b") // Same session, different turn; historical permission belongs to the earlier turn.
	history("")
	write(t, filepath.Join(cfg.Loop.StateDir, "state.json"), `{"activeTarget":"fallback"}`, 0600)
	history("unavailable")
}
