//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
)

func gitForServicePath(t *testing.T, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + filepath.Join(t.TempDir(), "no-hooks")}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Example", "GIT_AUTHOR_EMAIL=example@example.com", "GIT_COMMITTER_NAME=Example", "GIT_COMMITTER_EMAIL=example@example.com", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

func newServicePathFixture(t *testing.T, systemd bool) (*serviceFixture, string) {
	t.Helper()
	var f *serviceFixture
	if systemd {
		f, _ = newSystemdFixture(t)
	} else {
		f = newServiceFixture(t)
	}
	project := filepath.Join(f.f.dir, "example-project")
	gitForServicePath(t, "init", "-q", project)
	raw, err := os.ReadFile(f.f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, f.f.cfg, strings.Replace(string(raw), "\nloop:\n", "\nloop:\n  progress: {repositories: ["+project+"]}\n", 1), 0o600)
	cfg, err := config.Load(f.f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Loop.Progress.Repositories) != 1 {
		t.Fatalf("project not configured: %+v", cfg.Loop.Progress)
	}
	return f, project
}

func TestServiceInstallRefusesPathEntriesInsideTheProject(t *testing.T) {
	for _, systemd := range []bool{false, true} {
		name := "launchd"
		if systemd {
			name = "systemd"
		}
		t.Run(name, func(t *testing.T) {
			f, project := newServicePathFixture(t, systemd)
			inside := filepath.Join(project, "bin")
			for _, tc := range []struct{ entry, want string }{
				{inside, `PATH entry "` + inside + `" is inside`},
				{"tools/bin", `PATH entry "tools/bin" is not an absolute path`},
				{"", "PATH has an empty entry"},
			} {
				f.host.searchPath = strings.Join([]string{"/usr/bin", tc.entry, "/bin"}, string(os.PathListSeparator))
				for _, args := range [][]string{{"--json"}, {"--json", "--dry-run"}} {
					code, out, errs := f.call(t, "install", args...)
					if code != exitFailed || !strings.Contains(errs, tc.want) || !strings.Contains(errs, servicePathFix) {
						t.Fatalf("%q %v: %d %s %s", tc.entry, args, code, out, errs)
					}
					var refusal servicePathRefusal
					if err := json.Unmarshal([]byte(out), &refusal); err != nil || refusal.Outcome != "refused" || refusal.Reason != servicePathReason || !strings.Contains(refusal.Message, tc.want) {
						t.Fatalf("report: %v %s", err, out)
					}
				}
				if _, exists, err := readServicePlan(f.host, f.cfg.Loop.StateDir); exists || err != nil {
					t.Fatalf("a refused install left a record: %v %v", exists, err)
				}
			}
			f.host.searchPath = "/usr/bin:/bin"
			f.installed(t)
		})
	}
}

func TestServiceInstallRefusalGivesACommandThatWorks(t *testing.T) {
	f, project := newServicePathFixture(t, false)
	kept := filepath.Join(f.f.dir, "it's a folder")
	if err := os.Mkdir(kept, 0o700); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(f.f.dir, "example looptender")
	write(t, program, "#!/bin/sh\nprintf '%s\\n' \"$PATH\" \"$@\"\n", 0o700)
	f.host.executable = program
	f.host.searchPath = strings.Join([]string{filepath.Join(project, "bin"), kept, "", "/usr/bin", "tools", "/bin"}, ":")
	code, _, errs := f.call(t, "install", "--json", "--max-starts", "3", "--start-window", "10m")
	_, command, found := strings.Cut(errs, servicePathFix+": ")
	if code != exitFailed || !found {
		t.Fatalf("%d %s", code, errs)
	}
	out, err := exec.Command("/bin/sh", "-c", command).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s\n%s", err, out, command)
	}
	want := []string{kept + ":/usr/bin:/bin", "service", "install", "-c", f.f.cfg, "--max-starts", "3", "--start-window", "10m"}
	got := strings.Split(strings.TrimSpace(string(out)), "\n")
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	f.host.searchPath = got[0]
	f.installed(t)
}

