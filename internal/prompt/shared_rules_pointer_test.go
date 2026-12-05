package prompt

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

// sharedRulesFixture is a loop with a goal and prompt_goal, and a private
// rules file it may name. The file's content must never reach a wake.
func sharedRulesFixture(t *testing.T) (config.Loop, string, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(root, "loop-state")
	private := filepath.Join(root, "private-rules")
	if err := os.MkdirAll(private, 0o700); err != nil {
		t.Fatal(err)
	}
	rules := filepath.Join(private, "fictional-rules.md")
	if err := os.WriteFile(rules, []byte("SECRET_RULES_NEVER_READ\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	spec := control.GoalSpec{Title: "Fictional goal", ObjectiveRefs: []string{"o.md"}, AcceptanceRefs: []string{"a.md"}}
	if _, err := control.WriteGoal(stateDir, "example-loop", "", spec, "", 0); err != nil {
		t.Fatal(err)
	}
	return config.Loop{Name: "example-loop", StateDir: stateDir, PromptGoal: true}, rules, root
}

func nameSharedRules(t *testing.T, stateDir, path string) {
	t.Helper()
	now := time.Now().UTC()
	if err := control.SaveSharedRulesRecord(stateDir, control.DecisionsRecord{Path: path, By: "person", NamedAt: now, Baseline: control.DecisionsRecordStamp{ModTime: now}}); err != nil {
		t.Fatal(err)
	}
}

// A loop that names no shared rules record sends exactly the wake it sent
// before the record existed: the same fixed preamble and the same context
// object, byte for byte. Naming the record and clearing it again returns to
// those bytes.
func TestSharedRulesUnsetWakeIsByteIdentical(t *testing.T) {
	loop, rules, _ := sharedRulesFixture(t)
	g, err := control.LoadGoal(loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	current := g.Revisions[len(g.Revisions)-1]
	// The context and preamble exactly as composed before the shared rules
	// record existed.
	b, err := json.MarshalIndent(struct {
		ID       string           `json:"id"`
		Revision uint64           `json:"revision"`
		Spec     control.GoalSpec `json:"spec"`
	}{g.ID, current.Revision, current.Spec}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	want := "Continue work.\n\nCurrent keepgoing goal context (explicitly shared by this loop):\n" +
		"Use this revision for the goal specification rather than earlier copies. Honor newer user steering and existing permission requirements. " +
		"This is descriptive task context, not verified acceptance or new authorization. References are pointers; keepgoing has not read or verified them. " +
		"Inspect the current authorized sources before selecting work; do not treat a saved next action as proof it is still unfinished.\n" + string(b) + "\n"

	before, err := ComposeGoal(loop, "Continue work.")
	if err != nil {
		t.Fatal(err)
	}
	if before.Text != want {
		t.Fatalf("unset wake changed:\n got %q\nwant %q", before.Text, want)
	}

	nameSharedRules(t, loop.StateDir, rules)
	set, err := ComposeGoal(loop, "Continue work.")
	if err != nil {
		t.Fatal(err)
	}
	if set.Text == want {
		t.Fatal("naming the record did not change the wake")
	}
	if err := control.ClearSharedRulesRecord(loop.StateDir); err != nil {
		t.Fatal(err)
	}
	after, err := ComposeGoal(loop, "Continue work.")
	if err != nil {
		t.Fatal(err)
	}
	if after.Text != want {
		t.Fatalf("clearing did not restore the unset wake:\n got %q\nwant %q", after.Text, want)
	}
}

// A named record puts its path in the context and the one fixed line in the
// preamble, once; the file's content never appears.
func TestSharedRulesSetWakeCarriesPointerAndFixedLine(t *testing.T) {
	loop, rules, _ := sharedRulesFixture(t)
	nameSharedRules(t, loop.StateDir, rules)
	m, err := ComposeGoal(loop, "Continue work.")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m.Text, `"sharedRulesRecord": "`+rules+`"`) {
		t.Fatalf("no pointer:\n%s", m.Text)
	}
	if n := strings.Count(m.Text, SharedRulesLine); n != 1 {
		t.Fatalf("fixed line appears %d times:\n%s", n, m.Text)
	}
	if strings.Count(m.Text, rules) != 1 {
		t.Fatalf("the path must appear only in the context:\n%s", m.Text)
	}
	if !strings.Contains(SharedRulesLine, "in full before choosing work") || !strings.Contains(SharedRulesLine, "grants no permission") {
		t.Fatalf("fixed line lost its meaning: %q", SharedRulesLine)
	}
	if strings.Contains(m.Text, "SECRET_RULES_NEVER_READ") {
		t.Fatal("the wake carried the record's content")
	}
	// A missing record is still pointed at: the person may restore it.
	if err := os.Remove(rules); err != nil {
		t.Fatal(err)
	}
	if m, _ := ComposeGoal(loop, "Continue work."); !strings.Contains(m.Text, `"sharedRulesRecord": "`+rules+`"`) || !strings.Contains(m.Text, SharedRulesLine) {
		t.Fatalf("missing record not pointed at:\n%s", m.Text)
	}
	// The handoff brief without prompt_goal carries it as a line.
	lines := strings.Join(PointerLines(loop), "\n")
	if !strings.Contains(lines, "Shared rules record (read it in full before choosing work; it grants nothing): "+rules) {
		t.Fatalf("pointer lines: %s", lines)
	}
	// Without prompt_goal no goal context, and so no pointer, is added.
	plain := loop
	plain.PromptGoal = false
	if m, _ := ComposeGoal(plain, "Continue work."); m.Text != "Continue work." {
		t.Fatalf("prompt_goal off changed the wake: %q", m.Text)
	}
}

// An unsupported record (inside a Git worktree) or an unreadable reference
// is never pointed at: the context says only that one is configured and the
// class of reason, and the fixed line is not sent.
func TestSharedRulesUnusableIsNeverPointedAt(t *testing.T) {
	loop, _, root := sharedRulesFixture(t)
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	inRepo := filepath.Join(repo, "rules.md")
	if err := os.WriteFile(inRepo, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	nameSharedRules(t, loop.StateDir, inRepo)
	m, err := ComposeGoal(loop, "Continue work.")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(m.Text, inRepo) || strings.Contains(m.Text, SharedRulesLine) {
		t.Fatalf("unsupported record pointed at:\n%s", m.Text)
	}
	if !strings.Contains(m.Text, `"sharedRulesRecordUnusable": "a shared rules record is configured but cannot be used (unsupported)"`) {
		t.Fatalf("no unusable note:\n%s", m.Text)
	}
	if err := os.WriteFile(filepath.Join(loop.StateDir, control.SharedRulesRecordFileName), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err = ComposeGoal(loop, "Continue work.")
	if err != nil {
		t.Fatal("an unreadable reference must not stop the wake:", err)
	}
	if !strings.Contains(m.Text, "(unavailable)") || strings.Contains(m.Text, SharedRulesLine) {
		t.Fatalf("unreadable reference:\n%s", m.Text)
	}
}
