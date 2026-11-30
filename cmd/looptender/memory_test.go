package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/registry"
)

func memorySupported(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("memory file/process boundary unsupported on this platform")
	}
}

func memoryTestWrite(t *testing.T, path string, raw []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
}
func memoryTestSource(t *testing.T, body string) string {
	memorySupported(t)
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{"memory.py", "projection.py", "core/project_work.py", "core/coordinator_coverage.py", "core/files.py", "core/validation.py", "__init__.py", "core/__init__.py", "inspect_projection.py"} {
		memoryTestWrite(t, filepath.Join(root, "tools", "continuity", name), []byte("# fictional fixture\n"))
	}
	memoryTestWrite(t, filepath.Join(root, "tools", "continuity", "memory.py"), []byte(body))
	return root
}
func memoryTestEnvelope(content string) map[string]any {
	return map[string]any{"version": 1, "operation": "brief", "completion": "complete", "sourceOnly": true, "objectiveComplete": false, "autoAction": "none", "verdict": "reconciliation_required", "mediaType": "text/plain", "content": content, "contentSha256": memoryDigest(content)}
}
func memoryTestJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
func memoryTestCall(args ...string) (int, string) {
	var out, errs bytes.Buffer
	code := memoryCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, args)
	return code, out.String()
}
func TestMemoryEnvelopeRefusals(t *testing.T) {
	good := memoryTestEnvelope("Complete fictional display.\n")
	if _, err := memoryContent(memoryTestJSON(t, good), "brief", 1000); err != nil {
		t.Fatal(err)
	}
	changes := map[string]any{"version": 2, "sourceOnly": false, "objectiveComplete": true, "completion": "partial", "autoAction": "resume", "operation": "inspect", "mediaType": "application/json", "contentSha256": "wrong", "content": nil, "verdict": "healthy"}
	for k, v := range changes {
		t.Run(k, func(t *testing.T) {
			copy := memoryTestEnvelope("Complete fictional display.\n")
			copy[k] = v
			if _, err := memoryContent(memoryTestJSON(t, copy), "brief", 1000); err == nil {
				t.Fatal("accepted changed envelope")
			}
		})
	}
	for k := range good {
		t.Run("missing_"+k, func(t *testing.T) {
			copy := memoryTestEnvelope("Complete fictional display.\n")
			delete(copy, k)
			if _, err := memoryContent(memoryTestJSON(t, copy), "brief", 1000); err == nil {
				t.Fatal("accepted missing field")
			}
		})
	}
	raw := memoryTestJSON(t, good)
	for _, bad := range [][]byte{nil, []byte("{}"), append(raw, raw...), raw[:len(raw)-1], []byte(`{"version":1,"version":1}`)} {
		if _, err := memoryContent(bad, "brief", 1000); err == nil {
			t.Fatal("accepted incomplete record")
		}
	}
	if _, err := memoryContent(raw, "brief", 2); err == nil {
		t.Fatal("accepted over budget")
	}
}
func TestMemoryJSONWholeDocument(t *testing.T) {
	for _, bad := range []string{`{"x":{"k":1,"k":2}}`, `[1] [2]`, `{"x":`, strings.Repeat("[", 70) + "0" + strings.Repeat("]", 70)} {
		if memoryJSON([]byte(bad)) == nil {
			t.Fatal("accepted", bad)
		}
	}
	if memoryJSON([]byte(`{"x":[1,true,null,"text"]}`)) != nil {
		t.Fatal("valid JSON refused")
	}
}
func TestMemoryInspectRequiresCompleteReport(t *testing.T) {
	report := map[string]any{"version": 1, "verdict": "reconciliation_required", "objectiveComplete": false,
		"assessability": map[string]string{"localRegister": "declared_items_only", "runtimeCoverage": "cannot_assess", "objectiveAcceptance": "cannot_assess"},
		"evidence":      map[string]any{"registerRevision": 1, "workSha256": strings.Repeat("a", 64), "context": strings.Repeat("b", 64), "assignments": strings.Repeat("c", 64), "pins": strings.Repeat("d", 64)},
		"itemCount":     0, "findings": []any{}, "missingInputs": []any{}, "limitations": []string{"declared_evidence_only"}}
	payload := map[string]any{"version": 1, "operation": "inspect", "autoAction": "none", "objectiveComplete": false, "limitations": []string{"supplied_declarations_only"}, "inspection": report, "projection": nil, "representation": nil}
	check := func() error {
		content := string(memoryTestJSON(t, payload))
		e := memoryTestEnvelope(content)
		e["operation"] = "inspect"
		e["mediaType"] = "application/json"
		_, err := memoryContent(memoryTestJSON(t, e), "inspect", 10000)
		return err
	}
	if check() != nil {
		t.Fatal("valid transport refused")
	}
	for _, key := range []string{"assessability", "evidence", "findings", "missingInputs", "limitations", "itemCount"} {
		original := report[key]
		report[key] = "wrong type"
		if check() == nil {
			t.Fatal("type-changed report accepted", key)
		}
		report[key] = original
	}
	for _, value := range []any{nil, map[string]any{}, map[string]any{"version": 1}} {
		payload["inspection"] = value
		if check() == nil {
			t.Fatal("accepted missing inspection")
		}
	}
}
func TestMemoryBridgeCompletionExitTimeoutAndOverflow(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("Python 3 required")
	}
	envelope := memoryTestJSON(t, memoryTestEnvelope("Fictional complete display\n"))
	body := "import sys\nsys.stdout.write(" + string(memoryTestJSON(t, string(envelope))) + ")\n"
	root := memoryTestSource(t, body)
	out, err := memoryBridge(context.Background(), root, "brief", []string{"brief"}, 1000, 3*time.Second)
	if err != nil || string(out) != "Fictional complete display\n" {
		t.Fatal(string(out), err)
	}
	for name, bad := range map[string]string{"zero_empty": "", "zero_partial": "print('{}')", "nonzero": body + "sys.exit(2)", "timeout": "import time\ntime.sleep(3)", "overflow": "print('x' * (9*1024*1024))", "stderr_overflow": "import sys\nsys.stderr.write('x'*9000)"} {
		t.Run(name, func(t *testing.T) {
			r := memoryTestSource(t, bad)
			b, err := memoryBridge(context.Background(), r, "brief", []string{"brief"}, 1000, 100*time.Millisecond)
			if err == nil || len(b) != 0 {
				t.Fatal("partial or unavailable result forwarded")
			}
		})
	}
}
func TestMemoryBridgeFixedArgvAndIsolation(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("Python 3 required")
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "not-created")
	value := "$(touch " + marker + ")"
	body := "import sys\nassert sys.flags.isolated == 1 and sys.flags.no_site == 1 and sys.dont_write_bytecode\nassert sys.argv[1:] == ['brief', '--work', " + string(memoryTestJSON(t, value)) + "]\nprint(" + string(memoryTestJSON(t, string(memoryTestJSON(t, memoryTestEnvelope("literal arguments\n"))))) + ")\n"
	root := memoryTestSource(t, body)
	if _, err := memoryBridge(context.Background(), root, "brief", []string{"brief", "--work", value}, 1000, 3*time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("argument interpreted as shell")
	}
	if _, err := os.Stat(filepath.Join(root, "tools", "continuity", "__pycache__")); !os.IsNotExist(err) {
		t.Fatal("bytecode written")
	}
}
func TestMemoryNoSourceOrInterpreterReturnsUnavailable(t *testing.T) {
	for _, args := range [][]string{{"inspect", "--source-root", t.TempDir(), "--work", filepath.Join(t.TempDir(), "WORK.md")}, {"brief", "--source-root", "relative", "--private", "--work", "/fictional/WORK.md"}} {
		code, out := memoryTestCall(args...)
		if code == 0 || !strings.Contains(out, `"completion":"unavailable"`) || strings.Contains(out, "content") {
			t.Fatal(code, out)
		}
	}
	root := memoryTestSource(t, "")
	t.Setenv("PATH", t.TempDir())
	if _, err := memoryBridge(context.Background(), root, "brief", nil, 1000, time.Second); err == nil {
		t.Fatal("missing interpreter accepted")
	}
}
func TestMemorySetupExactReferenceAccountingAndReadOnly(t *testing.T) {
	isolateMemorySetupHome(t)
	memorySupported(t)
	regdir, cfg, entry, regraw := memoryInventoryFixture(t)
	missing := filepath.Join(filepath.Dir(cfg), "missing.yaml")
	args := []string{"setup", "--all", "--preview", "--json", "--directory", regdir, "--config", cfg, "--config", missing, "--private"}
	code, out := memoryTestCall(args...)
	var report memorySetupReport
	if code != exitFailed || json.Unmarshal([]byte(out), &report) != nil || report.Version != 2 || report.Inventory == nil {
		t.Fatal(code, out)
	}
	src := "registry:0:" + memoryDigest(regdir)
	want := []string{inventoryRef(src, entry.ID), inventoryRef("explicit_config", "explicit:0:"+memoryDigest(cfg)), inventoryRef("explicit_config", "explicit:1:"+memoryDigest(missing))}
	rows := report.Inventory.Occurrences
	got := []string{}
	for _, r := range rows {
		got = append(got, r.Ref)
	}
	if !reflect.DeepEqual(got, want) || report.ConfiguredLoopUniverse != nil || report.Inventory.GlobalCoverage != "unavailable" || report.Inventory.DeploymentVerified {
		t.Fatal(report)
	}
	if rows[0].Status != "captured" || rows[0].Private.CapturedLoop != entry.Loop || rows[0].Private.CapturedState != entry.StateDir || rows[2].Status != "unavailable" || rows[1].RepeatedReference != rows[0].RepeatedReference {
		t.Fatal(rows)
	}
	if len(rows[0].Private.Sources) != 1 || rows[0].Private.Sources[0].SHA256 != memoryDigest(inventoryFixtureConfig) {
		t.Fatal(rows[0])
	}
	after, err := os.ReadFile(filepath.Join(regdir, registry.FileName))
	if err != nil || !bytes.Equal(after, regraw) {
		t.Fatal("registry changed")
	}
	if _, err := os.Stat(entry.StateDir); !os.IsNotExist(err) {
		t.Fatal("runtime created")
	}
	code, small := memoryTestCall(append(args, "--max-bytes", "10")...)
	if code != exitFailed || small != "" {
		t.Fatal("tiny budget leaked output", small)
	}
}

