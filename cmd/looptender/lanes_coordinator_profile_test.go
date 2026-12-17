//go:build unix

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/looptender/looptender/internal/nativelane"
)

func coordinatorProfileFixture(t *testing.T, route string) *fixture {
	t.Helper()
	dir := t.TempDir()
	f := &fixture{t: t, dir: dir, cfg: filepath.Join(dir, "example.yaml")}
	write(t, f.cfg, "version: 1\nloop:\n  name: example-coordinator\n  state_dir: state\n  prompt: Coordinate the example.\n  adapter: "+route+"\n", 0o600)
	return f
}

func TestLanesCoordinatorProfileReview(t *testing.T) {
	prev := lanesEnableByPerson
	t.Cleanup(func() { lanesEnableByPerson = prev })
	lanesEnableByPerson = func() bool { return true }
	for _, tc := range []struct {
		name, args, status string
		enabled            bool
	}{
		{"defaults", "[]", "missing", true},
		{"unrelated", "[-c, 'model_reasoning_effort=high']", "missing", true},
		{"explicit", "[-c, 'default_permissions=\"example-private\"']", "present", false},
		{"inline", "[--config=default_permissions=example-private]", "present", false},
		{"defined and selected", "[-c, 'permissions.example.extends=\":workspace\"', --config, default_permissions=example]", "present", false},
		{"duplicate", "[-cdefault_permissions=one, --config, default_permissions=two]", "ambiguous", false},
		{"empty", "[-c, 'default_permissions=\"\"']", "ambiguous", false},
		{"non-string", "[-c, 'default_permissions=123']", "ambiguous", false},
		{"incomplete", "[--config]", "ambiguous", false},
		{"profile", "[--profile, example-private]", "ambiguous", false},
		{"definition only", "[-c, 'permissions.example.extends=\":workspace\"']", "ambiguous", false},
		{"non-Codex", "", "not applicable", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route := "codex\n  codex: {workdir: project, sandbox: workspace-write, extra_args: " + tc.args + "}"
			if tc.args == "" {
				route = "claude\n  claude: {workdir: project}"
			}
			f := coordinatorProfileFixture(t, route)
			before, _ := os.ReadFile(f.cfg)
			code, out, errs := f.run("lanes", "enable", "--max-active", "1", "--max-per-day", "2", "--yes")
			if !strings.Contains(out, "Coordinator Git") || !strings.Contains(out, "primary route: "+tc.status) || strings.Contains(out+errs, "example-private") {
				t.Fatalf("review: %d %s %s", code, out, errs)
			}
			if tc.args != "" && !strings.Contains(out, "Effective Git access is unknown") {
				t.Fatalf("missing limits of the check: %s", out)
			}
			after, err := os.ReadFile(f.cfg)
			if err != nil || string(before) != string(after) {
				t.Fatal("enable changed the loop configuration")
			}
			record, exists, err := nativelane.Load(filepath.Join(f.dir, "state"))
			if err != nil || exists != tc.enabled || record.Enabled != tc.enabled || record.LaneGit || record.LaneNetwork || (code == exitOK) != tc.enabled {
				t.Fatalf("lane defaults or eligibility changed: %d %s %s %v", code, out, errs, err)
			}
		})
	}
}

func TestLanesCoordinatorProfileRecommendation(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	f := coordinatorProfileFixture(t, "codex\n  codex: {workdir: project, sandbox: workspace-write}")
	repo := filepath.Join(f.dir, "example \"repo\" café")
	gitInit(t, repo)
	project := filepath.Join(f.dir, "project")
	gitOut(t, repo, "worktree", "add", "--detach", project, "HEAD")
	admin := gitOut(t, project, "rev-parse", "--absolute-git-dir")
	common := gitOut(t, project, "rev-parse", "--path-format=absolute", "--git-common-dir")
	top := gitOut(t, project, "rev-parse", "--show-toplevel")
	t.Setenv("GIT_DIR", filepath.Join(f.dir, "unrelated"))
	t.Setenv("CODEX_HOME", filepath.Join(f.dir, "example-home"))
	before := treeDigest(t, f.dir)
	if code, out, _ := f.run("lanes", "codex-profile"); code != exitUsage || out != "" {
		t.Fatalf("missing --coordinator: %d %s", code, out)
	}
	code, out, errs := f.run("lanes", "codex-profile", "--coordinator")
	if code != exitOK || !strings.Contains(errs, "shared objects") || !strings.Contains(errs, "refs") {
		t.Fatalf("recommendation: %d %s %s", code, out, errs)
	}
	var profile struct {
		Permissions map[string]struct {
			Extends    string
			Filesystem map[string]string
		}
	}
	meta, err := toml.Decode(out, &profile)
	if err != nil || len(meta.Undecoded()) != 0 || len(profile.Permissions) != 1 {
		t.Fatalf("unexpected recommendation: %v %s", err, out)
	}
	want := map[string]string{
		filepath.Join(top, ".git"):               "read",
		admin:                                    "write",
		filepath.Join(common, "objects"):         "write",
		filepath.Join(common, "objects", "info"): "read",
		filepath.Join(common, "refs"):            "write",
		filepath.Join(common, "logs"):            "write",
	}
	for _, file := range []string{"commondir", "gitdir", "config.worktree", "locked"} {
		want[filepath.Join(admin, file)] = "read"
	}
	p := profile.Permissions["looptender-coordinator"]
	if p.Extends != ":workspace" || !reflect.DeepEqual(p.Filesystem, want) {
		t.Fatalf("unexpected rules: %s", out)
	}
	if treeDigest(t, f.dir) != before {
		t.Fatal("recommendation changed the configuration, repository or state")
	}
}

