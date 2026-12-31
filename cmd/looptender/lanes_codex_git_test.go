//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/testexec"
)

func TestCodexLanesWithLaneGit(t *testing.T) {
	f := newFixture(t)
	fake := filepath.Join(f.dir, "fake")
	os.Mkdir(fake, 0o700)
	codex := filepath.Join(f.dir, "bin", "codex-lanes")
	testexec.Script(t, codex, fmt.Sprintf(fakeLaneCodex, fake))
	repo := filepath.Join(f.dir, "repo")
	gitInit(t, repo)
	cfg := filepath.Join(f.dir, "coordinator.yaml")
	write(t, cfg, fmt.Sprintf("version: 1\nloop:\n  name: example-coordinator\n  state_dir: coordinator-state\n  prompt: Continue the fictional coordination task.\n  adapter: codex\n  codex: {workdir: %s, cli: %s, model: example-model, sandbox: workspace-write}\n", repo, codex), 0o600)
	stateDir := filepath.Join(f.dir, "coordinator-state")
	brief := filepath.Join(f.dir, "brief.md")
	write(t, brief, "Fictional brief: update the example docs page.\n", 0o600)

	prevPerson, prevAdmit, prevAnswer := lanesEnableByPerson, lanesAdmitted, lanesEnableAnswer
	t.Cleanup(func() { lanesEnableByPerson, lanesAdmitted, lanesEnableAnswer = prevPerson, prevAdmit, prevAnswer })
	lanesAdmitted = func() (bool, string) { return true, "admitted" }
	lanesEnableByPerson = func() bool { return true }
	cli := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := run(context.Background(), args, &out, &errb)
		return code, out.String(), errb.String()
	}
	recorded := func() bool { _, exists, _ := nativelane.Load(stateDir); return exists }
	enable := []string{"lanes", "enable", "-c", cfg, "--max-active", "2", "--max-per-day", "4"}

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--lane-network", "on"}, "--lane-network on needs --lane-git"},
		{[]string{"--lane-git", "--lane-network", "maybe"}, "--lane-network is on or off"},
		{[]string{"--lane-git", "--provider", "claude-code"}, "--lane-git is for Codex lanes only"},
	} {
		if code, _, errs := cli(append(append([]string(nil), enable...), c.args...)...); code != exitUsage || !strings.Contains(errs, c.want) || recorded() {
			t.Fatalf("%v: %d %s", c.args, code, errs)
		}
	}
	lanesEnableAnswer = strings.NewReader("n\n")
	code, out, _ := cli(append(append([]string(nil), enable...), "--lane-git")...)
	for _, want := range []string{
		"Lane Git        on: each lane gets its own repository in its lane folder",
		"writes nothing in your repository",
		"Lane folder     " + filepath.Join(nativelane.Dir(stateDir), "<id>"),
		"write  <lane folder>/git, the lane's own Git folder",
		"never your repository, another lane's folder or anything of the coordinator's",
		"Network         off: the coordinator fetches",
		"Needs           a full clone",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("review lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Sandbox         workspace-write") || code != exitFailed || recorded() {
		t.Fatalf("review or answer: %d\n%s", code, out)
	}
	localServices := []string{
		"lanes can reach any network address\n",
		"and may reach the local services of your user on this computer, including this account's\n",
		"stored logins and Looptender's own router\n",
	}
	if strings.Contains(out, "local services") {
		t.Fatalf("review with network off names local services:\n%s", out)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--lane-git", "--lane-network", "on"}, "Network         on: lanes"},
		{nil, "Network         where a route's configuration turns it on, lanes"},
	} {
		lanesEnableAnswer = strings.NewReader("n\n")
		code, out, _ := cli(append(append([]string(nil), enable...), c.args...)...)
		review, _, asked := strings.Cut(out, "Enable lanes for example-coordinator?")
		for _, want := range append([]string{c.want}, localServices...) {
			if !asked || !strings.Contains(review, want) {
				t.Fatalf("%v: review before the question lacks %q:\n%s", c.args, want, out)
			}
		}
		if code != exitFailed || recorded() {
			t.Fatalf("%v: declined review: %d", c.args, code)
		}
	}
	lanesEnableAnswer = strings.NewReader("y\n")
	if code, out, errs := cli(append(append([]string(nil), enable...), "--lane-git")...); code != exitOK || !strings.Contains(out, "lane Git on, lane network off") {
		t.Fatalf("enable: %d %s %s", code, out, errs)
	}
	if code, out, _ := cli("lanes", "list", "-c", cfg, "--json"); code != exitOK || !strings.Contains(out, `"laneGit":true`) || !strings.Contains(out, `"laneNetwork":false`) {
		t.Fatalf("list: %d %s", code, out)
	}

	if code, out, errs := cli("lanes", "spawn", "-c", cfg, "--id", "docs", "--route", "primary", "--repo", repo, "--base", "main", "--branch", "lt/docs", "--prompt-file", brief); code != exitOK || !strings.Contains(out, "lane docs running") {
		t.Fatalf("spawn: %d %s %s", code, out, errs)
	}
	waitUntil(t, "the lane's turn to end", func() bool {
		st, err := runner.Dir(nativelane.TurnDir(stateDir, "docs")).Status()
		return err == nil && st.Phase == runner.Finished
	})
	rec, _, err := nativelane.Load(stateDir)
	if err != nil || len(rec.Lanes) != 1 || !rec.Lanes[0].LaneRepository() {
		t.Fatalf("record %+v %v", rec, err)
	}
	canon, _ := filepath.EvalSymlinks(stateDir)
	profile, err := nativelane.CodexLaneProfileArgs(canon, "docs", rec.Lanes[0].ProfileNonce, false)
	if err != nil {
		t.Fatal(err)
	}
	argv, _ := os.ReadFile(filepath.Join(fake, "docs-argv"))
	want := strings.Join(append(append([]string{"exec", "--json", "-m", "example-model"}, profile...), "-"), "\n") + "\n"
	if string(argv) != want {
		t.Fatalf("lane argv:\n%s\nwant:\n%s", argv, want)
	}
	if out, err := exec.Command("git", "-C", repo, "branch", "--list", "lt/docs").CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("the person's repository has the lane's branch: %q %v", out, err)
	}
	if code, out, errs := cli("enable", "-c", cfg); code != exitOK {
		t.Fatalf("enable loop: %d %s %s", code, out, errs)
	}
	if code, out, errs := cli("tick", "-c", cfg); code != exitOK {
		t.Fatalf("tick: %d %s %s", code, out, errs)
	}
	code, out, _ = cli("lanes", "show", "-c", cfg, "--json", "docs")
	var docs struct{ Resume *nativelane.Resume }
	name, _ := nativelane.CodexLaneProfileName(rec.Lanes[0].ProfileNonce)
	if code != exitOK || json.Unmarshal([]byte(out), &docs) != nil || docs.Resume == nil || !strings.Contains(docs.Resume.Command, "codex resume '-c' 'default_permissions=\""+name+"\"'") {
		t.Fatalf("show: %d %s", code, out)
	}
}
