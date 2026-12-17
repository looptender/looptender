package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestStudioCoordinatorProjectPath(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	x.git(t, "update-ref", "refs/remotes/origin/release", "HEAD")
	x.git(t, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/release")
	linked := filepath.Join(x.root, "Café 東京")
	x.git(t, "worktree", "add", "-q", "--detach", linked, "HEAD")
	req := x.request()
	req.Project = linked
	rep := x.prepare(t, req)
	if rep.Preview == nil || rep.Preview.Project != linked || rep.Preview.Base != "origin/release" {
		t.Fatalf("expected the exact linked checkout and default base, got %+v, %+v", rep.Preview, rep.Result)
	}

	paths := []string{" " + linked, linked + " ", linked + "\t", linked + "\u00a0", linked + "\n", linked + "\r\n"}
	if runtime.GOOS != "windows" {
		other := linked + " "
		x.git(t, "worktree", "add", "-q", "--detach", other, "HEAD")
		alias := filepath.Join(x.root, "alias")
		if err := os.Symlink(other, alias); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, alias)
	}
	for _, path := range paths {
		req.Project = path
		rep := x.prepare(t, req)
		if rep.Preview != nil || rep.Result == nil || rep.Result.Outcome != "refused" || rep.Result.Field != "project" {
			t.Errorf("expected a project refusal for %q, got %+v", path, rep.Result)
		}
	}
}

func TestStudioCoordinatorDefaultBranchIdentity(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	const exact = "origin/release\u00a0"
	const sibling = "origin/release"
	x.git(t, "update-ref", "refs/remotes/"+exact, "HEAD")
	x.git(t, "commit", "--allow-empty", "-q", "-m", "test: advance the sibling branch")
	x.git(t, "update-ref", "refs/remotes/"+sibling, "HEAD")
	x.git(t, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/"+exact)
	want := x.git(t, "rev-parse", "refs/remotes/origin/HEAD")
	other := x.git(t, "rev-parse", "refs/remotes/"+sibling)
	if want == other {
		t.Fatal("the two branches must have different commits")
	}
	rep := x.prepare(t, x.request())
	if rep.Preview == nil {
		t.Fatalf("prepare: %+v", rep.Result)
	}
	if rep.Preview.Base != exact || rep.Preview.BaseCommit != want {
		t.Fatalf("review chose %q at %s, want %q at %s", rep.Preview.Base, rep.Preview.BaseCommit, exact, want)
	}
	x.git(t, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/"+sibling)
	x.startsNothing(t, x.confirm(t, rep.Preview.Form), "review_again")
	if len(x.launches(t).Entries) != 0 {
		t.Fatal("changing the default branch counted as a launch")
	}
	rep = x.prepare(t, x.request())
	if rep.Preview == nil || rep.Preview.Base != sibling || rep.Preview.BaseCommit != other {
		t.Fatalf("expected the sibling branch at %s, got %+v, %+v", other, rep.Preview, rep.Result)
	}
}

func TestStudioCoordinatorCommonDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires distinct directories with and without a trailing space")
	}
	x := newCoordinatorLaunchTest(t)
	linked := filepath.Join(x.root, "linked")
	x.git(t, "worktree", "add", "-q", "--detach", linked, "HEAD")
	x.project = linked
	admin := x.git(t, "rev-parse", "--absolute-git-dir")
	original := x.git(t, "rev-parse", "--path-format=absolute", "--git-common-dir")
	common := original + " "
	if err := os.CopyFS(common, os.DirFS(original)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(admin, "commondir"), []byte(common+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := x.git(t, "rev-parse", "--git-path", "objects"); got != filepath.Join(common, "objects") {
		t.Fatalf("unexpected Git objects folder %q", got)
	}
	rep := x.prepare(t, x.request())
	if rep.Preview == nil || rep.Preview.Project != linked {
		t.Fatalf("clean linked checkout refused: %+v", rep.Result)
	}
	for _, tc := range []struct{ path, reason string }{
		{"modules", "submodules"},
		{"objects/info/alternates", "borrows objects"},
		{"objects/info/http-alternates", "borrows objects"},
		{"info/grafts", "grafts"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			path := filepath.Join(common, tc.path)
			var err error
			if tc.path == "modules" {
				err = os.Mkdir(path, 0o700)
			} else {
				err = os.WriteFile(path, nil, 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
			defer os.Remove(path)
			res := x.prepare(t, x.request())
			if res.Result == nil || res.Result.Field != "project" || !strings.Contains(res.Result.Text, tc.reason) {
				t.Fatalf("expected %q refusal, got %+v", tc.reason, res.Result)
			}
		})
	}
	decoy := filepath.Join(original, "modules")
	if err := os.Mkdir(decoy, 0o700); err != nil {
		t.Fatal(err)
	}
	if r := x.prepare(t, x.request()); r.Preview == nil {
		t.Fatalf("checked the other Git folder: %+v", r.Result)
	}
	if err := os.Rename(decoy, filepath.Join(common, "modules")); err != nil {
		t.Fatal(err)
	}
	x.startsNothing(t, x.confirm(t, rep.Preview.Form), "review_again")
	if len(x.launches(t).Entries) != 0 {
		t.Fatal("a changed repository counted as a launch")
	}
}

func TestStudioCoordinatorGitPathOutput(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	run := studioCoordinatorGit
	studioCoordinatorGit = func(ctx context.Context, repo string, args ...string) (string, error) {
		if args[len(args)-1] == "--show-toplevel" {
			return repo + " \n", nil
		}
		return run(ctx, repo, args...)
	}
	if _, err := studioCoordinatorRepo(t.Context(), x.project); err == nil || !strings.Contains(err.Error(), "top folder") {
		t.Fatalf("accepted a different checkout root: %v", err)
	}
	common := filepath.Join(x.project, ".git")
	for _, out := range []string{"", "\n", ".git\n", common, common + "\n\n", common + "\nextra\n", common + "\x00\n", common + "\r\r\n", common + "\r\n"} {
		studioCoordinatorGit = func(ctx context.Context, repo string, args ...string) (string, error) {
			if args[len(args)-1] == "--git-common-dir" {
				return out, nil
			}
			return run(ctx, repo, args...)
		}
		_, err := studioCoordinatorRepo(t.Context(), x.project)
		if runtime.GOOS == "windows" && out == common+"\r\n" {
			if err != nil {
				t.Errorf("CRLF on Windows: %v", err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "Git folder") {
			t.Errorf("unexpected result for common directory output %q: %v", out, err)
		}
	}
}