func TestServiceInstallRefusesAnExecutableInsideTheProject(t *testing.T) {
	f, project := newServicePathFixture(t, false)
	built := filepath.Join(project, "bin", "looptender")
	if err := os.MkdirAll(filepath.Dir(built), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, built, "#!/bin/sh\nexit 0\n", 0o700)
	link := filepath.Join(f.f.dir, "linked-looptender")
	if err := os.Symlink(built, link); err != nil {
		t.Fatal(err)
	}
	for _, executable := range []string{built, link} {
		f.host.executable = executable
		code, _, errs := f.call(t, "install")
		if code != exitFailed || !strings.Contains(errs, `the looptender executable "`+executable+`" is inside`) || !strings.Contains(errs, "1. Install a looptender release in a folder the loop's agent does not write, as ~/.local/bin/looptender. 2. Run the command below with that copy. Then run: ~/.local/bin/looptender service install -c "+f.f.cfg) || len(f.manager.calls) != 0 {
			t.Fatalf("%s: %d %s %v", executable, code, errs, f.manager.calls)
		}
	}
}

func TestServiceInstallRefusalKeepsAnInstalledService(t *testing.T) {
	f, project := newServicePathFixture(t, false)
	f.installed(t)
	before := f.plan(t)
	f.host.searchPath = filepath.Join(project, "bin")
	code, _, errs := f.call(t, "install")
	if code != exitFailed || !strings.Contains(errs, "installed already and was kept") || !strings.Contains(errs, " service remove -c ") || !strings.Contains(errs, " && PATH=") || strings.Contains(errs, "already recorded") {
		t.Fatalf("%d %s", code, errs)
	}
	if after := f.plan(t); after != before || !f.manager.loaded {
		t.Fatalf("the installed service changed: %+v", after)
	}
	record := filepath.Join(f.cfg.Loop.StateDir, f.host.recordName())
	write(t, record, "{}", 0o600)
	if code, _, errs := f.call(t, "install"); code != exitFailed || strings.Contains(errs, "installed already") || !strings.Contains(errs, "refused, nothing changed") {
		t.Fatalf("a record that cannot be read: %d %s", code, errs)
	}
}

func TestServiceInstallRefusesAProgramLinkedIntoTheProject(t *testing.T) {
	f, project := newServicePathFixture(t, false)
	folder := func(name string, programs ...string) string {
		dir := filepath.Join(f.f.dir, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, p := range programs {
			write(t, filepath.Join(dir, p), "#!/bin/sh\nexit 0\n", 0o700)
		}
		return dir
	}
	clean, linked := folder("clean", "git", "bb"), folder("linked", "other-tool")
	target := filepath.Join(project, "tools", "git")
	link := filepath.Join(linked, "git")
	for _, tc := range []struct {
		name, path, want, fixed, missing string
		exists                           bool
	}{
		{"another copy", linked + ":" + clean, link, clean + ":" + linked, "", true},
		{"no other copy", linked, link, "/usr/bin:/bin:/usr/sbin:/sbin", "", true},
		{"target not there yet", linked + ":" + clean, link, clean + ":" + linked, "", false},
		{"found first elsewhere", clean + ":" + linked, "", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_ = os.Remove(link)
			_ = os.RemoveAll(filepath.Dir(target))
			if tc.exists {
				if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
					t.Fatal(err)
				}
				write(t, target, "#!/bin/sh\nexit 0\n", 0o700)
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			f.host.searchPath = tc.path
			code, _, errs := f.call(t, "install", "--dry-run")
			if tc.want == "" {
				if code != exitOK {
					t.Fatalf("%d %s", code, errs)
				}
				return
			}
			if code != exitFailed || !strings.Contains(errs, `the program git is the link "`+link+`", which leads into`) || !strings.Contains(errs, tc.missing) || !strings.Contains(errs, "PATH="+shellQuote(tc.fixed)+" ") {
				t.Fatalf("%d %s", code, errs)
			}
			f.host.searchPath = tc.fixed
			if code, _, errs := f.call(t, "install", "--dry-run"); code != exitOK {
				t.Fatalf("suggested PATH: %d %s", code, errs)
			}
		})
	}
}

