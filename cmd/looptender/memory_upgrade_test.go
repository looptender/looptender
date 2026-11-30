package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

const upgradeFixtureYAML = "version: 1\nloop: # preserved\n  name: example-loop\n  state_dir: state\n  adapter: bb\n  bb:\n    thread: thr_example123\n  prompt: |\n    Continue. memory: null is task text.\n    café 世界\n"

func upgradeFixture(t *testing.T) (memoryUpgradeRequest, memoryInventoryRequest, memoryInventoryReport, memoryUpgradeDeps) {
	t.Helper()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("private replacement unsupported")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "loop.yaml")
	if err := os.WriteFile(path, []byte(upgradeFixtureYAML), 0600); err != nil {
		t.Fatal(err)
	}
	artifact := filepath.Join(dir, "looptender")
	if err := os.WriteFile(artifact, []byte("fictional selected artifact"), 0500); err != nil {
		t.Fatal(err)
	}
	scope := upgradeScope{Version: 1, Profiles: []upgradeProfile{{ID: "direct-example", Kind: "direct", Executable: artifact, Config: path, WorkingDirectory: dir, StandardRoutes: ""}}}
	b, _ := json.Marshal(scope)
	sp := filepath.Join(dir, "selected.json")
	if err := os.WriteFile(sp, b, 0600); err != nil {
		t.Fatal(err)
	}
	d := memoryUpgradeDependencies()
	artifactPath, artifactErr := inspectUpgradePath(artifact, false)
	if artifactErr != nil {
		t.Fatal(artifactErr)
	}
	artifactBytes, artifactID, artifactErr := upgradeRead(artifactPath.Path, upgradeArtifactMax, artifactPath.Target, d.files)
	d.startup = func() (upgradeIdentity, string, error) { return artifactID, upgradeHash(artifactBytes), artifactErr }
	r := memoryUpgradeRequest{Target: path, Occurrence: 0, Scope: sp, Binding: config.Memory{Version: 1, WorkFile: filepath.Join(dir, "WORK.md"), WorkID: "work_example"}}
	req := memorySetupRequest(nil, []string{path}, "", "explicit")
	report, err := captureMemoryInventory(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	return r, req, report, d
}
func upgradeRun(t *testing.T, r memoryUpgradeRequest, req memoryInventoryRequest, report memoryInventoryReport, d memoryUpgradeDeps, private bool, budget int) (memorySetupReport, bool) {
	t.Helper()
	return memoryUpgradeRun(context.Background(), r, req, report, memorySetupEnvelope(&report, req, private, "unavailable", ""), private, budget, d)
}
func TestMemoryInventoryUpgradeReplaceAndNoop(t *testing.T) {
	r, req, report, d := upgradeFixture(t)
	before, _ := os.Stat(r.Target)
	preview, ok := upgradeRun(t, r, req, report, d, true, memoryMax)
	if !ok || preview.Upgrade.Private == nil || preview.Upgrade.Write != "not_attempted" {
		t.Fatalf("preview: %+v", preview.Upgrade)
	}
	raw, _ := os.ReadFile(r.Target)
	if string(raw) != upgradeFixtureYAML {
		t.Fatal("preview wrote")
	}
	r.Apply = true
	r.Expect = preview.Upgrade.Private.Expect
	applied, ok := upgradeRun(t, r, req, report, d, true, memoryMax)
	if !ok || applied.Upgrade.Write != "replaced_verified" {
		t.Fatalf("apply: %+v", applied.Upgrade)
	}
	got, _ := os.ReadFile(r.Target)
	block := "  memory:\n    version: 1\n    work_file: " + string(mustUpgradeJSON(t, r.Binding.WorkFile)) + "\n    work_id: \"work_example\"\n"
	expected := strings.Replace(upgradeFixtureYAML, "loop: # preserved\n", "loop: # preserved\n"+block, 1)
	if string(got) != expected {
		t.Fatalf("exact splice mismatch: %s", got)
	}
	after, _ := os.Stat(r.Target)
	if os.SameFile(before, after) {
		t.Fatal("replacement did not replace object")
	}
	entries, _ := os.ReadDir(filepath.Dir(r.Target))
	if len(entries) != 3 {
		t.Fatal("unexpected temp/state/WORK files", len(entries))
	}
	// Historical collector rows remain the exact originals, not relabeled after write.
	if !reflect.DeepEqual(applied.Inventory.Occurrences[0].Capture, report.Occurrences[0].Capture) || applied.ObjectiveComplete || applied.ConfiguredLoopUniverse != nil {
		t.Fatal("historical/global authority changed")
	}
	report, err := captureMemoryInventory(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	r.Apply = false
	r.Expect = ""
	p, ok := upgradeRun(t, r, req, report, d, true, memoryMax)
	if !ok || p.Upgrade.Mapping != "matches" {
		t.Fatal(p.Upgrade)
	}
	r.Apply = true
	r.Expect = p.Upgrade.Private.Expect
	n, ok := upgradeRun(t, r, req, report, d, true, memoryMax)
	if !ok || n.Upgrade.Write != "no_change" {
		t.Fatal(n.Upgrade)
	}
	final, _ := os.Stat(r.Target)
	if !os.SameFile(after, final) {
		t.Fatal("no-op replaced target")
	}
}
func mustUpgradeJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	return b
}

