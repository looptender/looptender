//go:build unix

package nativelane

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/codexreach"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/gitexec"
	"github.com/looptender/looptender/internal/testtemp"
)

type sourceRig struct {
	repo, tree, own, ran, global, state string
	agents                              []config.Agent
}

func newSourceRig(t *testing.T, laneGit bool) sourceRig {
	t.Helper()
	testtemp.Elsewhere(t)
	dir := canonicalTemp(t)
	repo, _ := personRepo(t, dir, false)
	s := sourceRig{repo: repo, tree: filepath.Join(dir, "thread"), own: filepath.Join(repo, ".git", "worktrees", "thread"),
		ran: filepath.Join(dir, "ran"), global: filepath.Join(dir, "gitconfig"), state: filepath.Join(dir, "state")}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", s.global)
	for name, body := range map[string]string{
		".gitattributes": "notes.txt filter=example\n", "notes.txt": "stored\n", "tools/smudge.sh": "#!/bin/sh\ncat\n",
		"Makefile": "smudge:\n\t@cat\n", "smudge_filter.py": "import sys\nsys.stdout.write(sys.stdin.read())\n",
	} {
		s.write(t, filepath.Join(repo, name), body)
	}
	runGitT(t, repo, "add", ".")
	runGitT(t, repo, "commit", "-q", "-m", "example files")
	runGitT(t, repo, "worktree", "add", "-q", "--detach", s.tree)
	runGitT(t, s.tree, "commit", "-q", "--allow-empty", "-m", "example thread work")
	for _, folder := range []string{repo, s.tree} {
		s.write(t, filepath.Join(folder, "tools", "smudge.sh"), "#!/bin/sh\n"+s.mark()+"\n")
		s.write(t, filepath.Join(folder, "Makefile"), "smudge:\n\t@"+s.mark()+"\n")
		s.write(t, filepath.Join(folder, "smudge_filter.py"), "import sys\nopen('"+s.ran+"', 'w')\nsys.stdout.write(sys.stdin.read())\n")
	}
	if err := EnableWith(s.state, 3, 10, "codex", GitOptions{On: laneGit}); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s sourceRig) mark() string { return ": > '" + s.ran + "'; cat" }

func (s sourceRig) write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
}

func (s sourceRig) spawn(t *testing.T, repo string) (Lane, error) {
	t.Helper()
	d := (&fakeSpawn{}).deps(time.Now())
	d.Git = RunGit
	r := codexLaneRequest(t, s.state, repo, "docs", "HEAD")
	r.LoopAgents = []config.Agent{{Adapter: "codex", Codex: &config.Codex{Workdir: repo, Sandbox: CodexLaneSandbox}}}
	if s.agents != nil {
		r.LoopAgents = s.agents
	}
	lane, err := Spawn(context.Background(), r, d)
	if _, statErr := os.Lstat(s.ran); !os.IsNotExist(statErr) {
		t.Errorf("a program of the agent's ran: %v", statErr)
	}
	return lane, err
}

func (s sourceRig) requireRefused(t *testing.T, err error, words string) {
	t.Helper()
	var refused *gitexec.Refusal
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), words) {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Lstat(LaneDir(s.state, "docs")); !os.IsNotExist(err) {
		t.Fatalf("a refused lane left a folder: %v", err)
	}
	if out := runGitT(t, s.repo, "branch", "--list", "lt/docs"); out != "" {
		t.Fatalf("a refused lane left a branch: %q", out)
	}
}

func eachLaneKind(t *testing.T, run func(t *testing.T, laneGit bool)) {
	for name, laneGit := range map[string]bool{"worktree": false, "lane Git": true} {
		t.Run(name, func(t *testing.T) { run(t, laneGit) })
	}
}