func TestLanesCoordinatorProfileRefusals(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, tc := range []struct{ adapter, workdir string }{
		{"claude", "project"},
		{"codex", "missing"},
		{"codex", "project"},
	} {
		t.Run(tc.adapter+"-"+tc.workdir, func(t *testing.T) {
			f := coordinatorProfileFixture(t, fmt.Sprintf("%s\n  %s: {workdir: %s}", tc.adapter, tc.adapter, tc.workdir))
			gitInit(t, filepath.Join(f.dir, "project"))
			if code, out, _ := f.run("lanes", "codex-profile", "--coordinator"); code == exitOK || out != "" {
				t.Fatalf("unsafe recommendation: %d %s", code, out)
			}
		})
	}
}

func TestLanesCoordinatorProfileUnsafePaths(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, problem := range []string{"glob", "newline", "redirect", "wrong backlink", "symlink"} {
		t.Run(problem, func(t *testing.T) {
			route := "codex\n  codex: {workdir: project}"
			if problem == "redirect" {
				route = "codex\n  codex: {workdir: project, extra_args: [--cd, other]}"
			}
			f := coordinatorProfileFixture(t, route)
			name := "repo"
			switch problem {
			case "glob":
				name = "repo[abc]"
			case "newline":
				name = "repo\nother"
			}
			repo := filepath.Join(f.dir, name)
			project := filepath.Join(f.dir, "project")
			gitInit(t, repo)
			gitOut(t, repo, "worktree", "add", "--detach", project, "HEAD")
			switch problem {
			case "wrong backlink":
				admin := gitOut(t, project, "rev-parse", "--absolute-git-dir")
				write(t, filepath.Join(admin, "gitdir"), filepath.Join(f.dir, "other", ".git")+"\n", 0o600)
			case "symlink":
				logs := filepath.Join(repo, ".git", "logs")
				if err := os.Rename(logs, logs+"-elsewhere"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(logs+"-elsewhere", logs); err != nil {
					t.Fatal(err)
				}
			}
			if code, out, errs := f.run("lanes", "codex-profile", "--coordinator"); code != exitFailed || out != "" || strings.Contains(errs, repo) {
				t.Fatalf("unsafe recommendation: %d %s %s", code, out, errs)
			}
		})
	}
}

func TestLanesCoordinatorProfileGitPaths(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, tc := range []string{"whitespace common", "alias backlink", "alias ancestor", "nested symlink", "relative"} {
		t.Run(tc, func(t *testing.T) {
			f := coordinatorProfileFixture(t, "codex\n  codex: {workdir: project}")
			root, err := filepath.EvalSymlinks(f.dir)
			if err != nil {
				t.Fatal(err)
			}
			repo, project := filepath.Join(root, "repo"), filepath.Join(root, "project")
			gitInit(t, repo)
			gitOut(t, repo, "worktree", "add", "--detach", project, "HEAD")
			admin := gitOut(t, project, "rev-parse", "--absolute-git-dir")
			link, back := filepath.Join(project, ".git"), filepath.Join(admin, "gitdir")
			switch tc {
			case "whitespace common":
				other := filepath.Join(root, "alternate")
				gitInit(t, other)
				common := filepath.Join(repo, ".git ")
				if err := os.Rename(filepath.Join(other, ".git"), common); err != nil {
					t.Fatal(err)
				}
				write(t, filepath.Join(admin, "commondir"), common+"\n", 0o600)
				if got := gitOut(t, project, "rev-parse", "--git-path", "objects"); got != filepath.Join(common, "objects") {
					t.Fatalf("unexpected Git object store %q", got)
				}
			case "alias backlink":
				other := filepath.Join(root, "other", "project")
				nested := filepath.Join(root, "other", "a", "b", "c", "d", "e")
				for _, dir := range []string{other, nested} {
					if err := os.MkdirAll(dir, 0o700); err != nil {
						t.Fatal(err)
					}
				}
				write(t, filepath.Join(other, ".git"), "gitdir: "+admin+"\n", 0o600)
				if err := os.Symlink(nested, filepath.Join(admin, "alias")); err != nil {
					t.Fatal(err)
				}
				const target = "alias/../../../../../project/.git"
				write(t, back, target+"\n", 0o600)
				if got, err := filepath.EvalSymlinks(admin + "/" + target); err != nil || got != filepath.Join(other, ".git") || filepath.Join(admin, target) != link {
					t.Fatalf("expected distinct physical and lexical targets, got %q: %v", got, err)
				}
			case "alias ancestor":
				alias := filepath.Join(root, "alias")
				if err := os.Symlink(repo, alias); err != nil {
					t.Fatal(err)
				}
				write(t, link, "gitdir: "+filepath.Join(alias, ".git", "worktrees", filepath.Base(admin))+"\n", 0o600)
			case "nested symlink":
				if err := os.Symlink(project, filepath.Join(repo, ".git", "refs", "heads", "alias")); err != nil {
					t.Fatal(err)
				}
			case "relative":
				write(t, link, "gitdir: ../repo/.git/worktrees/"+filepath.Base(admin)+"\n", 0o600)
				write(t, back, "../../../../project/.git\n", 0o600)
			}
			before := treeDigest(t, f.dir)
			code, out, errs := f.run("lanes", "codex-profile", "--coordinator")
			if treeDigest(t, f.dir) != before {
				t.Fatal("recommendation changed the fixture")
			}
			if tc == "relative" {
				if code != exitOK || !strings.Contains(out, fmt.Sprintf("%q = \"write\"", admin)) {
					t.Fatalf("relative worktree: %d %s %s", code, out, errs)
				}
			} else if code != exitFailed || out != "" || strings.Contains(errs, root) {
				t.Fatalf("ambiguous path returned exit %d and %d bytes of stdout", code, len(out))
			}
		})
	}
}
