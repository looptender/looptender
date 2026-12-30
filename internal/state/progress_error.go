package state

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const (
	GitWorktreePrunablePresent = "worktree_prunable_but_present"
	GitWorktreeUnreadable      = "worktree_unreadable"
	GitRepositoryUnreadable    = "repository_unreadable"
	GitWorktreeCommandFailed   = "worktree_git_failed"
	GitFileMetadataUnavailable = "file_metadata_unavailable"
	GitAttributesPipe          = "attributes_pipe"
	GitTimedOut                = "timed_out"
	GitReadingUnfinished       = "reading_unfinished"
	GitListingTimedOut         = "listing_timed_out"
)

type GitProgressError struct {
	Code                               string
	Repository, Repositories, Worktree int
	err                                error
}

func (e *GitProgressError) Unwrap() error { return e.err }

func (e *GitProgressError) Error() string { return e.Sentence() }

func (e *GitProgressError) where() string {
	repo := "the repository"
	if e.Repositories > 1 {
		repo = fmt.Sprintf("repository %d of %d in progress.repositories", e.Repository, e.Repositories)
	}
	if e.Worktree <= 0 {
		return repo
	}
	if e.Worktree == 1 {
		return repo + " itself (the first entry of `git worktree list`)"
	}
	return fmt.Sprintf("worktree %d of `git worktree list` in %s", e.Worktree, repo)
}

func (e *GitProgressError) Sentence() string {
	if e.Code == GitReadingUnfinished {
		return "Git did not finish reading " + e.repositoryWords() + " in time" + e.reached()
	}
	what := map[string]string{
		GitWorktreePrunablePresent: "is marked prunable by Git but its directory still exists",
		GitWorktreeUnreadable:      "cannot be read and Git does not mark it prunable",
		GitRepositoryUnreadable:    "could not list its worktrees",
		GitWorktreeCommandFailed:   "could not be read by git log, status or diff",
		GitFileMetadataUnavailable: "has a changed file whose size and time could not be read",
		GitAttributesPipe:          "has a named pipe in place of a .gitattributes file, which Git would wait on",
		GitTimedOut:                "did not answer Git in time",
		GitListingTimedOut:         "did not list its worktrees in time, and no earlier list of them is recorded",
	}[e.Code]
	if what == "" {
		what = "could not be read"
	}
	return e.where() + " " + what
}

func (e *GitProgressError) repositoryWords() string {
	if e.Repositories > 1 {
		return fmt.Sprintf("the worktrees of repository %d of %d in progress.repositories", e.Repository, e.Repositories)
	}
	return "the repository's worktrees"
}

func (e *GitProgressError) reached() string {
	if e.Worktree <= 0 {
		return ""
	}
	return fmt.Sprintf(" (it had reached worktree %d of `git worktree list`)", e.Worktree)
}

func (e *GitProgressError) Fix() string {
	switch e.Code {
	case GitWorktreePrunablePresent:
		return "If that worktree is no longer used, run `git worktree prune` in the repository; if it is still used, run `git worktree repair <the worktree's path>` in the repository (it reports the broken .git file and exits 1 while it recreates it), then check `git worktree list`"
	case GitWorktreeUnreadable:
		return "Make its directory readable (mount its volume); if it is gone for good, run `git worktree unlock` on it and then `git worktree prune` in the repository"
	case GitRepositoryUnreadable:
		return "Check that the configured path is a Git repository and that `git worktree list` works there"
	case GitWorktreeCommandFailed:
		return "Run `git status` and `git log -1` in that worktree to see why; a repository needs at least one commit"
	case GitFileMetadataUnavailable:
		return "Check the permissions of the changed files in that worktree"
	case GitAttributesPipe:
		return "Remove that pipe (`status` shows where it is) or put a regular file in its place"
	case GitTimedOut:
		return fmt.Sprintf("Check that the worktree's volume answers; a check gives one worktree %d seconds, plus up to %d for git to exit, within about a minute for every worktree together, and counts a worktree that does not answer as unchanged", int(treeTimeout/time.Second), int((gitWaitDelay+time.Second)/time.Second))
	case GitListingTimedOut:
		return fmt.Sprintf("Check that the volumes of the repository's worktrees answer (`git worktree list` there); a check gives the listing %d seconds, and once one listing succeeds, later checks use its list when the listing does not answer", int(listTimeout/time.Second))
	case GitReadingUnfinished:
		return "Check that the repository's volume answers, and remove worktrees that are no longer used; a check gives Git at most a minute to read every worktree"
	}
	return "Run `git worktree list` in the repository to see which worktree cannot be read"
}

type ProgressUnavailable struct {
	At           time.Time `json:"at"`
	Code         string    `json:"code"`
	Repository   int       `json:"repository,omitempty"`
	Repositories int       `json:"repositories,omitempty"`
	Worktree     int       `json:"worktree,omitempty"`
	Text         string    `json:"text"`
	Fix          string    `json:"fix"`
}

func ProgressUnavailableOf(err error) *ProgressUnavailable {
	var g *GitProgressError
	if !errors.As(err, &g) {
		return nil
	}
	return &ProgressUnavailable{Code: g.Code, Repository: g.Repository, Repositories: g.Repositories, Worktree: g.Worktree, Text: g.Sentence(), Fix: g.Fix()}
}

func gitFailure(code string, worktree int, err error) *GitProgressError {
	if errors.Is(err, context.DeadlineExceeded) {
		code = GitTimedOut
	}
	return &GitProgressError{Code: code, Worktree: worktree, err: err}
}

const gitProgressName = "git-progress.json"

func SaveProgressUnavailable(dir string, u *ProgressUnavailable) error {
	path := filepath.Join(dir, gitProgressName)
	if u == nil {
		if err := snapshot.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	b, err := json.Marshal(u)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".git-progress-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, werr := f.Write(b)
	if cerr := f.Close(); werr != nil || cerr != nil {
		return errors.Join(werr, cerr)
	}
	return snapshot.Replace(f.Name(), path)
}

func LoadProgressUnavailable(dir string, checkedAt time.Time) *ProgressUnavailable {
	b, err := snapshot.ReadRecord(filepath.Join(dir, gitProgressName))
	if err != nil || len(b) > 4096 {
		return nil
	}
	var u ProgressUnavailable
	if json.Unmarshal(b, &u) != nil || checkedAt.IsZero() || !u.At.Equal(checkedAt) || !knownGitProgressCode[u.Code] ||
		u.Repositories < 0 || u.Repository < 0 || u.Repository > u.Repositories || u.Worktree < 0 || u.Worktree > 1<<20 {
		return nil
	}
	g := &GitProgressError{Code: u.Code, Repository: u.Repository, Repositories: u.Repositories, Worktree: u.Worktree}
	u.Text, u.Fix = g.Sentence(), g.Fix()
	return &u
}

var knownGitProgressCode = map[string]bool{GitWorktreePrunablePresent: true, GitWorktreeUnreadable: true, GitRepositoryUnreadable: true,
	GitWorktreeCommandFailed: true, GitFileMetadataUnavailable: true, GitAttributesPipe: true, GitTimedOut: true, GitReadingUnfinished: true, GitListingTimedOut: true}
