package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCortexInitCoordinatorFilesHeadingsOnlyNeverOverwrite(t *testing.T) {
	setupCortexInitTestEnv(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, root)
	repo := filepath.Join(root, "workspace", "example-notes")
	makeCortexTestRepo(t, repo)

	code, out, errOut := runCLIForCortexInitTest("cortex", "init", "--project", repo, "--slug", "example-notes", "--coordinator-files", "--private", "--json")
	if code != exitOK {
		t.Fatalf("cortex init failed (%d): %s", code, errOut)
	}
	var rep cortexInitReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	want := []string{"MEMORY.md", "PROJECT.md", "coordinator-takeover.md", "coordinator/WORK.md", "coordinator/DECISIONS.md", "shared-owner-rules-record.md"}
	if len(rep.Files) != len(want) {
		t.Fatalf("files: %+v", rep.Files)
	}
	mem := rep.Canonical.Path
	for i, f := range rep.Files {
		if f.Name != want[i] || f.Outcome != cortexFileCreated {
			t.Fatalf("file %d: %+v", i, f)
		}
		body, err := os.ReadFile(filepath.Join(mem, filepath.FromSlash(f.Name)))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(body)), "\n") {
			if line != "" && !strings.HasPrefix(line, "#") && !(f.Name == "MEMORY.md" && strings.HasPrefix(line, "- [")) {
				t.Fatalf("%s holds more than headings: %q", f.Name, line)
			}
		}
		if info, _ := os.Stat(filepath.Join(mem, filepath.FromSlash(f.Name))); info.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode %v", f.Name, info.Mode().Perm())
		}
	}
	takeover, _ := os.ReadFile(filepath.Join(mem, "coordinator-takeover.md"))
	if !strings.Contains(string(takeover), "\n## Current\n") {
		t.Fatalf("takeover note has no Current block: %q", takeover)
	}

	edited := "# Project\n\nThe goal a person wrote.\n"
	if err := os.WriteFile(filepath.Join(mem, "PROJECT.md"), []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(mem, "coordinator", "DECISIONS.md")); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "outside.md")
	if err := os.Symlink(outside, filepath.Join(mem, "coordinator", "DECISIONS.md")); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLIForCortexInitTest("cortex", "init", "--project", repo, "--slug", "example-notes", "--coordinator-files")
	if code != exitOK {
		t.Fatalf("second cortex init failed (%d): %s", code, errOut)
	}
	if !strings.Contains(out, "Already there, left unchanged: MEMORY.md, PROJECT.md") || strings.Contains(out, "Created with headings only") {
		t.Fatalf("second run output: %s", out)
	}
	if body, _ := os.ReadFile(filepath.Join(mem, "PROJECT.md")); string(body) != edited {
		t.Fatalf("PROJECT.md overwritten: %q", body)
	}
	if _, err := os.Lstat(outside); !os.IsNotExist(err) {
		t.Fatal("a symbolic link in the memory directory was followed")
	}
}

func TestCortexInitWithoutCoordinatorFilesWritesNone(t *testing.T) {
	setupCortexInitTestEnv(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, root)
	repo := filepath.Join(root, "workspace", "example-notes")
	makeCortexTestRepo(t, repo)
	code, out, errOut := runCLIForCortexInitTest("cortex", "init", "--project", repo, "--slug", "example-notes", "--private", "--json")
	if code != exitOK {
		t.Fatalf("cortex init failed (%d): %s", code, errOut)
	}
	var rep cortexInitReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(rep.Canonical.Path, "MEMORY.md")); !os.IsNotExist(err) || rep.Files != nil {
		t.Fatalf("plain cortex init wrote coordinator files: %v %+v", err, rep.Files)
	}
}

func TestCortexCoordinatorIndexLinksSharedRulesOnlyWhenPresent(t *testing.T) {
	bodies := cortexCoordinatorFileBodies("example-notes", "../../../shared/memory/RULES.md")
	if !strings.Contains(bodies[0][1], "[Shared owner rules](../../../shared/memory/RULES.md)") || !strings.Contains(bodies[0][1], "(shared-owner-rules-record.md)") {
		t.Fatalf("index: %q", bodies[0][1])
	}
	if strings.Contains(cortexCoordinatorFileBodies("example-notes", "")[0][1], "Shared owner rules") {
		t.Fatal("index links a shared rules file that is not there")
	}
}
