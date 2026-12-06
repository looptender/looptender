package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/userdir"
)

// cortexRootFixture isolates the user directories under a fresh temporary
// root and makes the platform root differ from the canonical one by giving
// the configuration directory an entry under the earlier name, as on a
// computer that ran a build from before the rename. It returns the canonical
// and platform roots.
func cortexRootFixture(t *testing.T) (root, canonical, platform string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("on Windows the canonical root is the platform root")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, root)
	t.Setenv("LOOPTENDER_CORTEX_ROOT", "")
	base, err := userdir.ConfigHome()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(base, userdir.LegacyName, "registry"), 0o700); err != nil {
		t.Fatal(err)
	}
	canonical = filepath.Join(root, "xdg-cfg", userdir.Name, "projects")
	platform = filepath.Join(base, userdir.LegacyName, "projects")
	if c, _ := cortexCanonicalRoot(); c != canonical {
		t.Fatalf("canonical root %q, want %q", c, canonical)
	}
	if p, _ := cortexPlatformRoot(); p != platform {
		t.Fatalf("platform root %q, want %q", p, platform)
	}
	return root, canonical, platform
}

func writeTestRegistry(t *testing.T, projectsRoot string, entries map[string]string) {
	t.Helper()
	reg := cortexRegistry{SchemaVersion: cortexSchemaVersion, Projects: map[string]cortexProjectEntry{}}
	now := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	for repo, slug := range entries {
		reg.Projects[repo] = cortexProjectEntry{Slug: slug, RepoPath: repo, MemoryDir: filepath.Join(projectsRoot, slug, "memory"), CreatedAt: now, UpdatedAt: now}
		if err := os.MkdirAll(filepath.Join(projectsRoot, slug, "memory"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(projectsRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(reg)
	if err := os.WriteFile(filepath.Join(projectsRoot, cortexRegistryFileName), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCortexRootResolutionOrder(t *testing.T) {
	root, canonical, platform := cortexRootFixture(t)

	// 4. Nothing registered anywhere: the canonical root is the default.
	c, err := chooseCortexRoot()
	if err != nil || c.Path != canonical || c.Source != cortexRootFromDefault {
		t.Fatalf("fresh: got %+v, %v; want canonical default", c, err)
	}

	// 3. A registry only in the platform root, as earlier builds wrote it,
	// keeps that root in effect even when the canonical root holds project
	// folders, and doctor reports those folders.
	writeTestRegistry(t, platform, map[string]string{filepath.Join(root, "work", "example-app"): "example-app"})
	if err := os.MkdirAll(filepath.Join(canonical, "example-notes", "memory"), 0o700); err != nil {
		t.Fatal(err)
	}
	c, err = chooseCortexRoot()
	if err != nil || c.Path != platform || c.Source != cortexRootFromPlatform {
		t.Fatalf("platform registry: got %+v, %v; want platform", c, err)
	}
	if got, err := cortexProjectsRoot(); err != nil || got != platform {
		t.Fatalf("cortexProjectsRoot = %q, %v; want %q", got, err, platform)
	}
	look := lookCortexRoot()
	if len(look.Unread) != 0 || len(look.Orphaned) != 1 || look.Orphaned[0] != "example-notes" {
		t.Fatalf("platform registry look: %+v", look)
	}
	var r doctorReport
	doctorCortexRoot(&r, look)
	if len(r.Checks) != 2 || r.Checks[0].Status != "ok" || r.Checks[1].ID != "cortex.root.canonical" || r.Checks[1].Status != "warning" ||
		!strings.Contains(r.Checks[1].Fix, "LOOPTENDER_CORTEX_ROOT="+canonical) || !strings.Contains(r.Checks[1].Message, "example-notes") {
		t.Fatalf("doctor checks: %+v", r.Checks)
	}

	// 2. Once the canonical root holds a registry it wins, and the platform
	// registry is reported as not read.
	writeTestRegistry(t, canonical, map[string]string{filepath.Join(root, "work", "example-notes"): "example-notes"})
	c, err = chooseCortexRoot()
	if err != nil || c.Path != canonical || c.Source != cortexRootFromCanonical {
		t.Fatalf("both registries: got %+v, %v; want canonical", c, err)
	}
	look = lookCortexRoot()
	if len(look.Unread) != 1 || look.Unread[0] != platform || len(look.Orphaned) != 0 {
		t.Fatalf("both registries look: %+v", look)
	}
	r = doctorReport{}
	doctorCortexRoot(&r, look)
	if len(r.Checks) != 2 || r.Checks[1].ID != "cortex.root.unread.1" || r.Checks[1].Status != "warning" {
		t.Fatalf("doctor checks: %+v", r.Checks)
	}

	// 1. The variable wins over both; under either name.
	elsewhere := filepath.Join(root, "elsewhere", "projects")
	t.Setenv("KEEPGOING_CORTEX_ROOT", elsewhere)
	c, err = chooseCortexRoot()
	if err != nil || c.Path != elsewhere || c.Source != cortexRootFromEnv || c.EnvName != "KEEPGOING_CORTEX_ROOT" {
		t.Fatalf("variable: got %+v, %v", c, err)
	}
	if look := lookCortexRoot(); len(look.Unread) != 2 {
		t.Fatalf("variable look: %+v", look)
	}

	// A relative or unclean value is refused, never skipped.
	for _, bad := range []string{"relative/projects", elsewhere + "/../projects"} {
		t.Setenv("KEEPGOING_CORTEX_ROOT", "")
		t.Setenv("LOOPTENDER_CORTEX_ROOT", bad)
		if _, err := chooseCortexRoot(); err == nil {
			t.Fatalf("variable %q was accepted", bad)
		}
		if _, err := cortexProjectsRoot(); err == nil {
			t.Fatalf("cortexProjectsRoot accepted variable %q", bad)
		}
		r = doctorReport{}
		doctorCortexRoot(&r, lookCortexRoot())
		if len(r.Checks) != 1 || r.Checks[0].Status != "error" {
			t.Fatalf("doctor on bad variable: %+v", r.Checks)
		}
	}
	// Two names set to different places are refused.
	t.Setenv("LOOPTENDER_CORTEX_ROOT", elsewhere)
	t.Setenv("KEEPGOING_CORTEX_ROOT", canonical)
	if _, err := chooseCortexRoot(); err == nil {
		t.Fatal("disagreeing variables were accepted")
	}
}

func TestCortexInitUsesCanonicalRootOnFreshComputer(t *testing.T) {
	root, canonical, platform := cortexRootFixture(t)
	repo := filepath.Join(root, "work", "example-app")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	if code := cortexCommand(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, []string{"init", "--project", repo, "--slug", "example-app"}); code != exitOK {
		t.Fatalf("cortex init: %d %s", code, errBuf.String())
	}
	if _, err := os.Lstat(filepath.Join(canonical, cortexRegistryFileName)); err != nil {
		t.Fatalf("registry not in canonical root: %v", err)
	}
	if info, err := os.Lstat(filepath.Join(canonical, "example-app", "memory")); err != nil || !info.IsDir() {
		t.Fatalf("memory folder not in canonical root: %v", err)
	}
	if _, err := os.Lstat(platform); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("platform root was created: %v", err)
	}
}

// The documented migration path: a computer with a platform registry and
// canonical project folders but no canonical registry. Registering once with
// the variable adopts the existing folder unchanged; afterwards the
// canonical root is used without it, and the platform registry is untouched.
func TestCortexRootMigrationPathAdoptsCanonicalFolders(t *testing.T) {
	root, canonical, platform := cortexRootFixture(t)
	legacyRepo := filepath.Join(root, "work", "example-app")
	writeTestRegistry(t, platform, map[string]string{legacyRepo: "example-app"})
	platformReg, err := os.ReadFile(filepath.Join(platform, cortexRegistryFileName))
	if err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(canonical, "example-notes", "memory", "WORK.md")
	if err := os.MkdirAll(filepath.Dir(note), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(note, []byte("example work\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(root, "work", "example-notes")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOOPTENDER_CORTEX_ROOT", canonical)
	var out, errBuf bytes.Buffer
	if code := cortexCommand(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, []string{"init", "--project", repo, "--slug", "example-notes"}); code != exitOK {
		t.Fatalf("cortex init: %d %s", code, errBuf.String())
	}
	t.Setenv("LOOPTENDER_CORTEX_ROOT", "")
	if c, err := chooseCortexRoot(); err != nil || c.Source != cortexRootFromCanonical {
		t.Fatalf("after registering: %+v, %v", c, err)
	}
	if got, err := os.ReadFile(note); err != nil || string(got) != "example work\n" {
		t.Fatalf("adopted note changed: %q %v", got, err)
	}
	if got, _ := os.ReadFile(filepath.Join(platform, cortexRegistryFileName)); !bytes.Equal(got, platformReg) {
		t.Fatal("platform registry changed")
	}
	if look := lookCortexRoot(); len(look.Unread) != 1 || look.Unread[0] != platform {
		t.Fatalf("platform registry not reported as unread: %+v", look)
	}
}

func TestMemoryMigrateDefaultFollowsCortexRoot(t *testing.T) {
	root, canonical, platform := cortexRootFixture(t)
	src := filepath.Join(root, "src")
	if err := os.MkdirAll(src, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "WORK.md"), []byte("example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	registered := filepath.Join(root, "work", "example-app")
	other := filepath.Join(root, "work", "example-site")
	for _, d := range []string{registered, other} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	// Fresh computer: the canonical root.
	dest, slug, err := defaultProjectMemoryDir(other)
	if err != nil || dest != filepath.Join(canonical, "example-site", "memory") || slug != "example-site" {
		t.Fatalf("fresh default = %q %q %v", dest, slug, err)
	}

	// A registry in the platform root keeps working: a registered project
	// migrates into its registered slug there.
	writeTestRegistry(t, platform, map[string]string{registered: "example-registered"})
	dest, slug, err = defaultProjectMemoryDir(registered)
	if err != nil || dest != filepath.Join(platform, "example-registered", "memory") || slug != "example-registered" {
		t.Fatalf("registered default = %q %q %v", dest, slug, err)
	}

	// A folder name whose slug belongs to another registered project is refused.
	clash := filepath.Join(root, "elsewhere", "example-registered")
	if err := os.MkdirAll(clash, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := defaultProjectMemoryDir(clash); err == nil || !strings.Contains(err.Error(), "--to") {
		t.Fatalf("slug clash: %v", err)
	}

	// The earlier default, when present, is mentioned and not written.
	base, _ := userdir.ConfigHome()
	earlier := filepath.Join(base, userdir.LegacyName, "project-memory", "example-site")
	if err := os.MkdirAll(earlier, 0o700); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	code := memoryMigrateCommand(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, []string{"--from", src, "--project", other}, time.Now)
	if code != exitOK {
		t.Fatalf("migrate: %d %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "Note: "+earlier) {
		t.Fatalf("earlier default not mentioned: %s", out.String())
	}
	// The platform registry is still the one in effect, so that is where
	// the unregistered project's folder goes.
	if _, err := os.Lstat(filepath.Join(platform, "example-site", "memory", "WORK.md")); err != nil {
		t.Fatalf("not migrated into the root in effect: %v", err)
	}
	if entries, _ := os.ReadDir(earlier); len(entries) != 0 {
		t.Fatalf("earlier default was written: %v", entries)
	}
}

func TestMemoryMigrateBoundsFitRealStoresAndNameOverride(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, root)
	run := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := memoryMigrateCommand(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, args, time.Now)
		return code, out.String(), errBuf.String()
	}

	// A store shaped like a real one (600 notes, folders six deep, one
	// 3 MiB file) migrates under the defaults. The bounds before this
	// change (256 files, depth 4, 2 MiB per file) refused it.
	store := filepath.Join(root, "store")
	deep := filepath.Join(store, "a", "b", "c", "d", "e", "f")
	if err := os.MkdirAll(deep, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600; i++ {
		dir := store
		if i%2 == 1 {
			dir = deep
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("note-%03d.md", i)), []byte("example note\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(store, "large.md"), bytes.Repeat([]byte("a"), 3<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	if 601 <= 256 || 6 <= 4 || 3<<20 <= 2<<20 {
		t.Fatal("fixture no longer exceeds the earlier bounds")
	}
	dest := filepath.Join(root, "out", "example-store")
	if code, _, errs := run("--from", store, "--to", dest, "--dry-run"); code != exitOK {
		t.Fatalf("real-sized store refused under defaults: %d %s", code, errs)
	}

	// Over a limit: refused before writing, naming the limit and its flag.
	small := filepath.Join(root, "out", "small")
	code, _, errs := run("--from", store, "--to", small, "--max-files", "100")
	if code != exitFailed || !strings.Contains(errs, "more than 100 files") || !strings.Contains(errs, "--max-files N (default 4096, at most 65536)") || !strings.Contains(errs, "nothing was written") {
		t.Fatalf("file limit refusal: %d %q", code, errs)
	}
	if _, err := os.Lstat(small); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("destination written after refusal: %v", err)
	}
	code, _, errs = run("--from", store, "--to", small, "--max-depth", "3")
	if code != exitFailed || !strings.Contains(errs, "exceeds 3 levels") || !strings.Contains(errs, "--max-depth N") {
		t.Fatalf("depth limit refusal: %d %q", code, errs)
	}
	code, _, errs = run("--from", store, "--to", small, "--max-file-mib", "2")
	if code != exitFailed || !strings.Contains(errs, "--max-file-mib N") {
		t.Fatalf("file size refusal: %d %q", code, errs)
	}
	code, _, errs = run("--from", store, "--to", small, "--max-total-mib", "1")
	if code != exitFailed || !strings.Contains(errs, "--max-total-mib N") {
		t.Fatalf("total size refusal: %d %q", code, errs)
	}

	// Raising a limit lets the same store through; past the ceiling is refused.
	if code, _, errs := run("--from", store, "--to", small, "--dry-run", "--max-files", "700"); code != exitOK {
		t.Fatalf("raised limit refused: %d %s", code, errs)
	}
	for _, bad := range [][]string{{"--max-files", "65537"}, {"--max-depth", "0"}, {"--max-file-mib", "65"}, {"--max-total-mib", "1025"}} {
		code, _, errs := run(append([]string{"--from", store, "--to", small, "--dry-run"}, bad...)...)
		if code != exitUsage || !strings.Contains(errs, bad[0]+" must be between 1 and") {
			t.Fatalf("%v: %d %q", bad, code, errs)
		}
	}

	// Cortex commands show the refusal without a path.
	be := &migrateBoundError{Kind: migrateBoundFiles, Limit: 4096}
	msg := formatCortexErr(fmt.Errorf("%s: %w", store, be), false, "")
	if strings.Contains(msg, root) || !strings.Contains(msg, "more than 4096 files") {
		t.Fatalf("cortex message %q", msg)
	}
}

// A root named by the variable inside the tool's own folders is refused
// before cortex init or memory migrate creates a lock or folder there; the
// platform root itself is still accepted.
func TestCortexRootVariableRefusedInsideToolFolders(t *testing.T) {
	root, _, platform := cortexRootFixture(t)
	cfg, err := userdir.Config()
	if err != nil {
		t.Fatal(err)
	}
	loopRegistry := filepath.Join(root, "registry") // LOOPTENDER_REGISTRY_DIR in isolateTestUserDir
	repo := filepath.Join(root, "work", "example-app")
	src := filepath.Join(root, "src")
	for _, d := range []string{repo, src, cfg} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(src, "WORK.md"), []byte("example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	listing := func(dir string) []string {
		var names []string
		_ = filepath.WalkDir(dir, func(p string, _ os.DirEntry, _ error) error {
			names = append(names, p)
			return nil
		})
		return names
	}
	for _, bad := range []struct{ root, slug string }{
		{loopRegistry, "example-app"},
		{cfg, "sessions"},
		{filepath.Join(cfg, "loops"), "example-app"},
	} {
		t.Setenv("LOOPTENDER_CORTEX_ROOT", bad.root)
		watch := filepath.Dir(bad.root)
		before := listing(watch)
		var out, errBuf bytes.Buffer
		code := cortexCommand(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, []string{"init", "--project", repo, "--slug", bad.slug})
		if code == exitOK || !strings.Contains(errBuf.String(), "LOOPTENDER_CORTEX_ROOT names a folder inside") {
			t.Fatalf("cortex init under %s: %d %q", bad.root, code, errBuf.String())
		}
		out.Reset()
		errBuf.Reset()
		code = memoryMigrateCommand(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, []string{"--from", src, "--project", repo}, time.Now)
		if code == exitOK || !strings.Contains(errBuf.String(), "LOOPTENDER_CORTEX_ROOT names a folder inside") {
			t.Fatalf("memory migrate under %s: %d %q", bad.root, code, errBuf.String())
		}
		if after := listing(watch); strings.Join(after, "\n") != strings.Join(before, "\n") {
			t.Fatalf("files created under %s:\nbefore %v\nafter  %v", watch, before, after)
		}
		var r doctorReport
		doctorCortexRoot(&r, lookCortexRoot())
		if len(r.Checks) != 1 || r.Checks[0].Status != "error" {
			t.Fatalf("doctor: %+v", r.Checks)
		}
	}

	// The platform root itself is accepted.
	t.Setenv("LOOPTENDER_CORTEX_ROOT", platform)
	var out, errBuf bytes.Buffer
	if code := cortexCommand(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, []string{"init", "--project", repo, "--slug", "example-app"}); code != exitOK {
		t.Fatalf("platform root refused: %d %s", code, errBuf.String())
	}
	if _, err := os.Lstat(filepath.Join(platform, "example-app", "memory")); err != nil {
		t.Fatal(err)
	}
}
