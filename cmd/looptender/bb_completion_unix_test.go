//go:build unix

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/testexec"
)

func denyLock(t *testing.T, dir, name string) {
	t.Helper()
	path := filepath.Join(dir, name+".lock")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(path, 0o600) })
	if file, err := os.OpenFile(path, os.O_RDWR, 0); err == nil {
		file.Close()
		t.Skip("this account can write read-only files")
	}
}

func TestADeniedLockInABBThreadIsExplainedWithoutCodex(t *testing.T) {
	for _, name := range []string{lock.Control, lock.Tick} {
		for cmd, wants := range map[string][]string{
			"complete":   {"complete failed", "not marked complete", "nothing was requested", "they can check the work and run looptender complete"},
			"await-user": {"await-user request failed", "no hold was recorded or requested", "ask your question in this conversation"},
		} {
			if cmd == "complete" && name == lock.Tick {
				continue
			}
			t.Run(cmd+" "+name, func(t *testing.T) {
				f := newFixture(t)
				if code, _, errs := f.run("enable"); code != exitOK {
					t.Fatal(errs)
				}
				if name == lock.Tick {
					b, err := os.ReadFile(f.cfg)
					if err != nil {
						t.Fatal(err)
					}
					write(t, f.cfg, strings.Replace(string(b), "loop:\n", "loop:\n  assignment_lifecycle: true\n", 1), 0o600)
				}
				dir := filepath.Join(f.dir, "state")
				record := filepath.Join(dir, control.FileName)
				before, err := os.ReadFile(record)
				if err != nil {
					t.Fatal(err)
				}
				denyLock(t, dir, name)
				t.Setenv("BB_THREAD_ID", "thr_primary")
				code, out, errs := f.run(cmd, "--note", "fictional private note")
				if code != exitFailed || out != "" || strings.Contains(errs, "Codex") || strings.Contains(errs, dir) || strings.Contains(errs, "fictional private note") {
					t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errs)
				}
				for _, want := range append(wants, "permission denied", "sandbox", "Report the failure to the person", "from an ordinary terminal", "Never grant write access to the state folder") {
					if !strings.Contains(errs, want) {
						t.Errorf("missing %q in %q", want, errs)
					}
				}
				if !strings.Contains(errs, "run bb looptender "+cmd+" [--note TEXT] instead: the looptender BB plugin (v0.8.0 or later)") {
					t.Errorf("the plugin's command and version are not named in %q", errs)
				}
				if after, err := os.ReadFile(record); err != nil || !bytes.Equal(before, after) {
					t.Fatal("control record changed", err)
				}
			})
		}
	}
}

func TestADeniedLockNamesThePluginOnlyToABBThreadThatIsNotALane(t *testing.T) {
	for name, c := range map[string]struct {
		thread, lane string
		want         bool
	}{
		"BB thread": {"thr_primary", "", true},
		"no thread": {"", "", false},
		"a lane":    {"thr_primary", "docs", false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			if code, _, errs := f.run("enable"); code != exitOK {
				t.Fatal(errs)
			}
			denyLock(t, filepath.Join(f.dir, "state"), lock.Control)
			t.Setenv("BB_THREAD_ID", c.thread)
			t.Setenv(nativelane.EnvLaneID, c.lane)
			code, _, errs := f.run("complete")
			if code != exitFailed || strings.Contains(errs, "bb looptender complete") != c.want {
				t.Fatalf("exit %d: %q", code, errs)
			}
		})
	}
}

func TestInitReadsTheModeAndSandboxFromBB(t *testing.T) {
	bb := filepath.Join(t.TempDir(), "bb")
	testexec.Script(t, bb, `#!/bin/sh
case "$*" in
"thread show thr_example --json") printf '%s' '`+bbShown("claude-code", bbMode("auto"))+`' ;;
"plugin config provider-claude-code --json") printf '%s' '{"ok":true,"values":{"sandboxEnabled":true}}' ;;
*) exit 2 ;;
esac
`)
	got := productionInitBBPermission(context.Background(), bb, "thr_example")
	if got.Mode != "auto" || got.Provider != "claude-code" || got.Workspace != "/example/workspace" || got.Sandbox == nil || !*got.Sandbox {
		t.Fatalf("%+v", got)
	}
	if got := productionInitBBPermission(context.Background(), bb, "thr_other"); got != (bbThreadPermission{}) {
		t.Fatalf("%+v", got)
	}
}
