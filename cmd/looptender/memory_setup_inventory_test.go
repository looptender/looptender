package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
)

func setupTestCall(t *testing.T, deps memorySetupDeps, extra ...string) (int, []byte, string) {
	t.Helper()
	var out, diagnostic bytes.Buffer
	args := append([]string{"--all", "--preview", "--json"}, extra...)
	code := memorySetupCommand(env{ctx: context.Background(), stdout: &out, stderr: &diagnostic}, args, deps)
	return code, out.Bytes(), diagnostic.String()
}
func setupTestDeps(t *testing.T) memorySetupDeps {
	t.Helper()
	return memorySetupDeps{
		locations: func(string, string, error) ([]string, error) { return nil, nil },
		directory: func(string) (string, error) { t.Fatal("unexpected directory access"); return "", errMemory },
		captureReferences: func(context.Context, memoryReferenceRequest) (memoryReferenceInventoryResult, error) {
			t.Fatal("unexpected capture")
			return memoryReferenceInventoryResult{}, errMemory
		},
		configHome:   func() (string, error) { return "", nil },
		home:         func() (string, error) { t.Fatal("unexpected home selection"); return "", errMemory },
		uid:          func() (uint32, bool) { t.Fatal("unexpected uid selection"); return 0, false },
		availability: func(string) string { return "unavailable" }, platform: "linux",
	}
}
func setupTestDecode(t *testing.T, raw []byte) memorySetupReport {
	t.Helper()
	var r memorySetupReport
	if err := json.Unmarshal(raw, &r); err != nil || r.Version != 2 {
		t.Fatalf("invalid v2 report: %s (%v)", raw, err)
	}
	return r
}
func setupPublicInventory(t *testing.T, r memoryInventoryReport, raw []byte) {
	t.Helper()
	expected, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Inventory json.RawMessage `json:"inventory"`
	}
	if json.Unmarshal(raw, &got) != nil {
		t.Fatal("invalid envelope")
	}
	var a, b any
	if json.Unmarshal(expected, &a) != nil || json.Unmarshal(got.Inventory, &b) != nil || !reflect.DeepEqual(a, b) {
		t.Fatalf("collector fields changed\nexpected %s\ngot %s", expected, got.Inventory)
	}
}

func TestMemoryInventorySetupStrictRequest(t *testing.T) {
	base := t.TempDir()
	dirs := []string{filepath.Join(base, "current"), filepath.Join(base, "legacy")}
	cfg := filepath.Join(base, "loop.yaml")
	standard := filepath.Join(base, "routes.yaml")
	deps := setupTestDeps(t)
	calls := 0
	checked := []string{}
	deps.locations = func(d, _ string, _ error) ([]string, error) {
		if d != "selected" {
			t.Fatal(d)
		}
		return dirs, nil
	}
	deps.directory = func(p string) (string, error) {
		checked = append(checked, p)
		return filepath.Join(base, "different-canonical"), nil
	}
	deps.captureReferences = setupTestCapture(func(ctx context.Context, req memoryInventoryRequest) (memoryInventoryReport, error) {
		calls++
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) <= 0 || time.Until(deadline) > 10*time.Second {
			t.Fatal("missing cooperative deadline")
		}
		if !req.SetupAdmission || req.StandardRoutesPath != standard || req.MaxAcquireBytes != inventoryAcquireMax || req.MaxOutputBytes != inventoryMetadataMax {
			t.Fatal("strict request changed", req)
		}
		expected := memoryInventoryRequest{SetupAdmission: true, StandardRoutesPath: standard, MaxAcquireBytes: inventoryAcquireMax, MaxOutputBytes: inventoryMetadataMax,
			Registries: []memoryInventoryRegistry{{"registry:0:" + memoryDigest(dirs[0]), dirs[0], true}, {"registry:1:" + memoryDigest(dirs[1]), dirs[1], true}},
			Explicit:   []memoryInventoryExplicit{{"explicit_config", "explicit:0:" + memoryDigest(cfg), cfg}, {"explicit_config", "explicit:1:" + memoryDigest(cfg), cfg}}}
		if !reflect.DeepEqual(req, expected) {
			t.Fatalf("exact ordered request changed: %#v", req)
		}
		return memorySetupUnobserved(req), nil
	})
	code, raw, _ := setupTestCall(t, deps, "--directory", "selected", "--config", cfg, "--config", cfg, "--standard-routes", standard)
	if code != exitFailed || calls != 1 || !reflect.DeepEqual(checked, dirs) {
		t.Fatal(code, calls, checked)
	}
	got := setupTestDecode(t, raw)
	if got.StandardRoutesSelector == nil || got.StandardRoutesSelector.Ref != inventoryRef("standard_routes", standard) || got.StandardRoutesSelector.Path != "" {
		t.Fatal(got)
	}
	if strings.Contains(string(raw), cfg) || strings.Contains(string(raw), standard) {
		t.Fatal("public selector leaked")
	}
}

