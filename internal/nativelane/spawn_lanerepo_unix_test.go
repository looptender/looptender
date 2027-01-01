//go:build unix

package nativelane

import (
	"context"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
)

func testGitEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	return append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
}

func laneRepoDeps(f *fakeSpawn, now time.Time) Deps {
	d := f.deps(now)
	d.Git = func(ctx context.Context, dir string, args ...string) error {
		f.gitCalls = append(f.gitCalls, append([]string{dir}, args...))
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
		cmd.Env = testGitEnv()
		if out, err := cmd.CombinedOutput(); err != nil {
			return &gitTestError{err, string(out)}
		}
		return nil
	}
	d.GitOutput = func(ctx context.Context, dir string, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
		cmd.Env = testGitEnv()
		out, err := cmd.Output()
		return strings.TrimSpace(string(out)), err
	}
	return d
}

type gitTestError struct {
	err error
	out string
}

func (e *gitTestError) Error() string { return e.err.Error() + ": " + e.out }

func personRepo(t *testing.T, dir string, origin bool) (string, string) {
	if origin {
		return personRepoWithOrigin(t, dir, "https://git.example.com/example/person.git")
	}
	return personRepoWithOrigin(t, dir, "")
}

func personRepoWithOrigin(t *testing.T, dir, origin string) (string, string) {
	t.Helper()
	repo := filepath.Join(dir, "person")
	os.MkdirAll(repo, 0o700)
	runGitT(t, repo, "init", "-q", "-b", "main")
	runGitT(t, repo, "commit", "-q", "--allow-empty", "-m", "fictional base")
	base := runGitT(t, repo, "rev-parse", "HEAD")
	runGitT(t, repo, "commit", "-q", "--allow-empty", "-m", "fictional later work")
	if origin != "" {
		runGitT(t, repo, "remote", "add", "origin", origin)
	}
	return repo, base
}

func codexLaneRequest(t *testing.T, stateDir, repo, id, base string) Request {
	r := spawnRequest(t, stateDir, id)
	r.Agent = config.Agent{Adapter: "codex", Codex: &config.Codex{CLI: "/example/bin/codex", Model: "example-model", Sandbox: CodexLaneSandbox, ExtraArgs: []string{"-c", "model_reasoning_effort=\"low\""}}}
	r.Repo, r.Base = repo, base
	return r
}

