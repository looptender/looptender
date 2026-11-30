package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func referenceTestRequest(t *testing.T) memoryReferenceRequest {
	t.Helper()
	base := filepath.Join(t.TempDir(), "fictional")
	return memoryReferenceRequest{ConfigHome: base, Inventory: memoryInventoryRequest{Explicit: []memoryInventoryExplicit{{"explicit_config", "explicit:0", filepath.Join(base, "original.yaml")}, {"explicit_config", "explicit:1", filepath.Join(base, "original.yaml")}}}}
}
func referenceTestCapture(t *testing.T, calls *int) memoryInventoryIO {
	t.Helper()
	return memoryInventoryIO{registry: func(string) ([]byte, error) { t.Fatal("unexpected registry acquisition"); return nil, nil }, config: func(p string, o config.CaptureOptions) (config.CapturedConfig, error) {
		*calls++
		if !o.PrivateNoFollow {
			t.Fatal("lost strict admission")
		}
		return config.CapturedConfig{Config: &config.Config{}, Complete: true, Sources: []config.SourceCapture{{Kind: config.SourceConfig, Path: p, SHA256: strings.Repeat("1", 64), Bytes: 17}}}, nil
	}}
}
func TestMemoryInventoryReferencesCombinedCoverage(t *testing.T) {
	req := referenceTestRequest(t)
	calls := 0
	access := memoryReferenceAccess()
	access.platform = "darwin"
	access.uid = func() (uint32, bool) { return 1, true }
	access.lstat = func(string) (os.FileInfo, error) { return nil, errors.New("fictional unread root") }
	access.inventory = referenceTestCapture(t, &calls)
	r, e := captureMemoryReferenceInventory(context.Background(), req, access)
	if e != nil || calls != 2 || !r.Collector.ConfigCoverageComplete || r.EnumerationComplete || r.ConfigCoverageComplete || len(r.Producer.Observations) != 2 || len(r.Producer.References) != 0 {
		t.Fatalf("zero-reference failure lost: %+v %v", r, e)
	}
	if !reflect.DeepEqual(req.Inventory.Explicit, r.OriginalExplicit) || len(r.Collector.Occurrences) != 2 {
		t.Fatal("original indices changed")
	}
	raw, _ := json.Marshal(r)
	if strings.Contains(string(raw), req.ConfigHome) || strings.Contains(string(raw), "original.yaml") {
		t.Fatal("public projection leaked private paths")
	}
	if r.Producer.Selection.ConfigHome != req.ConfigHome {
		t.Fatal("private selector/provenance lost")
	}
}
func TestMemoryInventoryReferencesNoIO(t *testing.T) {
	for _, platform := range []string{"windows", "plan9"} {
		t.Run(platform, func(t *testing.T) {
			req := referenceTestRequest(t)
			req.Inventory.Registries = []memoryInventoryRegistry{{"registered", filepath.Join(req.ConfigHome, "registry"), true}}
			access := memoryReferenceAccess()
			access.platform = platform
			access.uid = func() (uint32, bool) { t.Fatal("unsupported user lookup"); return 0, false }
			access.lstat = func(string) (os.FileInfo, error) { t.Fatal("unsupported producer IO"); return nil, nil }
			access.inventory = memoryInventoryIO{registry: func(string) ([]byte, error) { t.Fatal("unsupported registry IO"); return nil, nil }, config: func(string, config.CaptureOptions) (config.CapturedConfig, error) {
				t.Fatal("unsupported config IO")
				return config.CapturedConfig{}, nil
			}}
			r, e := captureMemoryReferenceInventory(context.Background(), req, access)
			if e != nil || r.ReservedBytes != 0 || r.ConfigCoverageComplete || r.EnumerationComplete || len(r.Collector.Occurrences) != 2 || r.Collector.Sources[0].Entries != nil || !r.Producer.NoAcquisition {
				t.Fatalf("unsupported became empty/success %+v %v", r, e)
			}
		})
	}
	// Spend the exact entire small pool before a failed root observation. The
	// positive-one boundary must not restore the collector's default 12 MiB.
	req := referenceTestRequest(t)
	req.Inventory.MaxAcquireBytes = 4096
	calls := 0
	access := memoryReferenceAccess()
	access.platform = "darwin"
	access.uid = func() (uint32, bool) { return 1, true }
	access.lstat = func(string) (os.FileInfo, error) { return nil, os.ErrPermission }
	access.inventory = referenceTestCapture(t, &calls)
	r, e := captureMemoryReferenceInventory(context.Background(), req, access)
	if e != nil || calls != 0 || r.ReservedBytes != 4096 || r.Collector.ReservedBytes != 0 || len(r.Collector.Occurrences) != 2 {
		t.Fatalf("zero remainder reset allowance %+v %v", r, e)
	}
	for _, o := range r.Collector.Occurrences {
		if o.Status != "unprocessed" {
			t.Fatal("unprocessed occurrence lost")
		}
	}
}
func TestMemoryInventoryReferencesRequestAndMetadata(t *testing.T) {
	req := referenceTestRequest(t)
	access := memoryReferenceAccess()
	access.platform = "windows"
	for _, change := range []func(*memoryReferenceRequest){
		func(r *memoryReferenceRequest) { r.OmitDefaults = true; r.ConfigHome = "relative" },
		func(r *memoryReferenceRequest) { r.Inventory.Explicit[0].SourceID = referenceDomain },
		func(r *memoryReferenceRequest) { r.Roots = []memoryReferenceRoot{{"x", "relative", false}} },
		func(r *memoryReferenceRequest) {
			r.ConfigHome = ""
			r.Roots = []memoryReferenceRoot{{strings.Repeat("x", 257), r.Inventory.Explicit[0].ConfigPath, false}}
		},
		func(r *memoryReferenceRequest) {
			r.SavedServices = []memoryReferenceService{{SourceID: "s", OccurrenceID: "o", StateDir: r.ConfigHome, Home: r.ConfigHome, Platform: "linux", UID: -1}}
		},
	} {
		r := referenceTestRequest(t)
		change(&r)
		if _, e := captureMemoryReferenceInventory(context.Background(), r, access); e == nil {
			t.Fatal("invalid request accepted")
		}
	}
	// Public report fits, but full private selectors do not: refuse whole result.
	req.Inventory.MaxOutputBytes = 2048
	r, e := captureMemoryReferenceInventory(context.Background(), req, access)
	if e == nil || !reflect.DeepEqual(r, memoryReferenceInventoryResult{}) {
		t.Fatal("metadata overflow returned prefix")
	}
	c := referenceCounter{4}
	if !c.charge("a") || c.remaining != 0 || c.charge(0) {
		t.Fatal("exact metadata/newline boundary")
	}
	original := referenceTestRequest(t)
	normalized, _, e := referenceRequest(original)
	if e != nil {
		t.Fatal(e)
	}
	normalized.Inventory.Explicit[0].ConfigPath = "changed"
	if original.Inventory.Explicit[0].ConfigPath == "changed" {
		t.Fatal("caller selections aliased")
	}
}
func TestMemoryInventoryReferencesCompositePrivateBound(t *testing.T) {
	req := referenceTestRequest(t)
	calls := 0
	access := memoryReferenceAccess()
	access.platform = "darwin"
	access.uid = func() (uint32, bool) { return 1, true }
	access.lstat = func(string) (os.FileInfo, error) { return nil, os.ErrPermission }
	access.inventory = referenceTestCapture(t, &calls)
	r, e := captureMemoryReferenceInventory(context.Background(), req, access)
	if e != nil {
		t.Fatal(e)
	}
	public, _ := json.Marshal(r)
	r.Collector.Occurrences[0].Capture.Sources[0].Path = strings.Repeat("p", inventoryMetadataMax)
	if !referenceFits(r, len(public)+2) {
		t.Fatal("fixture public JSON unexpectedly changed")
	}
	if referenceCompositeFits(r, inventoryMetadataMax) {
		t.Fatal("private capture source escaped metadata accounting")
	}
}
func TestMemoryInventoryReferencesCancellation(t *testing.T) {
	req := referenceTestRequest(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	access := memoryReferenceAccess()
	access.platform = "darwin"
	access.uid = func() (uint32, bool) { return 1, true }
	access.lstat = func(string) (os.FileInfo, error) { t.Fatal("cancelled acquisition"); return nil, nil }
	calls := 0
	access.inventory = referenceTestCapture(t, &calls)
	r, e := captureMemoryReferenceInventory(ctx, req, access)
	if e != nil || calls != 0 || r.ReservedBytes != 0 || len(r.Producer.Observations) != 2 || len(r.Collector.Occurrences) != 2 {
		t.Fatal("cancelled known selections lost", e)
	}
}

// OS temporary roots may have a shared writable ancestor (notably /tmp on
// Linux). Mint only this fixture below the test checkout, with private mode and
// owned cleanup, rather than weakening production ancestor admission.
func referenceNativeFixture(t *testing.T) string {
	t.Helper()
	cwd, e := os.Getwd()
	if e != nil {
		t.Fatal(e)
	}
	path, e := os.MkdirTemp(cwd, ".memory-reference-fixture-")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		if e := os.RemoveAll(path); e != nil {
			t.Error(e)
		}
	})
	path, e = filepath.EvalSymlinks(path)
	if e != nil {
		t.Fatal(e)
	}
	return path
}