func TestMemoryInventorySetupExactRows(t *testing.T) {
	zero := 0
	two := 2
	report := memoryInventoryReport{Sources: []memoryInventorySource{
		{Ref: inventoryRef("optional"), Status: "absent_optional", Entries: &zero},
		{Ref: inventoryRef("required"), Required: true, Status: "unavailable"},
		{Ref: inventoryRef("empty"), Status: "captured", Entries: &zero},
		{Ref: inventoryRef("invalid"), Status: "invalid"},
		{Ref: inventoryRef("known"), Status: "captured", Entries: &two},
	}, GlobalCoverage: "unavailable", WorkMapping: "not_assessed", RuntimeCoverage: "unavailable", AutoAction: "none", ReservedBytes: 9182, AcceptedBytes: 201, Limitations: []string{"selected_sources_only", "alias_equivalence_unassessed"}}
	for i, status := range []string{"unreconciled", "unprocessed", "unavailable", "incomplete", "mismatch", "captured"} {
		report.Occurrences = append(report.Occurrences, memoryInventoryOccurrence{Ref: inventoryRef("source", fmt.Sprint(i)), SourceRef: inventoryRef("source"), Status: status, Reasons: []string{"alias_equivalence_unassessed", "reference_capture_drift"}, RepeatedReference: "repeat", RuntimeGroup: "shared"})
	}
	deps := setupTestDeps(t)
	calls := 0
	deps.captureReferences = setupTestCapture(func(context.Context, memoryInventoryRequest) (memoryInventoryReport, error) {
		calls++
		return report, nil
	})
	for _, status := range []string{"unavailable", "embedded_available", "override_available"} {
		deps.availability = func(string) string { return status }
		code, raw, _ := setupTestCall(t, deps)
		if code != exitFailed {
			t.Fatal(code)
		}
		setupPublicInventory(t, report, raw)
		r := setupTestDecode(t, raw)
		if r.SourceStatus != status || !r.SourceOnly || r.ObjectiveComplete || r.ConfiguredLoopUniverse != nil || r.Installation != "unverified" || r.Verdict != "cannot_assess" {
			t.Fatal(r)
		}
	}
	if calls != 3 {
		t.Fatal(calls)
	}
}

func TestMemoryInventorySetupSelectionRefusal(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "registry")
	cfg := filepath.Join(base, "loop.yaml")
	for _, mode := range []string{"conflict", "policy", "nonclean", "invalid-utf8", "invalid-standard", "metadata-overflow"} {
		t.Run(mode, func(t *testing.T) {
			deps := setupTestDeps(t)
			selected := []string{dir}
			extra := []string{"--directory", dir, "--config", cfg}
			if mode == "nonclean" {
				selected[0] = dir + string(filepath.Separator) + ".."
			}
			if mode == "invalid-utf8" {
				selected[0] += "\xff"
			}
			if mode == "invalid-standard" {
				extra = append(extra, "--standard-routes", "relative")
			}
			if mode == "metadata-overflow" {
				for i := 0; i < 350; i++ {
					selected = append(selected, filepath.Join(base, strings.Repeat("a", 3500)+fmt.Sprint(i)))
				}
			}
			deps.locations = func(string, string, error) ([]string, error) {
				if mode == "conflict" {
					return selected, errors.New("fictional-private-error")
				}
				return selected, nil
			}
			deps.directory = func(string) (string, error) {
				if mode != "policy" {
					t.Fatal("metadata was not validated first")
				}
				return "", errors.New("fictional-private-error")
			}
			_, raw, diagnostic := setupTestCall(t, deps, extra...)
			r := setupTestDecode(t, raw)
			if r.Inventory == nil { // Unrepresentable selection is refused before acquisition.
				if mode != "metadata-overflow" || r.ReferenceInventory != nil || r.Reason != "selection_unavailable" {
					t.Fatal(r)
				}
				return
			}
			if r.Inventory.EnumerationComplete || r.Inventory.ConfigCoverageComplete || r.SourceStatus != "not_assessed" || len(r.Inventory.Occurrences) != 1 {
				t.Fatal(r)
			}
			row := r.Inventory.Occurrences[0]
			if row.Ref != inventoryRef("explicit_config", "explicit:0:"+memoryDigest(cfg)) || row.Status != "unprocessed" || !reflect.DeepEqual(row.Reasons, []string{"selection_unavailable"}) {
				t.Fatal(row)
			}
			for i, s := range r.Inventory.Sources {
				if s.Ref != inventoryRef(fmt.Sprintf("registry:%d:%s", i, memoryDigest(selected[i]))) || s.Entries != nil || s.Status != "unavailable" {
					t.Fatal(s)
				}
			}
			if strings.Contains(string(raw)+diagnostic, "fictional-private-error") {
				t.Fatal("error leaked")
			}
		})
	}
	for _, n := range []int{256, 257} {
		deps := setupTestDeps(t)
		calls := 0
		deps.captureReferences = setupTestCapture(func(_ context.Context, req memoryInventoryRequest) (memoryInventoryReport, error) {
			calls++
			if len(req.Explicit) != 256 {
				t.Fatal(len(req.Explicit))
			}
			return memorySetupUnobserved(req), nil
		})
		args := []string{}
		for i := 0; i < n; i++ {
			args = append(args, "--config", cfg)
		}
		code, raw, diagnostic := setupTestCall(t, deps, args...)
		if n == 256 {
			if code != exitFailed || calls != 1 || len(setupTestDecode(t, raw).Inventory.Occurrences) != 256 {
				t.Fatal(code, calls)
			}
		} else if code != exitUsage || calls != 0 || len(raw) != 0 || diagnostic != "memory setup unavailable\n" {
			t.Fatal("partial CLI acceptance", code, calls, string(raw), diagnostic)
		}
	}
}

