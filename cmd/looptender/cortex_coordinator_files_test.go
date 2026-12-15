package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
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
		if info, _ := os.Stat(filepath.Join(mem, filepath.FromSlash(f.Name))); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode %v", f.Name, info.Mode().Perm())
		}
	}
	project, _ := os.ReadFile(filepath.Join(mem, "PROJECT.md"))
	if string(project) != "# Project\n\n## Stage\n\n## Goal\n\n## Working agreement\n\n### Pushing\n\n### Merging\n\n### Spending and outside changes\n\n### Privacy\n" {
		t.Fatalf("PROJECT.md headings: %q", project)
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
		t.Skip("symbolic links unavailable:", err)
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

func cortexCoordinatorTestProject(t *testing.T) (root, repo string) {
	t.Helper()
	setupCortexInitTestEnv(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, root)
	repo = filepath.Join(root, "workspace", "example-notes")
	makeCortexTestRepo(t, repo)
	return root, repo
}

func cortexCoordinatorTestMemory(t *testing.T, repo string) string {
	t.Helper()
	code, out, errOut := runCLIForCortexInitTest("cortex", "init", "--project", repo, "--slug", "example-notes", "--private", "--json")
	if code != exitOK {
		t.Fatalf("cortex init failed (%d): %s", code, errOut)
	}
	var rep cortexInitReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	return rep.Canonical.Path
}

func TestCortexCoordinatorFilesRefuseANestedCheckoutOrLinkedFolder(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(t *testing.T, root, mem string)
	}{
		{"checkout at memory/coordinator", func(t *testing.T, _, mem string) {
			if err := os.MkdirAll(filepath.Join(mem, "coordinator", ".git"), 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		{"checkout at the memory directory", func(t *testing.T, _, mem string) {
			if err := os.MkdirAll(filepath.Join(mem, ".git"), 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		{"coordinator linked elsewhere", func(t *testing.T, root, mem string) {
			elsewhere := filepath.Join(root, "elsewhere")
			if err := os.MkdirAll(elsewhere, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(elsewhere, filepath.Join(mem, "coordinator")); err != nil {
				t.Skip("symbolic links unavailable:", err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			root, repo := cortexCoordinatorTestProject(t)
			mem := cortexCoordinatorTestMemory(t, repo)
			c.setup(t, root, mem)
			code, _, errOut := runCLIForCortexInitTest("cortex", "init", "--project", repo, "--slug", "example-notes", "--coordinator-files")
			if code == exitOK {
				t.Fatalf("want a refusal, got success: %s", errOut)
			}
			for _, name := range []string{"coordinator/WORK.md", "coordinator/DECISIONS.md"} {
				if _, err := os.Lstat(filepath.Join(mem, filepath.FromSlash(name))); err == nil {
					t.Fatalf("%s was written", name)
				}
			}
			if _, err := os.Lstat(filepath.Join(root, "elsewhere", "WORK.md")); err == nil {
				t.Fatal("a file was written through the linked folder")
			}
		})
	}
}

func TestCortexCoordinatorIndexFindsTheSharedRulesFile(t *testing.T) {
	_, repo := cortexCoordinatorTestProject(t)
	mem := cortexCoordinatorTestMemory(t, repo)
	shared := filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(mem))), "shared", "memory", "RULES.md")
	if err := os.MkdirAll(filepath.Dir(shared), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shared, []byte("# Shared rules\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := runCLIForCortexInitTest("cortex", "init", "--project", repo, "--slug", "example-notes", "--coordinator-files"); code != exitOK {
		t.Fatalf("cortex init failed (%d): %s", code, errOut)
	}
	index, _ := os.ReadFile(filepath.Join(mem, "MEMORY.md"))
	if !strings.Contains(string(index), "[Shared owner rules](../../../shared/memory/RULES.md)") {
		t.Fatalf("MEMORY.md does not link the shared rules file at %s:\n%s", shared, index)
	}
}
