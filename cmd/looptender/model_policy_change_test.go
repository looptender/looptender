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

func TestInitSucceedsCarriesModelPolicy(t *testing.T) {
	f := newSetupFixture(t)
	t.Setenv(registryDirEnv, filepath.Join(f.root, "registry"))
	policy := filepath.Join(f.root, "policy.yaml")
	write(t, policy, "label: example-policy-2030-04\nloop:\n  - {provider: codex, model: example-model-large}\nlanes:\n  - {provider: codex, model: example-model-small, effort: [low]}\n", 0o600)
	if code, _, errs := f.run(t, append(f.args(), "--model-policy", policy, "--model", "example-model-large"), ""); code != exitOK {
		t.Fatalf("predecessor: %d %s", code, errs)
	}
	a := filepath.Join(f.destination, config.FileName)
	pred, err := config.Load(a)
	if err != nil {
		t.Fatal(err)
	}
	next := func(dir string, extra ...string) []string {
		return append([]string{"--non-interactive", "--name", "example-next", "--agent", "codex", "--project", f.project, "--directory", filepath.Join(f.root, "private", dir),
			"--task", "Continue the fictional example task.", "--succeeds", a}, extra...)
	}

	code, out, errs := f.run(t, next("b", "--model", "example-model-large", "--dry-run"), "")
	if code != exitOK || !strings.Contains(out, "Model policy: example-policy-2030-04, revision "+pred.Loop.ModelPolicy.Digest()+", carried over from loop example-loop.") {
		t.Fatalf("preview: %d %s %s", code, out, errs)
	}
	code, out, errs = f.run(t, next("b", "--model", "example-model-large", "--json"), "")
	var rep struct {
		ModelPolicy *initModelPolicyReport `json:"modelPolicy"`
	}
	if code != exitOK || json.Unmarshal([]byte(out), &rep) != nil || rep.ModelPolicy == nil ||
		*rep.ModelPolicy != (initModelPolicyReport{Label: "example-policy-2030-04", Revision: pred.Loop.ModelPolicy.Digest(), Source: "inherited", From: "example-loop"}) {
		t.Fatalf("carried: %d %s %s", code, out, errs)
	}
	b, err := config.Load(filepath.Join(f.root, "private", "b", config.FileName))
	if err != nil || b.Loop.ModelPolicy == nil || b.Loop.ModelPolicy.Digest() != pred.Loop.ModelPolicy.Digest() || !reflect.DeepEqual(b.Loop.ModelPolicy, pred.Loop.ModelPolicy) {
		t.Fatalf("carried policy: %v %+v", err, b)
	}

	code, _, errs = f.run(t, next("c", "--model", "example-model-other"), "")
	if code == exitOK || !strings.Contains(errs, "primary would run codex, model example-model-other") || !strings.Contains(errs, "carried over from loop example-loop; name another with --model-policy FILE, or decline it with --no-model-policy.") {
		t.Fatalf("outside carried: %d %s", code, errs)
	}
	if _, err := os.Lstat(filepath.Join(f.root, "private", "c")); !os.IsNotExist(err) {
		t.Fatal("a refused setup wrote its directory")
	}

	if code, _, errs := f.run(t, next("d", "--model", "example-model-other", "--no-model-policy"), ""); code != exitOK {
		t.Fatalf("declined: %d %s", code, errs)
	}
	if d, err := config.Load(filepath.Join(f.root, "private", "d", config.FileName)); err != nil || d.Loop.ModelPolicy != nil {
		t.Fatalf("declined policy: %v %+v", err, d)
	}

	other := filepath.Join(f.root, "other.yaml")
	write(t, other, "loop:\n  - {provider: codex, model: example-model-other}\n", 0o600)
	code, out, errs = f.run(t, next("e", "--model", "example-model-other", "--model-policy", other), "")
	if code != exitOK || strings.Contains(out, "carried over") {
		t.Fatalf("replaced: %d %s %s", code, out, errs)
	}
	if e, err := config.Load(filepath.Join(f.root, "private", "e", config.FileName)); err != nil || e.Loop.ModelPolicy == nil || e.Loop.ModelPolicy.Loop[0].Model != "example-model-other" {
		t.Fatalf("replaced policy: %v %+v", err, e)
	}

	if code, _, errs := f.run(t, append(f.args(), "--no-model-policy"), ""); code != exitUsage || !strings.Contains(errs, "--no-model-policy applies only with --succeeds") {
		t.Fatalf("no-model-policy alone: %d %s", code, errs)
	}
	if code, _, _ := f.run(t, next("f", "--no-model-policy", "--model-policy", other), ""); code != exitUsage {
		t.Fatalf("both: %d", code)
	}

	if code, out, errs := f.run(t, append([]string{"--non-interactive", "--name", "example-after", "--agent", "codex", "--project", f.project, "--directory", filepath.Join(f.root, "private", "g"),
		"--task", "Continue the fictional example task.", "--succeeds", filepath.Join(f.root, "private", "d", config.FileName)}, "--dry-run"), ""); code != exitOK || strings.Contains(out, "Model policy:") {
		t.Fatalf("no policy to carry: %d %s %s", code, out, errs)
	}
}