func TestMemoryInventorySetupPublicPrivate(t *testing.T) {
	p := filepath.Join(t.TempDir(), "private-config.yaml")
	c := &config.Config{}
	c.Loop.Name = "captured-example-loop"
	c.Loop.StateDir = filepath.Join(filepath.Dir(p), "captured-state")
	c.Loop.Prompt = "fictional-prompt-secret"
	c.Loop.PromptFile = "fictional-prompt-file-secret"
	c.Loop.Account = "fictional-account-secret"
	c.Loop.Network.Command = []string{"fictional-command-secret"}
	sources := []config.SourceCapture{{Kind: config.SourceConfig, Path: p, SHA256: "private-hash-a", Bytes: 19}, {Kind: config.SourceFallbacks, Path: filepath.Join(filepath.Dir(p), "fallbacks.yaml"), SHA256: "private-hash-b", Bytes: 41, Problem: "unavailable"}}
	row := memoryInventoryOccurrence{Ref: inventoryRef("declared-source", "declared-occurrence"), SourceRef: inventoryRef("declared-source"), SourceID: "declared-source", OccurrenceID: "declared-occurrence", RegistrationID: "declared-registration", ConfigPath: p, DeclaredLoop: "declared-example-loop", DeclaredState: "declared-state", Status: "mismatch", Reasons: []string{"registered_loop_mismatch", "reference_capture_drift"}, Capture: config.CapturedConfig{Config: c, Sources: sources, Complete: false}}
	report := memoryInventoryReport{Sources: []memoryInventorySource{{Ref: inventoryRef("declared-source"), ID: "declared-source", Path: p, SHA256: "registry-hash", Status: "invalid"}}, Occurrences: []memoryInventoryOccurrence{row}}
	req := memoryInventoryRequest{StandardRoutesPath: filepath.Join(filepath.Dir(p), "standard.yaml")}
	for _, private := range []bool{false, true} {
		raw, err := json.Marshal(memorySetupEnvelope(&report, req, private, "unavailable", ""))
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{"fictional-prompt-secret", "fictional-prompt-file-secret", "fictional-account-secret", "fictional-command-secret", `"PromptFile":`, `"Config":`, `"prompt_file":`} {
			if bytes.Contains(raw, []byte(secret)) {
				t.Fatal("nonallowlisted config leaked", secret)
			}
		}
		got := setupTestDecode(t, raw)
		if private {
			q := got.Inventory.Occurrences[0].Private
			expected := &memorySetupOccurrencePrivate{SourceID: row.SourceID, OccurrenceID: row.OccurrenceID, RegistrationID: row.RegistrationID, ConfigPath: p, DeclaredLoop: row.DeclaredLoop, DeclaredState: row.DeclaredState, CapturedLoop: c.Loop.Name, CapturedState: c.Loop.StateDir, Sources: []memorySetupCaptureSource{{"config", p, "private-hash-a", 19, ""}, {"fallbacks", sources[1].Path, "private-hash-b", 41, "unavailable"}}}
			if !reflect.DeepEqual(q, expected) || got.StandardRoutesSelector.Path != req.StandardRoutesPath {
				t.Fatal("private allowlist changed", q)
			}
			if got.Inventory.Sources[0].Private.ID != "declared-source" || got.Inventory.Sources[0].Private.SHA256 != "registry-hash" {
				t.Fatal("source metadata lost")
			}
			// Removing the private appendages must reproduce every public field exactly.
			var obj map[string]any
			_ = json.Unmarshal(raw, &obj)
			inv := obj["inventory"].(map[string]any)
			for _, key := range []string{"sources", "occurrences"} {
				for _, item := range inv[key].([]any) {
					delete(item.(map[string]any), "private")
				}
			}
			stripped, _ := json.Marshal(obj)
			setupPublicInventory(t, report, stripped)
		} else {
			setupPublicInventory(t, report, raw)
			for _, secret := range []string{p, "declared-source", "declared-example-loop", "private-hash-a", "registry-hash"} {
				if bytes.Contains(raw, []byte(secret)) {
					t.Fatal("private metadata leaked", secret)
				}
			}
		}
	}
}

