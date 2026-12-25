//go:build unix

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/supervise"
	"github.com/looptender/looptender/internal/testexec"
)

func newLanelessCodexFixture(t *testing.T) *codexRequestFixture {
	t.Helper()
	f := newFixture(t)
	fake := filepath.Join(f.dir, "fake")
	os.Mkdir(fake, 0o700)
	codex := filepath.Join(f.dir, "bin", "codex-lanes")
	testexec.Script(t, codex, fmt.Sprintf(fakeLaneCodex, fake))
	repo := filepath.Join(f.dir, "repo")
	gitInit(t, repo)
	cfg := filepath.Join(f.dir, "coordinator.yaml")
	write(t, cfg, fmt.Sprintf("version: 1\nloop:\n  name: example-coordinator\n  state_dir: coordinator-state\n  prompt: Continue the fictional coordination task.\n  adapter: codex\n  codex: {workdir: %s, cli: %s, model: example-model, sandbox: workspace-write}\n", repo, codex), 0o600)
	brief := filepath.Join(f.dir, "brief.md")
	write(t, brief, "Fictional brief: update the example docs page.\n", 0o600)
	prevPerson, prevLoad := lanesEnableByPerson, supervise.LaneStartAdmitted
	t.Cleanup(func() { lanesEnableByPerson, supervise.LaneStartAdmitted = prevPerson, prevLoad })
	lanesEnableByPerson = func() bool { return true }
	supervise.LaneStartAdmitted = func() bool { return true }
	x := &codexRequestFixture{t: t, cfg: cfg, stateDir: filepath.Join(f.dir, "coordinator-state"), repo: repo, fake: fake, brief: brief}
	x.must("enable", "-c", cfg)
	return x
}

func (x *codexRequestFixture) firstTurn() string {
	x.t.Helper()
	x.must("tick", "-c", x.cfg)
	waitUntil(x.t, "the coordinator's first turn", func() bool {
		st, err := runner.Dir(filepath.Join(x.stateDir, "targets", "primary")).Status()
		return err == nil && st.Phase == runner.Finished
	})
	b, err := os.ReadFile(filepath.Join(x.fake, "parent-argv"))
	if err != nil {
		x.t.Fatal(err)
	}
	return string(b)
}

func (x *codexRequestFixture) addsFolder(argv string) bool {
	return strings.Contains(argv, "--add-dir\n"+nativelane.RequestsDir(x.stateDir)+"\n")
}

func (x *codexRequestFixture) writeLaneRequest(id string) {
	x.t.Helper()
	b, err := json.Marshal(nativelane.SpawnRequest{Version: nativelane.RequestVersion, ID: id, Loop: "example-coordinator", Route: "primary",
		Repo: x.repo, Base: "main", Branch: "lt/" + id, RequestedAt: time.Now().UTC(), Prompt: "Fictional brief."})
	if err != nil {
		x.t.Fatal(err)
	}
	write(x.t, filepath.Join(nativelane.RequestsDir(x.stateDir), id+".json"), string(b), 0o600)
}

func (x *codexRequestFixture) folderStatus() *requestFolderView {
	x.t.Helper()
	var st struct {
		RequestFolder *requestFolderView `json:"requestFolder"`
	}
	if err := json.Unmarshal([]byte(x.must("status", "--json", "-c", x.cfg)), &st); err != nil {
		x.t.Fatal(err)
	}
	return st.RequestFolder
}

