package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/prompt"
)

func (f agreementFixture) bind(t *testing.T, memoryDir string) string {
	t.Helper()
	dir := t.TempDir()
	now := time.Now().UTC()
	if err := control.SaveMemoryDir(dir, control.MemoryDir{Path: memoryDir, By: "setup", NamedAt: now, Baseline: control.MemoryDirStamp{ModTime: now}}); err != nil {
		t.Fatal(err)
	}
	return dir
}

func (f agreementFixture) set(t *testing.T, args ...string) {
	t.Helper()
	if code, _, errOut := runCLIForCortexInitTest(append([]string{"project", "agreement", "set", "--slug", "example-app"}, args...)...); code != exitOK {
		t.Fatalf("set failed (%d): %s", code, errOut)
	}
}

func TestLoopWorkingAgreementFollowsTheRecord(t *testing.T) {
	f := setupAgreementTest(t)
	bound := f.bind(t, filepath.Join(f.projectDir, "memory"))
	nothing := func(name, stateDir string) {
		t.Helper()
		if got := loopWorkingAgreement(stateDir); got != (prompt.WorkingAgreement{}) {
			t.Fatalf("%s: %+v", name, got)
		}
	}
	unusable := func(name, want string) {
		t.Helper()
		if got := loopWorkingAgreement(bound); !strings.Contains(got.Unusable, want) || got.Items != "" {
			t.Fatalf("%s: %+v", name, got)
		}
	}
	nothing("no agreement", bound)
	f.set(t, "--preset", "standard", "--goal", "Example sign-in works")
	nothing("no memory directory", t.TempDir())
	nothing("unregistered memory directory", f.bind(t, filepath.Join(f.root, "other", "memory")))

	first := loopWorkingAgreement(bound)
	if first.Project != "example-app" || first.Unusable != "" || !strings.Contains(first.Items, "Goal: Example sign-in works") || !strings.Contains(first.Items, "Pushing: batched, at most once every 4 hours") {
		t.Fatalf("confirmed: %+v", first)
	}
	agreementNow = func() time.Time { return time.Date(2030, 1, 6, 9, 30, 0, 0, time.UTC) }
	f.set(t, "--preset", "standard", "--goal", "Example sign-in works")
	if again := loopWorkingAgreement(bound); again.Revision() != first.Revision() {
		t.Fatal("confirming the same answers counted as a change")
	}
	f.set(t, "--preset", "local")
	if changed := loopWorkingAgreement(bound); changed.Revision() == first.Revision() {
		t.Fatal("a new preset did not count as a change")
	}

	raw, err := os.ReadFile(f.agreementPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.agreementPath(), []byte(strings.Replace(string(raw), "on_request", "per_change", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	unusable("edited", agreementStatusChanged)
	if err := os.Remove(f.agreementPath()); err != nil {
		t.Fatal(err)
	}
	unusable("removed", "missing since a person confirmed it")
	if err := os.Mkdir(f.agreementPath(), 0o700); err != nil {
		t.Fatal(err)
	}
	unusable("unreadable", "agreement.json: ")
	if err := os.WriteFile(filepath.Join(filepath.Dir(f.projectDir), cortexRegistryFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	unusable("registry", "registry could not be read")
}

func composeWakeForTest(loop config.Loop) (prompt.Message, error) { return prompt.ComposeWake(loop) }

func expectLaneAgreement(t *testing.T) func(stateDir, lane string) {
	t.Helper()
	previous := prompt.WorkingAgreementObserver
	t.Cleanup(func() { prompt.WorkingAgreementObserver = previous })
	var asked []string
	prompt.WorkingAgreementObserver = func(stateDir string) prompt.WorkingAgreement {
		asked = append(asked, stateDir)
		return prompt.WorkingAgreement{Project: "example-app", Items: "  Merging: person (preset)\n"}
	}
	return func(stateDir, lane string) {
		t.Helper()
		brief, err := os.ReadFile(filepath.Join(nativelane.LaneDir(stateDir, lane), nativelane.PromptName))
		if err != nil || strings.Count(string(brief), "  Merging: person (preset)\n") != 1 {
			t.Fatalf("lane brief without the working agreement: %v\n%s", err, brief)
		}
		if len(asked) == 0 {
			t.Fatal("the agreement was never read")
		}
		got, gotErr := os.Stat(asked[len(asked)-1])
		want, wantErr := os.Stat(stateDir)
		if gotErr != nil || wantErr != nil || !os.SameFile(got, want) {
			t.Fatalf("agreement read for %v, want %s", asked, stateDir)
		}
	}
}