func TestServiceProgramsCoverTheLoopsCommands(t *testing.T) {
	route := func(a config.Agent) config.Candidate { return config.Candidate{Agent: a} }
	cfg := &config.Config{
		Loop: config.Loop{Agent: config.Agent{BB: &config.BB{CLI: "bb-example"}}, Yield: &config.Yield{BusyCommand: []string{"busy-example"}}},
		FallbackSet: &config.Fallbacks{Candidates: []config.Candidate{
			route(config.Agent{Claude: &config.Claude{CLI: "claude-example"}}),
			route(config.Agent{Codex: &config.Codex{CLI: "codex-example"}}),
			route(config.Agent{Cursor: &config.Cursor{CLI: "grok-example"}}),
			route(config.Agent{Antigravity: &config.Antigravity{CLI: "agy-example"}}),
			route(config.Agent{ACP: &config.ACPConfig{Command: []string{"acp-example", "serve"}}}),
			route(config.Agent{Process: &config.Process{StatusCommand: []string{"status-example"}, ResumeCommand: []string{"/opt/example/resume"}}}),
		}},
	}
	got := servicePrograms(cfg)
	for _, name := range []string{"git", "gh", "bb-example", "busy-example", "claude-example", "codex-example", "grok-example", "agy-example", "acp-example", "status-example"} {
		if !slices.Contains(got, name) {
			t.Errorf("%s is not checked: %v", name, got)
		}
	}
	if slices.Contains(got, "serve") || slices.Contains(got, "/opt/example/resume") {
		t.Errorf("arguments and full paths are not looked up on PATH: %v", got)
	}
}

