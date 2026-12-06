package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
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
)

// Independent documented identity encoding, not a comparison against output.
func setupReferenceOracle(parts ...string) string {
	b, _ := json.Marshal(parts)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func setupReferenceComposite(t *testing.T, req memoryReferenceRequest) memoryReferenceInventoryResult {
	t.Helper()
	access := memoryReferenceAccess()
	access.platform = "linux"
	access.uid = func() (uint32, bool) { return 17, true }
	access.lstat = func(string) (os.FileInfo, error) { return nil, os.ErrPermission }
	calls := 0
	access.inventory = referenceTestCapture(t, &calls)
	r, err := captureMemoryReferenceInventory(context.Background(), req, access)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
func TestMemoryInventorySetupReferencesSelectors(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "config")
	root := filepath.Join(base, "custom")
	state := filepath.Join(base, "state")
	cfg := filepath.Join(base, "config.yaml")
	deps := setupTestDeps(t)
	homes, users, captures := 0, 0, 0
	deps.configHome = func() (string, error) { homes++; return home, nil }
	deps.home = func() (string, error) { users++; return base, nil }
	deps.uid = func() (uint32, bool) { return 17, true }
	deps.locations = func(d, h string, e error) ([]string, error) {
		if d != "selected" || h != home || e != nil {
			t.Fatal("selection pin")
		}
		return nil, nil
	}
	deps.captureReferences = func(ctx context.Context, req memoryReferenceRequest) (memoryReferenceInventoryResult, error) {
		captures++
		if req.OmitDefaults || req.ConfigHome != home || len(req.Roots) != 2 || req.Roots[0].Path != root || req.Roots[1].Path != root || len(req.SavedServices) != 2 || req.SavedServices[0].StateDir != state || req.SavedServices[0].Home != base || req.SavedServices[0].UID != 17 {
			t.Fatal("selectors changed", req)
		}
		if len(req.Inventory.Explicit) != 2 || req.Inventory.Explicit[0].OccurrenceID != "explicit:0:"+memoryDigest(cfg) || req.Inventory.Explicit[1].OccurrenceID != "explicit:1:"+memoryDigest(cfg) || !req.Inventory.SetupAdmission {
			t.Fatal("explicit indices/admission changed")
		}
		return setupReferenceComposite(t, req), nil
	}
	_, raw, _ := setupTestCall(t, deps, "--directory", "selected", "--config", cfg, "--config", cfg, "--setup-root", root, "--setup-root", root, "--saved-service-state-dir", state, "--saved-service-state-dir", state, "--private")
	out := setupTestDecode(t, raw)
	if homes != 1 || users != 1 || captures != 1 || out.ReferenceInventory == nil {
		t.Fatal("recaptured selection")
	}
	s := out.ReferenceInventory.Selection
	expected := []memorySetupReferenceSelector{
		{setupReferenceOracle(referenceDomain, "root", "0", "default:looptender", filepath.Join(home, "looptender", "loops")), "current_setup_root", false},
		{setupReferenceOracle(referenceDomain, "root", "1", "default:keepgoing", filepath.Join(home, "keepgoing", "loops")), "legacy_setup_root", false},
		{setupReferenceOracle(referenceDomain, "root", "2", "setup_root:0:"+memoryDigest(root), root), "custom_setup_root", true},
		{setupReferenceOracle(referenceDomain, "root", "3", "setup_root:1:"+memoryDigest(root), root), "custom_setup_root", true},
		{setupReferenceOracle(referenceDomain, "service", "0", "saved_service_selection", "service:0:"+memoryDigest(state)), "saved_service", true},
		{setupReferenceOracle(referenceDomain, "service", "1", "saved_service_selection", "service:1:"+memoryDigest(state)), "saved_service", true},
	}
	if !reflect.DeepEqual(s, expected) {
		t.Fatalf("role/identity mismatch %#v", s)
	}
	if out.Inventory.EnumerationComplete || out.Inventory.ConfigCoverageComplete || !out.ReferenceInventory.CollectorSelectedSourcesOnly.ConfigCoverageComplete || len(out.ReferenceInventory.Producer.Observations) != 6 || len(out.ReferenceInventory.Private.Generated) != 0 {
		t.Fatal("zero-reference failures lost")
	}
	for _, sel := range s {
		found := false
		for _, o := range out.ReferenceInventory.Producer.Observations {
			if o.Ref == sel.Ref {
				found = true
				if o.Entries != nil || o.Status != "unavailable" {
					t.Fatal("unknown source lost")
				}
			}
		}
		if !found {
			t.Fatal("selector omitted")
		}
	}
}
func TestMemoryInventorySetupReferencesProjection(t *testing.T) {
	req := referenceTestRequest(t)
	r := setupReferenceComposite(t, req)
	r.Collector.Occurrences[0].Status = "unavailable"
	r.Collector.Occurrences[0].Reasons = []string{"capture_failed", "registration_config_mismatch"}
	r.Collector.Occurrences[1].RuntimeGroup = "opaque-group"
	r.Collector.Occurrences[1].RepeatedReference = r.Collector.Occurrences[0].Ref
	r.Producer.Observations[0].ParentRef = "parent-ref"
	r.Producer.Observations[0].RawNameBase64 = "/w=="
	r.Producer.Observations[0].SHA256 = strings.Repeat("b", 64)
	r.Producer.Observations[0].ConfigRefs = []string{r.Collector.Occurrences[0].Ref}
	before, _ := json.Marshal(r)
	for _, private := range []bool{false, true} {
		v := memorySetupReferenceEnvelope(r, req.Inventory, private, "unavailable")
		after, _ := json.Marshal(r)
		if !bytes.Equal(before, after) || !r.Collector.ConfigCoverageComplete {
			t.Fatal("historical collector mutated")
		}
		if v.Inventory.EnumerationComplete || v.Inventory.ConfigCoverageComplete || v.Inventory.ReservedBytes != r.ReservedBytes || v.Inventory.AcceptedBytes != r.AcceptedBytes || v.ReferenceInventory.CollectorSelectedSourcesOnly.ReservedBytes != r.Collector.ReservedBytes {
			t.Fatal("combined/local summary lost")
		}
		for i, row := range v.Inventory.Occurrences {
			if !reflect.DeepEqual(row.memoryInventoryOccurrence, r.Collector.Occurrences[i]) {
				t.Fatal("MI-R1 or row identity changed")
			}
		}
		raw, _ := json.Marshal(v)
		if !private {
			for _, secret := range []string{req.ConfigHome, "parent-ref", "/w==", strings.Repeat("b", 64), "original.yaml"} {
				if bytes.Contains(raw, []byte(secret)) {
					t.Fatal("public metadata leak", secret)
				}
			}
		} else {
			p := v.ReferenceInventory.Producer.Observations[0].Private
			if p == nil || p.ParentRef != "parent-ref" || p.RawNameBase64 != "/w==" || p.SHA256 != strings.Repeat("b", 64) || !reflect.DeepEqual(p.ConfigRefs, r.Producer.Observations[0].ConfigRefs) || v.ReferenceInventory.Private.Selection.ConfigHome != req.ConfigHome || !reflect.DeepEqual(v.ReferenceInventory.Private.OriginalExplicit, r.OriginalExplicit) {
				t.Fatal("private provenance lost")
			}
		}
	}
	// Locally complete enumeration with an unresolved selection still cannot
	// become combined config coverage; the command copies canonical decisions.
	r.Producer.EnumerationComplete = true
	r.Producer.UnresolvedSelection = true
	r.EnumerationComplete = true
	r.ConfigCoverageComplete = false
	v := memorySetupReferenceEnvelope(r, req.Inventory, false, "unavailable")
	if !v.Inventory.EnumerationComplete || v.Inventory.ConfigCoverageComplete || !v.ReferenceInventory.Producer.UnresolvedSelection {
		t.Fatal("unresolved selection discarded")
	}
}
func TestMemoryInventorySetupReferencesNativeDefaults(t *testing.T) {
	memorySupported(t)
	home := referenceNativeFixture(t)
	paths := []string{filepath.Join(home, "looptender", "loops", "one", "looptender.yaml"), filepath.Join(home, "looptender", "loops", "one", "keepgoing.yaml"), filepath.Join(home, "keepgoing", "loops", "two", "keepgoing.yaml")}
	for _, p := range paths {
		memoryTestWrite(t, p, []byte(inventoryFixtureConfig))
	}
	deps := memorySetupDependencies()
	deps.configHome = func() (string, error) { return home, nil }
	deps.locations = func(string, string, error) ([]string, error) { return nil, nil }
	deps.availability = func(string) string { return "unavailable" }
	_, raw, _ := setupTestCall(t, deps, "--config", paths[0], "--private")
	out := setupTestDecode(t, raw)
	if out.ReferenceInventory == nil || len(out.Inventory.Occurrences) != 4 || !out.ReferenceInventory.Producer.EnumerationComplete {
		t.Fatalf("normal roots not wired: %s", raw)
	}
	want := map[string]string{setupReferenceOracle("explicit_config", "explicit:0:"+memoryDigest(paths[0])): paths[0]}
	for i, name := range []string{"looptender", "keepgoing"} {
		root := filepath.Join(home, name, "loops")
		rootRef := setupReferenceOracle(referenceDomain, "root", fmt.Sprint(i), "default:"+name, root)
		child := "one"
		if i == 1 {
			child = "two"
		}
		entry := setupReferenceOracle("memory_reference_entry_v1", rootRef, base64.StdEncoding.EncodeToString([]byte(child)))
		for _, p := range paths {
			if filepath.Dir(p) == filepath.Join(root, child) {
				occ := setupReferenceOracle(referenceDomain, entry, filepath.Base(p))
				want[setupReferenceOracle(referenceDomain, occ)] = p
			}
		}
	}
	for _, o := range out.Inventory.Occurrences {
		if want[o.Ref] != o.Private.ConfigPath || o.Status != "captured" || !o.Private.Complete {
			t.Fatal("exact capture/path lost", o)
		}
		delete(want, o.Ref)
	}
	if len(want) != 0 {
		t.Fatal("default/legacy filename omitted", want)
	}
	for _, p := range paths {
		b, _ := os.ReadFile(p)
		if string(b) != inventoryFixtureConfig {
			t.Fatal("read-only setup mutated input")
		}
	}
}
func TestMemoryInventorySetupReferencesSavedService(t *testing.T) {
	memorySupported(t)
	home := referenceNativeFixture(t)
	state := filepath.Join(home, "state")
	cfg := filepath.Join(home, "loop.yaml")
	configHome := filepath.Join(home, "config")
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	memoryTestWrite(t, cfg, []byte(inventoryFixtureConfig))
	uid, _ := memoryCurrentUID()
	h := serviceHost{platform: runtime.GOOS, home: home, configHome: configHome, uid: int(uid), executable: filepath.Join(home, "never-executed"), searchPath: "fictional-secret-PATH"}
	plan, err := newServicePlan(h, state, cfg)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(plan)
	file := filepath.Join(state, h.recordName())
	memoryTestWrite(t, file, raw)
	deps := memorySetupDependencies()
	deps.configHome = func() (string, error) { return configHome, nil }
	deps.home = func() (string, error) { return home, nil }
	deps.locations = func(string, string, error) ([]string, error) { return nil, nil }
	deps.availability = func(string) string { return "unavailable" }
	_, public, _ := setupTestCall(t, deps, "--saved-service-state-dir", state)
	if bytes.Contains(public, []byte(home)) || bytes.Contains(public, []byte("fictional-secret-PATH")) {
		t.Fatal("service metadata leak")
	}
	_, private, _ := setupTestCall(t, deps, "--saved-service-state-dir", state, "--private")
	out := setupTestDecode(t, private)
	if len(out.Inventory.Occurrences) != 1 || out.Inventory.Occurrences[0].Status != "captured" || out.Inventory.Occurrences[0].Private.ConfigPath != cfg {
		t.Fatalf("declaration not forwarded %s", private)
	}
	sourceRef := setupReferenceOracle(referenceDomain, "service", "0", "saved_service_selection", "service:0:"+memoryDigest(state))
	occ := setupReferenceOracle(referenceDomain, sourceRef, "saved_service_config")
	if out.Inventory.Occurrences[0].Ref != setupReferenceOracle(referenceDomain, occ) {
		t.Fatal("service occurrence identity")
	}
	for _, o := range out.ReferenceInventory.Producer.Observations {
		if o.Ref == sourceRef && (o.Private == nil || o.Private.SHA256 != memoryDigest(string(raw)) || o.Private.Path != file) {
			t.Fatal("saved digest lost")
		}
	}
	if bytes.Contains(private, []byte("fictional-secret-PATH")) || bytes.Contains(private, []byte("never-executed")) {
		t.Fatal("non-allowlisted record contents")
	}
	b, _ := os.ReadFile(file)
	if !bytes.Equal(raw, b) {
		t.Fatal("declaration modified")
	}
}
func TestMemoryInventorySetupReferencesRefusals(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	state := filepath.Join(base, "state")
	for _, mode := range []string{"registry", "host"} {
		t.Run(mode, func(t *testing.T) {
			deps := setupTestDeps(t)
			deps.configHome = func() (string, error) { return base, nil }
			deps.home = func() (string, error) {
				if mode == "host" {
					return "", errors.New("fictional-secret")
				}
				return base, nil
			}
			deps.uid = func() (uint32, bool) { return 17, mode != "host" }
			deps.locations = func(string, string, error) ([]string, error) {
				if mode == "registry" {
					return nil, errors.New("fictional-secret")
				}
				return nil, nil
			}
			_, raw, _ := setupTestCall(t, deps, "--config", filepath.Join(base, "loop.yaml"), "--setup-root", root, "--saved-service-state-dir", state, "--private")
			v := setupTestDecode(t, raw)
			if v.ReferenceInventory == nil || v.ReferenceInventory.Producer != nil || v.ReferenceInventory.Status != "not_acquired" || len(v.ReferenceInventory.Selection) != 4 || v.Inventory.Occurrences[0].Status != "unprocessed" || v.Inventory.EnumerationComplete {
				t.Fatal("preflight selectors lost")
			}
			if mode == "host" && v.ReferenceInventory.Private.Selection.SavedServices[0].UID != nil {
				t.Fatal("invented host")
			}
			if bytes.Contains(raw, []byte("fictional-secret")) {
				t.Fatal("error leak")
			}
		})
	}
	for _, platform := range []string{"windows", "plan9"} {
		deps := setupTestDeps(t)
		deps.platform = platform
		deps.configHome = func() (string, error) { t.Fatal("unsupported home access"); return "", nil }
		deps.locations = func(string, string, error) ([]string, error) { t.Fatal("unsupported locations"); return nil, nil }
		deps.availability = func(string) string { t.Fatal("unsupported availability"); return "" }
		_, raw, _ := setupTestCall(t, deps, "--setup-root", root, "--saved-service-state-dir", state)
		v := setupTestDecode(t, raw)
		if v.Reason != "unsupported_platform" || v.Inventory != nil || v.ReferenceInventory != nil {
			t.Fatal("unsupported claimed acquisition")
		}
	}
	deps := setupTestDeps(t)
	deps.captureReferences = func(ctx context.Context, r memoryReferenceRequest) (memoryReferenceInventoryResult, error) {
		return setupReferenceComposite(t, r), nil
	}
	_, raw, _ := setupTestCall(t, deps)
	v := setupTestDecode(t, raw)
	if len(v.ReferenceInventory.Selection) != 1 || v.ReferenceInventory.Selection[0].Role != "default_setup_selection_unknown" || v.ReferenceInventory.Selection[0].Ref != setupReferenceOracle(referenceDomain, "default_selection") {
		t.Fatal("unknown default selection erased")
	}
	for _, bad := range []string{"relative", root + string(filepath.Separator) + "..", root + "\n"} {
		code, raw, _ := setupTestCall(t, setupTestDeps(t), "--setup-root", bad)
		if code != exitUsage || len(raw) != 0 {
			t.Fatal("invalid selector accepted")
		}
	}
	var many memorySetupPaths
	for i := 0; i < 300; i++ {
		if many.Set(filepath.Join(base, fmt.Sprint(i))) != nil {
			t.Fatal("unexpected root count cap")
		}
	}
	if many.Set(filepath.Join(base, strings.Repeat("x", 4097))) == nil {
		t.Fatal("unbounded selector")
	}
}
func TestMemoryInventorySetupReferencesWholeOutput(t *testing.T) {
	req := referenceTestRequest(t)
	r := setupReferenceComposite(t, req)
	r.Producer.Observations[0].RawNameBase64 = strings.Repeat("c", 8000)
	public := memorySetupReferenceEnvelope(r, req.Inventory, false, "unavailable")
	private := memorySetupReferenceEnvelope(r, req.Inventory, true, "unavailable")
	pub, _ := json.Marshal(public)
	raw, _ := json.Marshal(private)
	for _, limit := range []int{len(pub) + 1, len(raw), len(raw) + 1} {
		w := &setupTestWriter{}
		memorySetupWrite(env{stdout: w}, private, limit)
		v := setupTestDecode(t, w.bytes)
		if w.calls != 1 || len(w.bytes) > limit {
			t.Fatal("writer bound")
		}
		if limit == len(raw)+1 {
			if !bytes.Equal(w.bytes, append(raw, '\n')) {
				t.Fatal("exact newline changed")
			}
		} else if v.Inventory != nil || v.ReferenceInventory != nil || v.Reason != "output_unavailable" {
			t.Fatal("private provenance clipped")
		}
	}
	for _, w := range []*setupTestWriter{{short: true}, {fail: true}} {
		var diag bytes.Buffer
		memorySetupWrite(env{stdout: w, stderr: &diag}, private, memoryMax)
		if w.calls != 1 || diag.String() != "memory setup unavailable\n" {
			t.Fatal("output retried")
		}
	}
}

func TestMemoryInventorySetupReferencesSelectionBinding(t *testing.T) {
	r, req, report, d := upgradeFixture(t)
	base := filepath.Dir(r.Target)
	original := memoryReferenceRequest{Inventory: req, ConfigHome: filepath.Join(base, "config"), Roots: []memoryReferenceRoot{{ID: "first", Path: filepath.Join(base, "first"), Required: true}, {ID: "second", Path: filepath.Join(base, "second")}}, SavedServices: []memoryReferenceService{{SourceID: "service", OccurrenceID: "first", StateDir: filepath.Join(base, "state-one"), Platform: "linux", Home: base, ConfigHome: filepath.Join(base, "config"), UID: 17}, {SourceID: "service", OccurrenceID: "second", StateDir: filepath.Join(base, "state-two"), Platform: "linux", Home: base, ConfigHome: filepath.Join(base, "config"), UID: 17}}}
	legacy, ok := upgradeRun(t, r, req, report, d, true, memoryMax)
	if !ok {
		t.Fatal(legacy.Upgrade)
	}
	digest, err := memorySetupReferenceDigest(original)
	if err != nil {
		t.Fatal(err)
	}
	r.ReferenceSelection = digest
	preview, ok := upgradeRun(t, r, req, report, d, true, memoryMax)
	if !ok {
		t.Fatal(preview.Upgrade)
	}
	// Independently verify the optional layer binds the exact legacy token.
	wrapped, _ := json.Marshal(map[string]string{"Domain": "looptender-memory-upgrade-reference-selection-v1", "Legacy": legacy.Upgrade.Private.Expect, "ReferenceSelection": digest})
	want := sha256.Sum256(wrapped)
	if preview.Upgrade.Private.Expect != hex.EncodeToString(want[:]) {
		t.Fatal("optional digest binding changed legacy fingerprint")
	}
	mutations := map[string]func(*memoryReferenceRequest){
		"add-root": func(q *memoryReferenceRequest) {
			q.Roots = append(q.Roots, memoryReferenceRoot{ID: "third", Path: filepath.Join(base, "third")})
		},
		"remove-root":    func(q *memoryReferenceRequest) { q.Roots = q.Roots[:1] },
		"reorder-roots":  func(q *memoryReferenceRequest) { q.Roots[0], q.Roots[1] = q.Roots[1], q.Roots[0] },
		"duplicate-root": func(q *memoryReferenceRequest) { q.Roots = append(q.Roots, q.Roots[0]) },
		"root-id":        func(q *memoryReferenceRequest) { q.Roots[0].ID = "different" },
		"root-path":      func(q *memoryReferenceRequest) { q.Roots[0].Path = filepath.Join(base, "other") },
		"root-required":  func(q *memoryReferenceRequest) { q.Roots[0].Required = false },
		"config-home":    func(q *memoryReferenceRequest) { q.ConfigHome = filepath.Join(base, "other-config") },
		"default-policy": func(q *memoryReferenceRequest) { q.OmitDefaults = true },
		"add-service": func(q *memoryReferenceRequest) {
			q.SavedServices = append(q.SavedServices, q.SavedServices[0])
			q.SavedServices[2].OccurrenceID = "third"
		},
		"remove-service": func(q *memoryReferenceRequest) { q.SavedServices = q.SavedServices[:1] },
		"reorder-services": func(q *memoryReferenceRequest) {
			q.SavedServices[0], q.SavedServices[1] = q.SavedServices[1], q.SavedServices[0]
		},
		"duplicate-service":   func(q *memoryReferenceRequest) { q.SavedServices = append(q.SavedServices, q.SavedServices[0]) },
		"service-source":      func(q *memoryReferenceRequest) { q.SavedServices[0].SourceID = "other" },
		"service-occurrence":  func(q *memoryReferenceRequest) { q.SavedServices[0].OccurrenceID = "other" },
		"service-state":       func(q *memoryReferenceRequest) { q.SavedServices[0].StateDir = filepath.Join(base, "other-state") },
		"service-platform":    func(q *memoryReferenceRequest) { q.SavedServices[0].Platform = "darwin" },
		"service-home":        func(q *memoryReferenceRequest) { q.SavedServices[0].Home = filepath.Join(base, "other-home") },
		"service-config-home": func(q *memoryReferenceRequest) { q.SavedServices[0].ConfigHome = filepath.Join(base, "other-config") },
		"service-uid":         func(q *memoryReferenceRequest) { q.SavedServices[0].UID++ },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			q := original
			q.Roots = append([]memoryReferenceRoot(nil), original.Roots...)
			q.SavedServices = append([]memoryReferenceService(nil), original.SavedServices...)
			mutate(&q)
			changed, err := memorySetupReferenceDigest(q)
			if err != nil || changed == digest {
				t.Fatal("selection change not bound", err)
			}
			copy := r
			copy.ReferenceSelection = changed
			copy.Apply = true
			copy.Expect = preview.Upgrade.Private.Expect
			out, ok := upgradeRun(t, copy, req, report, d, true, memoryMax)
			if ok || out.Upgrade.Reason != "expect_mismatch" || out.Upgrade.Write != "not_attempted" {
				t.Fatal("stale selection authorized replacement", out.Upgrade)
			}
			b, _ := os.ReadFile(r.Target)
			if string(b) != upgradeFixtureYAML {
				t.Fatal("stale selection wrote")
			}
		})
	}
	stable, _ := memorySetupReferenceDigest(original)
	again, ok := upgradeRun(t, r, req, report, d, true, memoryMax)
	if !ok || stable != digest || again.Upgrade.Private.Expect != preview.Upgrade.Private.Expect {
		t.Fatal("unchanged selection unstable")
	}
	for _, bad := range []string{"bad", strings.Repeat("A", 64), strings.Repeat("a", 66)} {
		copy := r
		copy.ReferenceSelection = bad
		if copy.valid(req) {
			t.Fatal("invalid digest accepted")
		}
	}
	bad := original
	bad.ConfigHome = "relative"
	if _, err := memorySetupReferenceDigest(bad); err == nil {
		t.Fatal("unvalidated selection hashed")
	}
	// Missing or unreadable selections emit no config references, but still bind.
	zero := setupReferenceComposite(t, original)
	if len(zero.Producer.References) != 0 || zero.EnumerationComplete {
		t.Fatal("failed-source fixture invalid")
	}
}

