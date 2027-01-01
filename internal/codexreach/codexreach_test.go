package codexreach

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
		"below and also the top of one":        {codexAgent(repo, at("work")), repo, false},
		"top of one, its Git folder another":   {codexAgent(repo, filepath.Join(repo, ".git")), repo, true},
		"top of one, second one below":         {codexAgent(at("elsewhere", "lane"), at("work")), repo, true},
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
		args       []string
		configured string
		folders    []string
		widest     string
		workspace  bool
	}{
		{nil, "", nil, "", true},
		{nil, "workspace-write", nil, "workspace-write", true},
		{nil, "danger-full-access", nil, "danger-full-access", false},
		{[]string{"-c", `sandbox_workspace_write.writable_roots=['/a', "/b"]`}, "read-only", []string{"/a", "/b"}, "read-only", false},
		{[]string{"--config=sandbox_workspace_write={writable_roots=['/a']}"}, "", []string{"/a"}, "", true},
		{[]string{"--sandbox", "read-only"}, "", nil, "read-only", false},
		{[]string{"-s", "workspace-write", "--add-dir", "/a"}, "read-only", []string{"/a"}, "workspace-write", true},
		{[]string{"-c", "sandbox_mode=workspace-write"}, "read-only", nil, "workspace-write", true},
		{[]string{"-csandbox_mode=workspace-write", "-C/a", "-C=/b"}, "read-only", []string{"/a", "/b"}, "workspace-write", true},
		{[]string{"-sread-only", `-csandbox_workspace_write.writable_roots=["/a"]`}, "", []string{"/a"}, "read-only", false},
		{[]string{"-s", "read-only", "--approve-for-me"}, "", nil, "workspace-write", true},
		{[]string{"-s", "danger-full-access", "-c", "sandbox_mode=workspace-write"}, "", nil, "danger-full-access", true},
		{[]string{"--yolo"}, "workspace-write", nil, "--yolo", false},
		{[]string{"-s", "danger-full-access", "--yolo"}, "workspace-write", nil, "danger-full-access", false},
		{[]string{"-c", "sandbox_mode=read-only"}, "workspace-write", nil, "workspace-write", true},
		{[]string{"-c", `sandbox_mode="read-only"`, "-C", "/a"}, "", []string{"/a"}, "read-only", false},
	} {
		if got := Arguments(tc.args, tc.configured); !slices.Equal(got.Folders, tc.folders) || got.Widest != tc.widest || got.MayBeWorkspace != tc.workspace {
			t.Errorf("%q with %q: %+v", tc.args, tc.configured, got)
		}
	}
}

func TestTemporaryFoldersCountOnlyForASandboxThatWritesThem(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := func(name ...string) string { return filepath.Join(append([]string{root}, name...)...) }
	for _, dir := range []string{at("work"), at("temporary", "example-app", ".git"), at("shared")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, at("temporary"))
	}
	shared := SharedTemporaryFolder
	SharedTemporaryFolder = at("shared")
	t.Cleanup(func() { SharedTemporaryFolder = shared })
	lane := Set{}
	lane.AddThread(at("work"))
	for name, tc := range map[string]struct {
		set  Set
		want bool
	}{
		"workspace-write": {Of(codexAgent(at("work"))), true},
		"not set":         {Of(config.Agent{Codex: &config.Codex{Workdir: at("work")}}), true},
		"a thread's own":  {lane, true},
		"read-only":       {Of(config.Agent{Codex: &config.Codex{Workdir: at("work"), Sandbox: "read-only"}}), false},
		"no sandbox":      {Of(config.Agent{Codex: &config.Codex{Workdir: at("work"), Sandbox: "danger-full-access"}}), false},
		"another agent":   {Of(config.Agent{Claude: &config.Claude{Workdir: at("work")}}), false},
	} {
		counted := tc.set.WithTemporaryFolders()
		if root, held := counted.Holding(at("temporary", "tool")); held != tc.want || held && root != at("temporary") {
			t.Errorf("%s: the temporary folder: %q, %v", name, root, held)
		}
		if _, held := counted.Holding(at("shared", "tool")); held != (tc.want && runtime.GOOS != "windows") {
			t.Errorf("%s: the shared temporary folder: %v", name, held)
		}
		if _, held := tc.set.Holding(at("temporary", "tool")); held {
			t.Errorf("%s: counted without being asked for", name)
		}
	}
	project := at("temporary", "example-app")
	if _, held := Of(codexAgent(project)).WithTemporaryFolders().Holding(filepath.Join(project, ".git", "config")); held {
		t.Error("the working folder's own Git folder counts as writable")
	}
}

