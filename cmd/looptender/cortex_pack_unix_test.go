//go:build darwin || linux

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/cortexpack"
)

type packReaderFunc func([]byte) (int, error)

func (f packReaderFunc) Read(b []byte) (int, error) { return f(b) }

func packText(t *testing.T, before string, take ...string) string {
	t.Helper()
	c, err := cortexpack.Plan([]byte(before), take)
	if err != nil {
		t.Fatal(err)
	}
	return string(c.After)
}

func TestCortexPackApplyInATerminalTakesTheSuggestionAlone(t *testing.T) {
	root, file := packFixture(t, "")
	packAnswers(t, true, "\n\n\n\n\ny\n")
	code, out, errs := runPack(t, "apply", "--project", root)
	if code != exitOK || strings.Count(out, "[Y/n]") != 1 || strings.Count(out, "[y/N]") != len(cortexpack.Entries()) || !strings.Contains(out, "Nothing was committed") {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	packWant(t, file, packText(t, "", "prove-ci-changes"))
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("%v %v", info, err)
	}
}

func TestCortexPackApplyByFlagTakesOnlyTheNamedEntries(t *testing.T) {
	const agents = "# Example\n\nKeep this."
	root, file := packFixture(t, agents)
	sub := filepath.Join(root, "docs")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if code, out, errs := runPack(t, "apply", "--project", sub, "--take", "docs-upkeep"); code != exitOK {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	first := packText(t, agents, "docs-upkeep")
	packWant(t, file, first)
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("the file's permissions changed: %v %v", info, err)
	}
	if code, out, errs := runPack(t, "apply", "--project", root, "--take", "docs-upkeep"); code != exitOK || !strings.Contains(out, "unchanged") {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	packWant(t, file, first)
	if code, out, errs := runPack(t, "apply", "--project", root, "--take", "no-ai-attribution", "--json"); code != exitOK || !strings.Contains(out, `"outcome": "written"`) {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	packWant(t, file, packText(t, first, "no-ai-attribution"))
}

func TestCortexPackLeavesAnEditedSectionAlone(t *testing.T) {
	edited := strings.Replace(packText(t, "# Example\n", "prove-ci-changes"), "real CI", "our CI", 1)
	root, file := packFixture(t, edited)
	for _, sub := range []string{"preview", "apply"} {
		if code, _, errs := runPack(t, sub, "--project", root, "--take", "docs-upkeep"); code != exitFailed || !strings.Contains(errs, "section_edited") {
			t.Fatalf("%s: %d %s", sub, code, errs)
		}
		packWant(t, file, edited)
	}
}

func TestCortexPackRefusesASymbolicLink(t *testing.T) {
	root, file := packFixture(t, "")
	other := filepath.Join(root, "OTHER.md")
	if err := os.WriteFile(other, []byte("# Other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("OTHER.md", file); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := runPack(t, "apply", "--project", root, "--take", "docs-upkeep"); code != exitFailed || !strings.Contains(errs, "not_a_regular_file") {
		t.Fatalf("%d %s", code, errs)
	}
	packWant(t, other, "# Other\n")
}

func TestCortexPackRefusesAFileChangedAfterThePreview(t *testing.T) {
	for name, change := range map[string]func(string) error{
		"edited":  func(f string) error { return os.WriteFile(f, []byte("# Newer\n"), 0o644) },
		"created": func(f string) error { return os.WriteFile(f, []byte("# Newer\n"), 0o644) },
		"removed": os.Remove,
	} {
		t.Run(name, func(t *testing.T) {
			agents, want := "# Example\n", "# Newer\n"
			if name == "created" {
				agents = ""
			}
			if name == "removed" {
				want = ""
			}
			root, file := packFixture(t, agents)
			packAnswers(t, true, "")
			answers := strings.NewReader("\n\n\n\n\ny\n")
			changed := false
			cortexPackStdin = packReaderFunc(func(b []byte) (int, error) {
				if !changed {
					changed = true
					if err := change(file); err != nil {
						t.Error(err)
					}
				}
				return answers.Read(b)
			})
			if code, out, errs := runPack(t, "apply", "--project", root); code != exitFailed || !strings.Contains(errs, "changed after the preview") {
				t.Fatalf("%d %s %s", code, out, errs)
			}
			packWant(t, file, want)
		})
	}
}

func TestCortexPackNeverStagesOrCommits(t *testing.T) {
	root, _ := packFixture(t, "")
	if err := os.Remove(filepath.Join(root, ".git")); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=Example", "-c", "user.email=person@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "chore: start")
	head := git("rev-parse", "HEAD")
	if code, _, errs := runPack(t, "apply", "--project", root, "--take", "docs-upkeep"); code != exitOK {
		t.Fatalf("%d %s", code, errs)
	}
	if git("rev-parse", "HEAD") != head || git("status", "--porcelain") != "?? AGENTS.md" {
		t.Fatalf("Git state changed: %s", git("status", "--porcelain"))
	}
}