func TestMemoryInventoryUpgradeYAML(t *testing.T) {
	m := config.Memory{Version: 1, WorkFile: "/private/example/WORK.md", WorkID: "work_example"}
	for _, end := range []string{"\n", "\r\n"} {
		for _, decl := range []string{"", "  memory: null # retain\n", "  memory: ~\n", "  memory:\n"} {
			input := strings.Replace(upgradeFixtureYAML, "  name:", decl+"  name:", 1)
			input = strings.ReplaceAll(input, "\n", end)
			out, err := spliceUpgradeMemory([]byte(input), m)
			if err != nil {
				t.Fatalf("supported %q: %v", decl, err)
			}
			if !bytes.Contains(out, []byte("Continue. memory: null is task text."+end+"    café 世界"+end)) {
				t.Fatal("scalar/comment/line ending modified")
			}
			if decl != "" && strings.Contains(decl, "retain") && !bytes.Contains(out, []byte("  memory: # retain"+end)) {
				t.Fatal("lost null header comment")
			}
		}
	}
	for name, bad := range map[string]string{
		"flow":       strings.Replace(upgradeFixtureYAML, "  bb:\n    thread: thr_example123", "  bb: {thread: thr_example123}", 1),
		"duplicate":  upgradeFixtureYAML + "  name: other\n",
		"alias":      strings.Replace(upgradeFixtureYAML, "  bb:", "  bb: &anchor", 1),
		"doc":        "---\n" + upgradeFixtureYAML,
		"second":     upgradeFixtureYAML + "---\nversion: 1\n",
		"newline":    strings.TrimSuffix(upgradeFixtureYAML, "\n"),
		"bom":        "\ufeff" + upgradeFixtureYAML,
		"mixed":      strings.Replace(upgradeFixtureYAML, "\n", "\r\n", 1),
		"inlineLoop": strings.Replace(upgradeFixtureYAML, "loop: # preserved", "loop: {}", 1),
		"tag":        strings.Replace(upgradeFixtureYAML, "name: example-loop", "name: !!str example-loop", 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := spliceUpgradeMemory([]byte(bad), m); err == nil {
				t.Fatal("unsupported layout accepted")
			}
		})
	}
}
func TestMemoryInventoryUpgradeDocumentMarkers(t *testing.T) {
	m := config.Memory{Version: 1, WorkFile: "/private/example/WORK.md", WorkID: "work_example"}
	for _, input := range []string{"--- # explicit document\n" + upgradeFixtureYAML, upgradeFixtureYAML + "... # document end\n"} {
		if _, err := spliceUpgradeMemory([]byte(input), m); err == nil {
			t.Fatal("commented document marker accepted")
		}
	}
	task := upgradeFixtureYAML + "    --- # task separator\n    ... # task text\n    % literal task directive\n"
	out, err := spliceUpgradeMemory([]byte(task), m)
	if err != nil || !bytes.Contains(out, []byte("    --- # task separator\n    ... # task text\n    % literal task directive\n")) {
		t.Fatal("task scalar mistaken for document syntax", err)
	}
}