func TestInitWizardAsksForModelPolicy(t *testing.T) {
	f := newSetupFixture(t)
	policy := filepath.Join(f.root, "policy.yaml")
	write(t, policy, "label: example-policy-2030-05\nloop:\n  - {provider: codex, model: example-model-large}\n", 0o600)
	args := append(f.args(), "--non-interactive=false", "--with-goal=false", "--group", "codex", "--account-dir", f.root, "--routes", "own",
		"--wake-every", "1h", "--stall-after", "30m", "--backoff", "10m", "--interval", "5m", "--max-nudges", "3", "--max-reprompts", "3")
	run := func(answer string, extra ...string) (int, string, string) {
		return f.run(t, append(append([]string{}, args...), extra...), answer+"\n\n")
	}
	code, out, errs := run(policy, "--model", "example-model-other", "--dry-run")
	if code == exitOK || !strings.Contains(out, "Model and effort policy file") || !strings.Contains(errs, "primary would run codex, model example-model-other") {
		t.Fatalf("outside: %d %s %s", code, out, errs)
	}
	if code, _, errs := run(filepath.Join(f.root, "missing.yaml"), "--model", "example-model-large"); code == exitOK || !strings.Contains(errs, "--model-policy: the file cannot be read") {
		t.Fatalf("missing file: %d %s", code, errs)
	}
	if _, err := os.Lstat(f.destination); !os.IsNotExist(err) {
		t.Fatal("a refused wizard wrote its directory")
	}
	if code, out, errs := run(policy, "--model", "example-model-large"); code != exitOK || !strings.Contains(out, "Model policy: example-policy-2030-05, revision ") {
		t.Fatalf("inside: %d %s %s", code, out, errs)
	}
	cfg, err := config.Load(filepath.Join(f.destination, config.FileName))
	if err != nil || cfg.Loop.ModelPolicy == nil || cfg.Loop.ModelPolicy.Label != "example-policy-2030-05" {
		t.Fatalf("written: %v %+v", err, cfg)
	}
	f2 := newSetupFixture(t)
	args2 := append(f2.args(), "--non-interactive=false", "--with-goal=false", "--group", "codex", "--account-dir", f2.root, "--routes", "own", "--model", "example-model-large", "--model-policy", policy,
		"--wake-every", "1h", "--stall-after", "30m", "--backoff", "10m", "--interval", "5m", "--max-nudges", "3", "--max-reprompts", "3")
	if code, out, errs := f2.run(t, args2, "\n"); code != exitOK || strings.Contains(out, "Model and effort policy file") {
		t.Fatalf("flag given: %d %s %s", code, out, errs)
	}
}