type setupTestWriter struct {
	calls int
	short bool
	fail  bool
	bytes []byte
}

func (w *setupTestWriter) Write(p []byte) (int, error) {
	w.calls++
	w.bytes = append(w.bytes, p...)
	if w.fail {
		return 0, io.ErrClosedPipe
	}
	if w.short {
		return len(p) - 1, nil
	}
	return len(p), nil
}
func TestMemoryInventorySetupWholeOutput(t *testing.T) {
	req := memorySetupRequest(nil, []string{filepath.Join(t.TempDir(), "loop.yaml")}, "", "explicit")
	report := memorySetupUnobserved(req)
	report.Occurrences[0].DeclaredLoop = strings.Repeat("x", 2048)
	for _, private := range []bool{false, true} {
		envelope := memorySetupEnvelope(&report, req, private, "unavailable", "")
		encoded, _ := json.Marshal(envelope)
		for _, budget := range []int{1, len(encoded), len(encoded) + 1} {
			out := &setupTestWriter{}
			var diag bytes.Buffer
			code := memorySetupWrite(env{stdout: out, stderr: &diag}, envelope, budget)
			if code != exitFailed || len(out.bytes) > budget || out.calls > 1 {
				t.Fatal("unbounded/multiple output")
			}
			if budget == 1 {
				if out.calls != 0 || diag.String() != "memory setup unavailable\n" {
					t.Fatal("minimum refusal failed")
				}
				continue
			}
			r := setupTestDecode(t, out.bytes)
			if budget == len(encoded)+1 {
				if r.Inventory == nil || !bytes.Equal(out.bytes, append(encoded, '\n')) {
					t.Fatal("exact newline boundary failed")
				}
			} else if r.Inventory != nil || r.Reason != "output_unavailable" || !r.SourceOnly || r.Installation != "unverified" || r.SourceStatus != "not_assessed" {
				t.Fatal("partial inventory escaped bound")
			}
		}
	}
	// Public collector metadata fits; private expansion alone must still refuse.
	pub, _ := json.Marshal(memorySetupEnvelope(&report, req, false, "unavailable", ""))
	var out bytes.Buffer
	memorySetupWrite(env{stdout: &out}, memorySetupEnvelope(&report, req, true, "unavailable", ""), len(pub)+1)
	if setupTestDecode(t, out.Bytes()).Inventory != nil {
		t.Fatal("private expansion escaped wrapper limit")
	}
	for _, w := range []*setupTestWriter{{short: true}, {fail: true}} {
		var diag bytes.Buffer
		memorySetupWrite(env{stdout: w, stderr: &diag}, memorySetupEnvelope(&report, req, false, "unavailable", ""), memoryMax)
		if w.calls != 1 || diag.String() != "memory setup unavailable\n" {
			t.Fatal("write failure ignored or retried", w.calls, diag.String())
		}
	}
}

