//go:build unix

package state

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestAPipeWhereGitExpectsPatternsStopsTheCount(t *testing.T) {
	for name, tc := range map[string]struct {
		pipe             string
		stopsTracked     bool
		stopsUntracked   bool
		tracked, changed int
	}{
		"ignore file beside tracked files": {pipe: "docs/.gitignore", stopsUntracked: true, tracked: 1},
		"ignore file in a new folder":      {pipe: "new/deep/.gitignore", stopsUntracked: true, tracked: 1},
		"attributes beside a changed file": {pipe: "docs/.gitattributes", stopsTracked: true, stopsUntracked: true},
		"ignore file in an ignored folder": {pipe: "ignored/.gitignore", tracked: 1, changed: 2},
		"another repository's ignore file": {pipe: "other/.gitignore", tracked: 1, changed: 3},
		"a pipe with another name":         {pipe: "docs/example-pipe", tracked: 1, changed: 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			repo, run := gitRepo(t)
			for path, body := range map[string]string{"docs/notes.txt": "example\n", ".gitignore": "ignored/\n"} {
				writeIn(t, repo, path, body)
			}
			run(repo, nil, "add", ".")
			run(repo, nil, "commit", "-q", "-m", "example files")
			writeIn(t, repo, "docs/notes.txt", "altered\n")
			writeIn(t, repo, "new/deep/one.txt", "new\n")
			if err := os.MkdirAll(filepath.Join(repo, filepath.Dir(tc.pipe)), 0o700); err != nil {
				t.Fatal(err)
			}
			if filepath.Dir(tc.pipe) == "other" {
				run(repo, nil, "init", "-q", "other")
				writeIn(t, repo, "other/one.txt", "other\n")
			}
			if err := syscall.Mkfifo(filepath.Join(repo, tc.pipe), 0o600); err != nil {
				t.Fatal(err)
			}
			for _, count := range []struct {
				name  string
				read  func(context.Context, string) (int, error)
				stops bool
				want  int
			}{{"tracked", DirtyCount, tc.stopsTracked, tc.tracked}, {"all", ChangedCount, tc.stopsUntracked, tc.changed}} {
				ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
				n, err := count.read(ctx, repo)
				cancel()
				var pipe *PatternPipe
				if stopped := errors.As(err, &pipe); stopped != count.stops || !stopped && (err != nil || n != count.want) {
					t.Errorf("%s: %d, %v; want %d", count.name, n, err, count.want)
				}
				if pipe != nil && pipe.Name != tc.pipe {
					t.Errorf("%s: named %q", count.name, pipe.Name)
				}
			}
		})
	}
}

func TestAProgressReadNamesThePipeWhereGitExpectsAttributes(t *testing.T) {
	repo, run := gitRepo(t)
	writeIn(t, repo, "docs/notes.txt", "example\n")
	run(repo, nil, "add", ".")
	run(repo, nil, "commit", "-q", "-m", "example files")
	lane := filepath.Join(filepath.Dir(repo), "lane-example")
	run(repo, nil, "worktree", "add", "-q", lane)
	before, err := ReadProgress(context.Background(), []string{repo}, ReadPlan{})
	if err != nil || len(before.Unread) != 0 {
		t.Fatalf("%+v, %v", before.Unread, err)
	}
	writeIn(t, lane, "docs/notes.txt", "altered\n")
	if err := syscall.Mkfifo(filepath.Join(lane, "docs", ".gitattributes"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeIn(t, repo, "docs/notes.txt", "changed\n")
	started := time.Now()
	r, err := ReadProgress(context.Background(), []string{repo}, ReadPlan{})
	if took := time.Since(started); err != nil || took > treeTimeout*3/4 {
		t.Fatalf("%v after %v", err, took)
	}
	if len(r.Unread) != 1 || r.Unread[0].Code != GitAttributesPipe || r.Unread[0].Pipe != "docs/.gitattributes" || r.Unread[0].Worktree != 2 {
		t.Fatalf("unread %+v", r.Unread)
	}
	if text := r.Unread[0].Problem().Sentence(); !strings.Contains(text, "named pipe in place of a .gitattributes file") || strings.Contains(text, "docs/") {
		t.Fatalf("text %q", text)
	}
	if SameProgress(before.Fingerprint, CarryUnread(before.Fingerprint, r.Fingerprint, r.Unread)) {
		t.Fatal("the change in the other worktree was not read")
	}
	if err := os.Remove(filepath.Join(lane, "docs", ".gitattributes")); err != nil {
		t.Fatal(err)
	}
	if r, err := ReadProgress(context.Background(), []string{repo}, ReadPlan{}); err != nil || len(r.Unread) != 0 {
		t.Fatalf("without the pipe: %+v, %v", r.Unread, err)
	}
}

func writeIn(t *testing.T, repo, path, body string) {
	t.Helper()
	path = filepath.Join(repo, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
