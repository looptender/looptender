//go:build unix

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/testexec"
)

func TestLoopRunsACodexRouteAtItsEffort(t *testing.T) {
	r := newRoutesFixture(t)
	write(t, r.list, "version: 1\nroutes:\n  - {id: example-route, provider: codex, model: example-model, effort: high, group: example-second, enter: headless}\n", 0o600)
	dir := filepath.Join(r.own.dir, "codex-loop")
	project := filepath.Join(dir, "project")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	record, cli := filepath.Join(dir, "argv"), filepath.Join(dir, "codex-stand-in")
	testexec.Script(t, cli, fmt.Sprintf(`#!/bin/sh
cat >/dev/null
printf '%%s\n' "$@" > %q
echo '{"type":"thread.started","thread_id":"00000000-0000-4000-8000-0000000000c1"}'
echo '{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":1}}'
`, record))
	cfgPath := filepath.Join(dir, config.FileName)
	write(t, cfgPath, fmt.Sprintf("version: 1\nloop:\n  name: codex-loop\n  state_dir: state\n  prompt: Continue the fictional task.\n  adapter: codex\n  provider: codex\n  group: example-first\n  codex: {workdir: %q, cli: %q, model: example-small, extra_args: [-c, 'model_reasoning_effort=\"low\"']}\n  routes: standard\n", project, cli), 0o600)
	cfg := loadFixture(t, cfgPath)
	if _, err := registry.Add(r.registry, cfg.Loop.Name, cfgPath, cfg.Loop.StateDir); err != nil {
		t.Fatal(err)
	}
	command := func(args ...string) string {
		t.Helper()
		var out, errs bytes.Buffer
		if code := run(t.Context(), args, &out, &errs); code != exitOK {
			t.Fatalf("%v: %d %s %s", args, code, &out, &errs)
		}
		return out.String()
	}

	_, list, _, _ := r.list_("--json")
	view := loopView(t, list, "codex-loop")
	if view.First == nil || view.First.Effort != "low" || len(view.Routes) != 1 || view.Routes[0].Effort != "high" || len(view.Skipped) != 0 {
		t.Fatalf("routes list: %+v", view)
	}
	if out := command("validate", "-c", cfgPath); strings.Contains(out, "left out") {
		t.Fatalf("validate: %s", out)
	}

	command("retarget", "example-route", "-c", cfgPath)
	command("enable", "-c", cfgPath)
	command("tick", "-c", cfgPath)
	waitUntil(t, "the stand-in to run", func() bool { _, err := os.Stat(record); return err == nil })
	raw, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	if want := "exec\n--json\n-m\nexample-model\n--add-dir\n" + nativelane.RequestsDir(cfg.Loop.StateDir) + "\n-c\nmodel_reasoning_effort=\"high\"\n-\n"; string(raw) != want {
		t.Errorf("argv:\n%s\nwant:\n%s", raw, want)
	}

	if code, v, errs := r.change("own", "--loop", "codex-loop", "--yes"); code != exitOK || v.Outcome != "changed" || len(v.Routes) != 1 || v.Routes[0].Effort != "high" {
		t.Fatalf("own: %d %+v %s", code, v, errs)
	}
	c, ok := loadFixture(t, cfgPath).FallbackSet.Find("example-route")
	if !ok || c.Effort() != "high" || len(c.Codex.ExtraArgs) != 2 {
		t.Fatalf("own list: %+v", c.Codex)
	}

	path := filepath.Join(t.TempDir(), config.EffortCeilingFileName)
	write(t, path, `{"version":1,"effort":"medium"}`, 0o600)
	old := config.EffortCeilingPath
	config.EffortCeilingPath = func() (string, error) { return path, nil }
	t.Cleanup(func() { config.EffortCeilingPath = old })
	var out, errs bytes.Buffer
	if code := run(t.Context(), []string{"validate", "-c", cfgPath}, &out, &errs); code != exitFailed || !strings.Contains(errs.String(), "route example-route runs effort high, above the ceiling medium") {
		t.Fatalf("ceiling: %d %s", code, &errs)
	}
}

func TestStudioWorkSpecReadsACodexRoutesEffort(t *testing.T) {
	loop := func(args ...string) config.Loop {
		return config.Loop{Routes: config.RoutesStandard, Agent: config.Agent{Adapter: "codex", Provider: "codex", Group: "example-first",
			Codex: &config.Codex{CLI: "codex", Workdir: "/private/example/app", Model: "gpt-example", ExtraArgs: args}}}
	}
	list := config.Routes{Version: 1, Routes: []config.Route{{ID: "example-route", Provider: "codex", Model: "gpt-example", Effort: "high", Group: "example-second", Enter: config.EnterHeadless, AccountDir: "/private/example/second"}}}
	for _, tc := range []struct {
		name    string
		args    []string
		warning string
	}{
		{"weaker coordinator", config.CodexEffortArgs("medium"), "uses higher effort than the parent loop"},
		{"equal coordinator", config.CodexEffortArgs("high"), ""},
		{"stronger coordinator", config.CodexEffortArgs("xhigh"), ""},
		{"coordinator states none", nil, "because the parent loop's effort is not stated or cannot be ranked"},
		{"coordinator uses a profile", append([]string{"--profile", "example-private"}, config.CodexEffortArgs("xhigh")...), "effort is not stated or cannot be ranked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := loop(tc.args...)
			fb, skipped := list.Resolve(l)
			if fb == nil {
				t.Fatalf("left out: %+v", skipped)
			}
			got, warning := studioRouteStrongerThan(studioWorkAgentSpec(fb.Candidates[0].Agent), studioWorkAgentSpec(l.Agent))
			if got != (tc.warning != "") || !strings.Contains(warning, tc.warning) || strings.Contains(warning, "example-private") {
				t.Errorf("asks %t: %q", got, warning)
			}
			if same, warning := studioRouteStrongerThan(studioWorkAgentSpec(l.Agent), studioWorkAgentSpec(l.Agent)); same {
				t.Errorf("the coordinator's own route asks: %q", warning)
			}
		})
	}
}
