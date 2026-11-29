package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/textfile"
)

const inventoryFixtureConfig = "version: 1\nloop:\n  name: example-loop\n  state_dir: state\n  adapter: bb\n  bb: {thread: thr_example123}\n  prompt_file: WORK-must-not-open.md\n"

func inventoryWrite(t *testing.T, path string, b []byte) {
	t.Helper()
	if e := os.WriteFile(path, b, 0600); e != nil {
		t.Fatal(e)
	}
}
func memoryInventoryFixture(t *testing.T) (string, string, registry.Entry, []byte) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "registry")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(root, "loop.yaml")
	inventoryWrite(t, path, []byte(inventoryFixtureConfig))
	entry := registry.Entry{ID: "loop_00000000000000000000000000000001", Loop: "example-loop", ConfigPath: path, StateDir: filepath.Join(root, "state")}
	raw, _ := json.Marshal(registry.File{SchemaVersion: 1, Entries: []registry.Entry{entry}})
	inventoryWrite(t, filepath.Join(dir, registry.FileName), raw)
	return dir, path, entry, raw
}
func inventoryRequest(dir, path string) memoryInventoryRequest {
	return memoryInventoryRequest{Registries: []memoryInventoryRegistry{{"private-source", dir, true}}, Explicit: []memoryInventoryExplicit{{"explicit", "one", path}}}
}
func inventoryHas(r memoryInventoryOccurrence, reason string) bool {
	for _, s := range r.Reasons {
		if s == reason {
			return true
		}
	}
	return false
}
func TestMemoryInventoryCapturedOccurrences(t *testing.T) {
	dir, path, entry, raw := memoryInventoryFixture(t)
	req := inventoryRequest(dir, path)
	got, err := captureMemoryInventory(context.Background(), req)
	if err != nil || len(got.Occurrences) != 2 || !got.EnumerationComplete || !got.ConfigCoverageComplete {
		t.Fatalf("lost occurrences: %+v %v", got, err)
	}
	if got.Occurrences[0].RegistrationID != entry.ID || got.Occurrences[1].RegistrationID != "" || got.Occurrences[0].Ref == got.Occurrences[1].Ref {
		t.Fatal("identities conflated")
	}
	sum := sha256.Sum256(raw)
	if got.Sources[0].SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatal("wrong captured hash")
	}
	for _, r := range got.Occurrences {
		if r.RepeatedReference == "" || r.RuntimeGroup == "" || !inventoryHas(r, "alias_equivalence_unassessed") {
			t.Fatal("alias silently certified")
		}
	}
	if got.WorkMapping != "not_assessed" || got.RuntimeCoverage != "unavailable" || got.GlobalCoverage != "unavailable" || got.DeploymentVerified || got.AutoAction != "none" {
		t.Fatal("invented runtime/WORK authority")
	}
	b, _ := json.Marshal(got)
	for _, secret := range []string{dir, path, entry.ID, "private-source", "example-loop", "thr_example123", "WORK-must-not-open", got.Sources[0].SHA256} {
		if strings.Contains(string(b), secret) {
			t.Fatal("private evidence leaked")
		}
	}
	after, e := os.ReadFile(filepath.Join(dir, registry.FileName))
	if e != nil || !bytes.Equal(after, raw) {
		t.Fatal("registry changed")
	}
	// No referenced prompt/WORK or runtime directory exists. Captures must not
	// call ordinary lifecycle, source checking, provider or prompt consumers.
	if _, e := os.Stat(entry.StateDir); !os.IsNotExist(e) {
		t.Fatal("runtime touched")
	}
	again, e := captureMemoryInventory(context.Background(), req)
	b2, _ := json.Marshal(again)
	if e != nil || !bytes.Equal(b, b2) {
		t.Fatal("nondeterministic public projection")
	}
}
func TestMemoryInventorySourceFailures(t *testing.T) {
	dir, path, _, raw := memoryInventoryFixture(t)
	tests := []struct {
		name     string
		required bool
		raw      []byte
		err      error
		status   string
		complete bool
	}{
		{"optional", false, nil, textfile.ErrNotExist, "absent_optional", true},
		{"required", true, nil, textfile.ErrNotExist, "missing_required", false},
		{"close", false, nil, errors.Join(textfile.ErrNotExist, textfile.ErrClose), "unavailable", false},
		{"prefix", false, raw, textfile.ErrNotExist, "unavailable", false},
		{"invalid", true, []byte(`{"schemaVersion":1,"entries":[] ,"secret":true}`), nil, "invalid", false},
		{"oversized", true, bytes.Repeat([]byte(" "), int(inventoryRegistryMax)+1), nil, "unavailable", false},
		{"read", true, raw, textfile.ErrRead, "unavailable", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := inventoryRequest(dir, path)
			req.Registries[0].Required = tt.required
			got, e := collectMemoryInventory(context.Background(), req, memoryInventoryIO{func(string) ([]byte, error) { return tt.raw, tt.err }, config.LoadCaptured})
			if e != nil || got.Sources[0].Status != tt.status || got.EnumerationComplete != tt.complete || len(got.Occurrences) != 1 {
				t.Fatalf("unknown membership became success: %+v %v", got, e)
			}
			if !tt.complete && got.Sources[0].Entries != nil {
				t.Fatal("unknown membership became empty")
			}
			if got.ReservedBytes != inventoryRegistryMax+1+2*(config.CaptureMaxBytes+1) {
				t.Fatal("failed acquisition not charged")
			}
		})
	}
}
func TestMemoryInventoryBudgetCancellationRetention(t *testing.T) {
	dir, path, _, _ := memoryInventoryFixture(t)
	req := inventoryRequest(dir, path)
	for i := 0; i < 300; i++ {
		req.Explicit = append(req.Explicit, memoryInventoryExplicit{"explicit", fmt.Sprint(i), path})
	}
	req.MaxAcquireBytes = inventoryRegistryMax + 1
	got, e := captureMemoryInventory(context.Background(), req)
	if e != nil || len(got.Occurrences) != 302 || got.ConfigCoverageComplete || !inventoryHas(got.Occurrences[301], "budget_unavailable") {
		t.Fatalf("late reference lost: %d %v", len(got.Occurrences), e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls := 0
	access := memoryInventoryIO{func(string) ([]byte, error) { calls++; return nil, nil }, func(string, config.CaptureOptions) (config.CapturedConfig, error) {
		calls++
		return config.CapturedConfig{}, nil
	}}
	got, e = collectMemoryInventory(ctx, req, access)
	if e != nil || calls != 0 || got.EnumerationComplete || len(got.Occurrences) != 301 || got.Sources[0].Entries != nil || !inventoryHas(got.Occurrences[300], "cancelled") {
		t.Fatal("cancelled collection lost known refs or invented registry membership")
	}
}
func TestMemoryInventoryNoRereadAndDrift(t *testing.T) {
	dir, path, _, raw := memoryInventoryFixture(t)
	req := inventoryRequest(dir, path)
	inventoryWrite(t, filepath.Join(dir, registry.FileName), []byte("poisoned-on-disk"))
	calls := 0
	access := memoryInventoryIO{func(string) ([]byte, error) { calls++; return raw, nil }, config.LoadCaptured}
	got, e := collectMemoryInventory(context.Background(), req, access)
	if e != nil || calls != 1 || len(got.Occurrences) != 2 || !got.EnumerationComplete {
		t.Fatal("registry captured bytes reread")
	}
	configCalls := 0
	access.config = func(p string, o config.CaptureOptions) (config.CapturedConfig, error) {
		configCalls++
		if configCalls == 2 {
			inventoryWrite(t, path, []byte(strings.Replace(inventoryFixtureConfig, "example-loop", "changed-loop", 1)))
		}
		return config.LoadCaptured(p, o)
	}
	got, e = collectMemoryInventory(context.Background(), req, access)
	if e != nil || got.ConfigCoverageComplete {
		t.Fatal("changed repeated capture certified")
	}
	for _, r := range got.Occurrences {
		if !inventoryHas(r, "reference_capture_drift") {
			t.Fatal("earlier drift occurrence omitted")
		}
	}
}
func TestMemoryInventoryAliasesAndMismatch(t *testing.T) {
	dir, path, entry, _ := memoryInventoryFixture(t)
	other := filepath.Join(filepath.Dir(path), "alias")
	if e := os.Mkdir(other, 0700); e != nil {
		t.Fatal(e)
	}
	alias := filepath.Join(other, "loop.yaml")
	if e := os.Link(path, alias); e != nil {
		t.Fatal(e)
	}
	req := inventoryRequest(dir, alias)
	got, e := captureMemoryInventory(context.Background(), req)
	if e != nil || len(got.Occurrences) != 2 {
		t.Fatal(e)
	}
	a, b := got.Occurrences[0], got.Occurrences[1]
	if a.Capture.Sources[0].SHA256 != b.Capture.Sources[0].SHA256 || a.Capture.Config.Loop.StateDir == b.Capture.Config.Loop.StateDir || a.Capture.Config.Loop.PromptFile == b.Capture.Config.Loop.PromptFile || b.RepeatedReference != "" {
		t.Fatal("alias spelling collapsed")
	}
	entry.Loop = "different-loop"
	entry.StateDir = filepath.Join(other, "different-state")
	raw, _ := json.Marshal(registry.File{SchemaVersion: 1, Entries: []registry.Entry{entry}})
	inventoryWrite(t, filepath.Join(dir, registry.FileName), raw)
	got, e = captureMemoryInventory(context.Background(), req)
	if e != nil || got.ConfigCoverageComplete || !inventoryHas(got.Occurrences[0], "registered_loop_mismatch") || !inventoryHas(got.Occurrences[0], "registered_runtime_path_not_matched") {
		t.Fatal("declared identity borrowed")
	}
}
func TestMemoryInventoryExternalSourcesAndSharedWork(t *testing.T) {
	_, path, _, _ := memoryInventoryFixture(t)
	for _, addition := range []string{"  fallbacks: missing.yaml\n", "  routes: standard\n"} {
		inventoryWrite(t, path, []byte(inventoryFixtureConfig+addition))
		req := memoryInventoryRequest{Explicit: []memoryInventoryExplicit{{"first", "one", path}, {"second", "two", path}}}
		got, e := captureMemoryInventory(context.Background(), req)
		if e != nil || got.ConfigCoverageComplete || len(got.Occurrences) != 2 || got.WorkMapping != "not_assessed" {
			t.Fatal("external source or shared WORK readiness invented")
		}
		for _, r := range got.Occurrences {
			if r.Status == "captured" {
				t.Fatal("incomplete source certified")
			}
		}
	}
}
func TestMemoryInventoryRequestAndOutputBounds(t *testing.T) {
	dir, path, _, _ := memoryInventoryFixture(t)
	req := inventoryRequest(dir, path)
	got, e := captureMemoryInventory(context.Background(), req)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(got)
	req.MaxOutputBytes = len(b) + 1
	if _, e = captureMemoryInventory(context.Background(), req); e != nil {
		t.Fatal("exact output rejected")
	}
	req.MaxOutputBytes--
	refused, e := captureMemoryInventory(context.Background(), req)
	if e == nil || !reflect.DeepEqual(refused, memoryInventoryReport{}) {
		t.Fatal("partial output emitted")
	}
	invalid := []memoryInventoryRequest{{Registries: []memoryInventoryRegistry{{"unclean", dir + string(filepath.Separator) + ".." + string(filepath.Separator) + "registry", true}}}, {MaxAcquireBytes: inventoryAcquireMax + 1}, {MaxOutputBytes: inventoryMetadataMax + 1}, {Registries: []memoryInventoryRegistry{{"same", dir, true}, {"same", dir, false}}}, {Explicit: []memoryInventoryExplicit{{"x", "one", path}, {"x", "one", path}}}, {Explicit: []memoryInventoryExplicit{{"x", "one", "relative"}}}}
	large := memoryInventoryRequest{}
	for i := 0; i < 1000; i++ {
		large.Explicit = append(large.Explicit, memoryInventoryExplicit{"explicit", fmt.Sprint(i), filepath.Join(filepath.Dir(path), strings.Repeat("x", 2000))})
	}
	invalid = append(invalid, large)
	for _, r := range invalid {
		_, e := collectMemoryInventory(context.Background(), r, memoryInventoryIO{func(string) ([]byte, error) { t.Fatal("invalid request read"); return nil, nil }, nil})
		if e == nil {
			t.Fatal("invalid request admitted")
		}
	}
	empty, e := captureMemoryInventory(context.Background(), memoryInventoryRequest{})
	if e != nil || empty.EnumerationComplete || empty.ConfigCoverageComplete {
		t.Fatal("no sources became complete coverage")
	}
}
func TestMemoryInventoryRegistryDescriptorPrivacy(t *testing.T) {
	dir, _, _, raw := memoryInventoryFixture(t)
	file := filepath.Join(dir, registry.FileName)
	if runtime.GOOS != "windows" {
		if e := os.Chmod(file, 0644); e != nil {
			t.Fatal(e)
		}
		if b, e := readInventoryRegistry(dir); e == nil || b != nil {
			t.Fatal("descriptor privacy not enforced")
		}
		if e := os.Chmod(file, 0600); e != nil {
			t.Fatal(e)
		}
	}
	target := filepath.Join(dir, "target.json")
	inventoryWrite(t, target, raw)
	if e := os.Remove(file); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(target, file); e != nil {
		t.Skipf("symlink unavailable: %v", e)
	}
	if b, e := readInventoryRegistry(dir); e == nil || b != nil {
		t.Fatal("registry symlink admitted")
	}
}

func TestMemoryInventoryUnavailableIsNotDrift(t *testing.T) {
	dir, path, entry, _ := memoryInventoryFixture(t)
	req := inventoryRequest(dir, path)
	req.MaxAcquireBytes = inventoryRegistryMax + 1 + 2*(config.CaptureMaxBytes+1)
	got, e := captureMemoryInventory(context.Background(), req)
	if e != nil || got.Occurrences[0].Status != "captured" || got.Occurrences[1].Status != "unprocessed" {
		t.Fatal("budget status lost", e)
	}
	for _, r := range got.Occurrences {
		if inventoryHas(r, "reference_capture_drift") || !inventoryHas(r, "reference_comparison_unavailable") {
			t.Fatal("unavailable comparison became observed drift")
		}
	}
	// Different declared registry identity does not change the captured bytes.
	entry.Loop = "mismatched-loop"
	raw, _ := json.Marshal(registry.File{SchemaVersion: 1, Entries: []registry.Entry{entry}})
	inventoryWrite(t, filepath.Join(dir, registry.FileName), raw)
	req.MaxAcquireBytes = 0
	got, e = captureMemoryInventory(context.Background(), req)
	if e != nil || got.Occurrences[0].Status != "mismatch" || got.Occurrences[1].Status != "captured" {
		t.Fatal("identity distinction lost")
	}
	for _, r := range got.Occurrences {
		if inventoryHas(r, "reference_capture_drift") {
			t.Fatal("declaration mismatch became byte drift")
		}
	}
}

func TestMemoryInventoryCancellationAfterEnumeration(t *testing.T) {
	dir, path, _, raw := memoryInventoryFixture(t)
	req := inventoryRequest(dir, path)
	req.Registries = append(req.Registries, memoryInventoryRegistry{"second", filepath.Join(dir, "unread"), true})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	got, e := collectMemoryInventory(ctx, req, memoryInventoryIO{func(string) ([]byte, error) { calls++; cancel(); return raw, nil }, func(string, config.CaptureOptions) (config.CapturedConfig, error) {
		t.Fatal("cancelled config acquisition")
		return config.CapturedConfig{}, nil
	}})
	if e != nil || calls != 1 || len(got.Occurrences) != 2 || got.Sources[0].Entries == nil || got.Sources[1].Entries != nil || got.EnumerationComplete {
		t.Fatal("mid-enumeration cancellation lost membership", e)
	}
	for _, r := range got.Occurrences {
		if r.Status != "unprocessed" || !inventoryHas(r, "cancelled") {
			t.Fatal("cancelled row falsely inspected")
		}
	}
}

func TestMemoryInventoryEmptyAndRepeatedRegistry(t *testing.T) {
	dir, path, _, _ := memoryInventoryFixture(t)
	req := inventoryRequest(dir, path)
	req.Registries = append(req.Registries, memoryInventoryRegistry{"second-selection", dir, true})
	got, e := captureMemoryInventory(context.Background(), req)
	if e != nil || len(got.Sources) != 2 || len(got.Occurrences) != 3 || got.Occurrences[0].Ref == got.Occurrences[1].Ref || got.Occurrences[0].RegistrationID != got.Occurrences[1].RegistrationID {
		t.Fatal("registry occurrences collapsed", e)
	}
	inventoryWrite(t, filepath.Join(dir, registry.FileName), []byte(`{"schemaVersion":1,"entries":[]}`))
	req.Registries = req.Registries[:1]
	req.Explicit = nil
	got, e = captureMemoryInventory(context.Background(), req)
	if e != nil || got.Sources[0].Status != "captured" || got.Sources[0].Entries == nil || *got.Sources[0].Entries != 0 || !got.EnumerationComplete || got.GlobalCoverage != "unavailable" || got.DeploymentVerified {
		t.Fatal("empty selected registry misclassified", e)
	}
	if e := os.Remove(filepath.Join(dir, registry.FileName)); e != nil {
		t.Fatal(e)
	}
	got, e = captureMemoryInventory(context.Background(), req)
	if e != nil || got.Sources[0].Entries != nil || got.EnumerationComplete {
		t.Fatal("missing required registry became observed empty", e)
	}
}

func TestMemoryInventoryGroupDriftPreservesObservation(t *testing.T) {
	for _, mode := range []string{"budget", "cancel", "failed", "incomplete", "stable-control"} {
		t.Run(mode, func(t *testing.T) {
			_, path, _, _ := memoryInventoryFixture(t)
			req := memoryInventoryRequest{Explicit: []memoryInventoryExplicit{{"manual", "a", path}, {"manual", "b", path}, {"manual", "c", path}}}
			if mode == "budget" || mode == "stable-control" {
				req.MaxAcquireBytes = 4 * (config.CaptureMaxBytes + 1)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			got, e := collectMemoryInventory(ctx, req, memoryInventoryIO{nil, func(p string, o config.CaptureOptions) (config.CapturedConfig, error) {
				calls++
				if calls == 2 && mode != "stable-control" {
					inventoryWrite(t, path, []byte(inventoryFixtureConfig+"# second observation\n"))
				}
				if calls == 3 && mode == "failed" {
					return config.CapturedConfig{}, textfile.ErrRead
				}
				if calls == 3 && mode == "incomplete" {
					inventoryWrite(t, path, []byte(inventoryFixtureConfig+"  routes: standard\n"))
				}
				c, e := config.LoadCaptured(p, o)
				if calls == 2 && mode == "cancel" {
					cancel()
				}
				return c, e
			}})
			if e != nil || len(got.Occurrences) != 3 || got.ConfigCoverageComplete {
				t.Fatal("fixture not exercised", e)
			}
			expected := "unprocessed"
			if mode == "failed" {
				expected = "unavailable"
			}
			if mode == "incomplete" {
				expected = "incomplete"
			}
			if mode == "stable-control" {
				for _, r := range got.Occurrences {
					if inventoryHas(r, "reference_capture_drift") {
						t.Fatal("stable control drifted")
					}
				}
			} else if !inventoryHas(got.Occurrences[0], "reference_capture_drift") || !inventoryHas(got.Occurrences[1], "reference_capture_drift") {
				t.Fatal("observed drift lost")
			}
			if mode == "budget" && !inventoryHas(got.Occurrences[2], "budget_unavailable") {
				t.Fatal("budget control failed")
			}
			if mode == "cancel" && !inventoryHas(got.Occurrences[2], "cancelled") {
				t.Fatal("cancellation control failed")
			}
			if got.Occurrences[2].Status != expected {
				t.Fatalf("occurrence acquired as %s relabeled %q by another pair's drift", expected, got.Occurrences[2].Status)
			}
		})
	}
}

func TestMemoryInventoryGroupDriftPreservesMismatch(t *testing.T) {
	dir, path, _, _ := memoryInventoryFixture(t)
	req := inventoryRequest(dir, path)
	req.Explicit = append(req.Explicit, memoryInventoryExplicit{"explicit", "two", path})
	calls := 0
	got, err := collectMemoryInventory(context.Background(), req, memoryInventoryIO{readInventoryRegistry, func(p string, o config.CaptureOptions) (config.CapturedConfig, error) {
		calls++
		body := strings.Replace(inventoryFixtureConfig, "example-loop", "different-loop", 1)
		body = strings.Replace(body, "state_dir: state", "state_dir: different-state", 1)
		if calls > 1 {
			body += "# second complete capture\n"
		}
		inventoryWrite(t, path, []byte(body))
		return config.LoadCaptured(p, o)
	}})
	if err != nil || calls != 3 || len(got.Occurrences) != 3 || got.ConfigCoverageComplete {
		t.Fatal("fixture not exercised", err)
	}
	if got.Occurrences[0].Status != "mismatch" || !inventoryHas(got.Occurrences[0], "registered_loop_mismatch") || !inventoryHas(got.Occurrences[0], "registered_runtime_path_not_matched") {
		t.Fatal("group drift erased declared identity mismatch")
	}
	for i, r := range got.Occurrences {
		if !inventoryHas(r, "reference_capture_drift") {
			t.Fatal("group drift lost")
		}
		if i > 0 && r.Status != "unreconciled" {
			t.Fatal("complete drifted capture not marked unreconciled")
		}
	}
}