func canonicalTemp(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestACodexLaneWithGitGetsItsOwnRepositoryAndProfile(t *testing.T) {
	dir := canonicalTemp(t)
	repo, base := personRepo(t, dir, true)
	before := snapshotTree(t, filepath.Join(repo, ".git"))
	state := filepath.Join(dir, "state")
	if err := EnableWith(state, 3, 10, "codex", GitOptions{On: true}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	f := &fakeSpawn{}
	lane, err := Spawn(context.Background(), codexLaneRequest(t, state, repo, "docs", "main~1"), laneRepoDeps(f, now))
	if err != nil {
		t.Fatal(err)
	}
	if !profileNonce.MatchString(lane.ProfileNonce) || lane.ProfileNetwork || lane.State != Running {
		t.Fatalf("lane %+v", lane)
	}
	wt := filepath.Join(LaneDir(state, "docs"), worktreeName)
	if got := runGitT(t, wt, "rev-parse", "HEAD"); got != base {
		t.Fatalf("lane HEAD %s, want the base %s", got, base)
	}
	if got := runGitT(t, wt, "symbolic-ref", "HEAD"); got != "refs/heads/lt/docs" {
		t.Fatalf("lane branch %s", got)
	}
	if got := runGitT(t, wt, "config", "--get", "remote.origin.url"); got != "https://git.example.com/example/person.git" {
		t.Fatalf("lane origin %s", got)
	}
	gitDir := filepath.Join(LaneDir(state, "docs"), LaneGitDirName)
	if got := runGitT(t, wt, "rev-parse", "--path-format=absolute", "--git-common-dir"); got != gitDir {
		t.Fatalf("lane Git folder %s, want %s", got, gitDir)
	}
	if _, err := os.Lstat(filepath.Join(gitDir, "hooks")); !os.IsNotExist(err) {
		t.Fatalf("the lane's Git folder has hooks from a template: %v", err)
	}
	if after := snapshotTree(t, filepath.Join(repo, ".git")); !maps.Equal(before, after) {
		t.Fatal("spawn changed the person's repository")
	}
	if runGitT(t, repo, "branch", "--list", "lt/docs") != "" || runGitT(t, repo, "worktree", "list", "--porcelain") != "worktree "+repo+"\nHEAD "+runGitT(t, repo, "rev-parse", "HEAD")+"\nbranch refs/heads/main" {
		t.Fatal("spawn made a branch or worktree in the person's repository")
	}
	if len(f.started) != 1 {
		t.Fatalf("started %d", len(f.started))
	}
	c := f.started[0].Codex
	want, err := CodexLaneProfileArgs(dir+"/state", "docs", lane.ProfileNonce, false)
	if err != nil {
		t.Fatal(err)
	}
	if c.Sandbox != "" || c.AddDirs != nil || !slices.Equal(c.ExtraArgs, append([]string{"-c", "model_reasoning_effort=\"low\""}, want...)) || c.Workdir != wt {
		t.Fatalf("lane agent %+v", c)
	}
	rec, _, err := Load(state)
	if err != nil || rec.Version != VersionWithLaneGit || lane.MoveSettings != "" || lane.MoveLogin != "" || rec.Lanes[0].ProfileNonce != lane.ProfileNonce {
		t.Fatalf("record %+v %v", rec, err)
	}
	sp, reason := readSpawnFacts(state, "docs")
	if reason != "" || sp.BaseCommit != base || sp.GitDir != gitDir || sp.CommonDir != gitDir || sp.RemoteURL != "https://git.example.com/example/person.git" {
		t.Fatalf("spawn facts %+v %q", sp, reason)
	}

	second, err := Spawn(context.Background(), codexLaneRequest(t, state, repo, "tests", "main"), laneRepoDeps(f, now))
	if err != nil {
		t.Fatal(err)
	}
	if second.ProfileNonce == lane.ProfileNonce || !profileNonce.MatchString(second.ProfileNonce) {
		t.Fatalf("two lanes share a profile name: %s %s", lane.ProfileNonce, second.ProfileNonce)
	}
	if slices.Equal(f.started[0].Codex.ExtraArgs, f.started[1].Codex.ExtraArgs) {
		t.Fatal("two lanes got the same profile")
	}
}

func TestLaneGitReadsOriginFromExactCommonDirectory(t *testing.T) {
	for _, kv := range os.Environ() {
		if key, _, _ := strings.Cut(kv, "="); strings.HasPrefix(key, "GIT_") {
			t.Setenv(key, "")
			if err := os.Unsetenv(key); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	dir := canonicalTemp(t)
	repo := filepath.Join(dir, "person")
	decoy := filepath.Join(dir, "common")
	common := decoy + " "
	const want = "https://git.example.com/example/person.git"
	runGitT(t, dir, "init", "-q", "-b", "main", "--separate-git-dir", common, repo)
	runGitT(t, repo, "commit", "-q", "--allow-empty", "-m", "fictional base")
	runGitT(t, repo, "remote", "add", "origin", want)
	if err := os.Mkdir(decoy, 0o700); err != nil {
		t.Fatal(err)
	}
	runGitT(t, dir, "config", "--file", filepath.Join(decoy, "config"), "remote.origin.url", "https://git.example.com/example/decoy.git")

	state := filepath.Join(dir, "state")
	if err := EnableWith(state, 3, 10, "codex", GitOptions{On: true}); err != nil {
		t.Fatal(err)
	}
	d := (&fakeSpawn{}).deps(time.Now())
	d.Git = RunGit
	lane, err := Spawn(t.Context(), codexLaneRequest(t, state, repo, "docs", "main"), d)
	if err != nil {
		t.Fatal(err)
	}
	if got := runGitT(t, lane.Worktree, "config", "--local", "--get", "remote.origin.url"); got != want {
		t.Fatalf("lane origin %q, want %q", got, want)
	}
}

func TestAResumedLaneGitLaneKeepsItsProfile(t *testing.T) {
	dir := canonicalTemp(t)
	repo, base := personRepo(t, dir, false)
	state := filepath.Join(dir, "state")
	if err := EnableWith(state, 3, 10, "codex", GitOptions{On: true, Network: true}); err != nil {
		t.Fatal(err)
	}
	f := &fakeSpawn{}
	lane, err := Spawn(context.Background(), codexLaneRequest(t, state, repo, "docs", base), laneRepoDeps(f, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(LaneDir(state, "docs"), worktreeName)
	if out := runGitT(t, wt, "remote"); out != "" {
		t.Fatalf("a repository with no origin gave the lane remotes %q", out)
	}
	if !lane.ProfileNetwork {
		t.Fatalf("lane %+v", lane)
	}
	lane.State, lane.SessionID = Settled, "00000000-0000-4000-8000-00000000000a"
	r, ok := ResumeOf(lane)
	if !ok {
		t.Fatal("no resume command")
	}
	name, _ := CodexLaneProfileName(lane.ProfileNonce)
	for _, part := range []string{
		"codex resume '-c' 'default_permissions=\"" + name + "\"'",
		"'permissions." + name + ".network.enabled=true'",
		filepath.Join(LaneDir(state, "docs"), LaneGitDirName) + "\"=\"write\"",
		" 00000000-0000-4000-8000-00000000000a",
	} {
		if !strings.Contains(r.Command, part) {
			t.Errorf("resume %q lacks %q", r.Command, part)
		}
	}
	moved := lane
	moved.Worktree = filepath.Join(dir, "elsewhere", worktreeName)
	if _, ok := ResumeOf(moved); ok {
		t.Error("a resume command for a lane whose worktree is outside its lane folder")
	}
	again, ok := ResumeOf(lane)
	if !ok || again.Command != r.Command {
		t.Errorf("a second resume differs: %q", again.Command)
	}
}

func TestLaneGitRefusesARepositoryItCannotShare(t *testing.T) {
	dir := canonicalTemp(t)
	repo, base := personRepo(t, dir, true)
	shallow := filepath.Join(dir, "shallow")
	runGitT(t, dir, "clone", "-q", "--depth", "1", "file://"+repo, shallow)
	partial := filepath.Join(dir, "partial")
	runGitT(t, dir, "clone", "-q", "--no-local", repo, partial)
	runGitT(t, partial, "config", "core.repositoryformatversion", "1")
	runGitT(t, partial, "config", "extensions.partialclone", "origin")
	for _, c := range []struct{ name, repo, base, want string }{
		{"shallow", shallow, "HEAD", "shallow"},
		{"partial", partial, "HEAD", "partial clone"},
		{"no such base", repo, "example-missing", "not a commit"},
		{"a tree, not a commit", repo, base + "^{tree}", "not a commit"},
		{"not a repository", filepath.Join(dir, "state"), "HEAD", "reading the repository"},
	} {
		state := filepath.Join(dir, "state-"+strings.ReplaceAll(c.name, " ", "-"))
		if err := EnableWith(state, 3, 10, "codex", GitOptions{On: true}); err != nil {
			t.Fatal(err)
		}
		f := &fakeSpawn{}
		_, err := Spawn(context.Background(), codexLaneRequest(t, state, c.repo, "docs", c.base), laneRepoDeps(f, time.Now()))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
		if _, err := os.Lstat(LaneDir(state, "docs")); !os.IsNotExist(err) {
			t.Errorf("%s: the lane folder was left: %v", c.name, err)
		}
		if rec, _, _ := Load(state); len(rec.Lanes) != 0 || len(f.started) != 0 {
			t.Errorf("%s: recorded or started: %+v %d", c.name, rec.Lanes, len(f.started))
		}
	}
}

func TestLaneGitCleansUpWhenTheBranchCannotBeMade(t *testing.T) {
	dir := canonicalTemp(t)
	repo, _ := personRepo(t, dir, true)
	state := filepath.Join(dir, "state")
	if err := EnableWith(state, 3, 10, "codex", GitOptions{On: true}); err != nil {
		t.Fatal(err)
	}
	f := &fakeSpawn{}
	d := laneRepoDeps(f, time.Now())
	real := d.Git
	d.Git = func(ctx context.Context, dir string, args ...string) error {
		if len(args) > 0 && args[0] == "switch" {
			return errors.New("example switch failure")
		}
		return real(ctx, dir, args...)
	}
	if _, err := Spawn(context.Background(), codexLaneRequest(t, state, repo, "docs", "main"), d); err == nil || !strings.Contains(err.Error(), "the lane's branch") {
		t.Fatalf("a branch that cannot be made: %v", err)
	}
	if len(f.gitCalls) < 2 {
		t.Fatalf("the clone did not run before the failure: %v", f.gitCalls)
	}
	if _, err := os.Lstat(LaneDir(state, "docs")); !os.IsNotExist(err) {
		t.Fatalf("the lane folder was left: %v", err)
	}
}

func TestALaneRepositoryNeverCopiesTheOriginsCredential(t *testing.T) {
	dir := canonicalTemp(t)
	repo, _ := personRepoWithOrigin(t, dir, "https://example-user:example-token@git.example.com/example/person.git?token=example-query")
	state := filepath.Join(dir, "state")
	if err := EnableWith(state, 3, 10, "codex", GitOptions{On: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := Spawn(context.Background(), codexLaneRequest(t, state, repo, "docs", "main"), laneRepoDeps(&fakeSpawn{}, time.Now())); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(LaneDir(state, "docs"), worktreeName)
	if got := runGitT(t, wt, "config", "--get", "remote.origin.url"); got != "https://git.example.com/example/person.git" {
		t.Fatalf("lane origin %q", got)
	}
	filepath.Walk(LaneDir(state, "docs"), func(p string, fi os.FileInfo, err error) error {
		if err == nil && fi.Mode().IsRegular() {
			if b, _ := os.ReadFile(p); strings.Contains(string(b), "example-token") || strings.Contains(string(b), "example-query") {
				t.Errorf("%s holds the origin's credential", p)
			}
		}
		return nil
	})
}

func TestLaneGitRefusesABranchThePersonAlreadyHas(t *testing.T) {
	dir := canonicalTemp(t)
	repo, base := personRepo(t, dir, true)
	runGitT(t, repo, "branch", "lt/docs", base)
	before := snapshotTree(t, filepath.Join(repo, ".git"))
	state := filepath.Join(dir, "state")
	if err := EnableWith(state, 3, 10, "codex", GitOptions{On: true}); err != nil {
		t.Fatal(err)
	}
	f := &fakeSpawn{}
	if _, err := Spawn(context.Background(), codexLaneRequest(t, state, repo, "docs", "main"), laneRepoDeps(f, time.Now())); err == nil || !strings.Contains(err.Error(), "already exists in the repository") {
		t.Fatalf("an existing branch: %v", err)
	}
	if len(f.gitCalls) != 0 {
		t.Fatalf("git ran after the refusal: %v", f.gitCalls)
	}
	if _, err := os.Lstat(LaneDir(state, "docs")); !os.IsNotExist(err) || !maps.Equal(before, snapshotTree(t, filepath.Join(repo, ".git"))) {
		t.Fatalf("left a lane folder or changed the repository: %v", err)
	}
}

func TestLaneGitRefusesABaseThatIsNotACommitID(t *testing.T) {
	dir := canonicalTemp(t)
	repo, _ := personRepo(t, dir, true)
	state := filepath.Join(dir, "state")
	if err := EnableWith(state, 3, 10, "codex", GitOptions{On: true}); err != nil {
		t.Fatal(err)
	}
	f := &fakeSpawn{}
	d := laneRepoDeps(f, time.Now())
	real := d.GitOutput
	d.GitOutput = func(ctx context.Context, dir string, args ...string) (string, error) {
		if len(args) > 0 && args[0] == "rev-parse" && slices.Contains(args, "--verify") {
			return "main", nil
		}
		return real(ctx, dir, args...)
	}
	if _, err := Spawn(context.Background(), codexLaneRequest(t, state, repo, "docs", "main"), d); err == nil || !strings.Contains(err.Error(), "not a commit") || len(f.gitCalls) != 0 {
		t.Fatalf("a base read as something other than a commit ID: %v %v", err, f.gitCalls)
	}
}

func TestResumeNeedsTheLaneFolderLayout(t *testing.T) {
	dir := canonicalTemp(t)
	l := Lane{ID: "docs", Adapter: "codex", State: Settled, SessionID: "00000000-0000-4000-8000-00000000000a", ProfileNonce: "0123456789abcdef0123456789abcdef"}
	for _, c := range []struct {
		worktree string
		ok       bool
	}{
		{filepath.Join(dir, DirName, "docs", worktreeName), true},
		{filepath.Join(dir, "other-lanes", "docs", worktreeName), false},
		{filepath.Join(dir, DirName, "tests", worktreeName), false},
		{filepath.Join(dir, DirName, "docs", "checkout"), false},
	} {
		l.Worktree = c.worktree
		if _, ok := ResumeOf(l); ok != c.ok {
			t.Errorf("%s: resume offered %v, want %v", c.worktree, ok, c.ok)
		}
	}
}

func TestALaneRepositoryCopiesNothingFromThePersonsGitConfig(t *testing.T) {
	dir := canonicalTemp(t)
	repo, _ := personRepo(t, dir, true)
	for _, kv := range [][2]string{
		{"url.https://example-token-insteadof@git.example.com/.insteadOf", "https://git.example.com/"},
		{"http.extraheader", "Authorization: Bearer example-token-header"},
		{"credential.helper", "store --file=/example/example-token-helper"},
		{"remote.origin.pushurl", "https://example-token-pushurl@git.example.com/example/person.git"},
	} {
		runGitT(t, repo, "config", kv[0], kv[1])
	}
	state := filepath.Join(dir, "state")
	if err := EnableWith(state, 3, 10, "codex", GitOptions{On: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := Spawn(context.Background(), codexLaneRequest(t, state, repo, "docs", "main"), laneRepoDeps(&fakeSpawn{}, time.Now())); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(LaneDir(state, "docs"), worktreeName)
	for _, key := range []string{"http.extraheader", "credential.helper", "remote.origin.pushurl"} {
		cmd := exec.Command("git", "-C", wt, "config", "--local", "--get-all", key)
		cmd.Env = testGitEnv()
		if out, _ := cmd.Output(); len(out) != 0 {
			t.Errorf("the lane's config has %s: %s", key, out)
		}
	}
	cmd := exec.Command("git", "-C", wt, "config", "--local", "--get-regexp", `^url\.`)
	cmd.Env = testGitEnv()
	if out, _ := cmd.Output(); len(out) != 0 {
		t.Errorf("the lane's config has a URL rewrite: %s", out)
	}
	filepath.Walk(LaneDir(state, "docs"), func(p string, fi os.FileInfo, err error) error {
		if err == nil && fi.Mode().IsRegular() {
			if b, _ := os.ReadFile(p); strings.Contains(string(b), "example-token") {
				t.Errorf("%s holds a value from the person's Git config", p)
			}
		}
		return nil
	})
}
