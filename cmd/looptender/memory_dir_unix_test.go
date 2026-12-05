//go:build unix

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

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/userdir"
)

func TestMemoryDirCommandSetShowClearAndStatus(t *testing.T) {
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
	// Refusals write nothing.
	repo := filepath.Join(private, "repo")
	_ = os.MkdirAll(filepath.Join(repo, ".git"), 0o700)
	inRepo := filepath.Join(repo, "mem")
	_ = os.MkdirAll(inRepo, 0o700)
	sym := filepath.Join(private, "sym-mem")
	if err := os.Symlink(memDir, sym); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{inRepo, sym, filepath.Join(private, "missing"), "relative/dir"} {
		if code, _, _ := f.run("memory-dir", "set", "--path", bad); code != exitFailed {
			t.Fatalf("expected failure for %q, got %d", bad, code)
		}
	}

	// Set, show (redacted), show --private, status (redacted), clear.
	t.Setenv("BB_THREAD_ID", "")
	if code, _, errs := f.run("memory-dir", "set", "--path", memDir); code != exitOK {
		t.Fatalf("set failed (%d): %s", code, errs)
	}
	code, out, errs := f.run("memory-dir", "show")
	if code != exitOK || !strings.Contains(out, "memory directory: present") || strings.Contains(out, memDir) {
		t.Fatalf("show leaked path or failed: code=%d out=%q errs=%q", code, out, errs)
	}
	code, out, _ = f.run("memory-dir", "show", "--private")
	if code != exitOK || !strings.Contains(out, "path: "+memDir) {
		t.Fatalf("show --private missing path: code=%d out=%q", code, out)
	}
	code, stOut, _ := f.run("status", "--json")
	var stParsed struct {
		MemoryDir *memoryDirView `json:"memoryDir"`
	}
	if code != exitOK || json.Unmarshal([]byte(stOut), &stParsed) != nil || stParsed.MemoryDir == nil || stParsed.MemoryDir.State != control.MemoryDirPresent || strings.Contains(stOut, memDir) {
		t.Fatalf("status JSON missing memoryDir or leaked path: %s", stOut)
	}
	if code, _, errs := f.run("memory-dir", "clear"); code != exitOK {
		t.Fatalf("clear failed (%d): %s", code, errs)
	}
	if _, err := os.Stat(memDir); err != nil {
		t.Fatalf("clear must never delete the directory: %v", err)
	}
}

