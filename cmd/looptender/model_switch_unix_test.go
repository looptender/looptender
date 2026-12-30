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
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/state"
)

const switchBB = `#!/bin/sh
d="$FAKE_BB"
case "$1 $2" in
"thread show") printf '{"thread":{"status":"%s","providerId":"claude-code"},"executionOptions":{"model":"%s","reasoningLevel":"%s","permissionMode":"accept-edits"}}' "$(cat "$d/status")" "$(cat "$d/model")" "$(cat "$d/effort")" ;;
"thread update") echo "$*" >> "$d/updates"; shift 4
  while [ $# -gt 1 ]; do case "$1" in --model) printf %s "$2" > "$d/model" ;; --reasoning-level) printf %s "$2" > "$d/effort" ;; esac; shift 2; done; echo '{"ok":true}' ;;
"thread tell") cat >> "$d/told"; echo '{"ok":true}' ;;
"thread list"|"thread log"|"thread interactions"|"thread queue") echo '[]' ;;
"concurrency-limit status") echo '{"globalLimit":null,"hostOverrides":[],"hosts":[]}' ;;
*) echo '{"ok":true}' ;;
esac
`

func switchFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f := newFixture(t)
	for _, name := range append([]string{control.SupervisedLoopVar, "KEEPGOING_SUPERVISED_LOOP"}, envvar.SupervisorSession...) {
		t.Setenv(name, "")
	}
	cli := filepath.Join(f.dir, "switch-bb")
	write(t, cli, switchBB, 0o700)
	raw, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	body := strings.ReplaceAll(string(raw), filepath.Join(f.dir, "bin", "bb"), cli)
	body = strings.Replace(body, "  fallbacks: fallbacks.yaml\n", "", 1)
	write(t, f.cfg, body, 0o600)
	for name, v := range map[string]string{"status": "active", "model": "example-medium", "effort": "medium"} {
		write(t, filepath.Join(f.bbDir, name), v, 0o600)
	}
	grants, ceiling, answer := control.ModelSwitchGrantDir, config.EffortCeilingPath, modelSwitchAnswer
	control.ModelSwitchGrantDir = func() (string, error) { return filepath.Join(f.dir, "grants"), nil }
	config.EffortCeilingPath = func() (string, error) { return filepath.Join(f.dir, "ceiling.json"), nil }
	t.Cleanup(func() {
		control.ModelSwitchGrantDir, config.EffortCeilingPath, modelSwitchAnswer = grants, ceiling, answer
	})
	if code, _, errs := f.run("enable"); code != exitOK {
		t.Fatal(errs)
	}
	return f, filepath.Join(f.dir, "state")
}

func (f *fixture) setSwitch(answer string, args ...string) (int, string, string) {
	modelSwitchAnswer = strings.NewReader(answer)
	return f.run(append([]string{"model-switch", "set"}, args...)...)
}

func (f *fixture) status(name string) { write(f.t, filepath.Join(f.bbDir, name), "idle", 0o600) }

