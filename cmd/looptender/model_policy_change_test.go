//go:build unix

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

// insertPolicy puts a loop.model_policy section, indented as a loop key,
// at the top of the loop mapping, as a person editing the file would.
func insertPolicy(t *testing.T, path, section string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?m)^loop:\n`)
	if !re.Match(raw) {
		t.Fatalf("no loop mapping in %s", raw)
	}
	// Match the file's indentation: the section is written with two spaces
	// a level, and init writes four.
	at := re.FindIndex(raw)[1]
	unit := len(raw[at:]) - len(strings.TrimLeft(string(raw[at:]), " "))
	var b strings.Builder
	for _, line := range strings.SplitAfter(section, "\n") {
		trimmed := strings.TrimLeft(line, " ")
		b.WriteString(strings.Repeat(" ", (len(line)-len(trimmed))/2*unit) + trimmed)
	}
	out := re.ReplaceAllLiteral(raw, []byte("loop:\n"+b.String()))
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(path); err != nil {
		t.Fatal(err)
	}
}

// init with --model-policy writes the section and refuses, before writing
// anything, a first route or a new-conversation fallback the policy does
// not allow. A model that is not stated cannot be compared and is let
// through, as status and doctor report it.
func TestInitModelPolicy(t *testing.T) {
	f := newSetupFixture(t)
	policy := filepath.Join(f.root, "policy.yaml")
	write(t, policy, "label: example-policy-2030-02\nloop:\n  - {provider: codex, model: example-model-large}\n  - {provider: claude-code, model: example-claude-large, effort: [high]}\n", 0o600)

	code, _, errs := f.run(t, append(f.args(), "--model-policy", policy, "--model", "example-model-small"), "")
	if code == exitOK || !strings.Contains(errs, "primary would run codex, model example-model-small, effort not stated, which loop.model_policy.loop does not allow; it allows codex model example-model-large (any effort); claude-code model example-claude-large (effort high).") ||
		!strings.Contains(errs, "edit loop.model_policy first") {
		t.Fatalf("outside first route: %d %s", code, errs)
	}
	if _, err := os.Lstat(f.destination); !os.IsNotExist(err) {
		t.Fatal("a refused setup wrote its directory")
	}

	// A new conversation that would take over on a usage limit.
	for _, tc := range []struct {
		model, reasoning string
		ok               bool
	}{{"example-claude-small", "high", false}, {"example-claude-large", "low", false}, {"example-claude-large", "high", true}} {
		args := append(f.args(), "--agent", "bb", "--thread", "thr_example", "--provider", "codex", "--model-policy", policy, "--dry-run",
			"--new-thread-provider", "claude-code", "--new-thread-model", tc.model, "--new-thread-reasoning", tc.reasoning)
		code, _, errs := f.run(t, args, "")
		if (code == exitOK) != tc.ok || (!tc.ok && !strings.Contains(errs, "would run claude-code, model "+tc.model+", effort "+tc.reasoning+", which loop.model_policy.loop does not allow")) {
			t.Fatalf("new conversation %s %s: %d %s", tc.model, tc.reasoning, code, errs)
		}
	}

	if code, _, errs := f.run(t, append(f.args(), "--model-policy", policy, "--model", "example-model-large"), ""); code != exitOK {
		t.Fatalf("inside: %d %s", code, errs)
	}
	cfg, err := config.Load(filepath.Join(f.destination, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	p := cfg.Loop.ModelPolicy
	if p == nil || p.Label != "example-policy-2030-02" || len(p.Loop) != 2 || len(p.Lanes) != 0 || cfg.Loop.Codex.Model != "example-model-large" {
		t.Fatalf("written policy: %+v", p)
	}
}

func TestInitModelPolicyFileRefusals(t *testing.T) {
	f := newSetupFixture(t)
	for name, content := range map[string]string{
		"unknown key": "loop:\n  - {provider: codex, model: example-model-large}\nlanez: []\n",
		"empty":       "label: example-policy\n",
		"bad effort":  "loop:\n  - {provider: codex, model: example-model-large, effort: [High]}\n",
	} {
		policy := filepath.Join(f.root, "policy.yaml")
		write(t, policy, content, 0o600)
		if code, _, errs := f.run(t, append(f.args(), "--model-policy", policy), ""); code == exitOK {
			t.Fatalf("%s accepted: %s", name, errs)
		}
		if _, err := os.Lstat(f.destination); !os.IsNotExist(err) {
			t.Fatalf("%s wrote the setup directory", name)
		}
	}
	if code, _, _ := f.run(t, append(f.args(), "--model-policy", filepath.Join(f.root, "missing.yaml")), ""); code == exitOK {
		t.Fatal("a missing policy file was accepted")
	}
}

// The control: a loop whose first route is already outside its policy is
// left there. Adding a fallback the policy allows is accepted and moves
// nothing; adding one it does not allow is refused and writes nothing.
func TestFallbacksAddModelPolicy(t *testing.T) {
	f := newAddFixture(t, "--model", "example-model-old")
	insertPolicy(t, f.cfg, "  model_policy:\n    loop:\n      - {provider: claude-code, model: example-model-inside}\n")
	before := f.files(t)

	add := func(model string) (int, string) {
		code, _, errs := f.add(t, "", "--non-interactive", "--agent", "claude", "--account-dir", f.account("claude-b"), "--group", "pool-b", "--model", model)
		return code, errs
	}
	code, errs := add("example-model-outside")
	if code == exitOK || !strings.Contains(errs, "claude-pool-b would run claude-code, model example-model-outside, effort not stated, which loop.model_policy.loop does not allow; it allows claude-code model example-model-inside (any effort).") {
		t.Fatalf("outside: %d %s", code, errs)
	}
	if strings.Contains(errs, "primary") {
		t.Fatalf("the refusal blamed the existing first route: %s", errs)
	}
	if f.files(t) != before {
		t.Fatal("a refused fallback changed files")
	}

	if code, errs := add("example-model-inside"); code != exitOK {
		t.Fatalf("inside: %d %s", code, errs)
	}
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]config.PolicyVerdict{}
	for _, r := range cfg.ModelPolicyRoutes() {
		got[r.ID] = r.Verdict
	}
	want := map[string]config.PolicyVerdict{"primary": config.PolicyOutside, "claude-pool-b": config.PolicyInside}
	if cfg.Loop.Codex.Model != "example-model-old" || !reflect.DeepEqual(got, want) {
		t.Fatalf("first route %q, verdicts %v", cfg.Loop.Codex.Model, got)
	}
}

// replace-children refuses successor lanes outside loop.model_policy.lanes,
// creating none; inside it, they are created as before.
func TestTransferReplaceChildrenModelPolicy(t *testing.T) {
	m := newFakeMaker(3, 2)
	path, _ := replaceFixture(t, m)
	raw, _ := os.ReadFile(path)
	write(t, path, string(raw)+"  model_policy:\n    lanes:\n      - {provider: codex, model: example-small-model, effort: [low]}\n", 0o600)
	for _, args := range [][]string{{"--model", "example-large-model"}, {"--model", "example-small-model", "--reasoning", "medium"}, {"--model", "example-large-model", "--dry-run"}} {
		code, _, errs := runReplace(t, path, args...)
		if code != exitFailed || len(m.spawned) != 0 || !strings.Contains(errs, "successor lanes of the loop would run codex, model "+args[1]) || !strings.Contains(errs, "loop.model_policy.lanes does not allow") {
			t.Fatalf("%v: %d %s", args, code, errs)
		}
	}
	if code, _, errs := runReplace(t, path, "--dry-run"); code != exitOK || len(m.spawned) != 0 {
		t.Fatalf("a preview naming no model: %d %s", code, errs)
	}
	if code, _, errs := runReplace(t, path, "--model", "example-small-model", "--reasoning", "low"); code != exitOK || len(m.spawned) != 2 {
		t.Fatalf("inside: %d %s", code, errs)
	}
}

// A provider change is refused, before anything is written, when the
// destination model and effort are outside loop.model_policy.loop; the
// preview says so.
func TestTransferProviderModelPolicy(t *testing.T) {
	path, dir := crossProviderFixture(t)
	raw, _ := os.ReadFile(path)
	write(t, path, string(raw)+"  model_policy:\n    loop:\n      - {provider: codex, model: example-codex-large, effort: [high]}\n", 0o600)
	flags := func(model, reasoning string) []string {
		return []string{"--allow-provider-change", "--provider", "codex", "--quota-group", "example-codex", "--model=" + model, "--reasoning=" + reasoning}
	}

	code, r, _ := runTransfer(t, path, crossProviderRunner(t, nil), flags("example-codex-small", "high")...)
	if code == exitOK || r.Compatibility != "blocked" || !hasCheck(r.Checks, "model_policy", "error") {
		t.Fatalf("preview outside: %d %+v", code, r.Checks)
	}
	if code, r, _ := runTransfer(t, path, crossProviderRunner(t, nil), flags("example-codex-large", "high")...); code != exitOK || !hasCheck(r.Checks, "model_policy", "ok") {
		t.Fatalf("preview inside: %d %+v", code, r.Checks)
	}

	before := transferFiles(t, filepath.Dir(path))
	args := append([]string{"apply", "--from", "thr_source", "--thread", "thr_destination"}, flags("example-codex-large", "low")...)
	code, out := callProviderTransfer(t, path, crossProviderRunner(t, nil), nil, args...)
	if code == exitOK || !strings.Contains(out, "the loop after the move would run codex, model example-codex-large, effort low, which loop.model_policy.loop does not allow") {
		t.Fatalf("apply outside: %d %s", code, out)
	}
	after := transferFiles(t, filepath.Dir(path))
	delete(before, filepath.Join(dir, "tick.lock"))
	delete(after, filepath.Join(dir, "tick.lock"))
	if !reflect.DeepEqual(before, after) {
		t.Fatal("a refused move changed files")
	}

	args = append([]string{"apply", "--from", "thr_source", "--thread", "thr_destination"}, flags("example-codex-large", "high")...)
	if code, out := callProviderTransfer(t, path, crossProviderRunner(t, nil), nil, args...); code != exitOK {
		t.Fatalf("apply inside: %d %s", code, out)
	}
	cfg, err := config.Load(path)
	if err != nil || cfg.Loop.Provider != "codex" || cfg.Loop.BB.Model != "example-codex-large" || cfg.Loop.ModelPolicy == nil {
		t.Fatalf("after the move: %v %+v", err, cfg.Loop)
	}
}

func hasCheck(checks []doctorCheck, id, status string) bool {
	for _, c := range checks {
		if c.ID == id && c.Status == status {
			return true
		}
	}
	return false
}

// The control on a running loop: its first route is outside the policy. A
// check leaves it on that route and changes no configuration; status keeps
// reporting it outside.
func TestModelPolicyLoopOutsideIsNotMoved(t *testing.T) {
	f := newFixture(t)
	raw, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(raw), "bb: {thread: thr_primary, cli: ", "bb: {thread: thr_primary, model: example-old-model, reasoning: low, cli: ", 1)
	write(t, f.cfg, edited+fixturePolicy, 0o600)
	if code, _, errs := f.run("validate"); code != exitOK {
		t.Fatal(errs)
	}
	if code, _, errs := f.run("enable"); code != exitOK {
		t.Fatal(errs)
	}
	cfgBefore, _ := os.ReadFile(f.cfg)
	fbBefore, _ := os.ReadFile(filepath.Join(f.dir, "fallbacks.yaml"))
	f.tick()
	f.tick()
	cfg, _ := config.Load(f.cfg)
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil || st.Target() != state.Primary {
		t.Fatalf("target after checks: %v %q", err, st.Target())
	}
	cfgAfter, _ := os.ReadFile(f.cfg)
	fbAfter, _ := os.ReadFile(filepath.Join(f.dir, "fallbacks.yaml"))
	if string(cfgAfter) != string(cfgBefore) || string(fbAfter) != string(fbBefore) {
		t.Fatal("a check changed the configuration")
	}
	_, out, _ := f.run("status", "--json")
	var status statusOut
	if err := json.Unmarshal([]byte(out), &status); err != nil || status.ModelPolicy == nil {
		t.Fatalf("status: %v %s", err, out)
	}
	found := false
	for _, r := range status.ModelPolicy.Routes {
		if r.ID == "primary" && r.Role == config.PolicyRoleLoop {
			found = true
			if !r.Current || r.Verdict != "outside" {
				t.Fatalf("primary: %+v", r)
			}
		}
	}
	if !found {
		t.Fatalf("status has no primary route: %+v", status.ModelPolicy.Routes)
	}
}
