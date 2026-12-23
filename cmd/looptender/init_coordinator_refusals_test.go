package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

func TestInitCoordinatorHeadlessRefusalsAreUnchanged(t *testing.T) {
	for _, c := range []struct {
		name   string
		marker string
		args   []string
		code   int
		stderr string
	}{
		{"cursor", "", []string{"--agent", "cursor"}, exitUsage, "init: --role coordinator needs a headless --agent claude or codex; cursor is not supported, because the coordinator profile sets a headless route's permissions, commands and writable folders; nothing was written\n"},
		{"antigravity", "", []string{"--agent", "antigravity"}, exitUsage, "init: --role coordinator needs a headless --agent claude or codex; antigravity is not supported, because the coordinator profile sets a headless route's permissions, commands and writable folders; nothing was written\n"},
		{"sessionpipe", "", []string{"--agent", "sessionpipe", "--session", "claude-code:example"}, exitUsage, "init: --role coordinator needs a headless --agent claude or codex; sessionpipe is not supported, because the coordinator profile sets a headless route's permissions, commands and writable folders; nothing was written\n"},
		{"custom", "", []string{"--agent", "custom"}, exitUsage, "init: --role coordinator needs a headless --agent claude or codex; custom is not supported, because the coordinator profile sets a headless route's permissions, commands and writable folders; nothing was written\n"},
		{"a fallback", "", []string{"--agent", "claude", "--fallback", "codex"}, exitUsage, "init: --role coordinator and --fallback exclude each other: the coordinator profile covers the first route only; add fallbacks after reviewing the profile; nothing was written\n"},
		{"an unknown role", "", []string{"--agent", "claude", "--role", "lead"}, exitUsage, "init: --role is task or coordinator; nothing was written\n"},
		{"a codex effort on claude", "", []string{"--agent", "claude", "--effort", "minimal"}, exitUsage, "init: --effort \"minimal\" is not a claude effort; choose one of low, medium, high, xhigh, max; nothing was written\n"},
		{"an unknown toolchain", "", []string{"--agent", "codex", "--toolchain", "make"}, exitUsage, "init: --toolchain \"make\" is not one of go, node, cargo, python or none; --path-tool puts another tool's folder on the coordinator's PATH; nothing was written\n"},
		{"none with another toolchain", "", []string{"--agent", "codex", "--toolchain", "none", "--toolchain", "go"}, exitUsage, "init: --toolchain none cannot be combined with other toolchains; nothing was written\n"},
		{"claude from a BB thread", "BB_THREAD_ID", []string{"--agent", "claude"}, exitUsage, "init: --role coordinator is a person's step: it is refused from an agent session (a BB thread identity, a loop supervisor marker, or on macOS and Linux an agent among the parent processes); nothing was written\n"},
		{"codex from a supervised loop", "LOOPTENDER_SUPERVISED_LOOP", []string{"--agent", "codex"}, exitUsage, "init: --role coordinator is a person's step: it is refused from an agent session (a BB thread identity, a loop supervisor marker, or on macOS and Linux an agent among the parent processes); nothing was written\n"},
		{"cursor from a BB thread", "BB_THREAD_ID", []string{"--agent", "cursor"}, exitUsage, "init: --role coordinator is a person's step: it is refused from an agent session (a BB thread identity, a loop supervisor marker, or on macOS and Linux an agent among the parent processes); nothing was written\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.marker != "" {
				t.Setenv(c.marker, "thr_example")
			}
			f := newSetupFixture(t)
			args := append([]string{"--non-interactive", "--name", "example-loop", "--role", "coordinator", "--project", f.project, "--directory", f.destination, "--task", "Coordinate the fictional example task."}, c.args...)
			code, out, errOut := f.run(t, args, "")
			if code != c.code || errOut != c.stderr || out != "" {
				t.Fatalf("code %d, stdout %q, stderr:\n%q\nwant code %d, stderr:\n%q", code, out, errOut, c.code, c.stderr)
			}
			if _, err := os.Lstat(f.destination); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("something was written: %v", err)
			}
		})
	}
	f := newSetupFixture(t)
	for _, flagArgs := range [][]string{{"--toolchain", "go"}, {"--effort", "high"}} {
		code, _, errOut := f.run(t, append(f.args(), flagArgs...), "")
		if code != exitUsage || errOut != "init: --toolchain and --effort apply only with --role coordinator; nothing was written\n" {
			t.Fatalf("%v: %d %q", flagArgs, code, errOut)
		}
	}
}

func TestInitRecordsACoordinatorRoleForABBAgentWithoutAProfile(t *testing.T) {
	bb := []string{"--agent", "bb", "--thread", "thr_example123", "--provider", "claude-code", "--display-name", "Example Notes · Coordinator 2 (Claude Code)"}
	for _, marker := range []string{"", "BB_THREAD_ID"} {
		t.Run("marker "+marker, func(t *testing.T) {
			if marker != "" {
				t.Setenv(marker, "thr_example123")
			}
			f := newSetupFixture(t)
			args := append([]string{"--non-interactive", "--name", "example-loop", "--role", "coordinator", "--project", f.project, "--directory", f.destination, "--task", "Coordinate the fictional example task."}, bb...)
			code, out, errOut := f.run(t, append(args, "--json"), "")
			if code != 0 {
				t.Fatalf("%d: %s", code, errOut)
			}
			var report map[string]any
			if err := json.Unmarshal([]byte(out), &report); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			if report["role"] != "coordinator" || report["coordinatorProfile"] != nil {
				t.Fatalf("report: role %v, profile %v", report["role"], report["coordinatorProfile"])
			}
			raw, err := os.ReadFile(filepath.Join(f.destination, config.FileName))
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range []string{"lanes_own_folders_only", "allowedTools", "permission_mode", coordinatorBriefsDir} {
				if strings.Contains(string(raw), s) {
					t.Fatalf("a BB coordinator got profile setting %q:\n%s", s, raw)
				}
			}
			cfg, err := config.Load(filepath.Join(f.destination, config.FileName))
			if err != nil {
				t.Fatal(err)
			}
			role, err := state.LoadLoopRole(cfg.Loop.StateDir)
			if err != nil || role == nil || role.Role != state.RoleCoordinator || role.Project != "Example Notes" || role.Number != 2 {
				t.Fatalf("role %+v %v", role, err)
			}
		})
	}
	for _, extra := range [][]string{{"--toolchain", "go"}, {"--effort", "high"}} {
		f := newSetupFixture(t)
		args := append([]string{"--non-interactive", "--name", "example-loop", "--role", "coordinator", "--project", f.project, "--directory", f.destination, "--task", "Coordinate the fictional example task."}, append(bb, extra...)...)
		code, _, errOut := f.run(t, args, "")
		if code != exitUsage || errOut != "init: --toolchain and --effort apply only to a headless coordinator (--agent claude or codex); with --agent bb, --role coordinator records the role and name only; nothing was written\n" {
			t.Fatalf("%v: %d %q", extra, code, errOut)
		}
		if _, err := os.Lstat(f.destination); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("something was written: %v", err)
		}
	}
}
