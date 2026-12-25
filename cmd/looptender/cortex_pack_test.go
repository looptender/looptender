package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/cortexpack"
)

func packFixture(t *testing.T, agents string) (root, file string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, base)
	root = filepath.Join(base, "example-project")
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	file = filepath.Join(root, cortexpack.File)
	if agents != "" {
		if err := os.WriteFile(file, []byte(agents), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	packAnswers(t, false, "")
	return root, file
}

func packAnswers(t *testing.T, tty bool, answers string) {
	t.Helper()
	stdin, was := cortexPackStdin, cortexPackTTY
	cortexPackStdin, cortexPackTTY = strings.NewReader(answers), func() bool { return tty }
	t.Cleanup(func() { cortexPackStdin, cortexPackTTY = stdin, was })
}

func runPack(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errs bytes.Buffer
	code := cortexCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, append([]string{"pack"}, args...))
	return code, out.String(), errs.String()
}

func packWant(t *testing.T, file, want string) {
	t.Helper()
	got, err := os.ReadFile(file)
	if want == "" && os.IsNotExist(err) {
		return
	}
	if err != nil || string(got) != want {
		t.Fatalf("%s: %q, %v; want %q", cortexpack.File, got, err, want)
	}
}

func TestCortexPackPreviewWritesNothing(t *testing.T) {
	for _, agents := range []string{"", "# Example\n"} {
		root, file := packFixture(t, agents)
		packAnswers(t, true, "y\ny\ny\ny\ny\ny\n")
		code, out, errs := runPack(t, "preview", "--project", root)
		if code != exitOK || !strings.Contains(out, cortexpack.Digest()) || !strings.Contains(out, "+- Prove a CI change") || strings.Contains(out, "+- Do not add") || strings.Contains(out, root) {
			t.Fatalf("%d %s %s", code, out, errs)
		}
		for _, e := range cortexpack.Entries() {
			if !strings.Contains(out, e.ID) || !strings.Contains(out, e.Rule) {
				t.Fatalf("%s is not shown", e.ID)
			}
		}
		packWant(t, file, agents)
	}
}

func TestCortexPackPreviewJSON(t *testing.T) {
	root, file := packFixture(t, "")
	code, out, errs := runPack(t, "preview", "--project", root, "--take", "docs-upkeep", "--json")
	var v cortexPackView
	if code != exitOK || json.Unmarshal([]byte(out), &v) != nil || v.Outcome != "preview" || !v.NewFile || v.Project != "example-project" || len(v.Added) != 1 || v.Added[0] != "docs-upkeep" || len(v.Entries) != len(cortexpack.Entries()) {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	packWant(t, file, "")
}

func TestCortexPackApplyWithoutAChoiceWritesNothing(t *testing.T) {
	for name, c := range map[string]struct {
		tty     bool
		answers string
		args    []string
		code    int
	}{
		"no terminal":                 {false, "y\nn\nn\nn\nn\ny\n", nil, exitUsage},
		"json without take":           {true, "y\nn\nn\nn\nn\ny\n", []string{"--json"}, exitUsage},
		"empty take":                  {true, "y\nn\nn\nn\nn\ny\n", []string{"--take", ","}, exitUsage},
		"unknown entry":               {false, "", []string{"--take", "made-up"}, exitUsage},
		"every entry declined":        {true, "n\n\n\n\n\n", nil, exitOK},
		"the write not confirmed":     {true, "\n\n\n\n\n\n", nil, exitOK},
		"input ends at the question":  {true, "", nil, exitOK},
		"input ends before the write": {true, "\n\n\n\n\n", nil, exitOK},
		"input ends inside an answer": {true, "\n\n\n\n\ny", nil, exitOK},
		"an unclear answer":           {true, "maybe\n", nil, exitUsage},
	} {
		t.Run(name, func(t *testing.T) {
			root, file := packFixture(t, "# Example\n")
			packAnswers(t, c.tty, c.answers)
			code, out, errs := runPack(t, append([]string{"apply", "--project", root}, c.args...)...)
			if code != c.code {
				t.Fatalf("%d %s %s", code, out, errs)
			}
			packWant(t, file, "# Example\n")
		})
	}
}

func TestCortexPackNeedsAWorkingTree(t *testing.T) {
	root, _ := packFixture(t, "")
	if err := os.Remove(filepath.Join(root, ".git")); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := runPack(t, "apply", "--project", root, "--take", "docs-upkeep"); code != exitFailed || !strings.Contains(errs, "not_a_working_tree") {
		t.Fatalf("%d %s", code, errs)
	}
}
