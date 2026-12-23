package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func exampleTool(t *testing.T, f setupFixture, folder string) string {
	t.Helper()
	dir := filepath.Join(f.root, folder)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	tool := filepath.Join(dir, "example-messenger")
	if err := os.WriteFile(tool, []byte("example\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return tool
}

func TestInitPathToolPutsTheFolderLastOnPathAndGrantsNothing(t *testing.T) {
	for _, agent := range []string{"claude", "codex"} {
		t.Run(agent, func(t *testing.T) {
			f := newSetupFixture(t)
			tool := exampleTool(t, f, "Example App")
			look := func(name string) (string, error) {
				if name == "example-messenger" || name == tool {
					return tool, nil
				}
				return f.lookPath(name)
			}
			code, out, errOut := runSetupWith(t, coordinatorArgs(f, agent, "--path-tool", "example-messenger", "--path-tool", tool), look)
			if code != 0 {
				t.Fatalf("%d: %s", code, errOut)
			}
			cfg, err := config.Load(filepath.Join(f.destination, config.FileName))
			if err != nil {
				t.Fatal(err)
			}
			environment, extra, says := map[string]string{}, []string{}, ""
			if agent == "claude" {
				environment, extra, says = cfg.Loop.Claude.Env, cfg.Loop.Claude.ExtraArgs, "setup adds no allow rule for it"
			} else {
				environment, extra, says = cfg.Loop.Codex.Env, cfg.Loop.Codex.ExtraArgs, "the sandbox still governs"
			}
			dirs := filepath.SplitList(environment["PATH"])
			if len(dirs) == 0 || dirs[len(dirs)-1] != filepath.Dir(tool) || slices.Index(dirs, filepath.Dir(tool)) != len(dirs)-1 {
				t.Fatalf("PATH %v", dirs)
			}
			if strings.Contains(strings.Join(extra, " "), "example-messenger") {
				t.Fatalf("the tool got a permission: %v", extra)
			}
			if strings.Count(out, "On PATH only: example-messenger at "+tool) != 1 || !strings.Contains(out, says) {
				t.Fatalf("output:\n%s", out)
			}
		})
	}
}

func TestInitPathToolSaysWhenAnotherProgramComesFirst(t *testing.T) {
	f := newSetupFixture(t)
	first := exampleTool(t, f, "not-executable")
	tool := exampleTool(t, f, "messenger")
	look := func(name string) (string, error) {
		if name == tool {
			return tool, nil
		}
		return f.lookPath(name)
	}
	code, out, errOut := runSetupWith(t, append(coordinatorArgs(f, "claude", "--path-tool", tool), "--dry-run", "--json"), look)
	if code != 0 {
		t.Fatalf("%d: %s", code, errOut)
	}
	var report struct {
		Profile initCoordinatorProfile `json:"coordinatorProfile"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Profile.PathTools) != 1 || report.Profile.PathTools[0].Path != tool {
		t.Fatalf("path tools %+v", report.Profile.PathTools)
	}
	if !strings.Contains(strings.Join(report.Profile.Notes, "\n"), "is also in "+filepath.Dir(first)) {
		t.Fatalf("notes %v", report.Profile.Notes)
	}
}

func TestInitPathToolRefusals(t *testing.T) {
	type refusal struct {
		name string
		args func(setupFixture) []string
		want string
	}
	cases := []refusal{
		{"not found", func(f setupFixture) []string { return coordinatorArgs(f, "claude", "--path-tool", "example-missing") }, "no such program"},
		{"a relative path", func(f setupFixture) []string {
			return coordinatorArgs(f, "claude", "--path-tool", "./example-messenger")
		}, "not a command name or an absolute path"},
		{"empty", func(f setupFixture) []string { return coordinatorArgs(f, "codex", "--path-tool", "") }, "not a command name or an absolute path"},
		{"a task loop", func(f setupFixture) []string { return append(f.args(), "--path-tool", "example-messenger") }, "--path-tool applies only with --role coordinator"},
		{"a BB coordinator", func(f setupFixture) []string {
			return coordinatorArgs(f, "bb", "--thread", "thr_example123", "--provider", "claude-code", "--path-tool", "example-messenger")
		}, "applies only to a headless coordinator"},
	}
	if runtime.GOOS != "windows" {
		cases = append(cases, refusal{"a folder that would split PATH", func(f setupFixture) []string {
			return coordinatorArgs(f, "claude", "--path-tool", "/opt/example:bin/example-messenger")
		}, "separates folders in PATH"})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSetupFixture(t)
			look := func(name string) (string, error) {
				if name == "example-missing" {
					return "", errors.New("not found")
				}
				if filepath.IsAbs(name) {
					return name, nil
				}
				return f.lookPath(name)
			}
			code, _, errOut := runSetupWith(t, c.args(f), look)
			if code == 0 || !strings.Contains(errOut, c.want) {
				t.Fatalf("%d: %q", code, errOut)
			}
			if _, err := os.Lstat(f.destination); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("something was written: %v", err)
			}
		})
	}
}
