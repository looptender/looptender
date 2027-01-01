package gittest

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

type Configured struct {
	Repo      string
	Submodule string
	First     string
	marks     string
}

func RepositoryWithItsOwnConfiguration(t testing.TB) Configured {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	c := Configured{Repo: filepath.Join(root, "example-app"), marks: filepath.Join(root, "marks")}
	c.Submodule = filepath.Join(c.Repo, "lib")
	for _, dir := range []string{c.marks, c.Submodule} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, repo := range []string{c.Repo, c.Submodule} {
		run(t, repo, nil, "init", "-q")
		c.write(t, filepath.Join(repo, "notes.txt"), "example\n")
		run(t, repo, nil, "add", "notes.txt")
		run(t, repo, nil, "commit", "-q", "-m", "example")
	}
	c.First = run(t, c.Repo, nil, "rev-parse", "HEAD")[:40]
	c.write(t, filepath.Join(c.Repo, ".gitmodules"), "[submodule \"lib\"]\n\tpath = lib\n\turl = ./lib\n\tignore = none\n")
	run(t, c.Repo, nil, "add", ".gitmodules", "lib")
	run(t, c.Repo, nil, "commit", "-q", "-m", "add the example library")
	for name, repo := range map[string]string{"project": c.Repo, "library": c.Submodule} {
		c.write(t, filepath.Join(repo, ".git", "info", "attributes"), "notes.txt filter=example\n")
		run(t, repo, nil, "config", "filter.example.clean", c.mark(name+"-filter"))
		run(t, repo, nil, "config", "core.fsmonitor", c.mark(name+"-monitor"))
	}
	c.Touch(t, c.Repo, c.Submodule)
	run(t, c.Repo, []string{"GIT_OPTIONAL_LOCKS=0"}, "status", "--porcelain")
	for _, name := range []string{"project-filter", "project-monitor", "library-filter", "library-monitor"} {
		if err := os.Remove(filepath.Join(c.marks, name)); err != nil {
			t.Fatalf("a plain git status did not use the example configuration: %v", err)
		}
	}
	return c
}

func (c Configured) mark(name string) string {
	return ": > '" + filepath.ToSlash(filepath.Join(c.marks, name)) + "'"
}

func (c Configured) write(t testing.TB, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (c Configured) Touch(t testing.TB, trees ...string) {
	t.Helper()
	at := time.Now().Add(-time.Hour)
	for _, tree := range trees {
		if err := os.Chtimes(filepath.Join(tree, "notes.txt"), at, at); err != nil {
			t.Fatal(err)
		}
	}
}

func (c Configured) Git(t testing.TB, args ...string) {
	t.Helper()
	run(t, c.Repo, nil, append([]string{"-c", "core.fsmonitor=false", "-c", "filter.example.clean="}, args...)...)
}

func (c Configured) RequireUnused(t testing.TB) {
	t.Helper()
	used, err := os.ReadDir(c.marks)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range used {
		t.Errorf("the repository's %s setting was used", e.Name())
	}
}