func TestMemorySetupMissingInvalidAndEmptyDistinct(t *testing.T) {
	isolateMemorySetupHome(t)
	memorySupported(t)
	for _, kind := range []string{"missing", "invalid", "empty", "duplicate"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Chmod(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if kind != "missing" {
				raw := `{"schemaVersion":1,"entries":[]}`
				if kind == "invalid" {
					raw = `{`
				}
				if kind == "duplicate" {
					raw = `{"schemaVersion":1,"schemaVersion":1,"entries":[]}`
				}
				memoryTestWrite(t, filepath.Join(dir, registry.FileName), []byte(raw))
			}
			_, out := memoryTestCall("setup", "--all", "--preview", "--json", "--source-root", t.TempDir(), "--directory", dir)
			var report struct {
				Inventory *memorySetupInventoryView `json:"inventory"`
			}
			if json.Unmarshal([]byte(out), &report) != nil || report.Inventory == nil || len(report.Inventory.Sources) != 1 {
				t.Fatal(out)
			}
			l := report.Inventory.Sources[0]
			if kind == "empty" {
				if l.Entries == nil || *l.Entries != 0 || l.Status != "captured" {
					t.Fatal(l)
				}
			} else {
				want := "invalid"
				if kind == "missing" {
					want = "missing_required"
				}
				if l.Entries != nil || l.Status != want {
					t.Fatal(l)
				}
			}
		})
	}
}
func TestMemoryReadRefusesSymlinkPublicOversize(t *testing.T) {
	memorySupported(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "evidence")
	memoryTestWrite(t, path, []byte("private"))
	if _, err := memoryRead(path, true); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := memoryRead(path, true); err == nil {
		t.Fatal("public file accepted")
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(path, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := memoryRead(alias, false); err == nil {
		t.Fatal("symlink accepted")
	}
	memoryTestWrite(t, path, bytes.Repeat([]byte("x"), memoryMax+1))
	if _, err := memoryRead(path, false); err == nil {
		t.Fatal("oversized file accepted")
	}
}
func TestMemoryRealSourceBridge(t *testing.T) {
	memorySupported(t)
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("Python 3 required")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	// Empty canonical WORK is valid but explicitly unknown, never healthy.
	work := map[string]any{"version": 1, "id": "example_scope", "revision": 1, "binding": nil, "assignmentRecord": nil, "assignmentRevision": nil, "scopeComplete": false, "workSources": []any{}, "authoritySources": []any{}, "items": []any{}}
	dir := t.TempDir()
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	wp := filepath.Join(resolved, "WORK.md")
	memoryTestWrite(t, wp, append(append([]byte("# Fictional\n\n```looptender-work\n"), memoryTestJSON(t, work)...), []byte("\n```\n")...))
	for _, op := range []string{"inspect", "brief"} {
		args := []string{op, "--source-root", root, "--work", wp}
		if op == "brief" {
			args = append(args, "--private")
		}
		code, out := memoryTestCall(args...)
		if code != 0 || !strings.Contains(out, "empty_declared_inventory") {
			t.Fatal(op, code, out)
		}
	}
}

func TestMemorySetupBothMissingLocationsAndExplicitReference(t *testing.T) {
	isolateMemorySetupHome(t)
	memorySupported(t)
	dir := t.TempDir()
	dirs := []string{filepath.Join(dir, "looptender", "registry"), filepath.Join(dir, "keepgoing", "registry")}
	path := filepath.Join(dir, "unregistered.yaml")
	var out bytes.Buffer
	memorySetupSelected(env{stdout: &out}, t.TempDir(), dirs, nil, []string{path}, true, 10000, "default")
	var r memorySetupReport
	if json.Unmarshal(out.Bytes(), &r) != nil || r.Inventory == nil {
		t.Fatal(out.String())
	}
	if len(r.Inventory.Sources) != 2 || len(r.Inventory.Occurrences) != 1 {
		t.Fatal(r)
	}
	for i, l := range r.Inventory.Sources {
		if l.Ref != inventoryRef(fmt.Sprintf("registry:%d:%s", i, memoryDigest(dirs[i]))) || l.Private.Path != filepath.Join(dirs[i], registry.FileName) || l.Status != "absent_optional" || l.Required || l.Entries == nil || *l.Entries != 0 {
			t.Fatal(l)
		}
	}
	row := r.Inventory.Occurrences[0]
	if row.Ref != inventoryRef("explicit_config", "explicit:0:"+memoryDigest(path)) || row.Status != "unavailable" {
		t.Fatal(row)
	}
}

func TestMemoryConflictingRegistrySelectionRetained(t *testing.T) {
	isolateMemorySetupHome(t)
	memorySupported(t)
	first, second := t.TempDir(), t.TempDir()
	t.Setenv("LOOPTENDER_REGISTRY_DIR", first)
	t.Setenv("KEEPGOING_REGISTRY_DIR", second)
	code, out := memoryTestCall("setup", "--all", "--preview", "--json", "--private")
	var r memorySetupReport
	if code != exitFailed || json.Unmarshal([]byte(out), &r) != nil || r.Inventory == nil || len(r.Inventory.Sources) != 2 || r.Reason != "selection_unavailable" || r.Inventory.EnumerationComplete {
		t.Fatal(code, out)
	}
	for i, path := range []string{first, second} {
		l := r.Inventory.Sources[i]
		if l.Ref != inventoryRef(fmt.Sprintf("registry:%d:%s", i, memoryDigest(path))) || l.Private.Path != filepath.Join(path, registry.FileName) || l.Status != "unavailable" || l.Entries != nil {
			t.Fatal(l)
		}
	}
}

func TestMemoryInspectionBoundRetainsEveryReference(t *testing.T) {
	isolateMemorySetupHome(t)
	memorySupported(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "large.yaml")
	// A valid base config with large whitespace exercises acquisition limits,
	// while reusing one exact input avoids unnecessary fixture files.
	body := "version: 1\nloop:\n  name: example-loop\n  state_dir: state\n  adapter: process\n  process: {status_command: [fictional-status], resume_command: [fictional-resume]}\n  prompt: Example.\n"
	memoryTestWrite(t, path, []byte(body+strings.Repeat(" ", memoryMax-len(body))))
	configs := []string{}
	for i := 0; i < 13; i++ {
		configs = append(configs, path)
	}
	var out bytes.Buffer
	memorySetupSelected(env{stdout: &out}, t.TempDir(), nil, nil, configs, false, 100000, "explicit")
	var r struct {
		Inventory *memorySetupInventoryView `json:"inventory"`
	}
	if json.Unmarshal(out.Bytes(), &r) != nil || r.Inventory == nil || len(r.Inventory.Occurrences) != 13 {
		t.Fatal(out.String())
	}
	for i, row := range r.Inventory.Occurrences {
		want := "explicit:" + fmt.Sprint(i) + ":" + memoryDigest(path)
		if row.Ref != inventoryRef("explicit_config", want) {
			t.Fatal(row)
		}
	}
	if r.Inventory.Occurrences[12].Status != "unprocessed" || !slices.Contains(r.Inventory.Occurrences[12].Reasons, "budget_unavailable") {
		t.Fatal(r.Inventory.Occurrences[12])
	}
}

// Automatic setup roots must never point tests at the user's configurations.
func isolateMemorySetupHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("APPDATA", filepath.Join(home, "config"))
	return home
}