func TestMemoryInventoryUpgradeOccurrenceBinding(t *testing.T) {
	r, req, _, d := upgradeFixture(t)
	req = memorySetupRequest(nil, []string{r.Target, r.Target}, "", "explicit")
	report, err := captureMemoryInventory(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := upgradeRun(t, r, req, report, d, true, memoryMax); !ok {
		t.Fatal("equal duplicate refused")
	}
	for _, status := range []string{"unprocessed", "incomplete", "mismatch", "unavailable"} {
		t.Run(status, func(t *testing.T) {
			copy := report
			copy.Occurrences = append([]memoryInventoryOccurrence(nil), report.Occurrences...)
			copy.Occurrences[1].Status = status
			p, ok := upgradeRun(t, r, req, copy, d, false, memoryMax)
			if ok || p.Upgrade.Reason != "target_observations_disagree" {
				t.Fatal("first success hid repeated failure")
			}
			if p.Inventory.Occurrences[1].Status != status {
				t.Fatal("row status changed")
			}
		})
	}
	r.Occurrence = 1
	p, ok := upgradeRun(t, r, req, report, d, true, memoryMax)
	if !ok || p.Upgrade.TargetRef != inventoryRef("explicit_config", req.Explicit[1].OccurrenceID) {
		t.Fatal("selected wrong ID")
	}
	r.Occurrence = 0
	q, ok := upgradeRun(t, r, req, report, d, true, memoryMax)
	if !ok || p.Upgrade.Private.Expect == q.Upgrade.Private.Expect {
		t.Fatal("same count substituted occurrence token")
	}
}
func TestMemoryInventoryUpgradePublicAndBounds(t *testing.T) {
	r, req, report, d := upgradeFixture(t)
	p, ok := upgradeRun(t, r, req, report, d, false, memoryMax)
	if !ok {
		t.Fatal(p.Upgrade)
	}
	raw := mustUpgradeJSON(t, p)
	if bytes.Contains(raw, []byte(filepath.Dir(r.Target))) || bytes.Contains(raw, []byte(r.Binding.WorkID)) || p.Upgrade.Private != nil {
		t.Fatal("private metadata exposed")
	}
	private, _ := upgradeRun(t, r, req, report, d, true, memoryMax)
	r.Apply = true
	r.Expect = private.Upgrade.Private.Expect
	out, ok := upgradeRun(t, r, req, report, d, true, 1)
	if ok || out.Upgrade.Reason != "output_unavailable" {
		t.Fatal("output bound admitted mutation")
	}
	// Even a caller with the exact low-budget digest cannot bypass preflight.
	r.Expect = out.Upgrade.Private.Expect
	if again, ok := upgradeRun(t, r, req, report, d, true, 1); ok || again.Upgrade.Reason != "output_unavailable" {
		t.Fatal("matching token bypassed output bound")
	}
	raw, _ = os.ReadFile(r.Target)
	if string(raw) != upgradeFixtureYAML {
		t.Fatal("overflow wrote target")
	}
	r.Expect = strings.Repeat("0", 64)
	out, ok = upgradeRun(t, r, req, report, d, true, memoryMax)
	if ok || out.Upgrade.Reason != "expect_mismatch" {
		t.Fatal("stale expectation accepted")
	}
}

func TestMemoryInventoryUpgradeCommandAndDelivery(t *testing.T) {
	r, _, _, d := upgradeFixture(t)
	deps := setupTestDeps(t)
	deps.captureReferences = setupTestCapture(captureMemoryInventory)
	deps.upgrade = &d
	args := []string{"--all", "--preview", "--json", "--private", "--config", r.Target, "--upgrade-config", r.Target, "--upgrade-occurrence", "0", "--memory-work", r.Binding.WorkFile, "--memory-work-id", r.Binding.WorkID, "--upgrade-scope", r.Scope}
	var out bytes.Buffer
	code := memorySetupCommand(env{ctx: context.Background(), stdout: &out}, args, deps)
	var preview memorySetupReport
	if json.Unmarshal(out.Bytes(), &preview) != nil || code != exitOK || preview.Upgrade.Private == nil {
		t.Fatalf("real collector command failed: %d %s", code, out.Bytes())
	}
	// Independent reference formula, not counts or output self-comparison.
	expected := inventoryRef("explicit_config", "explicit:0:"+memoryDigest(r.Target))
	if preview.Inventory.Occurrences[0].Ref != expected || preview.Upgrade.TargetRef != expected {
		t.Fatal("wrong explicit occurrence")
	}
	args[1] = "--apply"
	args = append(args, "--expect", preview.Upgrade.Private.Expect)
	writes := 0
	rename := d.files.rename
	d.files.rename = func(a, b string) error { writes++; return rename(a, b) }
	short := &upgradeShortWriter{}
	code = memorySetupCommand(env{ctx: context.Background(), stdout: short}, args, deps)
	if code != exitFailed || short.calls != 1 || writes != 1 {
		t.Fatalf("delivery retried transaction/report: code=%d calls=%d renames=%d", code, short.calls, writes)
	}
	got, _ := os.ReadFile(r.Target)
	if !bytes.Contains(got, []byte("  memory:\n")) {
		t.Fatal("fixture did not publish before delivery failure")
	}
}

type upgradeShortWriter struct{ calls int }

func (w *upgradeShortWriter) Write(p []byte) (int, error) { w.calls++; return len(p) - 1, nil }

func TestMemoryInventoryUpgradeLateSourcesAndCancellation(t *testing.T) {
	for _, change := range []string{"primary", "scope", "artifact", "cancelled"} {
		t.Run(change, func(t *testing.T) {
			r, req, report, d := upgradeFixture(t)
			p, ok := upgradeRun(t, r, req, report, d, true, memoryMax)
			if !ok {
				t.Fatal(p.Upgrade)
			}
			r.Apply = true
			r.Expect = p.Upgrade.Private.Expect
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			d.files.before = func(stage string) {
				if stage != "before_revalidate" {
					return
				}
				switch change {
				case "primary":
					_ = os.WriteFile(r.Target, []byte(upgradeFixtureYAML+"  send: never\n"), 0600)
				case "scope":
					raw, _ := os.ReadFile(r.Scope)
					_ = os.WriteFile(r.Scope, append(raw, ' '), 0600)
				case "artifact":
					path := filepath.Join(filepath.Dir(r.Target), "looptender")
					_ = os.Chmod(path, 0700)
					_ = os.WriteFile(path, []byte("changed executable"), 0500)
				case "cancelled":
					cancel()
				}
			}
			renames := 0
			d.files.rename = func(string, string) error { renames++; t.Fatal("published stale inputs"); return nil }
			out, ok := memoryUpgradeRun(ctx, r, req, report, memorySetupEnvelope(&report, req, true, "unavailable", ""), true, memoryMax, d)
			if ok || renames != 0 || out.Upgrade.Write == "replaced_verified" {
				t.Fatal(out.Upgrade)
			}
		})
	}
}
func TestMemoryInventoryUpgradePlatformAndArgumentRefusal(t *testing.T) {
	deps := setupTestDeps(t)
	deps.platform = "windows"
	dir := t.TempDir()
	target := filepath.Join(dir, "loop.yaml")
	code, raw, _ := setupTestCall(t, deps, "--upgrade-config", target, "--config", target, "--upgrade-occurrence", "0", "--upgrade-scope", filepath.Join(dir, "selected.json"), "--memory-work", filepath.Join(dir, "WORK.md"), "--memory-work-id", "work_example")
	if code != exitFailed || !bytes.Contains(raw, []byte("unsupported_platform")) {
		t.Fatal("unsupported platform acquired inputs")
	}
	for _, args := range [][]string{{"--all", "--apply", "--json"}, {"--all", "--preview", "--apply", "--json"}, {"--all", "--json", "--upgrade-config", "/private/example/loop.yaml"}} {
		var out bytes.Buffer
		if memorySetupCommand(env{stdout: &out}, args, deps) != exitUsage {
			t.Fatal("invalid mode accepted", args)
		}
	}
}

func TestMemoryInventoryUpgradeBoundsAndSourceSignature(t *testing.T) {
	r, req, report, d := upgradeFixture(t)
	// Same hash with inconsistent size must not bless an injected repeated row.
	bad := report
	bad.Occurrences = append([]memoryInventoryOccurrence(nil), report.Occurrences...)
	bad.Occurrences[0].Capture.Sources = append([]config.SourceCapture(nil), report.Occurrences[0].Capture.Sources...)
	bad.Occurrences[0].Capture.Sources[0].Bytes++
	if _, ok := upgradeRun(t, r, req, bad, d, true, memoryMax); ok {
		t.Fatal("capture size omitted from binding")
	}
	calls := 0
	d.capture = func(string, config.CaptureOptions) (*config.EditCapture, error) {
		calls++
		return nil, errMemoryUpgrade
	}
	b := upgradeBudget{remaining: 2*(config.CaptureMaxBytes+1) - 1}
	if _, err := b.capture(r.Target, config.CaptureOptions{}, d); err == nil || calls != 0 {
		t.Fatal("read before full reservation")
	}
	m := r.Binding
	near := upgradeFixtureYAML + "#" + strings.Repeat("x", int(config.CaptureMaxBytes)-len(upgradeFixtureYAML)-2) + "\n"
	if len(near) != int(config.CaptureMaxBytes) {
		t.Fatal("incorrect bound fixture")
	}
	if _, err := spliceUpgradeMemory([]byte(near), m); err == nil {
		t.Fatal("oversized proposal accepted")
	}
	below := near[:len(near)-1024] + "\n"
	if _, err := spliceUpgradeMemory([]byte(below), m); err != nil {
		t.Fatal("bounded valid input rejected", err)
	}
}
func TestMemoryInventoryUpgradeKnownAliasAndStaleIdentity(t *testing.T) {
	r, req, report, d := upgradeFixture(t)
	p, ok := upgradeRun(t, r, req, report, d, true, memoryMax)
	if !ok {
		t.Fatal(p.Upgrade)
	}
	original, _ := os.ReadFile(r.Target)
	temp := r.Target + ".replacement"
	_ = os.WriteFile(temp, original, 0600)
	_ = os.Rename(temp, r.Target)
	r.Apply = true
	r.Expect = p.Upgrade.Private.Expect
	result, ok := upgradeRun(t, r, req, report, d, true, memoryMax)
	if ok || result.Upgrade.Reason != "expect_mismatch" {
		t.Fatal("same bytes different original identity accepted")
	}
	// A known alternate spelling through a stable ancestor link is not silently
	// used as the selected occurrence or collapsed into it.
	aliasParent := filepath.Join(filepath.Dir(r.Target), "alias")
	if err := os.Symlink(filepath.Dir(r.Target), aliasParent); err != nil {
		t.Fatal(err)
	}
	req = memorySetupRequest(nil, []string{r.Target, filepath.Join(aliasParent, filepath.Base(r.Target))}, "", "explicit")
	report, err := captureMemoryInventory(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	r.Apply = false
	r.Expect = ""
	result, ok = upgradeRun(t, r, req, report, d, false, memoryMax)
	if ok || result.Upgrade.Reason != "target_observations_disagree" || len(result.Inventory.Occurrences) != 2 {
		t.Fatal("known alias silently substituted")
	}
}

func TestMemoryInventoryUpgradeLateDependencies(t *testing.T) {
	for _, kind := range []string{"fallback", "standard"} {
		t.Run(kind, func(t *testing.T) {
			r, req, _, d := upgradeFixture(t)
			dependency := filepath.Join(filepath.Dir(r.Target), "routes.yaml")
			body := "version: 1\nredundancy: {min_healthy: 1, span: provider}\ncandidates:\n  - id: other-example\n    adapter: bb\n    provider: codex\n    bb: {thread: thr_example456}\n"
			addition := "  fallbacks: routes.yaml\n"
			if kind == "standard" {
				body = "version: 1\nredundancy: {min_healthy: 1, span: group}\nroutes:\n  - id: other-example\n    provider: codex\n    model: example-model\n    group: example-account\n    enter: same_conversation\n"
				addition = "  provider: codex\n  routes: standard\n"
				req.StandardRoutesPath = dependency
				scopeRaw, _ := os.ReadFile(r.Scope)
				var scope upgradeScope
				_ = json.Unmarshal(scopeRaw, &scope)
				scope.Profiles[0].StandardRoutes = dependency
				if err := os.WriteFile(r.Scope, mustUpgradeJSON(t, scope), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(dependency, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			original := upgradeFixtureYAML + addition
			if err := os.WriteFile(r.Target, []byte(original), 0600); err != nil {
				t.Fatal(err)
			}
			report, err := captureMemoryInventory(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			preview, ok := upgradeRun(t, r, req, report, d, true, memoryMax)
			if !ok || len(report.Occurrences[0].Capture.Sources) != 2 {
				t.Fatalf("complete dependency fixture unavailable: %+v", preview.Upgrade)
			}
			r.Apply = true
			r.Expect = preview.Upgrade.Private.Expect
			d.files.before = func(stage string) {
				if stage == "before_revalidate" {
					if err := os.WriteFile(dependency, []byte(body+"# changed after capture\n"), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			renames := 0
			d.files.rename = func(string, string) error { renames++; return nil }
			out, ok := upgradeRun(t, r, req, report, d, true, memoryMax)
			got, _ := os.ReadFile(r.Target)
			if ok || renames != 0 || string(got) != original || out.Upgrade.Reason != "source_changed" {
				t.Fatal("late dependency drift published", out.Upgrade)
			}
			if kind == "standard" {
				req.StandardRoutesPath = ""
				r.Apply = false
				r.Expect = ""
				out, ok = upgradeRun(t, r, req, report, d, true, memoryMax)
				if ok || out.Upgrade.Reason != "capture_unavailable" {
					t.Fatal("missing explicit standard selection accepted")
				}
			}
		})
	}
}
