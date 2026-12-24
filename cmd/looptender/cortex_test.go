package main

import (
	"bytes"
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/userdir"
)

func TestCortexClaudePathEncoding(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"/example/my-app", "-example-my-app"},
		{"/Users/example/.bb/worktrees/thr_example123-1/my_app.v2", "-Users-example--bb-worktrees-thr-example123-1-my-app-v2"},
		{"/example/path with spaces/App_Name", "-example-path-with-spaces-App-Name"},
		{"C:\\example\\my_project", "C--example-my-project"},
	}
	for _, tc := range cases {
		if got := encodeClaudeProjectPath(tc.in); got != tc.want {
			t.Errorf("encodeClaudeProjectPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCortexAllowlistAndForbiddenRoots(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfgHome := isolateTestUserDir(t, root)
	_ = os.MkdirAll(filepath.Join(cfgHome, "project-memory", "legacy-proj"), 0o700)
	_ = os.MkdirAll(filepath.Join(cfgHome, "projects", "example-proj", "memory", "notes"), 0o700)
	if r, err := filepath.EvalSymlinks(cfgHome); err == nil {
		cfgHome = r
	}
	stHome, err := userdir.State()
	if err != nil {
		t.Fatalf("userdir.State: %v", err)
	}
	if r, err := filepath.EvalSymlinks(stHome); err == nil {
		stHome = r
	}

	roots := decisionsForbiddenRootsFor(filepath.Join(root, "loop-state"), filepath.Join(root, "loop-cfg"))

	allowed := []string{
		filepath.Join(cfgHome, "project-memory", "legacy-proj"),
		filepath.Join(cfgHome, "project-memory", "legacy-proj", "decisions.md"),
		filepath.Join(cfgHome, "projects", "example-proj", "memory"),
		filepath.Join(cfgHome, "projects", "example-proj", "memory", "decisions.md"),
		filepath.Join(cfgHome, "projects", "example-proj", "memory", "notes", "WORK.md"),
	}
	for _, good := range allowed {
		if pathInForbiddenRoots(good, roots) {
			t.Errorf("expected %s to be allowed", good)
		}
	}

	forbidden := []string{
		cfgHome,
		filepath.Join(cfgHome, "routes.yaml"),
		filepath.Join(cfgHome, "admission.yaml"),
		filepath.Join(cfgHome, "accounts"),
		filepath.Join(cfgHome, "accounts", "accounts.json"),
		filepath.Join(cfgHome, "loops"),
		filepath.Join(cfgHome, "loops", "loop-a"),
		filepath.Join(cfgHome, "registry"),
		filepath.Join(cfgHome, "registry", "registry.json"),
		filepath.Join(cfgHome, "project-memory"),
		filepath.Join(cfgHome, "projects"),
		filepath.Join(cfgHome, "projects", "registry.json"),
		filepath.Join(cfgHome, "projects", "example-proj"),
		filepath.Join(cfgHome, "projects", "example-proj", "other"),
		filepath.Join(cfgHome, "projects", "example-proj", "other.json"),
		filepath.Join(cfgHome, "projects", "example-proj", "memory-other"),
		filepath.Join(cfgHome, "projects", "UPPER", "memory"),
		filepath.Join(cfgHome, "projects", ".hidden", "memory"),
		filepath.Join(cfgHome, "projects", "-bad", "memory"),
		stHome,
	}
	for _, bad := range forbidden {
		if !pathInForbiddenRoots(bad, roots) {
			t.Errorf("expected %s to be forbidden", bad)
		}
	}
}

func TestForbiddenRootsCaseVariant(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfgHome := isolateTestUserDir(t, root)
	_ = os.MkdirAll(filepath.Join(cfgHome, "project-memory", "legacy-proj"), 0o700)
	_ = os.MkdirAll(filepath.Join(cfgHome, "shared", "memory"), 0o700)
	if r, err := filepath.EvalSymlinks(cfgHome); err == nil {
		cfgHome = r
	}
	variant := filepath.Join(filepath.Dir(cfgHome), strings.ToUpper(filepath.Base(cfgHome)))
	a, errA := os.Stat(cfgHome)
	b, errB := os.Stat(variant)
	if variant == cfgHome || errA != nil || errB != nil || !os.SameFile(a, b) {
		t.Skip("the temporary volume is case-sensitive, so no other spelling names looptender's directory; internal/control covers the comparison")
	}
	roots := decisionsForbiddenRootsFor(filepath.Join(root, "loop-state"), filepath.Join(root, "loop-cfg"))
	for _, bad := range []string{
		filepath.Join(variant, "routes.yaml"),
		filepath.Join(variant, "accounts", "accounts.json"),
	} {
		if !pathInForbiddenRoots(bad, roots) {
			t.Errorf("expected %s to be forbidden", bad)
		}
	}
	exceptionIgnoresCase := runtime.GOOS == "windows"
	if path := filepath.Join(variant, "project-memory", "legacy-proj", "decisions.md"); pathInForbiddenRoots(path, roots) == exceptionIgnoresCase {
		t.Errorf("case variant %s of the project-memory exception: forbidden %v", path, !exceptionIgnoresCase)
	}
	if path := filepath.Join(variant, "Shared", "Memory", "RULES.md"); pathInForbiddenRootsExcept(path, roots, true) == exceptionIgnoresCase {
		t.Errorf("case variant %s of the shared/memory exception: forbidden %v", path, !exceptionIgnoresCase)
	}
	sibling := filepath.Join(filepath.Dir(cfgHome), filepath.Base(cfgHome)+"-notes")
	if err := os.MkdirAll(sibling, 0o700); err != nil {
		t.Fatal(err)
	}
	if pathInForbiddenRoots(filepath.Join(sibling, "decisions.md"), roots) {
		t.Errorf("unrelated sibling %s was refused", sibling)
	}
}

func TestCortexInitAndRegistryPortable(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfgHome := isolateTestUserDir(t, root)
	if r, err := filepath.EvalSymlinks(cfgHome); err == nil {
		cfgHome = r
	}

	repoA := filepath.Join(root, "workspace", "my-app")
	repoB := filepath.Join(root, "other", "my-app")
	for _, d := range []string{repoA, repoB} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	t0 := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	runCortex := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := cortexCommandWithClock(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, args, func() time.Time { return t0 })
		return code, out.String(), errBuf.String()
	}

	code, out, errOut := runCortex("init", "--project", repoA, "--json")
	if code != exitOK {
		t.Fatalf("cortex init failed (%d): %s", code, errOut)
	}
	if strings.Contains(out, repoA) || strings.Contains(out, cfgHome) {
		t.Fatalf("cortex init leaked paths without --private: %s", out)
	}
	var initRep cortexInitReport
	if err := json.Unmarshal([]byte(out), &initRep); err != nil {
		t.Fatalf("parse init JSON: %v", err)
	}
	if initRep.Outcome != "initialized" || initRep.Slug != "my-app" || initRep.Canonical.State != control.MemoryDirPresent || initRep.Canonical.Path != "" || initRep.RepoPath != "" {
		t.Fatalf("unexpected init report: %+v", initRep)
	}

	wantMem := filepath.Join(cfgHome, "projects", "my-app", "memory")
	wantReg := filepath.Join(cfgHome, "projects", "registry.json")
	if info, err := os.Lstat(wantMem); err != nil || !info.IsDir() {
		t.Fatalf("canonical memory dir missing: %v %v", info, err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Fatalf("expected 0700 canonical dir, got %o", info.Mode().Perm())
	}
	if info, err := os.Lstat(wantReg); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("registry.json missing: %v %v", info, err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 registry.json, got %o", info.Mode().Perm())
	}
	if entries, err := os.ReadDir(repoA); err != nil || len(entries) != 0 {
		t.Fatalf("cortex init must never write inside repoA: entries=%v err=%v", entries, err)
	}

	t0 = t0.Add(time.Hour)
	code, out, errOut = runCortex("init", "--project", repoA, "--private", "--json")
	if code != exitOK {
		t.Fatalf("second init failed (%d): %s", code, errOut)
	}
	var initRep2 cortexInitReport
	if err := json.Unmarshal([]byte(out), &initRep2); err != nil {
		t.Fatalf("parse second init JSON: %v", err)
	}
	if initRep2.Outcome != "already_initialized" || initRep2.Canonical.Path != wantMem || initRep2.RepoPath != repoA || initRep2.RegistryPath != wantReg {
		t.Fatalf("unexpected second init report: %+v", initRep2)
	}

	if code, _, errOut := runCortex("init", "--project", repoB); code != exitUsage || !strings.Contains(errOut, "already bound") {
		t.Fatalf("expected slug collision refusal for repoB, got code=%d err=%q", code, errOut)
	}
	if code, _, errOut := runCortex("init", "--project", repoB, "--slug", "my-app"); code != exitUsage || !strings.Contains(errOut, "already bound") {
		t.Fatalf("expected explicit slug collision refusal for repoB, got code=%d err=%q", code, errOut)
	}
	if code, _, errOut := runCortex("init", "--project", repoB, "--slug", "my-app-other"); code != exitOK {
		t.Fatalf("expected distinct slug to succeed for repoB, got code=%d err=%q", code, errOut)
	}

	if code, _, errOut := runCortex("init", "--project", repoA, "--slug", "renamed-slug"); code != exitUsage || !strings.Contains(errOut, "already registered") {
		t.Fatalf("expected rebind refusal, got code=%d err=%q", code, errOut)
	}

	for _, badSlug := range []string{"UPPER", "-leading", "a/b", "has space", strings.Repeat("a", 49)} {
		if code, _, _ := runCortex("init", "--project", repoA, "--slug", badSlug); code != exitUsage {
			t.Fatalf("expected refusal for invalid slug %q, got %d", badSlug, code)
		}
	}
	if code, _, errOut := runCortex("init", "--project", cfgHome); code != exitUsage || !strings.Contains(errOut, "configuration directory") {
		t.Fatalf("expected refusal for --project inside config dir, got code=%d err=%q", code, errOut)
	}

	code, out, errOut = runCortex("status", "--slug", "my-app", "--json")
	if code != exitOK {
		t.Fatalf("status by --slug failed (%d): %s", code, errOut)
	}
	var stRep cortexStatusReport
	if err := json.Unmarshal([]byte(out), &stRep); err != nil || !stRep.Registered || stRep.Slug != "my-app" || stRep.Canonical.State != control.MemoryDirPresent {
		t.Fatalf("unexpected status by --slug: %+v (%v)", stRep, err)
	}
	if strings.Contains(out, repoA) || strings.Contains(out, cfgHome) {
		t.Fatalf("status leaked paths without --private: %s", out)
	}

	if !strings.Contains(usage, "cortex init|status|link|unlink|manifest") {
		t.Fatalf("top-level usage missing cortex command")
	}
}

func TestSupervisionNeverInvokesCortex(t *testing.T) {
	fset := token.NewFileSet()
	files := []string{"supervise.go"}
	supEntries, err := os.ReadDir(filepath.Join("..", "..", "internal", "supervise"))
	if err != nil {
		t.Fatal(err)
	}
	for _, de := range supEntries {
		if strings.HasSuffix(de.Name(), ".go") && !strings.HasSuffix(de.Name(), "_test.go") {
			files = append(files, filepath.Join("..", "..", "internal", "supervise", de.Name()))
		}
	}
	forbidden := map[string]bool{
		"cortexCommand":          true,
		"cortexCommandWithClock": true,
		"cortexInitCommand":      true,
		"cortexStatusCommand":    true,
		"cortexLinkCommand":      true,
		"cortexUnlinkCommand":    true,
		"cortexManifestCommand":  true,
		"loadCortexRegistry":     true,
		"saveCortexRegistry":     true,
		"lookupCortexForRepos":   true,
		"discoverCortexTargets":  true,
		"dockCortexOf":           true,
	}
	for _, path := range files {
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok {
				return true
			}
			if forbidden[id.Name] {
				t.Errorf("%s references cortex symbol %s", path, id.Name)
			}
			return true
		})
	}
}

