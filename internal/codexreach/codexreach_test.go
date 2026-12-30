package codexreach

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func codexAgent(workdir string, roots ...string) config.Agent {
	return config.Agent{Codex: &config.Codex{Workdir: workdir, Sandbox: config.CodexWorkspaceWrite, WritableRoots: roots}}
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Example", "-c", "user.email=example@example.com"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return string(out)
}

func reader(dir string) Reader {
	return func(args ...string) (string, error) {
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
		return string(out), err
	}
}

func TestRepositoryIsExposedOnlyWhereTheSandboxWritesItsGitFolder(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	at := func(name ...string) string { return filepath.Join(append([]string{root}, name...)...) }
	for _, dir := range []string{at("work", "repo", "docs"), at("elsewhere"), at("home")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	repo, linked := at("work", "repo"), at("elsewhere", "lane")
	gitIn(t, repo, "init", "-q")
	gitIn(t, repo, "commit", "-q", "--allow-empty", "-m", "example")
	gitIn(t, repo, "worktree", "add", "-q", "--detach", linked)
	link := at("link")
	if err := os.Symlink(at("work"), link); err != nil {
		link = at("work")
	}
	for name, tc := range map[string]struct {
		agent   config.Agent
		dir     string
		exposed bool
	}{
		"repository is the working folder":     {codexAgent(repo), repo, false},
		"working folder inside the repository": {codexAgent(filepath.Join(repo, "docs")), repo, false},
		"repository below the working folder":  {codexAgent(at("work")), repo, true},
		"below a linked working folder":        {codexAgent(link), repo, true},
		"below a writable root":                {codexAgent(at("elsewhere"), at("work")), repo, true},
		"below and also the top of one":        {codexAgent(repo, at("work")), repo, true},
		"elsewhere":                            {codexAgent(at("spare")), repo, false},
		"worktree of a repository below":       {codexAgent(at("work")), linked, true},
		"worktree below, repository elsewhere": {codexAgent(at("elsewhere")), linked, true},
		"worktree is the working folder":       {codexAgent(linked), linked, false},
		"no sandbox":                           {config.Agent{Codex: &config.Codex{Workdir: at("work"), Sandbox: "danger-full-access"}}, repo, false},
		"read-only sandbox":                    {config.Agent{Codex: &config.Codex{Workdir: at("work"), Sandbox: "read-only"}}, repo, false},
		"sandbox turned off by an argument":    {config.Agent{Codex: &config.Codex{Workdir: at("work"), ExtraArgs: []string{"--yolo"}}}, repo, false},
		"sandbox not set":                      {config.Agent{Codex: &config.Codex{Workdir: at("work")}}, repo, true},
		"folder added by an argument":          {config.Agent{Codex: &config.Codex{Workdir: at("spare"), Sandbox: config.CodexWorkspaceWrite, ExtraArgs: []string{"--add-dir", "../work"}}}, repo, true},
		"not Codex":                            {config.Agent{Claude: &config.Claude{Workdir: at("work")}}, repo, false},
	} {
		err := Of(tc.agent).Repository(tc.dir, reader(tc.dir))
		var e *Exposure
		if errors.As(err, &e) != tc.exposed || !tc.exposed && err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestSettingsFilesInTheSandboxsFoldersAreFound(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, repo := filepath.Join(root, "home"), filepath.Join(root, "home", "repo")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	gitIn(t, repo, "init", "-q")
	gitIn(t, repo, "commit", "-q", "--allow-empty", "-m", "example")
	atTop := Of(codexAgent(repo))
	if err := atTop.Repository(repo, reader(repo)); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "config", "include.path", "../project.gitconfig")
	var e *Exposure
	if err := atTop.Repository(repo, reader(repo)); !errors.As(err, &e) || !e.Settings || e.Path != filepath.Join(repo, "project.gitconfig") {
		t.Fatalf("an included settings file in the working folder: %v", err)
	}
	if err := atTop.PersonalSettings(repo, reader(repo)); err != nil {
		t.Fatalf("the person's own settings: %v", err)
	}
	if err := Of(codexAgent(home)).PersonalSettings(repo, reader(repo)); !errors.As(err, &e) || e.Path != filepath.Join(home, ".gitconfig") {
		t.Fatalf("the home folder is writable: %v", err)
	}
	if err := Of(codexAgent(repo)).Repository(filepath.Join(root, "missing"), reader(filepath.Join(root, "missing"))); err == nil || errors.As(err, &e) {
		t.Fatalf("an unreadable repository: %v", err)
	}
}

func TestArgumentsNameTheirFoldersAndSandbox(t *testing.T) {
	for _, tc := range []struct {
		args    []string
		sandbox string
		folders []string
		want    string
	}{
		{[]string{"-c", `sandbox_workspace_write.writable_roots=['/a', "/b"]`}, "read-only", []string{"/a", "/b"}, "read-only"},
		{[]string{"--config=sandbox_workspace_write={writable_roots=['/a']}"}, "", []string{"/a"}, ""},
		{[]string{"--sandbox", "read-only"}, "", nil, "read-only"},
		{[]string{"-s", "workspace-write", "--add-dir", "/a"}, "read-only", []string{"/a"}, "workspace-write"},
		{[]string{"-c", "sandbox_mode=workspace-write"}, "read-only", nil, "workspace-write"},
		{[]string{"-csandbox_mode=workspace-write", "-C/a", "-C=/b"}, "read-only", []string{"/a", "/b"}, "workspace-write"},
		{[]string{"-sread-only", `-csandbox_workspace_write.writable_roots=["/a"]`}, "", []string{"/a"}, "read-only"},
	} {
		if folders, sandbox := Arguments(tc.args, tc.sandbox); !slices.Equal(folders, tc.folders) || sandbox != tc.want {
			t.Errorf("%q: %v, %q", tc.args, folders, sandbox)
		}
	}
}
