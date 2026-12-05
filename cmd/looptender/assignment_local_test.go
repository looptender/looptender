//go:build darwin || linux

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

// localCoordinator is a fictional non-BB (Antigravity, ACP-shaped)
// coordinator whose runtime carries a tagged local claim. No provider,
// worker or BB thread is involved.
type localCoordinator struct {
	cfg, runtime, inc string
}

func localCoordinatorFixture(t *testing.T) localCoordinator {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := localCoordinator{cfg: filepath.Join(root, "coordinator.yaml"), runtime: filepath.Join(root, "coordinator runtime"), inc: strings.Repeat("1", 32)}
	if err := os.Mkdir(c.runtime, 0700); err != nil {
		t.Fatal(err)
	}
	write(t, c.cfg, "version: 1\nloop:\n  name: example-coordinator\n  assignment_lifecycle: true\n  adapter: antigravity\n  antigravity:\n    workdir: "+root+"\n  state_dir: "+c.runtime+"\n  prompt: Fictional coordination.\n", 0600)
	write(t, filepath.Join(c.runtime, "control.lock"), "", 0600)
	c.claim(t, 4, c.inc)
	return c
}

// claim writes the tagged local claim, as a future enrollment would.
func (c localCoordinator) claim(t *testing.T, generation uint64, inc string) {
	t.Helper()
	cfg, err := config.Load(c.cfg)
	if err != nil {
		t.Fatal(err)
	}
	owner := control.LocalOwner{Kind: "local", Principal: "example-coordinator", Incarnation: inc, Generation: generation, EnrollmentRef: "example:enrollment", Coordinator: control.LocalCoordinator{SelectedConfig: c.cfg, CanonicalConfig: c.cfg, Runtime: c.runtime, Target: "primary", Sources: cfg.SourcesDigest()}}
	payload := map[string]any{"enabled": false, "paused": false, "stop": false, "awaitingUser": false, "ownership": owner, "updatedAt": time.Now().UTC()}
	raw, err := json.Marshal([]any{control.LocalControlTag, payload})
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(c.runtime, control.FileName), string(raw), 0600)
}

func (c localCoordinator) run(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errs bytes.Buffer
	code := run(context.Background(), append(append([]string{args[0], args[1]}, "-c", c.cfg), args[2:]...), &out, &errs)
	return code, out.String(), errs.String()
}