func TestCortexRegistryLockingAndConcurrency(t *testing.T) {
	if !migrateLockNames[cortexProjectsLock+".lock"] {
		t.Fatalf("%s.lock must be registered in migrateLockNames", cortexProjectsLock)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfgHome := isolateTestUserDir(t, root)
	if r, err := filepath.EvalSymlinks(cfgHome); err == nil {
		cfgHome = r
	}
	projectsBase := filepath.Join(cfgHome, "projects")
	if err := os.MkdirAll(projectsBase, 0o700); err != nil {
		t.Fatal(err)
	}

	repoLocked := filepath.Join(root, "repo-locked")
	_ = os.MkdirAll(repoLocked, 0o700)

	held, err := lock.AcquireNamed(projectsBase, cortexProjectsLock)
	if err != nil {
		t.Fatalf("acquire lock: %v", err)
	}
	var out, errBuf bytes.Buffer
	code := cortexCommand(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, []string{"init", "--project", repoLocked})
	_ = held.Release()
	if code != exitSkipped {
		t.Fatalf("expected exitSkipped when registry lock is held, got %d (err=%q)", code, errBuf.String())
	}
	if strings.Contains(errBuf.String(), projectsBase) || strings.Contains(errBuf.String(), repoLocked) {
		t.Fatalf("locked error leaked host path: %q", errBuf.String())
	}

	const n = 6
	repos := make([]string, n)
	for i := 0; i < n; i++ {
		repos[i] = filepath.Join(root, "work", "repo-"+string(rune('a'+i)))
		_ = os.MkdirAll(repos[i], 0o700)
	}
	var wg sync.WaitGroup
	errs := make(chan string, n)
	for i := 0; i < n; i++ {
		repo := repos[i]
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				var o, eb bytes.Buffer
				c := cortexCommand(env{ctx: context.Background(), stdout: &o, stderr: &eb}, []string{"init", "--project", repo, "--json"})
				if c == exitOK {
					return
				}
				if c == exitSkipped {
					time.Sleep(5 * time.Millisecond)
					continue
				}
				errs <- eb.String()
				return
			}
		}()
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Fatalf("concurrent init failed: %s", msg)
	}
	reg, err := loadCortexRegistry(projectsBase)
	if err != nil {
		t.Fatalf("loadCortexRegistry after concurrent init: %v", err)
	}
	if len(reg.Projects) != n {
		t.Fatalf("expected %d registered projects, got %d", n, len(reg.Projects))
	}

	raceA := filepath.Join(root, "race-a")
	raceB := filepath.Join(root, "race-b")
	_ = os.MkdirAll(raceA, 0o700)
	_ = os.MkdirAll(raceB, 0o700)
	var rwg sync.WaitGroup
	codes := make([]int, 2)
	for idx, r := range []string{raceA, raceB} {
		rwg.Add(1)
		go func(i int, repo string) {
			defer rwg.Done()
			for {
				var o, eb bytes.Buffer
				c := cortexCommand(env{ctx: context.Background(), stdout: &o, stderr: &eb}, []string{"init", "--project", repo, "--slug", "contested-slug"})
				if c == exitSkipped {
					time.Sleep(5 * time.Millisecond)
					continue
				}
				codes[i] = c
				return
			}
		}(idx, r)
	}
	rwg.Wait()
	wins := 0
	for _, c := range codes {
		if c == exitOK {
			wins++
		}
	}
	if wins != 1 {
		t.Fatalf("expected exactly 1 winner for contested slug, got codes=%v", codes)
	}
}

