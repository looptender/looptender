package state

import (
	"context"
	"errors"
	"fmt"
)

// Why Git progress could not be verified. A check that cannot verify
// progress does no automatic provider work, so the reason is said where a
// person looks (status, the check record, the panel) in fixed words: a
// code, the repository's place in progress.repositories and the worktree's
// place in `git worktree list`. No path, Git output or error text is kept,
// so it can be stored and shown anywhere.
const (
	// A worktree Git marks prunable whose directory still exists: Git no
	// longer recognises the directory as that worktree.
	GitWorktreePrunablePresent = "worktree_prunable_but_present"
	// A worktree Git does not mark prunable that cannot be read: a locked
	// worktree on a volume that is not mounted, or a permission problem.
	GitWorktreeUnreadable = "worktree_unreadable"
	// `git worktree list` failed in the configured repository: it is not a
	// Git repository, it is gone, or git cannot run there.
	GitRepositoryUnreadable = "repository_unreadable"
	// git log, status or diff failed in a worktree; a repository with no
	// commit yet is the usual cause.
	GitWorktreeCommandFailed = "worktree_git_failed"
	// A file Git reports as changed could not be inspected.
	GitFileMetadataUnavailable = "file_metadata_unavailable"
	// Git or the filesystem did not answer in time.
	GitTimedOut = "timed_out"
)

// GitProgressError is why a progress fingerprint could not be taken.
type GitProgressError struct {
	Code string
	// Repository is the repository's 1-based place among those fingerprinted,
	// of Repositories. Worktree is the worktree's 1-based place in that
	// repository's `git worktree list` (1 is the repository itself), 0 when
	// the failure is not about one worktree.
	Repository, Repositories, Worktree int
	err                                error
}

func (e *GitProgressError) Unwrap() error { return e.err }

func (e *GitProgressError) Error() string { return e.Sentence() }

// where names the repository and worktree by position.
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

// Sentence is the reason, in fixed words.
func (e *GitProgressError) Sentence() string {
	what := map[string]string{
		GitWorktreePrunablePresent: "is marked prunable by Git but its directory still exists",
		GitWorktreeUnreadable:      "cannot be read and Git does not mark it prunable",
		GitRepositoryUnreadable:    "could not list its worktrees",
		GitWorktreeCommandFailed:   "could not be read by git log, status or diff",
		GitFileMetadataUnavailable: "has a changed file whose size and time could not be read",
		GitTimedOut:                "did not answer Git in time",
	}[e.Code]
	if what == "" {
		what = "could not be read"
	}
	return e.where() + " " + what
}

// Fix is what a person can do about it, in fixed words.
func (e *GitProgressError) Fix() string {
	switch e.Code {
	case GitWorktreePrunablePresent:
		return "If that worktree is no longer used, run `git worktree prune` in the repository; if it is still used, run `git worktree repair` in its directory"
	case GitWorktreeUnreadable:
		return "Make its directory readable (mount its volume); if it is gone for good, run `git worktree unlock` on it and then `git worktree prune` in the repository"
	case GitRepositoryUnreadable:
		return "Check that the configured path is a Git repository and that `git worktree list` works there"
	case GitWorktreeCommandFailed:
		return "Run `git status` and `git log -1` in that worktree to see why; a repository needs at least one commit"
	case GitFileMetadataUnavailable:
		return "Check the permissions of the changed files in that worktree"
	case GitTimedOut:
		return "Check that the repository's volume answers; a check gives Git at most a minute"
	}
	return "Run `git worktree list` in the repository to see which worktree cannot be read"
}

// ProgressUnavailable is the stored form of a GitProgressError: everything
// in it is fixed words or numbers.
type ProgressUnavailable struct {
	Code         string `json:"code"`
	Repository   int    `json:"repository,omitempty"`
	Repositories int    `json:"repositories,omitempty"`
	Worktree     int    `json:"worktree,omitempty"`
	Text         string `json:"text"`
	Fix          string `json:"fix"`
}

// ProgressUnavailableOf is the stored reason for err, or nil when err is not
// a GitProgressError.
func ProgressUnavailableOf(err error) *ProgressUnavailable {
	var g *GitProgressError
	if !errors.As(err, &g) {
		return nil
	}
	return &ProgressUnavailable{Code: g.Code, Repository: g.Repository, Repositories: g.Repositories, Worktree: g.Worktree, Text: g.Sentence(), Fix: g.Fix()}
}

// gitFailure classifies err from one step; a timeout wins over the step's code.
func gitFailure(code string, worktree int, err error) *GitProgressError {
	if errors.Is(err, context.DeadlineExceeded) {
		code = GitTimedOut
	}
	return &GitProgressError{Code: code, Worktree: worktree, err: err}
}
