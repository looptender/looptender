package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

// init --succeeds tracks the repositories the continued loop tracked, also
// when the new loop's project is another checkout, and says which lie
// outside it; --repository chooses them instead.
func TestInitSucceedsCarriesRepositories(t *testing.T) {
	f := newSetupFixture(t)
	if code, _, errOut := f.run(t, f.args(), ""); code != 0 {
		t.Fatal(errOut)
	}
	pred := filepath.Join(f.destination, config.FileName)
	other := filepath.Join(f.root, "other-project")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + filepath.Join(f.root, "no-hooks"), "commit", "--allow-empty", "-q", "-m", "test: initialize fictional project"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = other
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Example", "GIT_AUTHOR_EMAIL=example@example.com", "GIT_COMMITTER_NAME=Example", "GIT_COMMITTER_EMAIL=example@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git: %s %v", out, err)
		}
	}
	plan := func(dest string, extra ...string) initReport {
		args := append([]string{"--non-interactive", "--name", "example-next", "--agent", "codex", "--project", other, "--directory", dest, "--task", "Continue the fictional example task.", "--succeeds", pred, "--json"}, extra...)
		code, out, errOut := f.run(t, args, "")
		if code != 0 {
			t.Fatalf("%v: %s", extra, errOut)
		}
		var r initReport
		if err := json.Unmarshal([]byte(out), &r); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		return r
	}
	r := plan(filepath.Join(f.root, "private", "next-preview"), "--dry-run")
	if r.Outcome != "preview" || len(r.Repositories) != 1 || r.Repositories[0].Path != f.project || r.Repositories[0].InProject || r.Repositories[0].From != "predecessor" {
		t.Fatalf("preview: %+v", r.Repositories)
	}
	r = plan(filepath.Join(f.root, "private", "next-chosen"), "--repository", other, "--repository", f.project)
	if len(r.Repositories) != 2 || r.Repositories[0].Path != other || !r.Repositories[0].InProject || r.Repositories[0].From != "flag" {
		t.Fatalf("chosen: %+v", r.Repositories)
	}
	next, err := config.Load(filepath.Join(f.root, "private", "next-chosen", config.FileName))
	if err != nil || strings.Join(next.Loop.Progress.Repositories, ",") != other+","+f.project {
		t.Fatalf("written: %v %v", next.Loop.Progress.Repositories, err)
	}
}

// A1: when the continued loop's configuration cannot be loaded, the plan
// says so and that only the project is tracked; it is never silent.
// A2: a repository that is not a Git repository with a commit is refused.
func TestInitRepositoriesNotCarriedAndNotGit(t *testing.T) {
	f := newSetupFixture(t)
	broken := filepath.Join(f.root, "broken.yaml")
	if err := os.WriteFile(broken, []byte("not: [a loop"), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--non-interactive", "--name", "example-next", "--agent", "codex", "--project", f.project, "--directory", filepath.Join(f.root, "private", "next"), "--task", "Continue the fictional example task.", "--succeeds", broken, "--dry-run"}
	code, out, errOut := f.run(t, append(append([]string{}, args...), "--json"), "")
	if code != 0 {
		t.Fatalf("%d %s", code, errOut)
	}
	var r initReport
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Repositories) != 1 || r.Repositories[0].From != "project" || !strings.Contains(r.RepositoriesNotCarried, "could not be loaded") || !strings.Contains(r.RepositoriesNotCarried, "only the project is tracked") {
		t.Fatalf("not carried: %+v %q", r.Repositories, r.RepositoriesNotCarried)
	}
	if code, out, _ := f.run(t, args, ""); code != 0 || !strings.Contains(out, "Not carried: the configuration of the loop this one continues could not be loaded") {
		t.Fatalf("text: %d %s", code, out)
	}
	plain := filepath.Join(f.root, "not-a-repository")
	if err := os.Mkdir(plain, 0o700); err != nil {
		t.Fatal(err)
	}
	code, _, errOut = f.run(t, []string{"--non-interactive", "--name", "example-other", "--agent", "codex", "--project", f.project, "--directory", filepath.Join(f.root, "private", "other"), "--task", "Fictional task.", "--repository", plain, "--dry-run"}, "")
	if code == 0 || !strings.Contains(errOut, "repository "+plain+" needs readable Git worktree metadata") {
		t.Fatalf("not a repository: %d %s", code, errOut)
	}
}