func TestMemoryInventorySetupReferencesUpgradeCommand(t *testing.T) {
	r, _, _, d := upgradeFixture(t)
	deps := setupTestDeps(t)
	deps.upgrade = &d
	home := filepath.Join(filepath.Dir(r.Target), "config")
	deps.configHome = func() (string, error) { return home, nil }
	calls := 0
	deps.captureReferences = func(ctx context.Context, q memoryReferenceRequest) (memoryReferenceInventoryResult, error) {
		calls++
		// Actual composite with failed, zero-reference roots. Upgrade target is the
		// original explicit config, captured once by the canonical strict collector.
		a := memoryReferenceAccess()
		a.lstat = func(string) (os.FileInfo, error) { return nil, os.ErrPermission }
		return captureMemoryReferenceInventory(ctx, q, a)
	}
	args := []string{"--all", "--preview", "--json", "--private", "--config", r.Target, "--upgrade-config", r.Target, "--upgrade-occurrence", "0", "--memory-work", r.Binding.WorkFile, "--memory-work-id", r.Binding.WorkID, "--upgrade-scope", r.Scope}
	var out, diag bytes.Buffer
	call := func(a []string) memorySetupReport {
		out.Reset()
		diag.Reset()
		memorySetupCommand(env{ctx: context.Background(), stdout: &out, stderr: &diag}, a, deps)
		return setupTestDecode(t, out.Bytes())
	}
	first := call(args)
	if first.Upgrade == nil || first.Upgrade.Private == nil || first.Upgrade.Reason != "" || len(first.ReferenceInventory.Private.Generated) != 0 {
		t.Fatalf("preview failed: %+v", first.Upgrade)
	}
	changed := append(append([]string(nil), args...), "--setup-root", filepath.Join(home, "required"))
	second := call(changed)
	if second.Upgrade.Private.Expect == first.Upgrade.Private.Expect {
		t.Fatal("zero-reference command selection unbound")
	}
	apply := append([]string(nil), changed...)
	for i, s := range apply {
		if s == "--preview" {
			apply[i] = "--apply"
		}
	}
	apply = append(apply, "--expect", first.Upgrade.Private.Expect)
	refused := call(apply)
	if refused.Upgrade.Reason != "expect_mismatch" || calls != 3 {
		t.Fatal("stale selection accepted or producer recaptured", refused.Upgrade, calls)
	}
	b, _ := os.ReadFile(r.Target)
	if string(b) != upgradeFixtureYAML {
		t.Fatal("stale command wrote")
	}
}