// F2 regression: userdir.Config()/State() remain fully forbidden (protecting
// routes.yaml, admission.yaml, and arbitrary sibling folders), with ONLY
// userdir.Config("project-memory", <slug>) allowed.
func TestForbiddenUserdirRefusesRoutesAdmissionAndSiblings(t *testing.T) {
	f := newFixture(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfgHome := isolateTestUserDir(t, root)
	t.Setenv("BB_THREAD_ID", "")
	_ = os.MkdirAll(cfgHome, 0o700)
	if r, err := filepath.EvalSymlinks(cfgHome); err == nil {
		cfgHome = r
	}
	routesFile := filepath.Join(cfgHome, "routes.yaml")
	admissionFile := filepath.Join(cfgHome, "admission.yaml")
	otherDir := filepath.Join(cfgHome, "other-internal")
	otherFile := filepath.Join(otherDir, "notes.md")
	pmRoot := filepath.Join(cfgHome, "project-memory")
	pmSlug := filepath.Join(pmRoot, "example-proj")
	pmDecisions := filepath.Join(pmSlug, "decisions.md")
	_ = os.MkdirAll(otherDir, 0o700)
	_ = os.MkdirAll(pmSlug, 0o700)
	for _, p := range []string{routesFile, admissionFile, otherFile, pmDecisions} {
		_ = os.WriteFile(p, []byte("example\n"), 0o600)
	}

	// decisions set must refuse routes.yaml, admission.yaml, and sibling folders,
	// while allowing files strictly under project-memory/<slug>.
	for _, bad := range []string{routesFile, admissionFile, otherFile} {
		if code, _, errs := f.run("decisions", "set", "--path", bad); code != exitFailed {
			t.Fatalf("decisions set unexpectedly accepted %s (code=%d errs=%q)", bad, code, errs)
		}
	}
	if code, _, errs := f.run("decisions", "set", "--path", pmDecisions); code != exitOK {
		t.Fatalf("decisions set refused valid project-memory file %s: code=%d errs=%q", pmDecisions, code, errs)
	}

	// memory-dir set must refuse cfgHome, sibling folders, and project-memory root,
	// while allowing project-memory/<slug>.
	for _, bad := range []string{cfgHome, otherDir, pmRoot} {
		if code, _, errs := f.run("memory-dir", "set", "--path", bad); code != exitFailed {
			t.Fatalf("memory-dir set unexpectedly accepted %s (code=%d errs=%q)", bad, code, errs)
		}
	}
	if code, _, errs := f.run("memory-dir", "set", "--path", pmSlug); code != exitOK {
		t.Fatalf("memory-dir set refused valid project-memory/<slug> %s: code=%d errs=%q", pmSlug, code, errs)
	}

	// memory migrate --to must refuse cfgHome, other-internal, and project-memory root,
	// while allowing project-memory/<slug>.
	src := filepath.Join(root, "mig-src")
	_ = os.MkdirAll(src, 0o700)
	_ = os.WriteFile(filepath.Join(src, "note.md"), []byte("hello\n"), 0o600)
	runMigrate := func(to string) (int, string) {
		var out, errBuf bytes.Buffer
		code := memoryMigrateCommand(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, []string{"--from", src, "--to", to, "--dry-run"}, time.Now)
		return code, errBuf.String()
	}
	for _, bad := range []string{cfgHome, otherDir, pmRoot} {
		if code, errs := runMigrate(bad); code != exitUsage {
			t.Fatalf("memory migrate --to unexpectedly accepted %s (code=%d errs=%q)", bad, code, errs)
		}
	}
	if code, errs := runMigrate(filepath.Join(pmRoot, "example-proj-migrated")); code != exitOK {
		t.Fatalf("memory migrate --to refused valid project-memory/<slug>: code=%d errs=%q", code, errs)
	}
}

// A computer that kept the tool's files under the earlier name keeps them
// there (userdir.NameIn), and Cortex records each project's memory folder
// as <config>/keepgoing/projects/<slug>/memory. That folder is allowed as a
// loop's memory directory, by memory-dir set and in status; the rest of the
// earlier-named home (registry, sessions, a loop's own folders, the Cortex
// registry file and a project folder outside memory/) stays refused.
func TestMemoryDirAcceptsCortexMemoryUnderLegacyHome(t *testing.T) {
	f := newFixture(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, root)
	t.Setenv("LOOPTENDER_REGISTRY_DIR", "")
	t.Setenv("BB_THREAD_ID", "")
	base, err := userdir.ConfigHome()
	if err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(base, userdir.LegacyName)
	if err := os.MkdirAll(filepath.Join(legacy, "registry"), 0o700); err != nil {
		t.Fatal(err)
	}
	if cfgHome, err := userdir.Config(); err != nil || cfgHome != legacy {
		t.Fatalf("userdir.Config() = %q, %v; want the earlier-named home %q", cfgHome, err, legacy)
	}
	projects := filepath.Join(legacy, "projects")
	memDir := filepath.Join(projects, "example-project", "memory")
	loopState := filepath.Join(legacy, "loops", "example-loop", "state")
	sessions := filepath.Join(legacy, "sessions")
	for _, d := range []string{memDir, loopState, sessions} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(projects, "registry.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Controls: looptender's own folders under the earlier name are refused
	// as internal, and nothing is written.
	for _, bad := range []string{
		legacy,
		filepath.Join(legacy, "registry"),
		sessions,
		loopState,
		projects,
		filepath.Join(projects, "example-project"),
	} {
		code, _, errs := f.run("memory-dir", "set", "--path", bad)
		if code != exitFailed || !strings.Contains(errs, memoryDirLocation) {
			t.Fatalf("memory-dir set accepted or misreported internal %s: code=%d errs=%q", bad, code, errs)
		}
	}
	roots := memoryDirForbiddenRootsFor(filepath.Join(root, "example-state"), filepath.Join(root, "example-config"))
	if !pathInForbiddenRoots(filepath.Join(projects, "registry.json"), roots) {
		t.Fatal("the Cortex registry file must stay internal")
	}

	if code, _, errs := f.run("memory-dir", "set", "--path", memDir); code != exitOK {
		t.Fatalf("memory-dir set refused the Cortex memory folder under the earlier name: code=%d errs=%q", code, errs)
	}
	code, out, _ := f.run("status", "--json")
	var st struct {
		MemoryDir *memoryDirView `json:"memoryDir"`
	}
	if code != exitOK || json.Unmarshal([]byte(out), &st) != nil || st.MemoryDir == nil || st.MemoryDir.State != control.MemoryDirPresent {
		t.Fatalf("status did not report the Cortex memory folder as present: code=%d out=%s", code, out)
	}
}