func TestACodexLoopWithoutLanesAsksForAPerson(t *testing.T) {
	x := newLanelessCodexFixture(t)
	if v := x.folderStatus(); v == nil || v.State != requestFolderPending || v.LaneRequests {
		t.Fatalf("status before the first check: %+v", v)
	}
	argv := x.firstTurn()
	if !x.addsFolder(argv) || strings.Count(argv, "--add-dir") != 1 {
		t.Fatalf("the first turn's arguments:\n%s", argv)
	}
	dir := nativelane.RequestsDir(x.stateDir)
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		t.Fatalf("request folder: %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("the new folder holds %v %v", entries, err)
	}
	if _, exists, _ := nativelane.Load(x.stateDir); exists {
		t.Fatal("the folder brought a lanes record with it")
	}
	if v := x.folderStatus(); v == nil || v.State != requestFolderReady || v.Path != dir {
		t.Fatalf("status: %+v", v)
	}
	if out := x.must("status", "-c", x.cfg); !strings.Contains(out, "request folder: "+dir) || !strings.Contains(out, "lanes are not enabled") {
		t.Fatalf("status:\n%s", out)
	}
	x.ask()
	if x.controlFile().AwaitingUser {
		t.Fatal("the request set the hold by itself")
	}
	x.must("tick", "-c", x.cfg)
	if f := x.controlFile(); !f.AwaitingUser || f.Note != awaitQuestion || x.pending() {
		t.Fatalf("hold not applied: %+v", f)
	}
}

func TestALoopWithoutLanesRefusesALaneRequest(t *testing.T) {
	x := newLanelessCodexFixture(t)
	if err := nativelane.EnsureRequestsDir(x.stateDir); err != nil {
		t.Fatal(err)
	}
	x.writeLaneRequest("docs")
	x.firstTurn()
	if x.laneStarted("docs") || checkedPendingCount(t, x.stateDir) != 0 {
		t.Fatal("a loop without lanes kept or started a lane request")
	}
	if rs := nativelane.Refusals(x.stateDir); len(rs) != 1 || rs[0].ID != "docs" || !strings.Contains(rs[0].Reason, "not enabled") {
		t.Fatalf("refusals: %+v", rs)
	}
	t.Setenv("LOOPTENDER_SUPERVISED_LOOP", x.stateDir)
	if code, _, errs := x.cli("lanes", "spawn", "-c", x.cfg, "--id", "guide", "--route", "primary", "--repo", x.repo, "--base", "main", "--branch", "lt/guide", "--prompt-file", x.brief); code == exitOK || x.laneStarted("guide") || checkedPendingCount(t, x.stateDir) != 0 {
		t.Fatal("lanes spawn worked without lanes", code, errs)
	}
}

func TestAHeldLoopWithoutLanesRefusesALaneRequest(t *testing.T) {
	x := newLanelessCodexFixture(t)
	if err := nativelane.EnsureRequestsDir(x.stateDir); err != nil {
		t.Fatal(err)
	}
	x.writeLaneRequest("docs")
	x.must("pause", "-c", x.cfg)
	x.must("tick", "-c", x.cfg)
	if x.laneStarted("docs") || checkedPendingCount(t, x.stateDir) != 0 {
		t.Fatal("a paused loop without lanes kept a lane request")
	}
}

func TestEnablingLanesStartsNoEarlierRequest(t *testing.T) {
	x := newLanelessCodexFixture(t)
	if err := nativelane.EnsureRequestsDir(x.stateDir); err != nil {
		t.Fatal(err)
	}
	x.writeLaneRequest("docs")
	x.must("lanes", "enable", "-c", x.cfg, "--max-active", "2", "--max-per-day", "4", "--yes")
	x.firstTurn()
	if x.laneStarted("docs") || checkedPendingCount(t, x.stateDir) != 0 {
		t.Fatal("a request written before lanes were enabled was kept or started")
	}
}

func TestACodexLoopWithClaudeLanesGetsTheFolder(t *testing.T) {
	x := newLanelessCodexFixture(t)
	if err := nativelane.Enable(x.stateDir, 1, 1, nativelane.LegacyLaneProvider); err != nil {
		t.Fatal(err)
	}
	if argv := x.firstTurn(); !x.addsFolder(argv) {
		t.Fatalf("the first turn's arguments:\n%s", argv)
	}
	if v := x.folderStatus(); v == nil || !v.LaneRequests {
		t.Fatalf("status: %+v", v)
	}
	x.ask()
	x.must("tick", "-c", x.cfg)
	if !x.controlFile().AwaitingUser {
		t.Fatal("hold not applied")
	}
}