func TestMemoryInventorySetupReferencesUpgradeEligibility(t *testing.T) {
	r, req, report, d := upgradeFixture(t)
	generated := report.Occurrences[0]
	generated.SourceID = referenceDomain
	generated.OccurrenceID = "generated"
	generated.Ref = setupReferenceOracle(referenceDomain, "generated")
	generatedInput := memoryInventoryExplicit{SourceID: referenceDomain, OccurrenceID: "generated", ConfigPath: r.Target}
	for _, mode := range []string{"equal", "disagreement", "generated-index"} {
		t.Run(mode, func(t *testing.T) {
			deps := setupTestDeps(t)
			deps.upgrade = &d
			deps.captureReferences = func(ctx context.Context, q memoryReferenceRequest) (memoryReferenceInventoryResult, error) {
				c := setupReferenceComposite(t, q)
				c.Collector = report
				c.Collector.Occurrences = append(append([]memoryInventoryOccurrence(nil), report.Occurrences...), generated)
				if mode == "disagreement" {
					c.Collector.Occurrences[1].Status = "unavailable"
					c.Collector.Occurrences[1].Reasons = []string{"capture_failed"}
				}
				c.Producer.References = []memoryInventoryExplicit{generatedInput}
				return c, nil
			}
			copy := r
			if mode == "generated-index" {
				copy.Occurrence = 1
			}
			var out bytes.Buffer
			memorySetupInventory(env{ctx: context.Background(), stdout: &out}, "", nil, nil, []string{r.Target}, "", true, memoryMax, "explicit", deps, memorySetupReferenceSelection{}, &copy)
			v := setupTestDecode(t, out.Bytes())
			if len(v.Inventory.Occurrences) != 2 || len(v.ReferenceInventory.Private.OriginalExplicit) != 1 || v.ReferenceInventory.Private.OriginalExplicit[0] != req.Explicit[0] {
				t.Fatal("expanded original explicit domain")
			}
			switch mode {
			case "equal":
				if v.Upgrade.Reason != "" || v.Upgrade.TargetRef != setupReferenceOracle(req.Explicit[0].SourceID, req.Explicit[0].OccurrenceID) {
					t.Fatal("original target identity lost", v.Upgrade)
				}
			case "disagreement":
				if v.Upgrade.Reason != "target_observations_disagree" || v.Inventory.Occurrences[1].Status != "unavailable" {
					t.Fatal("generated disagreement hidden")
				}
			case "generated-index":
				if v.Upgrade.Reason != "invalid_request" {
					t.Fatal("generated target authorized", v.Upgrade)
				}
			}
		})
	}
}