func TestMemoryInventorySetupVersionCompatibility(t *testing.T) {
	var helpOut, helpErr bytes.Buffer
	if run(context.Background(), []string{"--help"}, &helpOut, &helpErr) != exitUsage || helpOut.Len() != 0 || !strings.Contains(helpErr.String(), "Manual memory setup preview, inspection and brief\n                           Optional --source-root selects a trusted development override") || strings.Contains(helpErr.String(), "--source-root required") {
		t.Fatal("memory help does not match optional development override")
	}
	for _, args := range [][]string{{"--unknown=fictional-secret"}, {"--max-bytes", "fictional-secret"}, {"--config", "fictional-secret"}, {"--private=fictional-secret"}, {"fictional-secret"}} {
		code, raw, diagnostic := setupTestCall(t, setupTestDeps(t), args...)
		if code != exitUsage || len(raw) != 0 || diagnostic != "memory setup unavailable\n" {
			t.Fatal("unsanitized usage", code, string(raw), diagnostic)
		}
	}
	var out, diag bytes.Buffer
	if memorySetupCommand(env{stdout: &out, stderr: &diag}, []string{"--all"}, setupTestDeps(t)) != exitUsage || out.Len() != 0 || diag.String() != "memory setup unavailable\n" {
		t.Fatal("required flags")
	}
	for _, args := range [][]string{{"--max-bytes", "0"}, {"--max-bytes", "1048577"}, {"--source-root", "relative"}} {
		code, raw, _ := setupTestCall(t, setupTestDeps(t), args...)
		if code != exitFailed {
			t.Fatal(code)
		}
		if len(raw) > 0 && setupTestDecode(t, raw).Inventory != nil {
			t.Fatal("invalid request acquired inventory")
		}
	}
	deps := setupTestDeps(t)
	deps.platform = "windows"
	_, raw, _ := setupTestCall(t, deps)
	if r := setupTestDecode(t, raw); r.Reason != "unsupported_platform" || r.Inventory != nil {
		t.Fatal(r)
	}
	for _, op := range []string{"inspect", "brief"} {
		code, raw := memoryTestCall(op, "--source-root", "relative")
		var r struct {
			Version   int
			Operation string
		}
		if code != exitFailed || json.Unmarshal([]byte(raw), &r) != nil || r.Version != 1 || r.Operation != op {
			t.Fatal("v1 refusal changed", raw)
		}
	}
	if runtime.GOOS == "windows" {
		code, raw := memoryTestCall("setup", "--all", "--preview", "--json")
		if code != exitFailed || setupTestDecode(t, []byte(raw)).Reason != "unsupported_platform" {
			t.Fatal("native unsupported setup")
		}
		for _, op := range []string{"inspect", "brief"} {
			code, raw := memoryTestCall(op)
			if code != exitFailed || !strings.Contains(raw, `"version":1`) {
				t.Fatal("native v1 platform refusal", raw)
			}
		}
	}
	deps = setupTestDeps(t)
	deps.captureReferences = setupTestCapture(func(context.Context, memoryInventoryRequest) (memoryInventoryReport, error) {
		return memoryInventoryReport{}, errors.New("fictional-parser-secret")
	})
	_, raw, _ = setupTestCall(t, deps)
	if r := setupTestDecode(t, raw); r.Reason != "inventory_unavailable" || r.Inventory != nil || bytes.Contains(raw, []byte("fictional-parser-secret")) {
		t.Fatal(r)
	}
}

func TestMemoryInventorySetupRealCollector(t *testing.T) {
	isolateMemorySetupHome(t)
	memorySupported(t)
	dir, path, entry, _ := memoryInventoryFixture(t)
	deps := memorySetupDependencies()
	deps.availability = func(string) string { return "unavailable" }
	calls := 0
	deps.captureReferences = setupTestCapture(func(ctx context.Context, req memoryInventoryRequest) (memoryInventoryReport, error) {
		calls++
		return captureMemoryInventory(ctx, req)
	})
	code, raw, _ := setupTestCall(t, deps, "--directory", dir, "--config", path, "--config", path, "--private")
	r := setupTestDecode(t, raw)
	refs := []string{inventoryRef("registry:0:"+memoryDigest(dir), entry.ID), inventoryRef("explicit_config", "explicit:0:"+memoryDigest(path)), inventoryRef("explicit_config", "explicit:1:"+memoryDigest(path))}
	if code != exitFailed || calls != 1 || r.Inventory == nil || len(r.Inventory.Occurrences) != 3 {
		t.Fatal(code, calls, r)
	}
	for i, row := range r.Inventory.Occurrences {
		if row.Ref != refs[i] || row.Status != "captured" || row.Private.CapturedLoop != entry.Loop || row.Private.Sources[0].SHA256 != memoryDigest(inventoryFixtureConfig) {
			t.Fatal("capture identity lost", row)
		}
	}
	// Directory policy may resolve a link, but acquisition must see and refuse it.
	alias := filepath.Join(t.TempDir(), "registry-link")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	_, raw, _ = setupTestCall(t, deps, "--directory", alias, "--config", path)
	r = setupTestDecode(t, raw)
	if r.Inventory == nil || r.Inventory.Sources[0].Entries != nil || r.Inventory.Sources[0].Status == "captured" || r.Inventory.Occurrences[0].Status != "captured" {
		t.Fatal("final directory link acquired or unrelated config lost", r)
	}
}