func (c localCoordinator) record(t *testing.T) *control.AssignmentRecord {
	t.Helper()
	r, err := control.LoadAssignments(c.runtime)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func saveJSON(t *testing.T, path string, x any) {
	t.Helper()
	raw, err := json.Marshal(x)
	if err != nil {
		t.Fatal(err)
	}
	write(t, path, string(raw), 0600)
}

func TestLocalClaimAssignmentJourney(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	c := localCoordinatorFixture(t)
	worker, _ := portableRunnerFixture(t)
	wrong := strings.Repeat("2", 32)

	goal := filepath.Join(t.TempDir(), "goal.json")
	write(t, goal, `{"title":"Fictional objective","objectiveRefs":["example:objective"],"acceptanceRefs":["example:acceptance"]}`, 0600)
	if code, _, _ := c.run(t, "goal", "create", "--file", goal); code != exitUsage {
		t.Fatal("goal create without the claim incarnation", code)
	}
	if code, _, _ := c.run(t, "goal", "create", "--file", goal, "--owner-incarnation", wrong); code != exitFailed {
		t.Fatal("goal create with another incarnation", code)
	}
	if g, _ := control.LoadGoal(c.runtime); g != nil {
		t.Fatal("refused goal create saved a goal")
	}
	if code, _, e := c.run(t, "goal", "create", "--file", goal, "--owner-incarnation", c.inc); code != exitOK {
		t.Fatal("goal create under the local claim", e)
	}

	if code, _, _ := c.run(t, "assignment", "inventory", "--runner-config", worker, "--json"); code != exitUsage {
		t.Fatal("inventory without the claim incarnation", code)
	}
	code, out, e := c.run(t, "assignment", "inventory", "--runner-config", worker, "--owner-incarnation", c.inc, "--json")
	var inv control.AssignmentInventory
	if code != exitFailed || json.Unmarshal([]byte(out), &inv) != nil || inv.Coverage != "partial" || inv.Domains == nil || inv.Domains.BB != "partial" || len(inv.Lanes) != 0 || inv.Domains.Selected == nil || inv.Domains.Selected.State != "observed" {
		t.Fatalf("local inventory: code=%d out=%s err=%s", code, out, e)
	}
	spec := control.AssignmentSpec{ID: "worker", Lane: inv.Domains.Selected.Lane, Session: inv.Domains.Selected.Session, ScopeRefs: []string{"example:scope"}, AuthorizationRefs: []string{"example:authorization"}}
	plan := filepath.Join(t.TempDir(), "plan.json")
	saveJSON(t, plan, map[string]any{"assignments": []control.AssignmentSpec{spec}})

	// Failing controls before any record exists: a BB caller, another
	// incarnation, and a claim for another configuration spelling.
	t.Setenv("BB_THREAD_ID", "thr_example_owner")
	if code, _, _ := c.run(t, "assignment", "review", "--file", plan, "--runner-config", worker, "--owner-incarnation", c.inc); code != exitUsage {
		t.Fatal("BB caller wrote for a local claim", code)
	}
	t.Setenv("BB_THREAD_ID", "")
	if code, _, _ := c.run(t, "assignment", "review", "--file", plan, "--runner-config", worker, "--owner-incarnation", wrong); code != exitFailed {
		t.Fatal("review with another incarnation", code)
	}
	if c.record(t) != nil {
		t.Fatal("refused review saved a record")
	}
	if code, _, e := c.run(t, "assignment", "review", "--file", plan, "--runner-config", worker, "--owner-incarnation", c.inc); code != exitOK {
		t.Fatal("local review", e)
	}
	r := c.record(t)
	b := r.Revisions[0].Binding
	if r.Version != 4 || !b.Local() || b.Owner != "" || b.Coordinator != "" || b.LocalIncarnation != c.inc || b.Generation != 4 {
		t.Fatalf("local binding: version=%d %+v", r.Version, b)
	}

	mutate := func(wantOK bool, inc, cmd, path string) {
		t.Helper()
		before := c.record(t)
		code, out, e := c.run(t, "assignment", cmd, "--file", path, "--runner-config", worker, "--owner-incarnation", inc, "--id", before.ID, "--revision", strconv.Itoa(len(before.Revisions)))
		if (code == exitOK) != wantOK {
			t.Fatalf("%s code=%d out=%s err=%s", cmd, code, out, e)
		}
		if !wantOK && !reflect.DeepEqual(before, c.record(t)) {
			t.Fatal("refusal changed history")
		}
	}
	handoff := filepath.Join(t.TempDir(), "handoff.json")
	ack := filepath.Join(t.TempDir(), "ack.json")
	h := control.AssignmentHandoff{Assignment: "worker", AssignmentRevision: 1, DeclaredBy: spec.Lane, DeclaredAt: time.Now().UTC(), Outcome: "unfinished", Availability: "available", Blocker: "none", EvidenceRefs: []string{"example:review"}, RemainingRefs: []string{"example:fix"}, NextOwner: "coordinator"}
	saveJSON(t, handoff, h)
	saveJSON(t, ack, map[string]any{"assignment": "worker", "assignmentRevision": 1, "handoffRevision": 1})
	mutate(true, c.inc, "handoff", handoff)
	mutate(false, wrong, "acknowledge", ack)
	mutate(true, c.inc, "acknowledge", ack)
	mutate(true, c.inc, "handoff", handoff)

	// A later generation of the same claim invalidates the pending import:
	// acknowledgement is refused until an explicit review rebinds the row.
	c.claim(t, 5, c.inc)
	saveJSON(t, ack, map[string]any{"assignment": "worker", "assignmentRevision": 1, "handoffRevision": 2})
	mutate(false, c.inc, "acknowledge", ack)
	mutate(true, c.inc, "review", plan)
	last := c.record(t).Revisions[len(c.record(t).Revisions)-1]
	if last.Binding.Generation != 5 || last.Rows[0].Revision != 2 || last.Rows[0].Handoff != nil {
		t.Fatalf("generation rebind kept old evidence: %+v", last)
	}

	// Re-enrollment with a new incarnation: the old one no longer writes.
	c.claim(t, 1, wrong)
	mutate(false, c.inc, "review", plan)
	mutate(true, wrong, "review", plan)

	// A stale binding is refused under the control lock, not only by the
	// command's earlier read.
	cur := c.record(t)
	// Same claim incarnation, other generation: only the generation differs.
	stale := cur.Revisions[len(cur.Revisions)-1].Binding
	stale.Generation++
	// The change is a valid rebind, so only the owner check can refuse it.
	rebind := func(next *control.AssignmentRevision) error {
		for i := range next.Rows {
			next.Rows[i] = control.AssignmentRow{Spec: next.Rows[i].Spec, Revision: next.Rows[i].Revision + 1}
		}
		return nil
	}
	if _, err := control.WriteAssignments(c.runtime, "", stale, cur.ID, uint64(len(cur.Revisions)), rebind); err == nil {
		t.Fatal("stale local binding accepted at write")
	}
	if _, err := control.WriteAssignments(c.runtime, "thr_example_owner", cur.Revisions[len(cur.Revisions)-1].Binding, cur.ID, uint64(len(cur.Revisions)), func(*control.AssignmentRevision) error { return nil }); err == nil {
		t.Fatal("BB caller accepted for a local binding at write")
	}
	if !reflect.DeepEqual(cur, c.record(t)) {
		t.Fatal("refused writes changed history")
	}

	// A changed configuration no longer matches the claim's source digest.
	raw, _ := os.ReadFile(c.cfg)
	write(t, c.cfg, string(raw)+"# fictional edit\n", 0600)
	mutate(false, wrong, "review", plan)

	// Readers that do not know version 4 refuse it rather than rewrite it,
	// and a local binding never passes as version 3.
	path := filepath.Join(c.runtime, control.AssignmentName)
	v4, _ := os.ReadFile(path)
	write(t, path, strings.Replace(string(v4), `"version": 4`, `"version": 3`, 1), 0600)
	if _, err := control.LoadAssignments(c.runtime); err == nil {
		t.Fatal("local binding accepted as version 3")
	}
	// A version 4 record whose bindings name BB threads is refused too.
	var mixed control.AssignmentRecord
	if err := json.Unmarshal(v4, &mixed); err != nil {
		t.Fatal(err)
	}
	for i := range mixed.Revisions {
		b := &mixed.Revisions[i].Binding
		b.LocalPrincipal, b.LocalIncarnation, b.Owner, b.Coordinator = "", "", "thr_example_owner", "thr_example_owner"
	}
	saveJSON(t, path, mixed)
	if _, err := control.LoadAssignments(c.runtime); err == nil {
		t.Fatal("BB bindings accepted as version 4")
	}
	write(t, path, string(v4), 0600)
	if _, err := control.LoadAssignments(c.runtime); err != nil {
		t.Fatal("restored version 4 record unreadable", err)
	}
}

func TestBBAssignmentKeepsItsFormatBesideLocalClaims(t *testing.T) {
	f, cfg, plan := completionFixture(t, true)
	if code, _, _ := f.run("assignment", "review", "--file", plan, "--owner-incarnation", strings.Repeat("1", 32)); code != exitUsage {
		t.Fatal("claim incarnation accepted for a BB-owned loop", code)
	}
	if code, _, _ := f.run("goal", "show", "--owner-incarnation", strings.Repeat("1", 32)); code != exitUsage {
		t.Fatal("claim incarnation accepted for goal show", code)
	}
	if o, err := control.LoadLocalOwner(cfg.Loop.StateDir); err != nil || o != nil {
		t.Fatal("BB control read as a local claim", o, err)
	}
	r, err := control.LoadAssignments(cfg.Loop.StateDir)
	if err != nil || r == nil || r.Version != 1 || r.Revisions[0].Binding.Local() {
		t.Fatal("BB record format changed", r, err)
	}
	path := filepath.Join(cfg.Loop.StateDir, control.AssignmentName)
	raw, _ := os.ReadFile(path)
	if bytes.Contains(raw, []byte("localPrincipal")) || bytes.Contains(raw, []byte("localIncarnation")) {
		t.Fatal("BB binding serialised local fields")
	}
	// A BB-owned record cannot be relabelled as version 4.
	write(t, path, strings.Replace(string(raw), `"version": 1`, `"version": 4`, 1), 0600)
	if _, err := control.LoadAssignments(cfg.Loop.StateDir); err == nil {
		t.Fatal("BB binding accepted as version 4")
	}
}