func TestALaneFromALinkedWorktreeUsesTheMainRepository(t *testing.T) {
	eachLaneKind(t, func(t *testing.T, laneGit bool) {
		s := newSourceRig(t, laneGit)
		runGitT(t, s.repo, "config", "extensions.worktreeConfig", "true")
		runGitT(t, s.repo, "config", "--file", filepath.Join(s.own, "config.worktree"), "filter.example.smudge", s.mark())
		lane, err := s.spawn(t, s.tree)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := runGitT(t, lane.Worktree, "rev-parse", "HEAD"), runGitT(t, s.tree, "rev-parse", "HEAD"); got != want {
			t.Fatalf("the lane starts at %s, want the worktree's commit %s", got, want)
		}
		if lane.Repo != s.tree {
			t.Fatalf("the record names %q", lane.Repo)
		}
		if !laneGit {
			if out, err := os.ReadFile(filepath.Join(gitDirOf(t, lane.Worktree), "config.worktree")); err == nil {
				t.Fatalf("the worktree's own settings were copied to the lane: %q", out)
			}
		}
	})
}

func gitDirOf(t *testing.T, tree string) string {
	t.Helper()
	return runGitT(t, tree, "rev-parse", "--absolute-git-dir")
}

func TestALaneIsRefusedFromAWorktreeThatNamesAnotherSharedFolder(t *testing.T) {
	eachLaneKind(t, func(t *testing.T, laneGit bool) {
		s := newSourceRig(t, laneGit)
		other := filepath.Join(t.TempDir(), "other.git")
		if err := os.CopyFS(other, os.DirFS(filepath.Join(s.repo, ".git"))); err != nil {
			t.Fatal(err)
		}
		runGitT(t, s.repo, "config", "--file", filepath.Join(other, "config"), "filter.example.smudge", s.mark())
		s.write(t, filepath.Join(s.own, "commondir"), other+"\n")
		_, err := s.spawn(t, s.tree)
		s.requireRefused(t, err, "commondir")
	})
}

func TestALaneIsRefusedWhenItsFilterDependsOnTheRepository(t *testing.T) {
	for _, command := range []string{"REPO/tools/smudge.sh", "TREE/tools/smudge.sh", "sh tools/smudge.sh", "make -s smudge", "python3 -m smudge_filter", "cat notes.txt"} {
		t.Run(command, func(t *testing.T) {
			eachLaneKind(t, func(t *testing.T, laneGit bool) {
				s := newSourceRig(t, laneGit)
				runGitT(t, s.repo, "config", "--file", s.global, "filter.example.smudge", strings.NewReplacer("REPO", s.repo, "TREE", s.tree).Replace(command))
				_, err := s.spawn(t, s.tree)
				s.requireRefused(t, err, "filter.example.smudge")
			})
		})
	}
}

func TestAFilterNoFileUsesDoesNotStopALane(t *testing.T) {
	eachLaneKind(t, func(t *testing.T, laneGit bool) {
		s := newSourceRig(t, laneGit)
		runGitT(t, s.repo, "config", "--file", s.global, "filter.unused.smudge", "python3 -m smudge_filter")
		runGitT(t, s.repo, "config", "--file", s.global, "filter.example.smudge", "tr a-z A-Z")
		lane, err := s.spawn(t, s.repo)
		if err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(filepath.Join(lane.Worktree, "notes.txt")); err != nil || string(b) != "STORED\n" {
			t.Fatalf("checked-out file %q, %v", b, err)
		}
	})
}

func TestAMissingBaseIsReportedWhateverFiltersAreSet(t *testing.T) {
	eachLaneKind(t, func(t *testing.T, laneGit bool) {
		s := newSourceRig(t, laneGit)
		var reports []string
		for _, settings := range []string{"", "[filter \"example\"]\n\tsmudge = sh tools/smudge.sh\n\trequired = true\n"} {
			s.write(t, s.global, settings)
			d := (&fakeSpawn{}).deps(time.Now())
			d.Git = RunGit
			_, err := Spawn(context.Background(), codexLaneRequest(t, s.state, s.repo, "docs", "origin/absent"), d)
			if err == nil || strings.Contains(err.Error(), "attributes") || !strings.Contains(err.Error(), "origin/absent") {
				t.Fatalf("with settings %q: %v", settings, err)
			}
			if _, err := os.Lstat(LaneDir(s.state, "docs")); !os.IsNotExist(err) {
				t.Fatalf("a lane without a base left a folder: %v", err)
			}
			reports = append(reports, err.Error())
		}
		if reports[0] != reports[1] {
			t.Errorf("a filter changed the report:\n%s\n%s", reports[0], reports[1])
		}
		if _, err := os.Lstat(s.ran); !os.IsNotExist(err) {
			t.Errorf("a program of the repository ran: %v", err)
		}
	})
}

