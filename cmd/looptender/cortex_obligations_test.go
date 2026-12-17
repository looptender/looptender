//go:build darwin || linux

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/cortexrecords"
)

const obligationsFixture = "# Fictional invoices work\n\n```cortex-record\n" +
	`{"schemaVersion":1,"id":"example-run-reconcile","kind":"lane_obligation","scope":"example/invoices","claim":"Before changing invoice rounding, run the reconciliation fixture and record its result.","status":"active","observedAt":"2030-01-02T00:00:00Z","provenance":{"kind":"agent_claim","sourceRef":"example-handoff"},"fireOn":{"wake":true,"paths":["internal/invoice/rounding*.go"],"commands":["git tag"]}}` +
	"\n```\n\n```cortex-record\n" +
	`{"schemaVersion":1,"id":"example-owner-choice","kind":"person_decision","scope":"example/invoices","claim":"The owner must choose the rounding mode before release.","status":"active","observedAt":"2030-01-01T00:00:00Z","provenance":{"kind":"recorded_person_statement","sourceRef":"example-chat","recordedBy":"example-coordinator","verbatimStatement":"I will pick the rounding mode."},"fireOn":{"commands":["git tag"]}}` +
	"\n```\n"

func obligationsSetup(t *testing.T) (*fixture, string, string) {
	t.Helper()
	f := newFixture(t)
	private, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, private)
	memDir := filepath.Join(private, "example-project-memory")
	if err := os.MkdirAll(memDir, 0o700); err != nil {
		t.Fatal(err)
	}
	records := filepath.Join(memDir, "invoices.md")
	for p, body := range map[string]string{records: obligationsFixture, filepath.Join(memDir, "MEMORY.md"): "- [Invoices](invoices.md)\n"} {
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if code, _, errs := f.run("memory-dir", "set", "--path", memDir); code != exitOK {
		t.Fatalf("set: %s", errs)
	}
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	previous := cortexDueNow
	cortexDueNow = func() time.Time { return time.Date(2030, 1, 10, 12, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { cortexDueNow = previous })
	return f, records, cfg.Loop.StateDir
}

func TestCortexDueListsMatchesWithCommandsAndNothingElse(t *testing.T) {
	f, records, _ := obligationsSetup(t)
	before, _ := os.ReadFile(records)

	code, out, errs := f.run("cortex", "due", "--at", "wake")
	if code != exitOK {
		t.Fatalf("due %d: %s %s", code, out, errs)
	}
	for _, want := range []string{
		"Open obligations due (wake): 1.",
		"1. example-run-reconcile (lane_obligation, scope example/invoices, observed 2030-01-02T00:00:00Z, matched wake)",
		"   Before changing invoice rounding, run the reconciliation fixture and record its result.",
		"Resolve:  looptender cortex obligation resolve -c ",
		"--id example-run-reconcile --ref REF --note 'WHAT YOU DID' --evidence",
		"Escalate: looptender cortex obligation resolve -c ",
		"Defer:    looptender cortex obligation defer -c ",
		cortexDueTrustLine,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("due output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "example-owner-choice") {
		t.Fatalf("an obligation whose cue did not match was listed:\n%s", out)
	}

	code, out, _ = f.run("cortex", "due", "--path", "internal/invoice/round.go")
	if code != exitOK || out != "No open obligations match (path internal/invoice/round.go).\n"+cortexDueTrustLine+"\n" {
		t.Fatalf("no-match output %d:\n%s", code, out)
	}

	code, out, _ = f.run("cortex", "due", "--command", "git tag v1.2.0", "--json")
	var got cortexDueOutput
	if code != exitOK || json.Unmarshal([]byte(out), &got) != nil || len(got.Items) != 2 ||
		got.Items[0].ID != "example-owner-choice" || !strings.Contains(got.Items[0].Resolve, "--person-statement") || got.Items[1].Matched != "command git tag" {
		t.Fatalf("command due %d:\n%s", code, out)
	}
	if got.Items[0].Escalate != "" || got.Items[0].PersonNeeded != cortexDuePersonLine || got.Items[1].Escalate == "" || strings.Contains(got.Items[1].Escalate, "--person-statement") {
		t.Fatalf("escalate commands:\n%s", out)
	}
	_, text, _ := f.run("cortex", "due", "--command", "git tag v1.2.0")
	first, _, _ := strings.Cut(text, "\n2. ")
	if !strings.Contains(first, "example-owner-choice") || strings.Contains(first, "Escalate:") || !strings.Contains(first, cortexDuePersonLine) {
		t.Fatalf("person decision text:\n%s", text)
	}

	if code, out, _ := f.run("cortex", "due", "--at", "wake", "--path", "a.go"); code != 1 || strings.TrimSpace(out) != `{"code":"invalid_cue"}` {
		t.Fatalf("two cues: %d %s", code, out)
	}
	if after, _ := os.ReadFile(records); string(after) != string(before) {
		t.Fatal("due changed the memory file")
	}
}

func TestCortexDueRefusesAnInvalidSetAndFiresNothing(t *testing.T) {
	f, records, _ := obligationsSetup(t)
	bad := obligationsFixture + "\n```cortex-record\n" +
		`{"schemaVersion":1,"id":"example-bad","kind":"fact","scope":"example/invoices","claim":"A fact cannot fire.","status":"active","observedAt":"2030-01-01T00:00:00Z","provenance":{"kind":"agent_claim","sourceRef":"x"},"fireOn":{"wake":true}}` + "\n```\n"
	if err := os.WriteFile(records, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ := f.run("cortex", "due", "--at", "wake")
	if code != 1 || !strings.Contains(out, `"code":"records_refused"`) || !strings.Contains(out, `"refusal":"invalid_field"`) || strings.Contains(out, "example-run-reconcile") {
		t.Fatalf("invalid set: %d %s", code, out)
	}
}

func TestCortexDueHidesANotBeforeObligationUntilItsTime(t *testing.T) {
	f, records, _ := obligationsSetup(t)
	gated := obligationsFixture + "\n```cortex-record\n" +
		`{"schemaVersion":1,"id":"example-retire-later","kind":"lane_obligation","scope":"example/ops","claim":"At the first wake on or after 2030-01-11, retire the fictional example lane.","status":"active","observedAt":"2030-01-03T00:00:00Z","provenance":{"kind":"agent_claim","sourceRef":"example-handoff"},"fireOn":{"wake":true,"notBefore":"2030-01-11T00:00:00Z"}}` + "\n```\n"
	if err := os.WriteFile(records, []byte(gated), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ := f.run("cortex", "due", "--at", "wake")
	if code != exitOK || strings.Contains(out, "example-retire-later") || !strings.Contains(out, "example-run-reconcile") ||
		!strings.Contains(out, "1 matching obligation(s) not due until a later date and not shown.\n") {
		t.Fatalf("before notBefore:\n%s", out)
	}
	code, out, _ = f.run("cortex", "due", "--at", "wake", "--json")
	var counts struct{ NotYetDue, DeferredHidden int }
	if code != exitOK || json.Unmarshal([]byte(out), &counts) != nil || counts.NotYetDue != 1 || counts.DeferredHidden != 0 {
		t.Fatalf("json before notBefore: %s", out)
	}
	cortexDueNow = func() time.Time { return time.Date(2030, 1, 11, 0, 0, 0, 0, time.UTC) }
	code, out, _ = f.run("cortex", "due", "--at", "wake")
	if code != exitOK || !strings.Contains(out, "example-retire-later") || strings.Contains(out, "not due until") {
		t.Fatalf("at notBefore:\n%s", out)
	}
}

func TestCortexObligationResolveAndDefer(t *testing.T) {
	f, records, stateDir := obligationsSetup(t)

	for i := 0; i < cortexrecords.MaxDeferralsInARow; i++ {
		code, out, errs := f.run("cortex", "obligation", "defer", "--id", "example-run-reconcile", "--until", "2030-01-11T00:00:00Z", "--reason", "Waiting for the fixture data.")
		if code != exitOK {
			t.Fatalf("defer %d: %d %s %s", i+1, code, out, errs)
		}
	}
	code, out, _ := f.run("cortex", "due", "--at", "wake")
	if code != exitOK || !strings.HasPrefix(out, "No open obligations match (wake).\n1 matching obligation(s) deferred and not shown.\n") {
		t.Fatalf("deferred due:\n%s", out)
	}
	data, _ := os.ReadFile(filepath.Join(stateDir, cortexrecords.DeferralFileName))
	code, out, _ = f.run("cortex", "obligation", "defer", "--id", "example-run-reconcile", "--until", "next_wake", "--reason", "Still waiting.")
	if code != 1 || !strings.Contains(out, `"refusal":"defer_limit_reached"`) {
		t.Fatalf("third deferral: %d %s", code, out)
	}
	if again, _ := os.ReadFile(filepath.Join(stateDir, cortexrecords.DeferralFileName)); string(again) != string(data) || strings.Count(string(data), "\n") != 2 {
		t.Fatalf("deferral file changed or wrong:\n%s", again)
	}
	if st, err := os.Stat(filepath.Join(stateDir, "state.json")); err == nil && st.Size() > 0 {
		b, _ := os.ReadFile(filepath.Join(stateDir, "state.json"))
		if strings.Contains(string(b), "deferr") {
			t.Fatal("a deferral reached state.json")
		}
	}
	if code, out, _ := f.run("cortex", "obligation", "defer", "--id", "example-missing", "--until", "next_wake", "--reason", "r"); code != 1 || !strings.Contains(out, "unknown_obligation") {
		t.Fatalf("unknown defer: %d %s", code, out)
	}

	code, out, errs := f.run("cortex", "obligation", "resolve", "--id", "example-run-reconcile", "--evidence", "test_run", "--ref", "example-run-42", "--note", "Reconciliation fixture passed after the change.")
	if code != exitOK || !strings.Contains(out, "appended example-run-reconcile-resolved") {
		t.Fatalf("resolve: %d %s %s", code, out, errs)
	}
	after, _ := os.ReadFile(records)
	if !strings.HasPrefix(string(after), obligationsFixture) || !strings.Contains(string(after), `"supersedes": [`) {
		t.Fatalf("resolve did not append:\n%s", after)
	}
	if code, out, _ := f.run("cortex", "due", "--path", "internal/invoice/rounding.go"); code != exitOK || !strings.HasPrefix(out, "No open obligations match") {
		t.Fatalf("resolved obligation still fires:\n%s", out)
	}
	if code, out, _ := f.run("cortex", "obligation", "resolve", "--id", "example-owner-choice", "--ref", "r", "--note", "Done."); code != 1 || !strings.Contains(out, "person_statement_required") {
		t.Fatalf("person decision: %d %s", code, out)
	}
}

func TestCortexDueMCPServesOneReadOnlyTool(t *testing.T) {
	f, _, _ := obligationsSetup(t)
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"cortex_due","arguments":{"at":"wake"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"cortex_due","arguments":{"query":"x"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"cortex_recall"}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"cortex_due","arguments":{"command":"git tag v1","limit":1}}}`,
	}, "\n") + "\n"
	previous := cortexDueStdin
	cortexDueStdin = strings.NewReader(in)
	t.Cleanup(func() { cortexDueStdin = previous })
	code, out, errs := f.run("cortex", "due", "--mcp")
	if code != exitOK {
		t.Fatalf("serve %d: %s", code, errs)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 6 {
		t.Fatalf("got %d replies:\n%s", len(lines), out)
	}
	if !strings.Contains(lines[1], `"name":"cortex_due"`) || !strings.Contains(lines[1], `"readOnlyHint":true`) || strings.Contains(lines[1], "cortex_recall") {
		t.Fatalf("tools/list: %s", lines[1])
	}
	if !strings.Contains(lines[2], "example-run-reconcile") || !strings.Contains(lines[2], "cortex obligation resolve") {
		t.Fatalf("call: %s", lines[2])
	}
	if !strings.Contains(lines[5], "1 more match") || strings.Contains(lines[5], "example-run-reconcile") {
		t.Fatalf("limit: %s", lines[5])
	}
	if !strings.Contains(lines[3], "invalid arguments") || !strings.Contains(lines[4], "unknown tool") {
		t.Fatalf("refusals: %s / %s", lines[3], lines[4])
	}
}

func TestCortexObligationScanRefusals(t *testing.T) {
	t.Run("file limit", func(t *testing.T) {
		f, records, stateDir := obligationsSetup(t)
		dir := filepath.Dir(records)
		for i := 2; i < 512; i++ {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("note-%03d.md", i)), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if code, out, errs := f.run("cortex", "due", "--at", "wake"); code != exitOK || !strings.Contains(out, "example-run-reconcile") {
			t.Fatalf("512 files: %d %s %s", code, out, errs)
		}
		if err := os.WriteFile(filepath.Join(dir, "z-private.md"), []byte("fictional note"), 0o600); err != nil {
			t.Fatal(err)
		}
		checkObligationScanRefusal(t, f, records, stateDir, `{"code":"memory_scan_incomplete","reason":"file_limit","maxFiles":512}`)
	})
	t.Run("oversized", func(t *testing.T) {
		f, records, stateDir := obligationsSetup(t)
		file := filepath.Join(filepath.Dir(records), "z-private.md")
		if err := os.WriteFile(file, []byte(strings.Repeat("x", 2097152)), 0o600); err != nil {
			t.Fatal(err)
		}
		if code, out, errs := f.run("cortex", "due", "--at", "wake"); code != exitOK || !strings.Contains(out, "example-run-reconcile") {
			t.Fatalf("at byte limit: %d %s %s", code, out, errs)
		}
		if err := os.Truncate(file, 2097153); err != nil {
			t.Fatal(err)
		}
		checkObligationScanRefusal(t, f, records, stateDir, `{"code":"memory_scan_incomplete","reason":"file_read_refused","maxFileBytes":2097152}`)
	})
	t.Run("unreadable", func(t *testing.T) {
		f, records, stateDir := obligationsSetup(t)
		file := filepath.Join(filepath.Dir(records), "z-private.md")
		if err := os.WriteFile(file, []byte("fictional note"), 0); err != nil {
			t.Fatal(err)
		}
		if _, err := os.ReadFile(file); !os.IsPermission(err) {
			t.Skip("fixture requires file permission enforcement")
		}
		checkObligationScanRefusal(t, f, records, stateDir, `{"code":"memory_scan_incomplete","reason":"file_read_refused","maxFileBytes":2097152}`)
	})
	t.Run("skipped directory", func(t *testing.T) {
		f, records, stateDir := obligationsSetup(t)
		dir := filepath.Join(filepath.Dir(records), "z-private")
		if err := os.Mkdir(dir, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(dir, 0o700) })
		if _, err := os.ReadDir(dir); !os.IsPermission(err) {
			t.Skip("fixture requires directory permission enforcement")
		}
		checkObligationScanRefusal(t, f, records, stateDir, `{"code":"memory_scan_incomplete","reason":"entries_skipped"}`)
	})
}

func checkObligationScanRefusal(t *testing.T, f *fixture, records, stateDir, want string) {
	t.Helper()
	for _, args := range [][]string{
		{"cortex", "due", "--at", "wake"},
		{"cortex", "due", "--at", "wake", "--json"},
		{"cortex", "obligation", "resolve", "--id", "example-run-reconcile", "--evidence", "test_run", "--ref", "example-run", "--note", "Checked."},
		{"cortex", "obligation", "defer", "--id", "example-run-reconcile", "--until", "next_wake", "--reason", "Waiting."},
	} {
		if code, out, errs := f.run(args...); code != 1 || out != want+"\n" || errs != "" {
			t.Fatalf("%v: %d %q %q, want %s", args, code, out, errs, want)
		}
	}
	got, err := cortexDueCall(f.cfg, f.cfg, json.RawMessage(`{"name":"cortex_due","arguments":{"at":"wake"}}`))
	expected := map[string]any{"content": []any{map[string]any{"type": "text", "text": want}}, "isError": true}
	if err != nil || !reflect.DeepEqual(got, expected) {
		t.Fatalf("cortex_due: %v %v", got, err)
	}
	if data, err := os.ReadFile(records); err != nil || string(data) != obligationsFixture {
		t.Fatalf("record changed after refusal: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(stateDir, cortexrecords.DeferralFileName)); !os.IsNotExist(err) {
		t.Fatalf("expected no deferral file: %v", err)
	}
}
