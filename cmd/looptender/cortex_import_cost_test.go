//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/contextimport"
	"github.com/looptender/looptender/internal/state"
)

const exampleContextSize = `{"usage":{"estimated":false,"modelContextWindow":200000,"usedTokens":84321}}`

type importCostFixture struct {
	setupFixture
	bbDir string
}

func newImportCostFixture(t *testing.T) importCostFixture {
	t.Helper()
	f := importCostFixture{newSetupFixture(t), t.TempDir()}
	isolateTestUserDir(t, f.root)
	t.Setenv("FAKE_BB", f.bbDir)
	write(t, filepath.Join(f.bbDir, "bb"), fakeBB, 0o700)
	return f
}

func (f importCostFixture) lookPath(string) (string, error) { return filepath.Join(f.bbDir, "bb"), nil }

func (f importCostFixture) init(t *testing.T, input string, extra ...string) (int, string, string) {
	t.Helper()
	args := append([]string{"--name", "example-loop", "--agent", "bb", "--thread", "thr_example", "--provider", "codex", "--project", f.project, "--directory", f.destination, "--task", "Complete the fictional example task.", "--with-goal=false"}, extra...)
	var out, errOut bytes.Buffer
	code := setupLoop(env{context.Background(), &out, &errOut}, args, strings.NewReader(input), f.lookPath)
	return code, out.String(), errOut.String()
}

func (f importCostFixture) contextCalls(t *testing.T) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.bbDir, "calls"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line != "" && !strings.HasPrefix(line, "thread context thr_example --json") && !strings.HasPrefix(line, "provider ") {
			t.Fatalf("setup asked BB for more than sizes: %q", line)
		}
	}
	return strings.Count(string(b), "thread context thr_example --json")
}

func flat(s string) string { return strings.Join(strings.Fields(s), " ") }

func TestInitQuestionShowsTheImportCost(t *testing.T) {
	for name, c := range map[string]struct{ size, want string }{
		"known":     {exampleContextSize, "Cost: about one ordinary turn of this conversation on its current route. Estimate: each step of that turn reads about 84,000 tokens of context (reported by BB, read just now)"},
		"no size":   {"", "Estimate: unknown; there is no reading of the conversation's size. Nothing else reads this conversation."},
		"malformed": {`{"usage":{"estimated":false,"modelContextWindow":"200000","usedTokens":84321}}`, "Estimate: unknown;"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newImportCostFixture(t)
			importAsPerson(t, true)
			if c.size != "" {
				write(t, filepath.Join(f.bbDir, "thr_example.context"), c.size, 0o600)
			}
			code, out, errs := f.init(t, strings.Repeat("\n", 40), "--dry-run")
			if code != exitOK || !strings.Contains(flat(out), c.want) || !strings.Contains(out, "Choose 1-2 [2]") {
				t.Fatalf("%d %s\n%s", code, errs, out)
			}
			for _, line := range strings.Split(out, "\n") {
				if strings.Contains(line, "Estimate") && len(line) > importCostWidth+2 {
					t.Fatalf("not wrapped: %q", line)
				}
			}
			if f.contextCalls(t) != 1 {
				t.Fatal("the size was not read exactly once")
			}
		})
	}
}