func TestTemporaryFoldersAreTheOnesEachRouteUses(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := func(name string) string { return filepath.Join(root, name) }
	for _, name := range []string{"work", "inherited", "first", "second"} {
		if err := os.Mkdir(at(name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, at("inherited"))
	}
	shared := SharedTemporaryFolder
	SharedTemporaryFolder = at("shared")
	t.Cleanup(func() { SharedTemporaryFolder = shared })
	route := func(temporary string) config.Agent {
		a := codexAgent(at("work"))
		if temporary != "" {
			a.Codex.Env = map[string]string{"TMPDIR": temporary, "TMP": temporary, "TEMP": temporary}
		}
		return a
	}
	readOnly := route(at("second"))
	readOnly.Codex.Sandbox = "read-only"
	for name, tc := range map[string]struct {
		agents []config.Agent
		held   []string
	}{
		"inherited":               {[]config.Agent{route("")}, []string{"inherited"}},
		"its own":                 {[]config.Agent{route(at("first"))}, []string{"first"}},
		"a fallback with its own": {[]config.Agent{route(""), route(at("second"))}, []string{"inherited", "second"}},
		"each with its own":       {[]config.Agent{route(at("first")), route(at("second"))}, []string{"first", "second"}},
		"a read-only fallback":    {[]config.Agent{route(at("first")), readOnly}, []string{"first"}},
	} {
		set := Of(tc.agents...).WithTemporaryFolders()
		for _, folder := range []string{"inherited", "first", "second"} {
			if _, held := set.Holding(filepath.Join(at(folder), "tool")); held != slices.Contains(tc.held, folder) {
				t.Errorf("%s: %s counts: %v", name, folder, held)
			}
		}
	}
	empty := route(at("first"))
	empty.Codex.Env = map[string]string{"TMPDIR": ""}
	if _, held := Of(empty).WithTemporaryFolders().Holding(filepath.Join(at("inherited"), "tool")); held != (runtime.GOOS == "windows") {
		t.Errorf("an empty value: the inherited folder counts: %v", held)
	}
}

func TestLinksOnTheWayToAPathCount(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := func(parts ...string) string { return filepath.Join(append([]string{root}, parts...)...) }
	for _, dir := range []string{at("work", "tools"), at("outside", "tools")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{at("work", "out"): at("outside", "tools"), at("outside", "in"): at("work", "tools"), at("alias"): at("work"), at("other"): at("outside")} {
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("links are not available: %v", err)
		}
	}
	set := Of(codexAgent(at("work")))
	for path, want := range map[string]bool{
		at("work", "out", "tool"):           true,
		at("outside", "in", "tool"):         true,
		at("alias", "out", "tool"):          true,
		at("alias", "tools", "new", "tool"): true,
		at("outside", "tools", "tool"):      false,
		at("other", "tools", "tool"):        false,
	} {
		if folder, held := set.Holding(path); held != want || held && folder != at("work") {
			t.Errorf("%s: %q, %v", path, folder, held)
		}
	}
	if runtime.GOOS == "darwin" {
		set := Of(codexAgent(at("work"))).WithTemporaryFolders()
		for _, path := range []string{"/tmp/example-missing/tool", "/private/tmp/example-missing/tool"} {
			if folder, held := set.Holding(path); !held || folder != "/private/tmp" {
				t.Errorf("%s: %q, %v", path, folder, held)
			}
		}
	}
}

func TestOnlyFoldersAssumedForThreadsAreNoted(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, root)
	}
	work := filepath.Join(root, "work")
	threads := Set{}
	threads.AddThread(work)
	both := Of(codexAgent(work))
	both.AddThread(work)
	for name, tc := range map[string]struct {
		set   Set
		noted bool
	}{"a thread": {threads, true}, "a route and a thread": {both, false}, "a route": {Of(codexAgent(work)), false}} {
		set := tc.set.WithTemporaryFolders()
		folder, held := set.Holding(filepath.Join(root, "tool"))
		if !held || (set.Note(folder) != "") != tc.noted {
			t.Errorf("%s: %q, %v, %q", name, folder, held, set.Note(folder))
		}
		if set.Note(work) != "" {
			t.Errorf("%s: the thread's own folder is noted", name)
		}
	}
}