func TestMemoryInventorySetupReferencesUpgradeOutputGuard(t *testing.T) {
	r, req, report, d := upgradeFixture(t)
	composite := setupReferenceComposite(t, memoryReferenceRequest{Inventory: req, ConfigHome: filepath.Dir(r.Target)})
	composite.Collector = report
	composite.Producer.Observations[0].RawNameBase64 = strings.Repeat("c", 40000)
	envelope := memorySetupReferenceEnvelope(composite, req, true, "unavailable")
	plain := memorySetupEnvelope(&report, req, true, "unavailable", "")
	const budget = 20000
	if _, ok := memoryUpgradeRun(context.Background(), r, req, report, plain, true, budget, d); !ok {
		t.Fatal("control budget cannot fit ordinary report")
	}
	open := d.files.open
	d.files.open = func(path string, create bool) (*os.File, error) {
		if create {
			t.Fatal("overflow staged a file")
		}
		return open(path, create)
	}
	out, ok := memoryUpgradeRun(context.Background(), r, req, report, envelope, true, budget, d)
	if ok || out.Upgrade.Reason != "output_unavailable" || out.Upgrade.Private == nil {
		t.Fatal("private envelope bypassed preflight")
	}
	r.Apply = true
	r.Expect = out.Upgrade.Private.Expect
	out, ok = memoryUpgradeRun(context.Background(), r, req, report, envelope, true, budget, d)
	if ok || out.Upgrade.Reason != "output_unavailable" {
		t.Fatal("matching token bypassed complete envelope")
	}
	b, _ := os.ReadFile(r.Target)
	if string(b) != upgradeFixtureYAML {
		t.Fatal("overflow changed target")
	}
}