func TestServiceInstallAndDoctorWarnWhenNoProjectFolderIsNamed(t *testing.T) {
	f := newServiceFixture(t)
	raw, err := os.ReadFile(f.f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(f.f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if agentWritableFolders(cfg).project {
		t.Skipf("the fixture names a project folder: %s", raw)
	}
	code, _, errs := f.call(t, "install")
	if code != exitOK || !strings.Contains(errs, serviceNoProject) || !strings.Contains(errs, serviceNoProjectFix) {
		t.Fatalf("%d %s", code, errs)
	}
	old := doctorServiceHostFn
	t.Cleanup(func() { doctorServiceHostFn = old })
	doctorServiceHostFn = func() serviceHost { return f.host }
	var r doctorReport
	doctorServicePath(&r, cfg)
	if len(r.Checks) != 1 || r.Checks[0].Status != "warning" || !strings.Contains(r.Checks[0].Message, serviceNoProject) || r.Checks[0].Fix != serviceNoProjectFix {
		t.Fatalf("doctor: %+v", r.Checks)
	}
	named, _ := newServicePathFixture(t, false)
	if code, _, errs := named.call(t, "install"); code != exitOK || strings.Contains(errs, serviceNoProject) {
		t.Fatalf("a loop that names its project was warned: %d %s", code, errs)
	}
}

func TestServicePathCheckFollowsLinksAndCheckouts(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := func(parts ...string) string { return filepath.Join(append([]string{root}, parts...)...) }
	project, state := at("project"), at("state")
	gitForServicePath(t, "init", "-q", project)
	gitForServicePath(t, "-C", project, "commit", "--allow-empty", "-q", "-m", "test: initialize fictional project")
	gitForServicePath(t, "-C", project, "worktree", "add", "-q", "--detach", at("second-checkout"))
	gitForServicePath(t, "init", "-q", at("other-project"))
	for _, dir := range []string{at("tools"), at("extra"), at("project-tools"), at("other-project", "bin")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{
		at("into"):            at("project", "bin"),
		at("project", "out"):  at("tools"),
		at("through"):         at("project", "out"),
		at("outside"):         at("tools"),
		at("circle"):          at("circle"),
		at("project-by-link"): project,
	} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &config.Config{Loop: config.Loop{StateDir: state, Agent: config.Agent{Adapter: "claude", Claude: &config.Claude{Workdir: at("project-by-link"), ExtraArgs: []string{"--add-dir", at("extra")}}}}}
	folders := agentWritableFolders(cfg)
	for path, refused := range map[string]bool{
		project:                         true,
		at("project", "missing", "bin"): true,
		at("project-by-link", "bin"):    true,
		root + "/tools/../project/bin":  true,
		at("into"):                      true,
		at("through"):                   true,
		at("project", "out"):            true,
		at("second-checkout", "bin"):    true,
		at("extra", "bin"):              true,
		filepath.Join(nativelane.Dir(state), "example-lane", "worktree", "bin"): true,
		at("tools"):                false,
		at("outside"):              false,
		at("circle"):               false,
		at("project-tools"):        false,
		at("other-project", "bin"): false,
		"/usr/bin":                 false,
	} {
		if got := folders.check(path, "").any(); got != refused {
			t.Errorf("%s: refused %v, want %v", path, got, refused)
		}
	}
}

func TestServicePathFixStaysOutsideAHomeFolderProject(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	cfg := &config.Config{Loop: config.Loop{StateDir: filepath.Join(home, "state"), Agent: config.Agent{Claude: &config.Claude{CLI: "example-agent", Workdir: home}}}}
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(bin, "example-agent"), "#!/bin/sh\nexit 0\n", 0o700)
	folders := agentWritableFolders(cfg)
	p := folders.check(bin, filepath.Join(bin, "looptender"))
	if text := p.text("service", "install"); strings.Contains(text, "~/") || !strings.Contains(text, "/usr/local/bin/looptender service install") || !strings.Contains(text, "no longer finds example-agent") {
		t.Fatal(text)
	}
	if again := folders.check(strings.Join(p.kept, ":"), p.installed); again.any() {
		t.Fatalf("the suggested command is refused: %s", again.found())
	}
	cfg.Loop.Agent.Claude.Workdir = "/"
	if text := agentWritableFolders(cfg).check("/usr/bin", "/usr/bin/true").text("service", "install"); !strings.Contains(text, serviceNoFolderFix) || strings.Contains(text, "PATH=") {
		t.Fatal(text)
	}
}

func TestARelativeWorkingFolderIsNotACheckedProject(t *testing.T) {
	cfg := &config.Config{Loop: config.Loop{StateDir: t.TempDir(), Agent: config.Agent{Claude: &config.Claude{Workdir: "example-project"}}}}
	if agentWritableFolders(cfg).project {
		t.Fatal("a folder that was not checked counts as the project")
	}
}

func TestAgentArgumentsNameTheirFolders(t *testing.T) {
	if got := claudeArgFolders([]string{"-c", "--add-dir", "/a", "/b", "--verbose", "--add-dir=/c"}); !slices.Equal(got, []string{"/a", "/b", "/c"}) {
		t.Errorf("claude: %v", got)
	}
	for _, tc := range []struct {
		args    []string
		sandbox string
		folders []string
		want    string
	}{
		{[]string{"-c", `sandbox_workspace_write.writable_roots=['/a', "/b"]`}, "read-only", []string{"/a", "/b"}, "read-only"},
		{[]string{"--config=sandbox_workspace_write={writable_roots=['/a']}"}, "", []string{"/a"}, ""},
		{[]string{"--sandbox", "read-only"}, "", nil, "read-only"},
		{[]string{"-c", "sandbox_mode=read-only"}, "workspace-write", nil, "workspace-write"},
		{[]string{"-s", "read-only", "--approve-for-me"}, "", nil, "workspace-write"},
		{[]string{"-s", "workspace-write", "--add-dir", "/a"}, "read-only", []string{"/a"}, "workspace-write"},
		{[]string{"-c", "sandbox_mode=workspace-write"}, "read-only", nil, "workspace-write"},
		{[]string{"-csandbox_mode=workspace-write", "-C/a", "-C=/b"}, "read-only", []string{"/a", "/b"}, "workspace-write"},
		{[]string{"-sread-only", `-csandbox_workspace_write.writable_roots=["/a"]`}, "", []string{"/a"}, "read-only"},
		{[]string{"-c", `sandbox_mode="read-only"`, "-C", "/a"}, "", []string{"/a"}, "read-only"},
	} {
		folders, sandbox := codexArgFolders(tc.args, tc.sandbox)
		if !slices.Equal(folders, tc.folders) || sandbox != tc.want {
			t.Errorf("%v: %v %q", tc.args, folders, sandbox)
		}
	}
}

func TestServicePathCheckIgnoresCaseForAFolderNotThereYet(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("file names differ by case here")
	}
	root := t.TempDir()
	cfg := &config.Config{Loop: config.Loop{StateDir: filepath.Join(root, "state"), Agent: config.Agent{Claude: &config.Claude{Workdir: filepath.Join(root, "Project")}}}}
	if !agentWritableFolders(cfg).check(filepath.Join(root, "project", "bin"), "").any() {
		t.Fatal("another spelling of the folder was accepted")
	}
}

func TestAgentWritableFoldersCoverEveryRoute(t *testing.T) {
	root := t.TempDir()
	at := func(name string) string { return filepath.Join(root, name) }
	route := func(a config.Agent) config.Candidate { return config.Candidate{Agent: a} }
	cfg := &config.Config{
		Loop: config.Loop{StateDir: at("state"), Agent: config.Agent{Codex: &config.Codex{Workdir: at("codex"), Sandbox: "read-only", WritableRoots: []string{at("codex-root")},
			ExtraArgs: []string{"--add-dir=" + at("codex-joined"), "-c", `sandbox_workspace_write.writable_roots=["` + at("codex-setting") + `"]`}}}},
		FallbackSet: &config.Fallbacks{Candidates: []config.Candidate{
			route(config.Agent{Claude: &config.Claude{Workdir: at("claude"), ExtraArgs: []string{"--add-dir", at("claude-one"), at("claude-two"), "--verbose"}}}),
			route(config.Agent{Cursor: &config.Cursor{Workdir: at("cursor")}}),
			route(config.Agent{Antigravity: &config.Antigravity{Workdir: at("antigravity"), AddDirs: []string{at("antigravity-extra")}}}),
			route(config.Agent{ACP: &config.ACPConfig{Workdir: at("acp")}}),
			route(config.Agent{Custom: &config.Custom{Workdir: at("custom")}}),
		}},
	}
	folders := agentWritableFolders(cfg)
	for _, name := range []string{"codex", "codex-root", "codex-joined", "codex-setting", "claude", "claude-one", "claude-two", "cursor", "antigravity", "antigravity-extra", "acp", "custom"} {
		if !folders.check(at(name), "").any() {
			t.Errorf("%s was not covered", name)
		}
	}
	if folders.check(at("elsewhere"), "").any() {
		t.Error("an unrelated folder was refused")
	}
	cfg.Loop.Agent.Codex.Sandbox = config.CodexWorkspaceWrite
	if !agentWritableFolders(cfg).check(at("elsewhere"), "").any() {
		t.Error("the temporary folder a Codex workspace-write route may write was not covered")
	}
}

func TestDoctorReportsAnInstalledServicePathInsideTheProject(t *testing.T) {
	f, project := newServicePathFixture(t, false)
	old := doctorServiceHostFn
	t.Cleanup(func() { doctorServiceHostFn = old })
	doctorServiceHostFn = func() serviceHost { return f.host }
	check := func() *doctorCheck {
		t.Helper()
		var out, errs bytes.Buffer
		doctor(env{context.Background(), &out, &errs}, []string{"-c", f.f.cfg, "--offline", "--json"}, doctorExec)
		var r doctorReport
		if err := json.Unmarshal(out.Bytes(), &r); err != nil {
			t.Fatalf("%v: %s", err, errs.String())
		}
		for i := range r.Checks {
			if r.Checks[i].ID == "service.search_path" {
				return &r.Checks[i]
			}
		}
		return nil
	}
	if c := check(); c != nil {
		t.Fatalf("reported without an installed service: %+v", c)
	}
	f.installed(t)
	if c := check(); c == nil || c.Status != "ok" {
		t.Fatalf("clean service: %+v", c)
	}
	plan := f.plan(t)
	inside := filepath.Join(project, "bin")
	plan.SearchPath = inside + ":/usr/bin:tools"
	record, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(plan.StateDir, f.host.recordName()), string(record), 0o600)
	c := check()
	if c == nil || c.Status != "warning" || !strings.Contains(c.Message, inside) || !strings.Contains(c.Message, `"tools" is not an absolute path`) || !strings.Contains(c.Fix, "PATH=/usr/bin "+plan.Executable+" service remove -c "+plan.Config+" && PATH=/usr/bin "+plan.Executable+" service install -c "+plan.Config) {
		t.Fatalf("recorded entries: %+v", c)
	}
}

