//go:build unix

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

const fixturePolicy = `  model_policy:
    label: example-policy-2030-01
    loop:
      - {provider: claude-code, model: claude-fable-5-1, effort: [high]}
    lanes:
      - {provider: example-provider, model: example-model-large, effort: [medium]}
`

// Through the built command, on the fixture loop: its first route and its
// Codex route state no model, and its other Claude route runs at an effort
// the policy does not allow. status and doctor say so, the lanes on record
// are counted by verdict, and nothing else changes: the configuration and
// the state directory are as they were. Without the section, neither
// command says anything about a policy.
func TestModelPolicyStatusAndDoctor(t *testing.T) {
	f := newFixture(t)
	if code, out, _ := f.run("status", "--now", "2030-01-02T12:00:00Z"); code != exitOK || strings.Contains(out, "model policy") {
		t.Fatalf("status without a policy: %s", out)
	}
	if _, out, _ := f.run("doctor", "--offline", "--json"); strings.Contains(out, "model_policy") {
		t.Fatalf("doctor without a policy: %s", out)
	}
	raw, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, f.cfg, string(raw)+fixturePolicy, 0o600)
	if code, _, errs := f.run("validate"); code != exitOK {
		t.Fatal(errs)
	}
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2030, 1, 2, 11, 0, 0, 0, time.UTC)
	lane := func(key, provider, model, effort string) state.LaneModel {
		return state.LaneModel{Key: strings.Repeat(key, 24), Provider: provider, Model: model, Effort: effort, ReadAt: at}
	}
	if err := os.MkdirAll(cfg.Loop.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := state.SaveLaneModels(cfg.Loop.StateDir, at, []state.LaneModel{
		lane("a", "example-provider", "example-model-large", "medium"),
		lane("b", "example-provider", "example-model-large", "medium"),
		lane("c", "example-provider", "example-model-large", "xhigh"),
		lane("d", "other-provider", "", ""),
	}); err != nil {
		t.Fatal(err)
	}
	before := snapshotDir(t, filepath.Dir(f.cfg))

	code, out, errs := f.run("status", "--json", "--now", "2030-01-02T12:00:00Z")
	var status statusOut
	if err := json.Unmarshal([]byte(out), &status); err != nil || code != exitOK {
		t.Fatalf("status: %d %s %s", code, out, errs)
	}
	p := status.ModelPolicy
	if p == nil || p.Label != "example-policy-2030-01" || p.Revision != cfg.Loop.ModelPolicy.Digest() || len(p.Routes) != 3 {
		t.Fatalf("modelPolicy: %+v", p)
	}
	want := map[string]string{"primary": "not_stated", "claude-other-account": "outside", "codex-main": "not_stated"}
	for _, r := range p.Routes {
		if r.Role != "loop" || want[r.ID] != r.Verdict || r.Current != (r.ID == "primary") {
			t.Errorf("route %+v, want verdict %s", r, want[r.ID])
		}
	}
	if l := p.LanesOnRecord; l == nil || l.Inside != 2 || l.Outside != 1 || l.NotStated != 1 || len(l.ByOutside) != 1 || l.ByOutside[0].Effort != "xhigh" {
		t.Fatalf("lanesOnRecord: %+v", l)
	}
	_, text, _ := f.run("status", "--now", "2030-01-02T12:00:00Z")
	for _, line := range []string{
		"model policy: example-policy-2030-01, revision " + p.Revision + "; the loop is on primary, model or effort not stated, so not compared; " +
			"outside the policy: claude-other-account; model or effort not stated, so not compared: primary, codex-main\n",
		"lanes vs policy: at the check of 2030-01-02T11:00:00Z, 2 inside, 1 outside, 1 not compared (outside: 1 on example-provider, model example-model-large, effort xhigh)\n",
	} {
		if !strings.Contains(text, line) {
			t.Errorf("status text lacks %q:\n%s", line, text)
		}
	}

	_, out, _ = f.run("doctor", "--offline", "--json")
	var r doctorReport
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("doctor: %v %s", err, out)
	}
	got := map[string]string{}
	for _, c := range r.Checks {
		if strings.HasPrefix(c.ID, "model_policy") {
			got[c.ID] = c.Status
		}
	}
	wantChecks := map[string]string{
		"model_policy": "ok",
		"model_policy.outside.claude-other-account": "warning",
		"model_policy.unstated.primary":             "unavailable",
		"model_policy.unstated.codex-main":          "unavailable",
	}
	if len(got) != len(wantChecks) {
		t.Fatalf("doctor checks: %v", got)
	}
	for id, s := range wantChecks {
		if got[id] != s {
			t.Errorf("doctor %s = %q, want %q", id, got[id], s)
		}
	}
	if after := snapshotDir(t, filepath.Dir(f.cfg)); after != before {
		t.Fatalf("status or doctor changed files:\nbefore %s\nafter  %s", before, after)
	}
}

// snapshotDir lists every file under dir with its content, so a test can
// tell that nothing was written.
func snapshotDir(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		b.WriteString(path + "=" + string(content) + "\n")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// A loop on a route that is no longer in its list has no route marked
// current; status says so instead of dropping the clause.
func TestModelPolicyCurrentRouteNotInList(t *testing.T) {
	cfg, err := config.Parse([]byte("version: 1\nloop:\n  name: example-loop\n  state_dir: state\n  adapter: bb\n  provider: example-provider\n  bb: {thread: thr_example123}\n  prompt: Continue.\n" + fixturePolicy))
	if err != nil {
		t.Fatal(err)
	}
	s := describeModelPolicy(cfg, "removed-route", nil)
	if s.CurrentNotInList != "removed-route" || s.Routes[0].Current {
		t.Fatalf("status: %+v", s)
	}
	var b strings.Builder
	printModelPolicy(&b, s)
	if !strings.Contains(b.String(), "; the loop is on removed-route, a route no longer in its list, so not compared;") {
		t.Fatalf("line: %s", b.String())
	}
	if s := describeModelPolicy(cfg, "primary", nil); s.CurrentNotInList != "" || !s.Routes[0].Current {
		t.Fatalf("on primary: %+v", s)
	}
	if s := describeModelPolicy(cfg, "", nil); s.CurrentNotInList != "" { // state unreadable: not known
		t.Fatalf("unknown route: %+v", s)
	}
}