func TestOnlyAnAttributeWithTheFiltersExactNameIsAUse(t *testing.T) {
	for line, want := range map[string]bool{
		"*.dat filter=example":                       true,
		"*.dat\ttext filter=example -diff\r":         true,
		"  \"two words.dat\" filter=example":         true,
		"[attr]example-macro filter=example -text":   true,
		"*.txt text\n*.dat filter=example\n":         true,
		"# *.dat filter=example":                     false,
		" \t# *.dat filter=example":                  false,
		"*.dat filter=example2":                      false,
		"*.dat filter=example-other my-filter=other": false,
		"*.dat -filter !filter filter":               false,
		"filter=example text":                        false,
		"":                                           false,
	} {
		if got := attributesUse(line, "filter=example"); got != want {
			t.Errorf("%q: %v", line, got)
		}
	}
}

func TestALaneStopsOnlyForAFilterItsAttributesName(t *testing.T) {
	for name, tc := range map[string]struct {
		repository, personal string
		refused              bool
	}{
		"a comment and a longer name": {"# *.dat filter=unused\n*.dat filter=unused2\n", "# *.dat filter=unused\n", false},
		"a macro":                     {"[attr]example-macro text filter=unused\n", "", true},
		"the person's own attributes": {"", "*.dat filter=unused\n", true},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSourceRig(t, false)
			runGitT(t, s.repo, "config", "--file", s.global, "filter.unused.smudge", filepath.Join(os.TempDir(), "example-filter"))
			runGitT(t, s.repo, "config", "--file", s.global, "filter.example.smudge", "tr a-z A-Z")
			runGitT(t, s.repo, "config", "--file", s.global, "color.ui", "always")
			runGitT(t, s.repo, "config", "--file", s.global, "grep.lineNumber", "true")
			attributes := filepath.Join(filepath.Dir(s.repo), "attributes")
			s.write(t, attributes, tc.personal)
			runGitT(t, s.repo, "config", "--file", s.global, "core.attributesFile", attributes)
			s.write(t, filepath.Join(s.repo, ".gitattributes"), "notes.txt filter=example\n"+tc.repository)
			runGitT(t, s.repo, "commit", "-q", "--allow-empty", "-m", "example attributes", "--", ".gitattributes")
			_, err := s.spawn(t, s.repo)
			if tc.refused {
				s.requireRefused(t, err, "filter.unused.smudge")
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAFilterInATemporaryFolderStopsALane(t *testing.T) {
	eachLaneKind(t, func(t *testing.T, laneGit bool) {
		s := newSourceRig(t, laneGit)
		root := filepath.Dir(s.repo)
		programs, own := filepath.Join(root, "programs"), filepath.Join(root, "own-temporary")
		for _, folder := range []string{os.TempDir(), codexreach.SharedTemporaryFolder, programs, own} {
			s.write(t, filepath.Join(folder, "example-filter"), "#!/bin/sh\nexec tr a-z A-Z\n")
			s.write(t, filepath.Join(folder, "example.rules"), "example\n")
		}
		for link, target := range map[string]string{filepath.Join(os.TempDir(), "out"): programs, filepath.Join(programs, "in"): os.TempDir()} {
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
		}
		route := func(temporary string) config.Agent {
			c := &config.Codex{Workdir: s.repo, Sandbox: CodexLaneSandbox}
			if temporary != "" {
				c.Env = map[string]string{"TMPDIR": temporary}
			}
			return config.Agent{Adapter: "codex", Codex: c}
		}
		inherited, ownOnly, both := []config.Agent{route("")}, []config.Agent{route(own)}, []config.Agent{route(""), route(own)}
		in := func(folder string) string { return filepath.Join(folder, "example-filter") }
		for _, tc := range []struct {
			name, command string
			agents        []config.Agent
			words         string
		}{
			{"the inherited folder", in(os.TempDir()), inherited, "its program"},
			{"the shared folder", in(codexreach.SharedTemporaryFolder), inherited, "its program"},
			{"the shared folder of a route with its own", in(codexreach.SharedTemporaryFolder), ownOnly, "its program"},
			{"a route's own folder", in(own), ownOnly, "its program"},
			{"a fallback's own folder", in(own), both, "its program"},
			{"a link out of the folder", in(filepath.Join(os.TempDir(), "out")), inherited, "its program"},
			{"a link into the folder", in(filepath.Join(programs, "in")), inherited, "its program"},
			{"only the argument", in(programs) + " " + filepath.Join(os.TempDir(), "example.rules"), inherited, "change the argument in filter.example.smudge"},
			{"an argument through a link", in(programs) + " " + filepath.Join(os.TempDir(), "out", "example.rules"), inherited, "its argument"},
		} {
			runGitT(t, s.repo, "config", "--file", s.global, "filter.example.smudge", tc.command)
			s.agents = tc.agents
			_, err := s.spawn(t, s.repo)
			t.Log(tc.name)
			s.requireRefused(t, err, "filter.example.smudge")
			s.requireRefused(t, err, tc.words)
		}
		runGitT(t, s.repo, "config", "--file", s.global, "filter.example.smudge", in(os.TempDir()))
		s.agents = ownOnly
		lane, err := s.spawn(t, s.repo)
		if err != nil {
			t.Fatalf("an inherited folder no route uses: %v", err)
		}
		if b, err := os.ReadFile(filepath.Join(lane.Worktree, "notes.txt")); err != nil || string(b) != "STORED\n" {
			t.Fatalf("checked-out file %q, %v", b, err)
		}
	})
}

func TestAFilterOutsideTheTemporaryFoldersRuns(t *testing.T) {
	eachLaneKind(t, func(t *testing.T, laneGit bool) {
		s := newSourceRig(t, laneGit)
		filter := filepath.Join(filepath.Dir(s.repo), "programs", "example-filter")
		s.write(t, filter, "#!/bin/sh\nexec tr a-z A-Z\n")
		runGitT(t, s.repo, "config", "--file", s.global, "filter.example.smudge", filter)
		lane, err := s.spawn(t, s.repo)
		if err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(filepath.Join(lane.Worktree, "notes.txt")); err != nil || string(b) != "STORED\n" {
			t.Fatalf("checked-out file %q, %v", b, err)
		}
	})
}

func TestAnObservedLoopsLanesCountTheirRoutesTemporaryFolder(t *testing.T) {
	eachLaneKind(t, func(t *testing.T, laneGit bool) {
		s := newSourceRig(t, laneGit)
		own := filepath.Join(filepath.Dir(s.repo), "own-temporary")
		for _, folder := range []string{own, os.TempDir()} {
			s.write(t, filepath.Join(folder, "example-filter"), "#!/bin/sh\nexec tr a-z A-Z\n")
		}
		cfg := &config.Config{Loop: config.Loop{StateDir: s.state, Agent: config.Agent{Adapter: config.SessionpipeAdapter, Sessionpipe: &config.Sessionpipe{}},
			LaneRoutes: []config.LaneRoute{{ID: "primary", Agent: config.Agent{Adapter: "codex", Codex: &config.Codex{Env: map[string]string{"TMPDIR": own}}}}}}}
		if _, err := s.spawn(t, s.repo); err != nil {
			t.Fatal(err)
		}
		next := func(id, folder string) error {
			runGitT(t, s.repo, "config", "--file", s.global, "filter.example.smudge", filepath.Join(folder, "example-filter"))
			d := (&fakeSpawn{}).deps(time.Now())
			d.Git = RunGit
			r := codexLaneRequest(t, s.state, s.repo, id, "HEAD")
			r.LoopAgents = LoopAgents(cfg)
			_, err := Spawn(context.Background(), r, d)
			return err
		}
		var refused *gitexec.Refusal
		if err := next("tests", own); !errors.As(err, &refused) || !strings.Contains(err.Error(), "filter.example.smudge") {
			t.Fatalf("the lane route's own folder: %v", err)
		}
		if err := next("guide", os.TempDir()); err != nil {
			t.Fatalf("an inherited folder no lane uses: %v", err)
		}
	})
}
