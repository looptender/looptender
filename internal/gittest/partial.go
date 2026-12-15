package gittest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func run(t testing.TB, dir string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Example", "-c", "user.email=example@example.com", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + filepath.Join(dir, "no-hooks")}, args...)...)
	cmd.Env = append(os.Environ(), append([]string{"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1"}, env...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return string(out)
}

func PartialCloneNeedingABlob(t testing.TB) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	src, part := filepath.Join(root, "example-src"), filepath.Join(root, "example-partial")
	if err := os.MkdirAll(src, 0o700); err != nil {
		t.Fatal(err)
	}
	run(t, src, nil, "init", "-q")
	var lines []string
	for i := 0; i < 60; i++ {
		lines = append(lines, "line of the fictional example file")
	}
	body := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(src, "notes.txt"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	run(t, src, nil, "add", "notes.txt")
	run(t, src, nil, "commit", "-q", "-m", "example")
	run(t, src, nil, "config", "uploadpack.allowFilter", "true")
	cmd := exec.Command("git", "clone", "-q", "--filter=blob:none", "--no-checkout", "file://"+src, part)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("this git cannot make a partial clone: %v %s", err, out)
	}
	run(t, part, nil, "read-tree", "HEAD")
	moved := strings.Replace(body, "line of", "a line of", 1)
	if err := os.WriteFile(filepath.Join(part, "moved.txt"), []byte(moved), 0o600); err != nil {
		t.Fatal(err)
	}
	run(t, part, nil, "add", "moved.txt")
	if MissingObjects(t, part) == 0 {
		t.Fatal("the fixture clone has no missing object")
	}
	return part
}

func MissingObjects(t testing.TB, repo string) int {
	t.Helper()
	out := run(t, repo, []string{"GIT_NO_LAZY_FETCH=1"}, "-c", "protocol.allow=never", "rev-list", "--objects", "--all", "--missing=print")
	n := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "?") {
			n++
		}
	}
	return n
}