func TestMemoryInventorySetupCollectorInteraction(t *testing.T) {
	// Inject only config acquisition. Any registry or non-selected path access is a trap.
	// No WORK, prompt, state, provider, control or graph access is available to this seam.
	path := filepath.Join(t.TempDir(), "loop.yaml")
	for _, mode := range []string{"drift-budget", "drift-cancel", "drift-failed", "drift-incomplete", "stable", "mismatch"} {
		t.Run(mode, func(t *testing.T) {
			deps := setupTestDeps(t)
			calls := 0
			var captured memoryInventoryReport
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			deps.captureReferences = setupTestCapture(func(_ context.Context, req memoryInventoryRequest) (memoryInventoryReport, error) {
				if mode == "drift-budget" || mode == "stable" {
					req.MaxAcquireBytes = 4 * (config.CaptureMaxBytes + 1)
				}
				// Mismatch uses one declared registry entry and the same config captures.
				access := memoryInventoryIO{registry: func(string) ([]byte, error) { t.Fatal("unexpected registry/WORK/runtime read"); return nil, errMemory }, config: func(p string, o config.CaptureOptions) (config.CapturedConfig, error) {
					calls++
					if p != path || !o.PrivateNoFollow || o.StandardRoutesPath != "" {
						t.Fatal("unexpected read or weakened admission", p, o)
					}
					if calls == 3 && mode == "drift-failed" {
						return config.CapturedConfig{}, errors.New("fictional-parser-secret")
					}
					c := &config.Config{}
					c.Loop.Name = "example-loop"
					c.Loop.StateDir = filepath.Join(filepath.Dir(path), "state")
					c.Loop.PromptFile = filepath.Join(filepath.Dir(path), "WORK-must-not-open.md")
					hash := "a"
					if calls > 1 && mode != "stable" {
						hash = "b"
					}
					if calls == 2 && mode == "drift-cancel" {
						cancel()
					}
					return config.CapturedConfig{Config: c, Complete: !(calls == 3 && mode == "drift-incomplete"), Sources: []config.SourceCapture{{Kind: config.SourceConfig, Path: path, SHA256: hash, Bytes: 23}}}, nil
				}}
				if mode == "mismatch" {
					req.Registries = []memoryInventoryRegistry{{"declared", filepath.Dir(path), true}}
					access.registry = func(p string) ([]byte, error) {
						if p != filepath.Dir(path) {
							t.Fatal("unexpected registry read")
						}
						return json.Marshal(map[string]any{"schemaVersion": 1, "entries": []map[string]any{{"id": "loop_00000000000000000000000000000001", "loop": "different-loop", "configPath": path, "stateDir": filepath.Join(filepath.Dir(path), "different-state")}}})
					}
				}
				var err error
				captured, err = collectMemoryInventory(ctx, req, access)
				return captured, err
			})
			_, raw, _ := setupTestCall(t, deps, "--config", path, "--config", path, "--config", path)
			setupPublicInventory(t, captured, raw)
			r := setupTestDecode(t, raw)
			rows := r.Inventory.Occurrences
			if len(rows) < 3 {
				t.Fatal("fixture lost rows", r)
			}
			if mode == "mismatch" {
				if rows[0].Status != "mismatch" || !inventoryHas(rows[0].memoryInventoryOccurrence, "reference_capture_drift") {
					t.Fatal("mismatch fixture not exercised", rows)
				}
				return
			}
			want := "unprocessed"
			if mode == "drift-failed" {
				want = "unavailable"
			}
			if mode == "drift-incomplete" {
				want = "incomplete"
			}
			if rows[2].Status != want {
				t.Fatal("MI-R1 state lost", rows[2])
			}
			if mode != "stable" && rows[0].Status != "unreconciled" {
				t.Fatal("actual drift lost", rows[0])
			}
			if mode == "stable" && inventoryHas(rows[0].memoryInventoryOccurrence, "reference_capture_drift") {
				t.Fatal("manufactured drift")
			}
		})
	}
}