func TestCortexRegistryReadRetriesWhenReplaced(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	projectsBase := filepath.Join(root, "projects")
	entry := func(slug string) cortexRegistry {
		repo := filepath.Join(root, "work", slug)
		return cortexRegistry{Projects: map[string]cortexProjectEntry{
			repo: {Slug: slug, RepoPath: repo, MemoryDir: filepath.Join(projectsBase, slug, "memory")},
		}}
	}
	if err := saveCortexRegistry(projectsBase, entry("first-app")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cortexRegistryOpen = openCortexRegistry })

	for _, tc := range []struct {
		name     string
		replaces int
		wantErr  bool
		wantOpen int
	}{
		{"replaced once", 1, false, 2},
		{"replaced on every attempt", cortexRegistryReadAttempts, true, cortexRegistryReadAttempts},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opens := 0
			cortexRegistryOpen = func(path string) (*os.File, error) {
				opens++
				if opens <= tc.replaces {
					if err := saveCortexRegistry(projectsBase, entry("second-app")); err != nil {
						t.Fatal(err)
					}
				}
				return openCortexRegistry(path)
			}
			reg, err := loadCortexRegistry(projectsBase)
			if opens != tc.wantOpen {
				t.Fatalf("opens = %d, want %d", opens, tc.wantOpen)
			}
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "changed during read") {
					t.Fatalf("expected changed-during-read error after bounded retries, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("read after one replacement: %v", err)
			}
			if len(reg.Projects) != 1 {
				t.Fatalf("expected one project, got %d", len(reg.Projects))
			}
			for _, ent := range reg.Projects {
				if ent.Slug != "second-app" {
					t.Fatalf("expected the replacing registry, got slug %q", ent.Slug)
				}
			}
		})
	}
}

