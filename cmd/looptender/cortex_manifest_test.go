package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestCortexManifestJSONTextRedactionAndExclusions(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfgHome := isolateTestUserDir(t, root)
	if r, err := filepath.EvalSymlinks(cfgHome); err == nil {
		cfgHome = r
	}

	repo := filepath.Join(root, "workspace", "sync-app")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}

	fixedNow := time.Date(2026, 7, 1, 9, 30, 0, 0, time.UTC)
	runCortex := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := cortexCommandWithClock(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, args, func() time.Time { return fixedNow })
		return code, out.String(), errBuf.String()
	}

	// Missing canonical dir fails cleanly without leaking paths.
	code, _, errOut := runCortex("manifest", "--project", repo)
	if code != exitFailed || !strings.Contains(errOut, "missing") || strings.Contains(errOut, root) {
		t.Fatalf("expected missing canonical refusal without path leak: code=%d err=%q", code, errOut)
	}

	// Initialize and populate canonical memory dir, including migration-manifest.json
	// (which must be excluded from sync entries).
	if code, _, errOut := runCortex("init", "--project", repo); code != exitOK {
		t.Fatalf("init failed (%d): %s", code, errOut)
	}
	canonDir := filepath.Join(cfgHome, "projects", "sync-app", "memory")
	_ = os.MkdirAll(filepath.Join(canonDir, "notes"), 0o700)
	_ = os.WriteFile(filepath.Join(canonDir, "MEMORY.md"), []byte("PRIVATE_MEMORY_PROSE\n"), 0o600)
	_ = os.WriteFile(filepath.Join(canonDir, "notes", "plan.md"), []byte("PRIVATE_PLAN_PROSE\n"), 0o600)
	_ = os.WriteFile(filepath.Join(canonDir, memoryMigrateManifestFile), []byte(`{"schemaVersion":1}`+"\n"), 0o600)

	// 1. JSON output without --private redacts host paths, excludes migration-manifest.json, and carries zero prose.
	code, out, errOut := runCortex("manifest", "--project", repo, "--json")
	if code != exitOK {
		t.Fatalf("manifest --json failed (%d): %s", code, errOut)
	}
	for _, secret := range []string{root, repo, canonDir, "PRIVATE_MEMORY_PROSE", "PRIVATE_PLAN_PROSE", memoryMigrateManifestFile} {
		if strings.Contains(out, secret) {
			t.Fatalf("manifest JSON leaked %q: %s", secret, out)
		}
	}
	var rep cortexManifestReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("unmarshal manifest JSON: %v", err)
	}
	if rep.Operation != "manifest" || rep.Slug != "sync-app" || rep.Manifest.SchemaVersion != 1 || rep.Manifest.EntryCount != 2 || len(rep.Manifest.Entries) != 2 || len(rep.Manifest.TreeSHA256) != 64 {
		t.Fatalf("unexpected manifest report: %+v", rep)
	}
	if rep.RepoPath != "" || rep.MemoryDir != "" {
		t.Fatalf("manifest report included paths without --private: %+v", rep)
	}
	if rep.Manifest.Entries[0].RelativePath != "MEMORY.md" || rep.Manifest.Entries[1].RelativePath != "notes/plan.md" {
		t.Fatalf("unexpected sorted entries: %+v", rep.Manifest.Entries)
	}

	// 2. Text output without --private shows calm summary and redacts paths.
	code, out, errOut = runCortex("manifest", "--project", repo)
	if code != exitOK {
		t.Fatalf("manifest text failed (%d): %s", code, errOut)
	}
	if !strings.Contains(out, "files: 2") || !strings.Contains(out, rep.Manifest.TreeSHA256[:12]) {
		t.Fatalf("unexpected text summary: %q", out)
	}
	for _, secret := range []string{root, repo, canonDir, "PRIVATE_MEMORY_PROSE"} {
		if strings.Contains(out, secret) {
			t.Fatalf("manifest text leaked %q: %q", secret, out)
		}
	}

	// 3. --private includes canonical paths in JSON and text.
	code, out, errOut = runCortex("manifest", "--project", repo, "--private", "--json")
	if code != exitOK {
		t.Fatalf("manifest --private --json failed (%d): %s", code, errOut)
	}
	var privRep cortexManifestReport
	if err := json.Unmarshal([]byte(out), &privRep); err != nil || privRep.RepoPath != repo || privRep.MemoryDir != canonDir {
		t.Fatalf("manifest --private missing paths: %+v (%v)", privRep, err)
	}

	// 4. Symlink inside canonical memory directory is refused without leaking host paths.
	outside := filepath.Join(root, "outside.md")
	_ = os.WriteFile(outside, []byte("OUTSIDE\n"), 0o600)
	if err := os.Symlink(outside, filepath.Join(canonDir, "escape.md")); err == nil {
		code, _, errOut := runCortex("manifest", "--project", repo)
		if code != exitFailed || !strings.Contains(errOut, "symbolic link") {
			t.Fatalf("expected symlink refusal, got code=%d err=%q", code, errOut)
		}
		if strings.Contains(errOut, root) || strings.Contains(errOut, canonDir) {
			t.Fatalf("symlink refusal leaked host path without --private: %q", errOut)
		}
	} else if runtime.GOOS != "windows" {
		t.Fatal(err)
	}
}