func TestMemoryInventorySetupSelectedSources(t *testing.T) {
	isolateMemorySetupHome(t)
	memorySupported(t)
	const fallbacks = "version: 1\ncandidates:\n  - id: fictional-fallback\n    adapter: bb\n    provider: codex\n    bb: {thread: thr_example456}\n"
	const standard = "version: 1\nroutes:\n  - id: fictional-route\n    provider: claude-code\n    model: example-model\n    effort: high\n    group: example-account\n    enter: same_conversation\n"
	for _, mode := range []string{"inline-unused-selector", "fallback", "fallback-missing", "standard-omitted", "standard-invalid", "standard-valid"} {
		t.Run(mode, func(t *testing.T) {
			dir, path, _, _ := memoryInventoryFixture(t)
			source := filepath.Join(filepath.Dir(path), "routes.yaml")
			body := inventoryFixtureConfig
			if strings.HasPrefix(mode, "fallback") {
				body += "  fallbacks: routes.yaml\n"
			}
			if strings.HasPrefix(mode, "standard") {
				body += "  routes: standard\n"
			}
			inventoryWrite(t, path, []byte(body))
			data := standard
			if mode == "fallback" {
				data = fallbacks
			}
			if mode == "standard-invalid" {
				data = "fictional-invalid-route-content"
			}
			if mode != "fallback-missing" {
				inventoryWrite(t, source, []byte(data))
			}
			// Even a valid ambient selector is not permission to acquire standard routes.
			t.Setenv("LOOPTENDER_ROUTES_FILE", source)
			args := []string{"--directory", dir, "--private"}
			if mode != "standard-omitted" {
				args = append(args, "--standard-routes", source)
			}
			deps := memorySetupDependencies()
			deps.availability = func(string) string { return "unavailable" }
			_, raw, _ := setupTestCall(t, deps, args...)
			r := setupTestDecode(t, raw)
			if r.Inventory == nil || len(r.Inventory.Occurrences) != 1 {
				t.Fatal("missing occurrence", r)
			}
			row := r.Inventory.Occurrences[0]
			want := "captured"
			if mode == "fallback-missing" {
				want = "unavailable"
			}
			if mode == "standard-omitted" || mode == "standard-invalid" {
				want = "incomplete"
			}
			if row.Status != want || row.Private == nil || row.Private.Sources[0].SHA256 != memoryDigest(body) {
				t.Fatal(mode, row)
			}
			if mode == "inline-unused-selector" {
				if len(row.Private.Sources) != 1 || r.StandardRoutesSelector == nil {
					t.Fatal("unused selector acquired or lost")
				}
			} else {
				if len(row.Private.Sources) != 2 {
					t.Fatal("selected source lost", row)
				}
				second := row.Private.Sources[1]
				if mode == "fallback" || mode == "standard-valid" {
					if second.Path != source || second.SHA256 != memoryDigest(data) || !row.Private.Complete {
						t.Fatal("same-capture evidence changed", row)
					}
				}
				if mode == "standard-omitted" && (second.Path != "" || second.SHA256 != "" || row.Private.Complete) {
					t.Fatal("ambient standard routes acquired", row)
				}
			}
		})
	}
}

func TestMemoryInventorySetupReservationAndCancellation(t *testing.T) {
	base := t.TempDir()
	dirs := []string{filepath.Join(base, "current"), filepath.Join(base, "legacy")}
	path := filepath.Join(base, "loop.yaml")
	for _, mode := range []string{"budget", "before", "during"} {
		t.Run(mode, func(t *testing.T) {
			deps := setupTestDeps(t)
			deps.locations = func(string, string, error) ([]string, error) { return dirs, nil }
			deps.directory = func(p string) (string, error) { return p, nil }
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "before" {
				cancel()
			}
			regs, configs := 0, 0
			var captured memoryInventoryReport
			deps.captureReferences = setupTestCapture(func(_ context.Context, req memoryInventoryRequest) (memoryInventoryReport, error) {
				var err error
				captured, err = collectMemoryInventory(ctx, req, memoryInventoryIO{
					registry: func(p string) ([]byte, error) {
						if p != dirs[regs] {
							t.Fatal("registry order")
						}
						regs++
						return []byte(`{"schemaVersion":1,"entries":[]}`), nil
					},
					config: func(p string, o config.CaptureOptions) (config.CapturedConfig, error) {
						configs++
						if p != path || !o.PrivateNoFollow {
							t.Fatal("unexpected acquisition")
						}
						if mode == "during" {
							cancel()
						}
						c := &config.Config{}
						c.Loop.Name = "example-loop"
						c.Loop.StateDir = filepath.Join(base, "state")
						return config.CapturedConfig{Config: c, Complete: true, Sources: []config.SourceCapture{{Kind: config.SourceConfig, Path: path, SHA256: "same", Bytes: 11}}}, nil
					},
				})
				return captured, err
			})
			args := []string{"--directory", dirs[0]}
			for i := 0; i < 6; i++ {
				args = append(args, "--config", path)
			}
			_, raw, _ := setupTestCall(t, deps, args...)
			setupPublicInventory(t, captured, raw)
			r := setupTestDecode(t, raw)
			if len(r.Inventory.Occurrences) != 6 || r.Inventory.ConfigCoverageComplete {
				t.Fatal(r)
			}
			acquired := 4
			reason := "budget_unavailable"
			if mode == "before" {
				acquired = 0
				reason = "cancelled"
			}
			if mode == "during" {
				acquired = 1
				reason = "cancelled"
			}
			if configs != acquired {
				t.Fatal("reservation/cancellation did not bound capture", configs)
			}
			for i, row := range r.Inventory.Occurrences {
				if row.Ref != inventoryRef("explicit_config", fmt.Sprintf("explicit:%d:%s", i, memoryDigest(path))) {
					t.Fatal("late ID changed")
				}
				if i >= acquired && (row.Status != "unprocessed" || !inventoryHas(row.memoryInventoryOccurrence, reason)) {
					t.Fatal("late observation lost", row)
				}
			}
			if mode == "before" {
				if regs != 0 || r.Inventory.ReservedBytes != 0 {
					t.Fatal("cancelled source read")
				}
				for _, s := range r.Inventory.Sources {
					if s.Entries != nil {
						t.Fatal("unknown source called empty")
					}
				}
			} else if r.Inventory.ReservedBytes != 2*(inventoryRegistryMax+1)+int64(acquired)*2*(config.CaptureMaxBytes+1) {
				t.Fatal("reservation changed", r.Inventory.ReservedBytes)
			}
		})
	}
}