func TestBackgroundStartHandedToTheServiceManagerRefusesAPathInsideTheProject(t *testing.T) {
	project := t.TempDir()
	t.Setenv(backgroundLaunchEnv, "")
	t.Setenv("PATH", filepath.Join(project, "bin")+":/usr/bin:/bin")
	oldLook, oldDetached := launchLookPath, startDetached
	t.Cleanup(func() { launchLookPath, startDetached = oldLook, oldDetached })
	calls := 0
	manager := filepath.Join(t.TempDir(), "manager")
	ran := manager + ".ran"
	write(t, manager, "#!/bin/sh\ntouch '"+ran+"'\nexit 1\n", 0o700)
	launchLookPath = func(string) (string, error) { return manager, nil }
	startDetached = func(env, string, string, bool) int { calls++; return exitOK }
	cfg := &config.Config{Loop: config.Loop{Name: "example-loop", StateDir: t.TempDir(), Progress: config.Progress{Repositories: []string{project}}}}
	for _, studio := range []bool{true, false} {
		ctx := context.Background()
		if studio {
			ctx = withStudioCoordinatorLaunch(ctx)
		} else {
			t.Setenv("BB_THREAD_ID", "thr_example")
		}
		var out, errs bytes.Buffer
		code := startViaService(env{ctx, &out, &errs}, "/usr/bin/true", filepath.Join(t.TempDir(), "looptender.yaml"), cfg, false)
		if code != exitFailed || calls != 0 || !strings.Contains(errs.String(), filepath.Join(project, "bin")) || !strings.Contains(errs.String(), "PATH='/usr/bin:/bin' /usr/bin/true start --background -c ") {
			t.Fatalf("studio %v: %d, %d calls, %s", studio, code, calls, errs.String())
		}
	}
	if _, err := os.Stat(ran); err == nil {
		t.Fatal("the service manager was called")
	}
	t.Setenv("PATH", "/usr/bin:/bin")
	var warned bytes.Buffer
	unnamed := &config.Config{Loop: config.Loop{Name: "example-loop", StateDir: t.TempDir()}}
	startViaService(env{context.Background(), &bytes.Buffer{}, &warned}, "/usr/bin/true", filepath.Join(t.TempDir(), "looptender.yaml"), unnamed, false)
	if !strings.Contains(warned.String(), serviceNoProject) {
		t.Fatalf("no warning without a project folder: %s", warned.String())
	}
	_ = os.Remove(ran)
	calls = 0
	t.Setenv("PATH", filepath.Join(project, "bin")+":/usr/bin:/bin")
	launchLookPath = func(string) (string, error) { return "", errors.New("not found") }
	var out, errs bytes.Buffer
	if code := startViaService(env{context.Background(), &out, &errs}, "/usr/bin/true", filepath.Join(t.TempDir(), "looptender.yaml"), cfg, false); code != exitOK || calls != 1 {
		t.Fatalf("without a service manager: %d, %d calls, %s", code, calls, errs.String())
	}
}