func TestMemoryInventorySetupReferencesPartialAndAbsent(t *testing.T) {
	req := referenceTestRequest(t)
	a := memoryReferenceAccess()
	a.platform = "linux"
	a.uid = func() (uint32, bool) { return 17, true }
	a.lstat = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	calls := 0
	a.inventory = referenceTestCapture(t, &calls)
	req.Roots = []memoryReferenceRoot{{ID: "required", Path: filepath.Join(req.ConfigHome, "required"), Required: true}}
	r, err := captureMemoryReferenceInventory(context.Background(), req, a)
	if err != nil {
		t.Fatal(err)
	}
	v := memorySetupReferenceEnvelope(r, req.Inventory, true, "unavailable")
	for _, s := range v.ReferenceInventory.Selection {
		for _, o := range v.ReferenceInventory.Producer.Observations {
			if o.Ref != s.Ref {
				continue
			}
			if s.Required {
				if o.Status != "unavailable" || o.Entries != nil || !reflect.DeepEqual(o.Reasons, []string{"missing"}) {
					t.Fatal("required absence collapsed", o)
				}
			} else if o.Status != "absent_optional" || o.Entries == nil || *o.Entries != 0 {
				t.Fatal("optional absence lost", o)
			}
		}
	}
	// Lossless private provenance and a valid late occurrence survive partial
	// enumeration; no invalid raw name becomes an admitted configuration path.
	for i, raw := range [][]byte{{0xff}, {0xfe}} {
		encoded := base64.StdEncoding.EncodeToString(raw)
		r.Producer.Observations = append(r.Producer.Observations, memoryReferenceObservation{Ref: setupReferenceOracle("memory_reference_entry_v1", "root", encoded), Kind: "setup_entry", Status: "unavailable", Reasons: []string{"invalid_entry_name", "cancelled"}, ParentRef: "root", RawNameBase64: encoded})
		if i == 0 {
			r.Collector.Occurrences[0].Status = "unprocessed"
			r.Collector.Occurrences[0].Reasons = []string{"cancelled"}
		}
	}
	r.Producer.Observations = append(r.Producer.Observations, memoryReferenceObservation{Ref: "late-ref", Kind: "setup_entry", Status: "captured", ParentRef: "root", Path: filepath.Join(req.ConfigHome, "late"), RawNameBase64: base64.StdEncoding.EncodeToString([]byte("late")), ConfigRefs: []string{r.Collector.Occurrences[1].Ref}})
	for _, private := range []bool{false, true} {
		v := memorySetupReferenceEnvelope(r, req.Inventory, private, "unavailable")
		if len(v.ReferenceInventory.Producer.Observations) != len(r.Producer.Observations) {
			t.Fatal("partial observations truncated")
		}
		for i, o := range v.ReferenceInventory.Producer.Observations {
			if !reflect.DeepEqual(o.memoryReferenceObservation, r.Producer.Observations[i]) {
				t.Fatal("partial observation changed")
			}
			if private && (o.Private.RawNameBase64 != r.Producer.Observations[i].RawNameBase64 || !reflect.DeepEqual(o.Private.ConfigRefs, r.Producer.Observations[i].ConfigRefs)) {
				t.Fatal("lossless identity/edge lost")
			}
		}
		for i, row := range v.Inventory.Occurrences {
			if !reflect.DeepEqual(row.memoryInventoryOccurrence, r.Collector.Occurrences[i]) {
				t.Fatal("cancelled/late collector row changed")
			}
		}
	}
}

