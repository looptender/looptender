package supervise

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
)

func waitForLaneTurnAtCleanup(t *testing.T, stateDir, id string) {
	t.Helper()
	var wrappers []*os.Process
	remove := runner.ObserveSpawnsForTest(func(p *os.Process, _ string) { wrappers = append(wrappers, p) })
	t.Cleanup(func() {
		remove()
		for _, p := range wrappers {
			_, _ = p.Wait()
		}
		if st, err := runner.Dir(nativelane.TurnDir(stateDir, id)).Status(); err != nil || st.Phase != runner.Finished {
			t.Errorf("lane %s: its turn did not finish: phase %q, %d started, %v", id, st.Phase, len(wrappers), err)
		}
	})
}

func TestTheSupervisorPutsTheWorkingAgreementInARequestedLane(t *testing.T) {
	w := newWorld(t, false, false)
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"-c", "user.name=Example", "-c", "user.email=person@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "example"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git: %v %s", err, out)
		}
	}
	w.cfg.Loop.Agent = config.Agent{Adapter: "codex", Provider: "codex", Codex: &config.Codex{Sandbox: "workspace-write", Workdir: repo, CLI: filepath.Join(t.TempDir(), "missing-codex")}}
	w.cfg.Loop.Progress.Repositories = []string{repo}
	if err := nativelane.Enable(w.dir, 1, 1, "codex"); err != nil {
		t.Fatal(err)
	}
	if err := nativelane.EnsureRequestsDir(w.dir); err != nil {
		t.Fatal(err)
	}
	if _, err := nativelane.RequestSpawn(nativelane.Request{StateDir: w.dir, Loop: w.cfg.Loop.Name, ID: "docs", Route: state.Primary, Agent: w.cfg.Loop.Agent,
		Repo: repo, Base: "main", Branch: "lt/docs", PromptText: "Update the example guide.", AllowedRepos: []string{repo}}, t0); err != nil {
		t.Fatal(err)
	}
	if err := control.Save(w.dir, control.File{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	admitted, observer := LaneStartAdmitted, prompt.WorkingAgreementObserver
	t.Cleanup(func() { LaneStartAdmitted, prompt.WorkingAgreementObserver = admitted, observer })
	LaneStartAdmitted = func() bool { return true }
	prompt.WorkingAgreementObserver = func(dir string) prompt.WorkingAgreement {
		if dir != w.dir {
			t.Errorf("agreement read for %s", dir)
		}
		return prompt.WorkingAgreement{Project: "example-app", Items: "  Merging: person (preset)\n"}
	}
	waitForLaneTurnAtCleanup(t, w.dir, "docs")
	tk := &tick{ctx: context.Background(), cfg: w.cfg, loop: w.cfg.Loop, now: t0, opts: w.opts(t0)}
	tk.startRequestedLanes(context.Background())
	brief, err := os.ReadFile(filepath.Join(nativelane.LaneDir(w.dir, "docs"), nativelane.PromptName))
	if err != nil || strings.Count(string(brief), "  Merging: person (preset)\n") != 1 {
		t.Fatalf("lane brief: %v\n%s", err, brief)
	}
}