func TestMemoryInventoryReferencesNativeFiles(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("private native directory acquisition unsupported; refusal tested separately")
	}
	base := referenceNativeFixture(t)
	var e error
	home := filepath.Join(base, "config-home")
	loop := filepath.Join(home, "looptender", "loops", "example")
	if e = os.MkdirAll(loop, 0700); e != nil {
		t.Fatal(e)
	}
	for _, p := range []string{filepath.Join(loop, config.FileName), filepath.Join(loop, config.LegacyFileName)} {
		if e = os.WriteFile(p, []byte(inventoryFixtureConfig), 0600); e != nil {
			t.Fatal(e)
		}
	}
	req := memoryReferenceRequest{ConfigHome: home}
	r, e := captureMemoryReferenceInventory(context.Background(), req, memoryReferenceAccess())
	if e != nil {
		t.Fatal(e)
	}
	if len(r.Producer.References) != 2 || len(r.Collector.Occurrences) != 2 {
		t.Fatalf("native references not captured: %+v", r.Producer)
	}
	for _, o := range r.Collector.Occurrences {
		if o.Status != "captured" {
			t.Fatalf("strict real config capture failed: %+v", o)
		}
	}
	if r.ConfigCoverageComplete || !r.Producer.UnresolvedSelection {
		t.Fatal("two default filenames became an unambiguous selection")
	}
	for _, o := range r.Producer.Observations {
		if o.Kind == "setup_entry" && len(o.ConfigRefs) != 2 {
			t.Fatal("both provenance edges not retained")
		}
	}
	if r.ReservedBytes > inventoryAcquireMax {
		t.Fatal("combined reservation exceeded cap")
	}
	// Disabled setup/holds are not read. The fixture's WORK path does not exist.
	for _, p := range []string{filepath.Join(loop, config.FileName), filepath.Join(loop, config.LegacyFileName)} {
		raw, e := os.ReadFile(p)
		if e != nil || string(raw) != inventoryFixtureConfig {
			t.Fatal("config modified")
		}
	}
	if r.AcceptedBytes <= 0 || r.AcceptedBytes > r.ReservedBytes {
		t.Fatal("invalid accepted/reserved accounting")
	}
}
