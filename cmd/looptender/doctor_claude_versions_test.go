//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/registry"
)

type failedVersionFixture struct {
	t                     *testing.T
	config, bin, programs string
	registry, accounts    string
	sum                   string
}

func newFailedVersionFixture(t *testing.T) *failedVersionFixture {
	t.Helper()
	record := newCheckVersionFixture(t)
	_, path := meteredFixture(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &failedVersionFixture{t: t, config: path, bin: filepath.Join(root, "bin"), programs: filepath.Join(root, "programs"), registry: filepath.Join(root, "registry"), accounts: filepath.Join(root, "accounts")}
	t.Setenv("PATH", f.bin)
	t.Setenv(registryDirEnv, f.registry)
	old := doctorAccountsCatalog
	doctorAccountsCatalog = f.accounts
	t.Cleanup(func() { doctorAccountsCatalog = old })
	putProgram(t, filepath.Join(f.bin, "claude"), "example 2.1.998")
	f.sum = putProgram(t, filepath.Join(f.programs, "failed"), "example 2.1.999")
	record.result.SHA256, record.result.FailedCase = f.sum, runner.CaseResumedSession
	record.run(context.Background(), nil)
	if got := record.recorded(t); len(got) != 1 || got[0].Passed {
		t.Fatalf("no failure was recorded: %+v", got)
	}
	return f
}

func (f *failedVersionFixture) failed() string { return filepath.Join(f.programs, "failed") }

func (f *failedVersionFixture) doctor() (messages []string) {
	f.t.Helper()
	var out, e bytes.Buffer
	run(context.Background(), []string{"doctor", "-c", f.config, "--offline", "--json"}, &out, &e)
	var report struct {
		Checks []struct{ ID, Status, Message string }
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		f.t.Fatalf("%v: %s %s", err, out.String(), e.String())
	}
	for _, c := range report.Checks {
		if c.ID == "routes.claude_versions" {
			if c.Status != "warning" {
				f.t.Errorf("status %s", c.Status)
			}
			messages = append(messages, c.Message)
		}
	}
	return messages
}

func (f *failedVersionFixture) wants(name string, warned, unchecked bool) {
	f.t.Helper()
	got := f.doctor()
	if (len(got) == 1) != warned || len(got) > 1 {
		f.t.Errorf("%s: warned %v, want %v: %q", name, len(got) == 1, warned, got)
		return
	}
	if warned && strings.Contains(got[0], "could not be checked") != unchecked {
		f.t.Errorf("%s: could not be checked is %v, want %v: %q", name, !unchecked, unchecked, got[0])
	}
}

func (f *failedVersionFixture) edit(old, new string) {
	f.t.Helper()
	b, err := os.ReadFile(f.config)
	if err != nil {
		f.t.Fatal(err)
	}
	if !bytes.Contains(b, []byte(old)) {
		f.t.Fatalf("%q is not in the configuration", old)
	}
	if err := os.WriteFile(f.config, bytes.Replace(b, []byte(old), []byte(new), 1), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *failedVersionFixture) register(name, cli string) string {
	f.t.Helper()
	dir := filepath.Join(f.programs, name)
	path := filepath.Join(dir, "looptender.yaml")
	putProgram(f.t, path, "version: 1\nloop:\n  name: "+name+"\n  state_dir: state\n  adapter: claude\n  prompt: keep going\n  claude: {workdir: "+dir+", cli: "+cli+"}\n")
	if _, err := registry.Add(f.registry, name, path, filepath.Join(dir, "state")); err != nil {
		f.t.Fatal(err)
	}
	return path
}

func TestDoctorNamesAFailedClaudeCodeOnlyWhileItIsHere(t *testing.T) {
	f := newFailedVersionFixture(t)
	f.wants("the failed program is gone", false, false)
	var show, e bytes.Buffer
	run(context.Background(), []string{"metered", "show", "-c", f.config}, &show, &e)
	if !strings.Contains(show.String(), "Claude Code 2.1.999 (program "+f.sum[:12]+") failed this device's check") {
		t.Errorf("metered show dropped the failure: %s", show.String())
	}
	putProgram(t, filepath.Join(f.bin, "claude"), "example 2.1.999")
	f.wants("the same program came back", true, false)
}

func TestDoctorFindsAFailedClaudeCodeWhereverItIsUsed(t *testing.T) {
	account := func(t *testing.T, f *failedVersionFixture, cli string) {
		if err := accounts.Update(f.accounts, func(file *accounts.File) error {
			file.Entries = append(file.Entries, accounts.NewEntry(*file, accounts.Entry{Label: "example", Provider: "claude-code", Mode: "inherited", CLI: cli, Workdir: f.programs}, "", time.Now().UTC(), nil))
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	for name, use := range map[string]func(t *testing.T, f *failedVersionFixture){
		"this loop": func(t *testing.T, f *failedVersionFixture) {
			f.edit("  claude:\n", "  claude:\n    cli: "+f.failed()+"\n")
		},
		"this loop's own PATH": func(t *testing.T, f *failedVersionFixture) {
			own := filepath.Join(f.programs, "own")
			putProgram(t, filepath.Join(own, "claude"), "example 2.1.999")
			f.edit("env: {", "env: {PATH: "+own+", ")
		},
		"another registered loop": func(t *testing.T, f *failedVersionFixture) { f.register("other-loop", f.failed()) },
		"a fallback route": func(t *testing.T, f *failedVersionFixture) {
			path := f.register("other-loop", filepath.Join(f.bin, "claude"))
			putProgram(t, filepath.Join(filepath.Dir(path), "fallbacks.yaml"), "version: 1\ncandidates:\n  - id: second\n    provider: anthropic\n    group: example-second\n    adapter: claude\n    probe: {kind: claude}\n    claude: {workdir: "+f.programs+", cli: "+f.failed()+"}\n")
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, append(b, "  fallbacks: fallbacks.yaml\n"...), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := config.Load(path); err != nil {
				t.Fatal(err)
			}
		},
		"an account": func(t *testing.T, f *failedVersionFixture) { account(t, f, f.failed()) },
		"a link":     func(t *testing.T, f *failedVersionFixture) { relink(t, f.failed(), filepath.Join(f.bin, "claude")) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFailedVersionFixture(t)
			use(t, f)
			f.wants(name, true, false)
		})
	}
}

func relink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func TestDoctorKeepsTheFailureWhenAProgramCouldNotBeRead(t *testing.T) {
	for name, spoil := range map[string]func(t *testing.T, f *failedVersionFixture){
		"a loop's program is missing": func(t *testing.T, f *failedVersionFixture) {
			f.edit("  claude:\n", "  claude:\n    cli: "+filepath.Join(f.programs, "gone")+"\n")
		},
		"a loop's program is nowhere on PATH": func(t *testing.T, f *failedVersionFixture) {
			if err := os.Remove(filepath.Join(f.bin, "claude")); err != nil {
				t.Fatal(err)
			}
		},
		"a script": func(t *testing.T, f *failedVersionFixture) {
			putProgram(t, filepath.Join(f.bin, "claude"), "#!/bin/sh\nexit 0\n")
		},
		"a folder": func(t *testing.T, f *failedVersionFixture) {
			f.edit("  claude:\n", "  claude:\n    cli: "+f.programs+"\n")
		},
		"a loop's configuration": func(t *testing.T, f *failedVersionFixture) {
			if err := os.Remove(f.register("other-loop", filepath.Join(f.bin, "claude"))); err != nil {
				t.Fatal(err)
			}
		},
		"the registry": func(t *testing.T, f *failedVersionFixture) {
			putProgram(t, filepath.Join(f.registry, registry.FileName), "{")
		},
		"the account list": func(t *testing.T, f *failedVersionFixture) {
			putProgram(t, filepath.Join(f.accounts, accounts.FileName), "{")
		},
		"the service record": func(t *testing.T, f *failedVersionFixture) {
			putProgram(t, filepath.Join(filepath.Dir(f.config), "state", localServiceHost().recordName()), "{")
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFailedVersionFixture(t)
			spoil(t, f)
			f.wants(name, true, true)
		})
	}
}

func TestDoctorKeepsTheFailureWhenAFolderCannotBeSearched(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads every folder")
	}
	f := newFailedVersionFixture(t)
	locked := filepath.Join(f.programs, "locked")
	putProgram(t, filepath.Join(locked, "claude"), "example 2.1.999")
	t.Setenv("PATH", locked+string(os.PathListSeparator)+f.bin)
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	f.wants("a folder on PATH", true, true)
	t.Setenv("PATH", f.bin)
	f.edit("  claude:\n", "  claude:\n    cli: "+filepath.Join(locked, "claude")+"\n")
	f.wants("a loop's program", true, true)
}

func TestDoctorLooksOnThePathASupervisorServiceUses(t *testing.T) {
	f := newFailedVersionFixture(t)
	served := filepath.Join(f.programs, "served")
	putProgram(t, filepath.Join(served, "claude"), "example 2.1.999")
	state, err := canonicalFuturePath(filepath.Join(filepath.Dir(f.config), "state"))
	if err != nil {
		t.Fatal(err)
	}
	h := localServiceHost()
	if h.platform != "darwin" && h.platform != "linux" {
		t.Skip("no supervisor service here")
	}
	h.searchPath = served
	plan, err := newServicePlan(h, state, f.config)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	putProgram(t, filepath.Join(state, h.recordName()), string(b))
	f.wants("the service's PATH", true, false)
}