func TestMemoryInventorySetupReferencesMetadataOverflow(t *testing.T) {
	// Acquisition is trapped: use an uncreated fictional path of fixed byte
	// length so repeated host fields cannot vary with the runner's TMPDIR.
	// Verify both OS root literals remain printable ASCII and yield exact
	// 64-byte paths (guarding against accidental control-character escapes).
	rootLiterals := []struct {
		root string
		sep  string
	}{
		{"/fictional", "/"},
		{`C:\fictional`, `\`},
	}
	for _, spec := range rootLiterals {
		for i := 0; i < len(spec.root); i++ {
			if spec.root[i] < 0x20 || spec.root[i] >= 0x7f {
				t.Fatalf("overflow fixture root %q contains non-printable byte 0x%02x", spec.root, spec.root[i])
			}
		}
		joined := spec.root + spec.sep + strings.Repeat("p", 64-len(spec.root)-1)
		if len(joined) != 64 {
			t.Fatalf("overflow fixture path %q has length %d, want 64", joined, len(joined))
		}
	}
	root := rootLiterals[0].root
	if runtime.GOOS == "windows" {
		root = rootLiterals[1].root
	}
	base := filepath.Join(root, strings.Repeat("p", 64-len(root)-1))
	if len(base) != 64 || !inventoryPath(base) {
		t.Fatal("overflow fixture must use a valid fixed 64-byte native absolute path")
	}
	for _, combined := range []bool{false, true} {
		selection := memorySetupReferenceSelection{ConfigHome: base, Home: base, Platform: "linux", UID: 17, HostKnown: true}
		roots, services := 6000, 0
		if combined {
			roots, services = 1800, 1800
		}
		for i := 0; i < roots; i++ {
			selection.Roots = append(selection.Roots, filepath.Join(base, fmt.Sprintf("r%04d", i)))
		}
		for i := 0; i < services; i++ {
			selection.Services = append(selection.Services, filepath.Join(base, fmt.Sprintf("s%04d", i)))
		}
		// The flag lists fit separately. In the combined case each canonical
		// selection also fits alone; only their combined metadata exceeds the bound.
		if !referenceFits(selection.Roots, inventoryMetadataMax) || !referenceFits(selection.Services, inventoryMetadataMax) {
			t.Fatal("fixture only exercises flag-list bounds")
		}
		q := selection.request(memorySetupRequest(nil, nil, "", "explicit"))
		if _, _, err := referenceRequest(q); err == nil {
			t.Fatal("fixture does not exceed canonical selection bound")
		}
		if combined {
			for _, rootOnly := range []bool{false, true} {
				part := q
				if rootOnly {
					part.SavedServices = nil
				} else {
					part.Roots = nil
				}
				if _, _, err := referenceRequest(part); err != nil {
					t.Fatal("individual canonical selection should fit", err)
				}
			}
		}
		for _, private := range []bool{false, true} {
			t.Run(fmt.Sprintf("combined=%v/private=%v", combined, private), func(t *testing.T) {
				deps := setupTestDeps(t)
				deps.configHome = func() (string, error) { return base, nil }
				deps.home = func() (string, error) { return base, nil }
				deps.uid = func() (uint32, bool) { return 17, true }
				deps.availability = func(string) string { t.Fatal("overflow assessed resources"); return "" }
				args := []string{"--max-bytes", fmt.Sprint(memoryMax)}
				if private {
					args = append(args, "--private")
				}
				for _, p := range selection.Roots {
					args = append(args, "--setup-root", p)
				}
				for _, p := range selection.Services {
					args = append(args, "--saved-service-state-dir", p)
				}
				code, raw, diag := setupTestCall(t, deps, args...)
				v := setupTestDecode(t, raw)
				if code != exitFailed || v.Inventory != nil || v.ReferenceInventory != nil || v.Reason != "selection_unavailable" || diag != "" {
					t.Fatal("oversized selection returned partial report", code, v)
				}
				want, _ := json.Marshal(memorySetupEnvelope(nil, memoryInventoryRequest{}, false, "not_assessed", "selection_unavailable"))
				if !bytes.Equal(raw, append(want, '\n')) {
					t.Fatal("whole refusal retained selected metadata")
				}
			})
		}
	}
}

func TestMemoryInventorySetupReferencesBoundedPolicySelection(t *testing.T) {
	base := t.TempDir()
	for _, unknown := range []bool{false, true} {
		for _, private := range []bool{false, true} {
			t.Run(fmt.Sprintf("unknown=%v/private=%v", unknown, private), func(t *testing.T) {
				deps := setupTestDeps(t)
				deps.configHome = func() (string, error) {
					if unknown {
						return "", errMemoryReferences
					}
					return base, nil
				}
				deps.home = func() (string, error) {
					if unknown {
						return "", errMemoryReferences
					}
					return base, nil
				}
				deps.uid = func() (uint32, bool) { return 17, !unknown }
				deps.locations = func(string, string, error) ([]string, error) { return nil, errMemoryInventory }
				deps.availability = func(string) string { t.Fatal("policy refusal assessed resources"); return "" }
				args := []string{"--max-bytes", fmt.Sprint(memoryMax)}
				if private {
					args = append(args, "--private")
				}
				want := []memorySetupReferenceSelector{}
				offset := 2
				if unknown {
					want = append(want, memorySetupReferenceSelector{setupReferenceOracle(referenceDomain, "default_selection"), "default_setup_selection_unknown", false})
					offset = 0
				} else {
					for i, name := range []string{"looptender", "keepgoing"} {
						role := "current_setup_root"
						if i == 1 {
							role = "legacy_setup_root"
						}
						want = append(want, memorySetupReferenceSelector{setupReferenceOracle(referenceDomain, "root", fmt.Sprint(i), "default:"+name, filepath.Join(base, name, "loops")), role, false})
					}
				}
				for i := 0; i < 300; i++ {
					p := filepath.Join(base, fmt.Sprint(i))
					args = append(args, "--setup-root", p)
					want = append(want, memorySetupReferenceSelector{setupReferenceOracle(referenceDomain, "root", fmt.Sprint(i+offset), fmt.Sprintf("setup_root:%d:%s", i, memoryDigest(p)), p), "custom_setup_root", true})
				}
				for i := 0; i < 2; i++ {
					p := filepath.Join(base, "same-state")
					args = append(args, "--saved-service-state-dir", p)
					want = append(want, memorySetupReferenceSelector{setupReferenceOracle(referenceDomain, "service", fmt.Sprint(i), "saved_service_selection", fmt.Sprintf("service:%d:%s", i, memoryDigest(p))), "saved_service", true})
				}
				code, raw, _ := setupTestCall(t, deps, args...)
				v := setupTestDecode(t, raw)
				if code != exitFailed || v.Inventory == nil || v.ReferenceInventory == nil || v.ReferenceInventory.Producer != nil || !reflect.DeepEqual(v.ReferenceInventory.Selection, want) {
					t.Fatal("bounded policy selection lost")
				}
				if private {
					p := v.ReferenceInventory.Private
					if p == nil || len(p.Selection.Roots) != 300 || len(p.Selection.SavedServices) != 2 || (p.Selection.SavedServices[0].UID == nil) != unknown {
						t.Fatal("private policy provenance lost")
					}
				} else if bytes.Contains(raw, []byte(base)) {
					t.Fatal("public policy leaked path")
				}
			})
		}
	}
}

func TestMemoryInventorySetupReferencesConstructionRefusal(t *testing.T) {
	selected := memorySetupReferenceSelection{Roots: []string{"relative"}}
	req := memorySetupRequest(nil, nil, "", "explicit")
	if refs, err := memorySetupReferenceSelectors(selected.request(req)); err == nil || refs != nil {
		t.Fatal("construction failure became shortened selectors")
	}
	if memorySetupReferencesUnobserved(selected, req, true) != nil {
		t.Fatal("construction failure became policy view")
	}
	deps := setupTestDeps(t)
	deps.configHome = func() (string, error) { return "relative", nil }
	_, invalidRaw, _ := setupTestCall(t, deps)
	invalid := setupTestDecode(t, invalidRaw)
	if invalid.Inventory != nil || invalid.ReferenceInventory != nil || invalid.Reason != "selection_unavailable" {
		t.Fatal("invalid constructed selection acquired or returned partial display")
	}
	deps = setupTestDeps(t)
	deps.captureReferences = func(context.Context, memoryReferenceRequest) (memoryReferenceInventoryResult, error) {
		return memoryReferenceInventoryResult{Producer: memoryReferenceResult{Selection: selected.request(req)}}, nil
	}
	_, raw, _ := setupTestCall(t, deps)
	v := setupTestDecode(t, raw)
	if v.Inventory != nil || v.ReferenceInventory != nil || v.Reason != "selection_unavailable" {
		t.Fatal("invalid captured selection became display")
	}
}

// The running size Set keeps must decide exactly as encoding the whole list
// does: the same last path accepted, the same next one refused, and a list
// filled to the byte still accepted. Paths carry characters JSON escapes, so
// a size taken from the raw string instead of its encoding fails here.
func TestMemoryInventorySetupReferencesPathBoundMatchesWholeListEncoding(t *testing.T) {
	root := "/fictional"
	if runtime.GOOS == "windows" {
		root = `C:\fictional`
	}
	var p memorySetupPaths
	for i := 0; ; i++ {
		v := filepath.Join(root, fmt.Sprintf("r%05d-<&>-é-\u2028-%s", i, strings.Repeat("q", i%97)))
		if p.Set(v) != nil {
			if !referenceFits(p.paths, inventoryMetadataMax) || referenceFits(append(append([]string(nil), p.paths...), v), inventoryMetadataMax) {
				t.Fatal("refused where the whole list decides otherwise", i)
			}
			break
		}
	}
	// Fill to exactly the limit with one ASCII path, which encodes as its
	// length plus two quotes, after a one-byte separator. Drop paths first
	// until there is room for one.
	prefix := root + string(filepath.Separator)
	room := 0
	for {
		whole, _ := json.Marshal(p.paths)
		room = inventoryMetadataMax - (len(whole) + 1) - strings.Count(prefix, `\`) // a backslash encodes as two bytes
		if room >= 64 {
			break
		}
		kept := p.paths[:len(p.paths)-1]
		p = memorySetupPaths{}
		for _, v := range kept {
			if p.Set(v) != nil {
				t.Fatal("a shorter list was refused")
			}
		}
	}
	fill := prefix + strings.Repeat("f", room-1-2-len(prefix))
	if !inventoryPath(fill) {
		t.Fatal("fill fixture is not a valid path", len(fill))
	}
	if p.Set(fill) != nil {
		t.Fatal("a list that fills the bound to the byte was refused")
	}
	if b, _ := json.Marshal(p.paths); len(b)+1 != inventoryMetadataMax || !referenceFits(p.paths, inventoryMetadataMax) {
		t.Fatal("fixture did not fill the bound exactly", len(b)+1)
	}
	if p.Set(filepath.Join(root, "g")) == nil {
		t.Fatal("one more path past an exactly full bound was accepted")
	}
}