func TestMemoryInventorySetupAliasGroups(t *testing.T) {
	base := t.TempDir()
	paths := []string{filepath.Join(base, "first", "loop.yaml"), filepath.Join(base, "alias", "loop.yaml"), filepath.Join(base, "first", "loop.yaml")}
	for _, shared := range []bool{false, true} {
		deps := setupTestDeps(t)
		var captured memoryInventoryReport
		deps.captureReferences = setupTestCapture(func(ctx context.Context, req memoryInventoryRequest) (memoryInventoryReport, error) {
			var err error
			captured, err = collectMemoryInventory(ctx, req, memoryInventoryIO{config: func(p string, o config.CaptureOptions) (config.CapturedConfig, error) {
				if p != paths[0] && p != paths[1] {
					t.Fatal("unexpected path")
				}
				c := &config.Config{}
				c.Loop.Name = "example-loop"
				c.Loop.StateDir = filepath.Join(filepath.Dir(p), "state")
				if shared {
					c.Loop.StateDir = filepath.Join(base, "shared-state")
				}
				return config.CapturedConfig{Config: c, Complete: true, Sources: []config.SourceCapture{{Kind: config.SourceConfig, Path: p, SHA256: "same", Bytes: 10}}}, nil
			}})
			return captured, err
		})
		args := []string{}
		for _, p := range paths {
			args = append(args, "--config", p)
		}
		_, raw, _ := setupTestCall(t, deps, args...)
		setupPublicInventory(t, captured, raw)
		rows := setupTestDecode(t, raw).Inventory.Occurrences
		for i, row := range rows {
			if row.Ref != inventoryRef("explicit_config", fmt.Sprintf("explicit:%d:%s", i, memoryDigest(paths[i]))) || !inventoryHas(row.memoryInventoryOccurrence, "alias_equivalence_unassessed") {
				t.Fatal("alias identity lost", row)
			}
		}
		if rows[0].RepeatedReference == "" || rows[0].RepeatedReference != rows[2].RepeatedReference || rows[1].RepeatedReference != "" {
			t.Fatal("spelling conflated", rows)
		}
		if shared {
			if rows[0].RuntimeGroup == "" || rows[0].RuntimeGroup != rows[1].RuntimeGroup {
				t.Fatal("runtime group lost")
			}
		} else if rows[0].RuntimeGroup == rows[1].RuntimeGroup {
			t.Fatal("relative bases conflated")
		}
	}
}

func TestMemoryInventorySetupSelectionRoles(t *testing.T) {
	base := t.TempDir()
	dirs := []string{filepath.Join(base, "current"), filepath.Join(base, "legacy")}
	for _, selection := range []string{"default", "explicit"} {
		req := memorySetupRequest(dirs, nil, "", selection)
		report := memorySetupUnobserved(req)
		raw, err := json.Marshal(memorySetupEnvelope(&report, req, true, "not_assessed", "selection_unavailable"))
		if err != nil {
			t.Fatal(err)
		}
		rows := setupTestDecode(t, raw).Inventory.Sources
		for i, row := range rows {
			want := "explicit_required"
			if selection == "default" {
				want = "current_discovery"
				if i == 1 {
					want = "legacy_discovery"
				}
			}
			if row.Private == nil || row.Private.Role != want || row.Private.ID != req.Registries[i].ID || row.Required != (selection != "default") {
				t.Fatal("selection role lost", row)
			}
		}
	}
}

// Existing collector-boundary fixtures retain their exact assertions; new
// reference wiring fixtures exercise the actual producer separately.
func setupTestCapture(capture func(context.Context, memoryInventoryRequest) (memoryInventoryReport, error)) func(context.Context, memoryReferenceRequest) (memoryReferenceInventoryResult, error) {
	return func(ctx context.Context, req memoryReferenceRequest) (memoryReferenceInventoryResult, error) {
		r, e := capture(ctx, req.Inventory)
		return memoryReferenceInventoryResult{Producer: memoryReferenceResult{Selection: req, EnumerationComplete: true, Observations: []memoryReferenceObservation{}, References: []memoryInventoryExplicit{}}, Collector: r, OriginalExplicit: req.Inventory.Explicit, EnumerationComplete: r.EnumerationComplete, ConfigCoverageComplete: r.ConfigCoverageComplete, ReservedBytes: r.ReservedBytes, AcceptedBytes: r.AcceptedBytes}, e
	}
}