func TestARequestFolderThatIsNotItsOwnIsWithheld(t *testing.T) {
	for name, plant := range map[string]func(t *testing.T, x *codexRequestFixture, elsewhere string){
		"a link": func(t *testing.T, x *codexRequestFixture, elsewhere string) {
			if err := os.MkdirAll(nativelane.Dir(x.stateDir), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(elsewhere, nativelane.RequestsDir(x.stateDir)); err != nil {
				t.Fatal(err)
			}
		},
		"a link above it": func(t *testing.T, x *codexRequestFixture, elsewhere string) {
			if err := os.Symlink(elsewhere, nativelane.Dir(x.stateDir)); err != nil {
				t.Fatal(err)
			}
		},
		"a folder in it": func(t *testing.T, x *codexRequestFixture, _ string) {
			if err := os.MkdirAll(filepath.Join(nativelane.RequestsDir(x.stateDir), "worktree"), 0o700); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(nativelane.RequestsDir(x.stateDir), "worktree", "example.txt"), "kept", 0o600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			x := newLanelessCodexFixture(t)
			elsewhere := t.TempDir()
			keep := filepath.Join(elsewhere, "example.json")
			write(t, keep, "{}", 0o600)
			plant(t, x, elsewhere)
			if argv := x.firstTurn(); strings.Contains(argv, "--add-dir") {
				t.Fatalf("the folder was given to the session:\n%s", argv)
			}
			if v := x.folderStatus(); v == nil || v.State != requestFolderWithheld {
				t.Fatalf("status: %+v", v)
			}
			if _, out, _ := x.cli("doctor", "--offline", "-c", x.cfg); !strings.Contains(out, "is not given to new Codex sessions") {
				t.Fatalf("doctor:\n%s", out)
			}
			x.must("stop", "-c", x.cfg)
			x.cli("tick", "-c", x.cfg)
			if b, err := os.ReadFile(keep); err != nil || string(b) != "{}" {
				t.Fatalf("a check touched a file outside the request folder: %v", err)
			}
		})
	}
}

func TestADryRunMakesNoRequestFolder(t *testing.T) {
	x := newLanelessCodexFixture(t)
	x.must("tick", "--dry-run", "-c", x.cfg)
	if _, err := os.Lstat(nativelane.Dir(x.stateDir)); !os.IsNotExist(err) {
		t.Fatalf("a dry run made the folder: %v", err)
	}
}

func TestDoctorAndSetupNameTheRequestFolder(t *testing.T) {
	x := newLanelessCodexFixture(t)
	if _, out, _ := x.cli("doctor", "--offline", "-c", x.cfg); !strings.Contains(out, "agent.primary.request_folder") || !strings.Contains(out, nativelane.RequestsDir(x.stateDir)) {
		t.Fatalf("doctor:\n%s", out)
	}
	b, err := os.ReadFile(x.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, x.cfg, strings.Replace(string(b), "sandbox: workspace-write", "sandbox: read-only", 1), 0o600)
	if v := x.folderStatus(); v == nil || len(v.ReadOnlyRoutes) != 1 || !strings.Contains(v.Text, "still refuses it on: primary") {
		t.Fatalf("status: %+v", v)
	}
	if _, out, _ := x.cli("doctor", "--offline", "-c", x.cfg); !strings.Contains(out, "read-only sandbox, which refuses") {
		t.Fatalf("doctor:\n%s", out)
	}
	project := filepath.Join(t.TempDir(), "project")
	gitInit(t, project)
	setup := filepath.Join(t.TempDir(), "setup")
	args := []string{"init", "--agent", "codex", "--project", project, "--directory", setup, "--name", "example-setup", "--task", "Continue the fictional task.", "--dry-run", "--non-interactive"}
	if out := x.must(args...); !strings.Contains(out, "Request folder: this loop's new Codex sessions may also write ") {
		t.Fatalf("setup review:\n%s", out)
	}
	if out := x.must(append(args, "--json")...); !strings.Contains(out, "Request folder: this loop's new Codex sessions may also write ") {
		t.Fatalf("setup result:\n%s", out)
	}
	args[2] = "claude"
	if out := x.must(args...); strings.Contains(out, "Request folder:") {
		t.Fatalf("a Claude Code loop's review names the folder:\n%s", out)
	}
}