func TestInitJSONReportsTheImportCost(t *testing.T) {
	report := func(t *testing.T, f importCostFixture, extra ...string) *initImportReport {
		t.Helper()
		code, out, errs := f.init(t, "", append([]string{"--non-interactive", "--json", "--dry-run"}, extra...)...)
		var v struct {
			ContextImport *initImportReport `json:"contextImport"`
		}
		if err := json.Unmarshal([]byte(out), &v); code != exitOK || err != nil || v.ContextImport == nil {
			t.Fatalf("%d %v %s\n%s", code, err, errs, out)
		}
		return v.ContextImport
	}
	f := newImportCostFixture(t)
	importAsPerson(t, true)
	got := report(t, f)
	if got.Choice != "unset" || got.CostEstimate != nil || f.contextCalls(t) != 0 {
		t.Fatalf("setup with no choice asked BB: %+v", got)
	}
	got = report(t, f, "--context-import", "current")
	if got.Choice != "current" || got.CostEstimate == nil || got.CostEstimate.State != contextimport.EstimateUnknown || got.CostEstimate.Reason != contextimport.ReasonNoReading {
		t.Fatalf("no size: %+v", got)
	}
	write(t, filepath.Join(f.bbDir, "thr_example.context"), exampleContextSize, 0o600)
	got = report(t, f, "--context-import", "current")
	if c := got.CostEstimate; got.Choice != "current" || c == nil || c.State != contextimport.EstimateKnown || c.ContextTokens != 84_321 || c.WindowTokens != 200_000 || c.SizeSource != "reported" || c.ReadAt == nil {
		t.Fatalf("known: %+v", got)
	}
	before := f.contextCalls(t)
	if got = report(t, f, "--context-import", "none"); got.Choice != "none" || got.CostEstimate != nil || f.contextCalls(t) != before {
		t.Fatalf("a declined import was priced: %+v", got)
	}
	if code, out, _ := f.run(t, append(f.args(), "--json", "--dry-run"), ""); code != exitOK || strings.Contains(out, "contextImport") {
		t.Fatalf("a setup with no conversation reported an import: %s", out)
	}
	if code, out, _ := f.init(t, "", "--non-interactive", "--dry-run", "--context-import", "current"); code != exitOK || !strings.Contains(out, "Context import cost: about one ordinary turn") {
		t.Fatalf("text: %s", out)
	}
}

func TestCortexImportShowsTheRecordedCost(t *testing.T) {
	f, memDir, _ := recallFixture(t)
	if code, _, errs := f.run("memory-dir", "set", "--path", memDir); code != exitOK {
		t.Fatal(errs)
	}
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	dir := cfg.Loop.StateDir
	importAsPerson(t, true)
	question := func() string {
		importStdin(t, "\n")
		code, out, errs := f.run("cortex", "import")
		if code != exitOK || !strings.Contains(out, "Choose 1-2 [2]") {
			t.Fatalf("%d %s %s", code, out, errs)
		}
		return flat(out)
	}
	if out := question(); !strings.Contains(out, "Estimate: unknown; there is no reading") {
		t.Fatalf("no record: %s", out)
	}

	now := time.Now().UTC()
	record := func(target string, at time.Time) {
		st, err := state.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		st.NoteContext(target, state.ContextReading{UsedTokens: 84_321, WindowTokens: 200_000, Estimated: true, At: at})
		if err := state.Save(dir, st); err != nil {
			t.Fatal(err)
		}
	}
	record("example-other-route", now.Add(-2*time.Hour))
	if out := question(); !strings.Contains(out, "Estimate: unknown") {
		t.Fatalf("another route's size was used: %s", out)
	}
	record(state.Primary, now.Add(-2*time.Hour-time.Minute))
	if out := question(); !strings.Contains(out, "about 84,000 tokens of context (estimated by BB, read 2 h ago)") || strings.Contains(out, "weekly") {
		t.Fatalf("recorded: %s", out)
	}

	watch := state.UsageWatch{Account: "example-account", CheckedAt: now, ReadAt: now, UsedPercent: 42, ResetsAt: now.Add(48 * time.Hour)}
	if err := state.SaveUsageWatch(dir, watch); err != nil {
		t.Fatal(err)
	}
	if out := question(); strings.Contains(out, "weekly") {
		t.Fatalf("a watch nobody set was shown: %s", out)
	}
	if err := state.SaveUsageWatchSetting(dir, &state.UsageWatchSetting{Account: "example-account", Every: "30m", WarnWithin: "12h", SetAt: now}); err != nil {
		t.Fatal(err)
	}
	if out := question(); !strings.Contains(out, "weekly usage was last read at 42%") || strings.Contains(out, "example-account") {
		t.Fatalf("weekly usage: %s", out)
	}

	code, out, errs := f.run("cortex", "import", "--yes", "--json")
	var v struct {
		CostEstimate contextimport.CostEstimate `json:"costEstimate"`
	}
	if err := json.Unmarshal([]byte(out), &v); code != exitOK || err != nil || v.CostEstimate.ContextTokens != 84_321 || v.CostEstimate.UsageWindow == nil {
		t.Fatalf("json: %d %v %s %s", code, err, out, errs)
	}
	if _, err := os.Stat(filepath.Join(f.bbDir, "calls")); err == nil && strings.Contains(f.read("calls"), "thread ") {
		t.Fatalf("asking read the conversation from BB: %s", f.read("calls"))
	}
}