func TestCortexRefusesProjectInsideLoopStateSubdir(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, root)

	for _, marker := range []string{control.FileName, "state.json"} {
		stateDir := filepath.Join(root, "custom-state-"+marker)
		nested := filepath.Join(stateDir, "nested", "subdir")
		if err := os.MkdirAll(nested, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stateDir, marker), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		var out, errBuf bytes.Buffer
		code := cortexCommand(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, []string{"init", "--project", nested})
		if code != exitUsage || !strings.Contains(errBuf.String(), "loop's state directory") {
			t.Fatalf("marker=%s: expected loop state subdir refusal, got code=%d err=%q", marker, code, errBuf.String())
		}
		if strings.Contains(errBuf.String(), nested) || strings.Contains(errBuf.String(), stateDir) {
			t.Fatalf("marker=%s: refusal leaked path: %q", marker, errBuf.String())
		}
	}
}

func TestCortexRegistryValidationRejectsBadKeysAndDuplicateSlugs(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)

	repoA := filepath.Join(root, "repo-a")
	repoB := filepath.Join(root, "repo-b")
	memA := filepath.Join(root, "projects", "dup-slug", "memory")
	uncleanKey := repoA + string(filepath.Separator) + ".." + string(filepath.Separator) + "repo-a"

	cases := []struct {
		name    string
		reg     cortexRegistry
		wantSub string
	}{
		{
			name: "mismatched key and repoPath",
			reg: cortexRegistry{
				SchemaVersion: 1,
				Projects: map[string]cortexProjectEntry{
					repoA: {Slug: "app-a", RepoPath: repoB, MemoryDir: memA, CreatedAt: now, UpdatedAt: now},
				},
			},
			wantSub: "invalid project entry",
		},
		{
			name: "uncleaned map key",
			reg: cortexRegistry{
				SchemaVersion: 1,
				Projects: map[string]cortexProjectEntry{
					uncleanKey: {Slug: "app-a", RepoPath: uncleanKey, MemoryDir: memA, CreatedAt: now, UpdatedAt: now},
				},
			},
			wantSub: "invalid project entry",
		},
		{
			name: "duplicate slugs across entries",
			reg: cortexRegistry{
				SchemaVersion: 1,
				Projects: map[string]cortexProjectEntry{
					repoA: {Slug: "dup-slug", RepoPath: repoA, MemoryDir: memA, CreatedAt: now, UpdatedAt: now},
					repoB: {Slug: "dup-slug", RepoPath: repoB, MemoryDir: memA, CreatedAt: now, UpdatedAt: now},
				},
			},
			wantSub: "duplicate project slugs",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			projectsBase := filepath.Join(root, "case-"+slugifyProjectName(tc.name))
			if err := os.MkdirAll(projectsBase, 0o700); err != nil {
				t.Fatal(err)
			}
			raw, err := json.MarshalIndent(tc.reg, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(projectsBase, cortexRegistryFileName), raw, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := loadCortexRegistry(projectsBase); err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("expected error containing %q, got %v", tc.wantSub, err)
			}
		})
	}
}
