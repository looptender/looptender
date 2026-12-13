//go:build darwin || linux

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/prompt"
)

func importAsPerson(t *testing.T, person bool) {
	t.Helper()
	prev := cortexImportPerson
	cortexImportPerson = func() bool { return person }
	t.Cleanup(func() { cortexImportPerson = prev })
}

func importStdin(t *testing.T, s string) {
	t.Helper()
	prev := cortexImportStdin
	cortexImportStdin = strings.NewReader(s)
	t.Cleanup(func() { cortexImportStdin = prev })
}

const importSource = "import:bb:%s@%s"

func importNote(id, kind, claim, prov, words, extra string) string {
	w := ""
	if words != "" {
		w = fmt.Sprintf(`,"verbatimStatement":%q`, words)
	}
	return fmt.Sprintf("# Proposal\n\n```cortex-record\n{\"schemaVersion\":1,\"id\":%q,\"kind\":%q,\"scope\":\"project/example\",\"claim\":%q,\"status\":\"active\",\"observedAt\":\"2030-01-04T00:00:00Z\"%s,\"provenance\":{\"kind\":%q,\"sourceRef\":\"%%s\"%s}}\n```\n", id, kind, claim, extra, prov, w)
}

func TestContextImportAcceptance(t *testing.T) {
	f, memDir, _ := recallFixture(t)
	if code, _, errs := f.run("memory-dir", "set", "--path", memDir); code != exitOK {
		t.Fatalf("set: %s", errs)
	}
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	stateDir := cfg.Loop.StateDir

	importAsPerson(t, false)
	if code, _, errs := f.run("cortex", "import", "--yes"); code != exitFailed || !strings.Contains(errs, "person's step") {
		t.Fatalf("agent request: %d %s", code, errs)
	}
	if r, _ := control.LoadContextImport(stateDir); r != nil {
		t.Fatal("an agent's request was saved")
	}

	importAsPerson(t, true)
	importStdin(t, "\n")
	if code, out, _ := f.run("cortex", "import"); code != exitOK || !strings.Contains(out, "Choose 1-2 [2]") || !strings.Contains(out, "Not now") {
		t.Fatalf("default: %d %q", code, out)
	}
	if r, _ := control.LoadContextImport(stateDir); r != nil {
		t.Fatal("Not now requested an import")
	}
	importStdin(t, "1\n")
	if code, out, errs := f.run("cortex", "import"); code != exitOK || !strings.Contains(out, "Requested") {
		t.Fatalf("request: %d %q %s", code, out, errs)
	}
	if code, _, errs := f.run("cortex", "import", "--yes"); code != exitFailed || !strings.Contains(errs, "already pending") {
		t.Fatalf("second request: %d %s", code, errs)
	}

	f.run("enable")
	if v := f.tick(); v["action"] != "wake" {
		t.Fatalf("wake: %v", v)
	}
	if told := f.read("thr_primary.told"); strings.Count(told, strings.TrimSpace(prompt.ContextImportLine)) != 1 {
		t.Fatalf("first wake: %q", told)
	}
	r, err := control.LoadContextImport(stateDir)
	if err != nil || r == nil || r.State != control.ContextImportDelivered {
		t.Fatalf("%+v %v", r, err)
	}

	code, guide, errs := f.run("cortex", "import", "guide")
	staging := filepath.Join(memDir, ".proposals", "import", r.RunID)
	if code != exitOK || !strings.Contains(guide, staging) {
		t.Fatalf("guide: %d %s %q", code, errs, guide)
	}
	src := fmt.Sprintf(importSource, control.ContextImportDigest("thr_primary"), r.RequestedAt.UTC().Format("2006-01-02"))
	if !strings.Contains(guide, src) {
		t.Fatalf("guide lacks source %q", src)
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(staging, name), []byte(fmt.Sprintf(body, src)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("decision-release-window.md", importNote("release-window", "person_decision", "Ship the example release on Thursdays only", "recorded_person_statement", "releases go out on thursdays", ""))
	write("rule-changelog.md", importNote("changelog-voice", "fact", "Changelog entries describe what changed for a user", "agent_claim", "", ""))
	write("obligation-export.md", importNote("rerun-export", "lane_obligation", "Rerun the export check before the next release", "agent_claim", "", `,"fireOn":{"paths":["release/**"]}`))
	write("fact-sandbox.md", importNote("sandbox-key", "fact", "The sandbox key is sk-fictionalfictionalfictional01", "agent_claim", "", ""))

	code, out, errs := f.run("cortex", "import", "done")
	if code != exitFailed || !strings.Contains(out, "3 proposals passed, 1 rejected") || !strings.Contains(out, "rejected fact-sandbox.md: secret_api_key") || strings.Contains(out+errs, "sk-fictional") {
		t.Fatalf("done: %d %q %s", code, out, errs)
	}
	if _, err := os.Stat(filepath.Join(staging, "manifest.json")); err != nil {
		t.Fatal("no manifest")
	}
	if r, _ := control.LoadContextImport(stateDir); r.State != control.ContextImportDone {
		t.Fatalf("%+v", r)
	}

	importAsPerson(t, false)
	if code, _, errs := f.run("cortex", "import", "review", "--accept", "decision-release-window.md"); code != exitFailed || !strings.Contains(errs, "person's step") {
		t.Fatalf("agent accept: %d %s", code, errs)
	}
	importAsPerson(t, true)
	if code, _, errs := f.run("cortex", "import", "review", "--accept-remaining"); code != exitFailed || !strings.Contains(errs, "at least one") {
		t.Fatalf("accept all first: %d %s", code, errs)
	}
	if code, _, errs := f.run("cortex", "import", "review", "--accept", "fact-sandbox.md"); code != exitFailed || !strings.Contains(errs, "did not pass") {
		t.Fatalf("accept secret: %d %s", code, errs)
	}
	if code, out, errs := f.run("cortex", "import", "review", "--accept", "decision-release-window.md"); code != exitOK || !strings.Contains(out, "accepted decision-release-window.md") || !strings.Contains(out, "Proposed index lines") {
		t.Fatalf("accept: %d %q %s", code, out, errs)
	}
	if code, out, errs := f.run("cortex", "import", "review", "--reject", "rule-changelog.md"); code != exitOK || !strings.Contains(out, "rejected rule-changelog.md") {
		t.Fatalf("reject: %d %q %s", code, out, errs)
	}
	if code, out, errs := f.run("cortex", "import", "review", "--accept-remaining"); code != exitOK || !strings.Contains(out, "accepted obligation-export.md") {
		t.Fatalf("accept remaining: %d %q %s", code, out, errs)
	}
	for name, want := range map[string]bool{"decision-release-window.md": true, "obligation-export.md": true, "rule-changelog.md": false, "fact-sandbox.md": false} {
		if _, err := os.Stat(filepath.Join(memDir, name)); (err == nil) != want {
			t.Errorf("%s in memory: %v, want %v", name, err == nil, want)
		}
	}
	code, out, _ = f.run("cortex", "recall", "--query", "example release thursdays")
	if code != exitOK || !strings.Contains(out, "decision-release-window.md") || strings.Contains(out, ".proposals") {
		t.Fatalf("recall: %d %q", code, out)
	}
	code, out, _ = f.run("cortex", "import", "review", "--json")
	var runs struct {
		Runs []importRunView `json:"runs"`
	}
	if code != exitOK || json.Unmarshal([]byte(out), &runs) != nil || len(runs.Runs) != 1 || runs.Runs[0].State != "reviewed" {
		t.Fatalf("runs: %d %q", code, out)
	}

	importNow := cortexImportNow
	cortexImportNow = func() time.Time { return time.Now().Add(time.Hour) }
	t.Cleanup(func() { cortexImportNow = importNow })
	if code, _, errs := f.run("cortex", "import", "--yes"); code != exitOK {
		t.Fatalf("second import: %s", errs)
	}
	r2, _ := control.LoadContextImport(stateDir)
	staging2 := filepath.Join(memDir, ".proposals", "import", r2.RunID)
	if err := os.MkdirAll(staging2, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staging2, "rule-changelog.md"), []byte(fmt.Sprintf(importNote("changelog-voice", "fact", "Changelog entries describe what changed for a user", "agent_claim", "", ""), src)), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := f.run("cortex", "import", "done"); code != exitFailed || !strings.Contains(out, "rejected_before") {
		t.Fatalf("rejected again: %d %q", code, out)
	}
}

func TestContextImportDailyCapAndNotWritten(t *testing.T) {
	f, memDir, _ := recallFixture(t)
	if code, _, errs := f.run("memory-dir", "set", "--path", memDir); code != exitOK {
		t.Fatalf("set: %s", errs)
	}
	cfg, _ := config.Load(f.cfg)
	importAsPerson(t, true)
	now := time.Now().UTC()
	for i := 0; i < 3; i++ {
		at := now.Add(time.Duration(i) * time.Hour)
		prev := cortexImportNow
		cortexImportNow = func() time.Time { return at }
		if r, _ := control.LoadContextImport(cfg.Loop.StateDir); r != nil {
			if err := control.MarkContextImportDelivered(cfg.Loop.StateDir, r.RunID, "bb", "", at); err != nil {
				t.Fatal(err)
			}
		}
		code, _, errs := f.run("cortex", "import", "--yes")
		cortexImportNow = prev
		if code != exitOK {
			t.Fatalf("request %d: %s", i, errs)
		}
	}
	r, _ := control.LoadContextImport(cfg.Loop.StateDir)
	if err := control.MarkContextImportDelivered(cfg.Loop.StateDir, r.RunID, "bb", "", now.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	prev := cortexImportNow
	cortexImportNow = func() time.Time { return now.Add(3 * time.Hour) }
	defer func() { cortexImportNow = prev }()
	if code, _, errs := f.run("cortex", "import", "--yes"); code != exitFailed || !strings.Contains(errs, "3 import requests") {
		t.Fatalf("cap: %d %s", code, errs)
	}
	code, out, _ := f.run("cortex", "import", "review")
	if code != exitOK || !strings.Contains(out, "import not written") {
		t.Fatalf("not written: %d %q", code, out)
	}
}

func TestInitContextImportProblem(t *testing.T) {
	cases := []struct {
		name   string
		o      initOptions
		person bool
		bad    bool
	}{
		{"unset", initOptions{agent: "claude"}, false, false},
		{"none from agent", initOptions{agent: "bb", contextImport: "none"}, false, false},
		{"current by person", initOptions{agent: "bb", contextImport: "current"}, true, false},
		{"current from agent", initOptions{agent: "bb", contextImport: "current"}, false, true},
		{"current headless", initOptions{agent: "claude", contextImport: "current"}, true, true},
		{"unknown", initOptions{agent: "bb", contextImport: "all"}, true, true},
	}
	for _, c := range cases {
		importAsPerson(t, c.person)
		if err := initContextImportProblem(c.o, nil); (err != nil) != c.bad {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}
