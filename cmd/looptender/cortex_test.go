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
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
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

	// 1. Default init redacts raw filesystem paths in JSON.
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

	// Verify directory & registry exist with private permissions and repoA is untouched.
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

	// 2. Idempotent re-run with --private exposes paths and preserves createdAt.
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

	// 3. Refuse hijacking an existing slug for a different repo (derived or explicit).
	if code, _, errOut := runCortex("init", "--project", repoB); code != exitUsage || !strings.Contains(errOut, "already bound") {
		t.Fatalf("expected slug collision refusal for repoB, got code=%d err=%q", code, errOut)
	}
	if code, _, errOut := runCortex("init", "--project", repoB, "--slug", "my-app"); code != exitUsage || !strings.Contains(errOut, "already bound") {
		t.Fatalf("expected explicit slug collision refusal for repoB, got code=%d err=%q", code, errOut)
	}
	// Distinct explicit slug succeeds for repoB.
	if code, _, errOut := runCortex("init", "--project", repoB, "--slug", "my-app-other"); code != exitOK {
		t.Fatalf("expected distinct slug to succeed for repoB, got code=%d err=%q", code, errOut)
	}

	// 4. Refuse rebinding an already-registered project to a different slug.
	if code, _, errOut := runCortex("init", "--project", repoA, "--slug", "renamed-slug"); code != exitUsage || !strings.Contains(errOut, "already registered") {
		t.Fatalf("expected rebind refusal, got code=%d err=%q", code, errOut)
	}

	// 5. Refuse invalid slugs and --project inside looptender config/state dirs.
	for _, badSlug := range []string{"UPPER", "-leading", "a/b", "has space", strings.Repeat("a", 49)} {
		if code, _, _ := runCortex("init", "--project", repoA, "--slug", badSlug); code != exitUsage {
			t.Fatalf("expected refusal for invalid slug %q, got %d", badSlug, code)
		}
	}
	if code, _, errOut := runCortex("init", "--project", cfgHome); code != exitUsage || !strings.Contains(errOut, "configuration directory") {
		t.Fatalf("expected refusal for --project inside config dir, got code=%d err=%q", code, errOut)
	}

	// 6. Status by --slug resolves registered project from anywhere.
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

	// 7. Top-level usage documents cortex.
	if !strings.Contains(usage, "cortex init|status|link|unlink") {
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
		"loadCortexRegistry":     true,
		"saveCortexRegistry":     true,
		"discoverCortexTargets":  true,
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
