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
		if code != exitFailed || !strings.Contains(errs, `the looptender executable "`+executable+`" is inside`) || !strings.Contains(errs, serviceExecutableFix+" Then run: ~/.local/bin/looptender service install -c "+f.f.cfg) || len(f.manager.calls) != 0 {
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
	if code != exitFailed || !strings.Contains(errs, "refused, nothing changed") || strings.Contains(errs, "already recorded") {
		t.Fatalf("%d %s", code, errs)
	}
	if after := f.plan(t); after != before || !f.manager.loaded {
		t.Fatalf("the installed service changed: %+v", after)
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
	launchLookPath = func(string) (string, error) { calls++; return "", errors.New("not found") }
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
