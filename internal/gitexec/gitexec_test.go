package gitexec

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestEnvDropsEveryGitVariableAndAddsTheNoNetworkControls(t *testing.T) {
	base := []string{"HOME=/home/example", "GIT_CONFIG_PARAMETERS='protocol.allow'='always'", "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=protocol.file.allow", "GIT_CONFIG_VALUE_0=always", "GIT_ALLOW_PROTOCOL=file", "GIT_NO_LAZY_FETCH=0", "git_dir=/example", "GIT_DIR=/example/.git"}
	env := Env(base)
	for _, kv := range env {
		if strings.HasPrefix(strings.ToUpper(kv), "GIT_") && !slices.Contains([]string{"GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=" + NoProtocol}, kv) {
			t.Fatalf("kept %s", kv)
		}
	}
	if !slices.Contains(env, "HOME=/home/example") {
		t.Fatalf("dropped HOME: %v", env)
	}
	iso := IsolatedEnv(base)
	if !slices.Contains(iso, "GIT_CONFIG_GLOBAL="+os.DevNull) || !slices.Contains(iso, "GIT_CONFIG_NOSYSTEM=1") || !slices.Contains(iso, "GIT_NO_REPLACE_OBJECTS=1") {
		t.Fatalf("isolated env %v", iso)
	}
}

func TestCommandCannotReachAnotherRepositoryOverAnyProtocol(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	src, dst := filepath.Join(root, "example-src"), filepath.Join(root, "example-dst")
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Example", "-c", "user.email=example@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	for _, d := range []string{src, dst} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		run(d, "init", "-q")
	}
	run(src, "commit", "-q", "--allow-empty", "-m", "example")
	run(dst, "config", "protocol.file.allow", "always")
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	t.Setenv("GIT_CONFIG_PARAMETERS", "'protocol.allow'='always'")
	for _, cmd := range []*exec.Cmd{
		Command(context.Background(), os.Environ(), "-C", dst, "fetch", "-q", "file://"+src),
		Isolated(context.Background(), os.Environ(), "-C", dst, "fetch", "-q", "file://"+src),
	} {
		if out, err := cmd.CombinedOutput(); err == nil {
			t.Fatalf("a fetch went through: %s", out)
		}
	}
}

func TestCommandIsIsolatedInsideAnIsolatedContext(t *testing.T) {
	cmd := Command(WithIsolation(context.Background()), []string{"HOME=/home/example"}, "status")
	if !slices.Contains(cmd.Env, "GIT_CONFIG_GLOBAL="+os.DevNull) || !slices.Contains(cmd.Env, "GIT_CONFIG_NOSYSTEM=1") {
		t.Fatalf("env %v", cmd.Env)
	}
	if plain := Command(context.Background(), nil, "status"); slices.Contains(plain.Env, "GIT_CONFIG_NOSYSTEM=1") {
		t.Fatalf("plain env %v", plain.Env)
	}
}

func TestIsolatedCommandTurnsOffDriversOverEveryConfigFile(t *testing.T) {
	cmd := Isolated(context.Background(), nil, "status")
	for _, want := range []string{"protocol.allow=never", "core.fsmonitor=false", "core.hooksPath=" + os.DevNull, "submodule.recurse=false", "diff.ignoreSubmodules=all", "log.showSignature=false", "log.mailmap=false", "gc.auto=0", "maintenance.auto=false"} {
		if !slices.Contains(cmd.Args, want) {
			t.Fatalf("args %v lack %s", cmd.Args, want)
		}
	}
}

func TestFiltersOffCoversEveryListedFilterOnce(t *testing.T) {
	off, err := FiltersOff("filter.example.clean\x00filter.example.process\x00filter.other.name.smudge\x00filter.clean\x00")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"filter.example.clean=", "filter.example.smudge=", "filter.example.process=", "filter.example.required=false", "filter.other.name.clean="} {
		if !slices.Contains(off, want) {
			t.Fatalf("%v lacks %s", off, want)
		}
	}
	if len(off) != 16 {
		t.Fatalf("args %v", off)
	}
	if off, err := FiltersOff("filter.a=b.clean\x00"); err == nil {
		t.Fatalf("a name that cannot be turned off gave %v", off)
	}
}