func TestStudioCoordinatorReviewRefusesAPathInsideTheProject(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	inside := filepath.Join(x.project, "bin")
	t.Setenv("PATH", os.Getenv("PATH")+string(os.PathListSeparator)+inside)
	rep := x.prepare(t, x.request())
	if rep.Preview != nil || rep.Result == nil || !strings.Contains(rep.Result.Text, inside) || !strings.Contains(rep.Result.Text, " studio") || strings.Count(rep.Result.Text, inside) != 1 {
		t.Fatalf("prepare: %+v %+v", rep.Preview, rep.Result)
	}
	if len(x.starts) != 0 || len(x.launches(t).Entries) != 0 {
		t.Fatal("a refused review started or counted a launch")
	}
}

func TestStudioCoordinatorReviewRefusesAProgramInTheProject(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	inside, linked := filepath.Join(x.project, "bin"), filepath.Join(x.root, "linked")
	for _, dir := range []string{inside, linked} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(inside, "claude"), "#!/bin/sh\nexit 0\n", 0o700)
	if err := os.Symlink(filepath.Join(inside, "claude"), filepath.Join(linked, "claude")); err != nil {
		t.Fatal(err)
	}
	look := studioCoordinatorLookPath
	for _, dir := range []string{inside, linked} {
		studioCoordinatorLookPath = func(name string) (string, error) {
			if name == "claude" {
				return filepath.Join(dir, name), nil
			}
			return look(name)
		}
		rep := x.prepare(t, x.request())
		if rep.Preview != nil || rep.Result == nil || !strings.Contains(rep.Result.Text, "the configured program \""+filepath.Join(dir, "claude")+"\" is inside") || strings.Contains(rep.Result.Text, "Set loop.") {
			t.Fatalf("%s: %+v %+v", dir, rep.Preview, rep.Result)
		}
	}
	if len(x.starts) != 0 || len(x.launches(t).Entries) != 0 {
		t.Fatal("a refused review started or counted a launch")
	}
}