func TestModelSwitchFromTheCommandToTheRevert(t *testing.T) {
	f, dir := switchFixture(t)
	before, _ := os.ReadFile(f.cfg)
	args := []string{"--model", "example-large", "--effort", "high", "--for", "12h"}
	code, out, errs := f.setSwitch("", append(args, "--dry-run")...)
	for _, want := range []string{"now:       example-medium medium", "switch to: example-large high", "then back: example-medium medium", "nothing changed"} {
		if code != exitOK || !strings.Contains(out, want) {
			t.Fatalf("%d %q %q", code, out, errs)
		}
	}
	if code, out, _ := f.setSwitch("n\n", args...); code != exitFailed || !strings.Contains(out, "nothing changed") {
		t.Fatalf("%d %q", code, out)
	}
	if r, err := state.LoadModelSwitchRequest(dir); r != nil || err != nil {
		t.Fatalf("a request was written without a yes: %+v %v", r, err)
	}
	if code, out, errs := f.setSwitch("y\n", args...); code != exitOK {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	if _, out, _ := f.run("status"); !strings.Contains(out, "model: example-large high asked for until ") {
		t.Fatal(out)
	}
	f.status("status")
	f.tick()
	if got := f.read("updates"); got != "thread update thr_primary --json --model example-large --reasoning-level high\n" {
		t.Fatalf("%q", got)
	}
	_, out, _ = f.run("status")
	if !strings.Contains(out, "model: example-large high until ") || !strings.Contains(out, "(in 12h), then back to example-medium medium") {
		t.Fatal(out)
	}
	_, out, _ = f.run("status", "--json")
	var st struct {
		ModelSwitch *modelSwitchView `json:"modelSwitch"`
	}
	if err := json.Unmarshal([]byte(out), &st); err != nil || st.ModelSwitch == nil || st.ModelSwitch.Record.State != decide.SwitchInForce {
		t.Fatalf("%v %s", err, out)
	}
	if code, _, errs := f.run("pause"); code != exitOK {
		t.Fatal(errs)
	}
	code, out, errs = f.run("model-switch", "end")
	if code != exitOK || !strings.Contains(out, "ended early; put back to example-medium medium at ") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	if f.read("model") != "example-medium" || f.read("effort") != "medium" || strings.Count(f.read("updates"), "\n") != 2 {
		t.Fatal(f.read("updates"))
	}
	if code, out, _ := f.run("model-switch", "end"); code != exitOK || !strings.Contains(out, "no model switch to end") {
		t.Fatalf("%d %q", code, out)
	}
	if after, _ := os.ReadFile(f.cfg); string(after) != string(before) {
		t.Fatal("the configuration changed")
	}
	code, out, errs = f.run("timeline", "--kind", "model_switch")
	if code != exitOK || !strings.Contains(out, "model switch to example-large high is in force") || !strings.Contains(out, "ended by a person") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	if _, out, _ := f.run("timeline", "--checks"); !strings.Contains(out, "model switch in force") {
		t.Fatal(out)
	}
}

func TestEndingMidTurnLeavesTheRevertToACheck(t *testing.T) {
	f, dir := switchFixture(t)
	f.status("status")
	f.setSwitch("y\n", "--model", "example-large")
	f.tick()
	write(t, filepath.Join(f.bbDir, "status"), "active", 0o600)
	if code, out, errs := f.run("model-switch", "end"); code != exitOK || !strings.Contains(out, "puts it back at its next turn boundary") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	if f.read("model") != "example-large" {
		t.Fatal("changed mid-turn")
	}
	f.status("status")
	f.tick()
	if rec, err := state.LoadModelSwitch(dir); err != nil || rec.State != decide.SwitchReverted || f.read("model") != "example-medium" {
		t.Fatalf("%+v %v", rec, err)
	}
}

func TestEndingAWaitingRequestChangesNothing(t *testing.T) {
	f, dir := switchFixture(t)
	f.setSwitch("y\n", "--model", "example-large")
	if code, out, errs := f.run("model-switch", "end"); code != exitOK || !strings.Contains(out, "the waiting request is removed") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	f.status("status")
	f.tick()
	if rec, err := state.LoadModelSwitch(dir); rec != nil || err != nil || f.read("updates") != "" {
		t.Fatalf("%+v %v %q", rec, err, f.read("updates"))
	}
}

func TestModelSwitchIsAPersons(t *testing.T) {
	for _, marker := range append([]string{control.SupervisedLoopVar, "KEEPGOING_SUPERVISED_LOOP"}, envvar.SupervisorSession...) {
		t.Run(marker, func(t *testing.T) {
			f, dir := switchFixture(t)
			f.status("status")
			f.setSwitch("y\n", "--model", "example-large")
			f.tick()
			t.Setenv(marker, "example")
			for _, verb := range [][]string{{"set", "--effort", "low"}, {"end"}} {
				modelSwitchAnswer = strings.NewReader("y\n")
				if code, _, errs := f.run(append([]string{"model-switch"}, verb...)...); code != exitFailed || !strings.Contains(errs, "a person's action") {
					t.Fatalf("%v: %d %q", verb, code, errs)
				}
			}
			if code, out, _ := f.run("model-switch", "show"); code != exitOK || !strings.Contains(out, "example-large") {
				t.Fatalf("show: %d %q", code, out)
			}
			if rec, err := state.LoadModelSwitch(dir); err != nil || rec.State != decide.SwitchInForce || f.read("model") != "example-large" {
				t.Fatalf("%+v %v", rec, err)
			}
		})
	}
}

func TestModelSwitchSetRefusesWhatItCannotReview(t *testing.T) {
	f, dir := switchFixture(t)
	for _, bad := range [][]string{{}, {"--model", "../x"}, {"--model", "example-large", "--for", "14m"}, {"--model", "example-large", "--for", "73h"}, {"--model", "example-large", "--lanes", "example-large"}} {
		if code, _, _ := f.setSwitch("y\n", bad...); code != exitUsage {
			t.Fatalf("accepted %v", bad)
		}
	}
	write(t, filepath.Join(f.dir, "ceiling.json"), `{"version":1,"effort":"medium"}`, 0o600)
	if code, _, errs := f.setSwitch("y\n", "--effort", "high"); code != exitFailed || !strings.Contains(errs, "effort ceiling") {
		t.Fatalf("%d %q", code, errs)
	}
	if err := state.SaveModelStep(dir, &state.ModelStep{From: "example-medium", To: "example-small", ResetsAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := f.setSwitch("y\n", "--model", "example-large"); code != exitFailed || !strings.Contains(errs, "step-down") {
		t.Fatalf("%d %q", code, errs)
	}
	state.SaveModelStep(dir, nil)
	raw, _ := os.ReadFile(f.cfg)
	write(t, f.cfg, string(raw)+"  model_policy: {loop: [{provider: claude-code, model: example-medium}]}\n", 0o600)
	if code, _, errs := f.setSwitch("y\n", "--model", "example-large"); code != exitFailed || !strings.Contains(errs, "model policy") {
		t.Fatalf("%d %q", code, errs)
	}
	if r, _ := state.LoadModelSwitchRequest(dir); r != nil {
		t.Fatal("a refused switch left a request")
	}
}

func TestModelSwitchStatusSaysWhyItIsNotPutBack(t *testing.T) {
	at := time.Date(2026, 3, 6, 9, 0, 0, 0, time.UTC)
	rec := state.ModelSwitchRequest{ModelSwitchTerms: state.ModelSwitchTerms{Version: 1, ID: "ms-example", Route: "primary", Provider: "claude-code",
		Set: state.ModelSwitchValues{Model: "example-large"}, By: "command", ConfirmedAt: at, EndsAt: at.Add(12 * time.Hour)}}.Pending()
	rec.State, rec.AppliedAt = decide.SwitchInForce, at
	rec.BeforeModel = &state.ModelSwitchBefore{Value: "example-medium", Source: state.SwitchBeforeObserved}
	on := control.File{Enabled: true}
	paused := control.File{Enabled: true, Paused: true}
	for name, c := range map[string]struct {
		change  func(*state.ModelSwitch)
		ctl     control.File
		checked time.Time
		now     time.Time
		text    string
		notice  string
	}{
		"in force":     {nil, on, at, at.Add(3 * time.Hour), "(in 9h), then back to example-medium", ".switch_on"},
		"no check":     {nil, on, at, at.Add(13 * time.Hour), "not put back to example-medium yet: no check has run since", ".switch_due"},
		"paused":       {nil, paused, at.Add(13 * time.Hour), at.Add(13 * time.Hour), "yet: the loop is paused", ".switch_due"},
		"on elsewhere": {func(s *state.ModelSwitch) { s.State, s.EndedAt = decide.SwitchEndedElsewhere, s.EndsAt }, on, at, at.Add(13 * time.Hour), "may still be on example-large", ".switch_left"},
		"put back":     {func(s *state.ModelSwitch) { s.State, s.EndedAt = decide.SwitchReverted, s.EndsAt }, on, at, at.Add(13 * time.Hour), "put back to example-medium at", ""},
		"a day later":  {func(s *state.ModelSwitch) { s.State, s.EndedAt = decide.SwitchEndedElsewhere, s.EndsAt }, on, at, at.Add(37 * time.Hour), "may still be on example-large", ""},
	} {
		dir, r := t.TempDir(), rec
		if c.change != nil {
			c.change(&r)
		}
		if err := state.SaveModelSwitch(dir, r); err != nil {
			t.Fatal(name, err)
		}
		v := describeModelSwitch(dir, c.ctl, c.checked, c.now)
		if v == nil || !strings.Contains(strings.Join(v.Text, " "), c.text) {
			t.Fatalf("%s: %+v", name, v)
		}
		n, ok := modelSwitchNotice(dockLoop{Key: "example", ModelSwitch: v}, "example-loop", c.now)
		if ok != (c.notice != "") || !strings.HasSuffix(n.Group, c.notice) || strings.Contains(n.Text, "example-large") {
			t.Fatalf("%s: %+v", name, n)
		}
	}
}
