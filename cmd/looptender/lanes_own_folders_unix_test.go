//go:build unix

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
)

func TestLanesSpawnPassesTheOwnFoldersSetting(t *testing.T) {
	for _, optIn := range []bool{false, true} {
		t.Run(fmt.Sprint("opted in ", optIn), func(t *testing.T) {
			f := newFixture(t)
			repo := filepath.Join(f.dir, "repo")
			gitInit(t, repo)
			brief := filepath.Join(f.dir, "brief.md")
			write(t, brief, "Fictional brief: update the example docs page.\n", 0o600)
			cfg := filepath.Join(f.dir, "coordinator.yaml")
			extra := "lanes_own_folders_only: false\n"
			if optIn {
				extra = "lanes_own_folders_only: true\n"
			}
			write(t, cfg, fmt.Sprintf("version: 1\nloop:\n  name: example-coordinator\n  state_dir: coordinator-state\n  prompt: Continue the fictional coordination task.\n  %s  adapter: claude\n  claude: {workdir: %s, cli: /example/bin/claude, extra_args: [--allowedTools, \"Bash(git:*)\", --add-dir, /example/notes]}\n", extra, repo), 0o600)
			prevPerson, prevAdmit, prevDeps := lanesEnableByPerson, lanesAdmitted, lanesNativeDeps
			t.Cleanup(func() { lanesEnableByPerson, lanesAdmitted, lanesNativeDeps = prevPerson, prevAdmit, prevDeps })
			lanesEnableByPerson = func() bool { return true }
			lanesAdmitted = func() (bool, string) { return true, "admitted" }
			var started []config.Agent
			lanesNativeDeps = nativelane.Deps{
				Now:       func() time.Time { return time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC) },
				Git:       func(context.Context, string, ...string) error { return nil },
				GitOutput: func(context.Context, string, ...string) (string, error) { return "", nil },
				Start: func(_ context.Context, a config.Agent, _, _ string) error {
					started = append(started, a)
					return nil
				},
			}
			cli := func(args ...string) (int, string) {
				var out, errb bytes.Buffer
				code := run(context.Background(), args, &out, &errb)
				return code, out.String() + errb.String()
			}
			if code, out := cli("lanes", "enable", "-c", cfg, "--max-active", "1", "--max-per-day", "4", "--yes"); code != exitOK {
				t.Fatalf("enable: %d %s", code, out)
			}
			if code, out := cli("lanes", "spawn", "-c", cfg, "--id", "docs", "--route", "primary", "--repo", repo, "--base", "main", "--branch", "lt/docs", "--prompt-file", brief); code != exitOK {
				t.Fatalf("spawn: %d %s", code, out)
			}
			if len(started) != 1 {
				t.Fatalf("started %d lanes", len(started))
			}
			if got := slices.Contains(started[0].Claude.ExtraArgs, "--add-dir"); got == optIn {
				t.Fatalf("opted in %t, lane args %v", optIn, started[0].Claude.ExtraArgs)
			}
			_ = os.Remove(brief)
		})
	}
}