func TestAProgramNamedInTheConfigurationIsChecked(t *testing.T) {
	f, project := newServicePathFixture(t, false)
	folder := func(dir string) string {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	inside, clean, linked := folder(filepath.Join(project, "bin")), folder(filepath.Join(f.f.dir, "clean")), folder(filepath.Join(f.f.dir, "linked"))
	for _, name := range []string{"bb", "claude"} {
		write(t, filepath.Join(inside, name), "#!/bin/sh\nexit 0\n", 0o700)
		write(t, filepath.Join(clean, name), "#!/bin/sh\nexit 0\n", 0o700)
		if err := os.Symlink(filepath.Join(inside, name), filepath.Join(linked, name)); err != nil {
			t.Fatal(err)
		}
	}
	base := "version: 1\nloop:\n  name: example-loop\n  prompt: Continue.\n  state_dir: " + f.cfg.Loop.StateDir + "\n  progress: {repositories: [" + project + "]}\n"
	routes := map[string]func(cli string) string{
		"bb": func(cli string) string {
			return "  adapter: bb\n  provider: claude-code\n  bb: {thread: thr_example, cli: " + cli + "}\n"
		},
		"claude": func(cli string) string {
			return "  adapter: claude\n  claude: {workdir: " + project + ", cli: " + cli + "}\n"
		},
	}
	cleanPath := clean + ":/usr/bin:/bin"
	t.Setenv("PATH", cleanPath)
	f.host.searchPath = cleanPath
	for name, route := range routes {
		for _, bad := range []string{filepath.Join(inside, name), filepath.Join(linked, name)} {
			write(t, f.f.cfg, base+route(bad), 0o600)
			cfg, err := config.Load(f.f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			fix := "Set loop." + name + ".cli to \"" + filepath.Join(clean, name) + "\"."
			code, _, errs := f.call(t, "install")
			if code != exitFailed || !strings.Contains(errs, "the configured program \""+bad+"\" is inside") || !strings.Contains(errs, fix) || len(f.manager.calls) != 0 {
				t.Fatalf("%s: %d %s", bad, code, errs)
			}
			if err := launchPathError(agentWritableFolders(cfg), "/usr/bin/true", "start"); err == nil || !strings.Contains(err.Error(), fix) {
				t.Fatalf("%s start: %v", bad, err)
			}
			var r doctorReport
			doctorConfiguredPrograms(&r, cfg)
			if len(r.Checks) != 1 || r.Checks[0].ID != "config.programs" || !strings.Contains(r.Checks[0].Fix, fix) {
				t.Fatalf("%s doctor: %+v", bad, r.Checks)
			}
		}
	}
	fallback := filepath.Join(f.f.dir, "fallbacks.yaml")
	write(t, fallback, "version: 1\ncandidates:\n  - {id: other, provider: claude-code, group: other, adapter: claude, claude: {workdir: "+project+", cli: "+filepath.Join(inside, "claude")+"}}\n", 0o600)
	write(t, f.f.cfg, base+routes["bb"](filepath.Join(clean, "bb"))+"  fallbacks: fallbacks.yaml\n  network: {command: ["+filepath.Join(inside, "online")+"]}\n", 0o600)
	code, _, errs := f.call(t, "install")
	if code != exitFailed || !strings.Contains(errs, "Set claude.cli of route other to ") || !strings.Contains(errs, "Put online in a folder the loop's agent does not write, and set loop.network.command to its path there.") {
		t.Fatalf("fallback and command: %d %s", code, errs)
	}
	write(t, f.f.cfg, base+routes["claude"](filepath.Join(clean, "claude")), 0o600)
	if code, _, errs := f.call(t, "install"); code != exitOK {
		t.Fatalf("a program outside the project: %d %s", code, errs)
	}
}

func TestInitDoesNotWriteAProgramFromTheProject(t *testing.T) {
	for _, agent := range []string{"bb", "claude"} {
		for _, viaLink := range []bool{false, true} {
			f := newSetupFixture(t)
			folder := func(dir string) string {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				return dir
			}
			inside, clean, linked := folder(filepath.Join(f.project, "bin")), folder(filepath.Join(t.TempDir(), "clean")), folder(filepath.Join(t.TempDir(), "linked"))
			write(t, filepath.Join(inside, agent), "#!/bin/sh\nexit 0\n", 0o700)
			write(t, filepath.Join(clean, agent), "#!/bin/sh\nexit 0\n", 0o700)
			if err := os.Symlink(filepath.Join(inside, agent), filepath.Join(linked, agent)); err != nil {
				t.Fatal(err)
			}
			first := inside
			if viaLink {
				first = linked
			}
			args := []string{"--non-interactive", "--name", "example-loop", "--agent", agent, "--project", f.project, "--directory", f.destination, "--task", "Fictional task"}
			if agent == "bb" {
				args = append(args, "--thread", "thr_example", "--provider", "claude-code")
			}
			t.Setenv("PATH", first+":"+clean+":/usr/bin:/bin")
			var out, errs bytes.Buffer
			code := setupLoop(env{context.Background(), &out, &errs}, args, strings.NewReader(""), exec.LookPath)
			_, command, found := strings.Cut(errs.String(), servicePathFix+": PATH='")
			if code != exitFailed || !strings.Contains(errs.String(), "init refused, no setup written") || !found {
				t.Fatalf("%s, link %v: %d %s", agent, viaLink, code, errs.String())
			}
			if _, err := os.Stat(f.destination); err == nil {
				t.Fatal("a setup was written")
			}
			fixed, _, _ := strings.Cut(command, "'")
			t.Setenv("PATH", fixed)
			errs.Reset()
			if code := setupLoop(env{context.Background(), &out, &errs}, args, strings.NewReader(""), exec.LookPath); code != exitOK {
				t.Fatalf("%s, link %v, corrected PATH: %d %s", agent, viaLink, code, errs.String())
			}
			cfg, err := config.Load(filepath.Join(f.destination, config.FileName))
			if err != nil {
				t.Fatal(err)
			}
			if p := configuredPrograms(cfg)[0]; p.path != filepath.Join(clean, agent) {
				t.Fatalf("wrote %s", p.path)
			}
		}
	}
}

func TestConfiguredCommandsAndTheirArguments(t *testing.T) {
	f, project := newServicePathFixture(t, false)
	inside, beside := filepath.Join(project, "bin"), filepath.Join(f.f.dir, "bin")
	for _, dir := range []string{inside, beside} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(dir, "tool"), "#!/bin/sh\nexit 0\n", 0o700)
	}
	raw, err := os.ReadFile(f.f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	refused, warned := "the configured program", "warning: the file"
	for _, tc := range []struct{ command, want string }{
		{"[./example-project/bin/tool]", refused},
		{"[example-project/bin/tool]", refused},
		{"[./bin/tool]", ""},
		{"[bin/tool]", ""},
		{"[sh, " + inside + "/tool]", warned},
		{"[sh, example-project/bin/tool]", warned},
		{"[sh, " + beside + "/tool]", ""},
		{"[sh, " + inside + "/not-there]", ""},
		{"[sh, " + project + "]", ""},
	} {
		for _, key := range []string{"network: {command: ", "yield: {busy_command: "} {
			write(t, f.f.cfg, strings.Replace(string(raw), "\nloop:\n", "\nloop:\n  "+key+tc.command+"}\n", 1), 0o600)
			code, _, errs := f.call(t, "install", "--dry-run")
			if (code == exitFailed) != (tc.want == refused) || !strings.Contains(errs, tc.want) || tc.want == "" && errs != "" {
				t.Errorf("%s%s: %d %s", key, tc.command, code, errs)
			}
			cfg, err := config.Load(f.f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			var r doctorReport
			doctorConfiguredPrograms(&r, cfg)
			if want := map[string]int{refused: 1, warned: 1}[tc.want]; len(r.Checks) != want || want == 1 && r.Checks[0].Status != "warning" {
				t.Errorf("doctor %s%s: %+v", key, tc.command, r.Checks)
			}
		}
	}
}
