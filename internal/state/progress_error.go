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
	// Git or the filesystem did not answer in time for one worktree: its
	// own git command ran out of time while the check's bound was still open.
	GitTimedOut = "timed_out"
	// The one bound for every worktree of every repository ran out before
	// all were read; the worktree named is where reading had got to.
	GitReadingUnfinished = "reading_unfinished"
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
	if e.Code == GitReadingUnfinished {
		// One bound covers every worktree of every repository, so the place
		// named is where reading stopped, not necessarily a slow worktree.
		return "Git did not finish reading " + e.repositoryWords() + " in time" + e.reached()
	}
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

// repositoryWords names whose worktrees were being read.
func (e *GitProgressError) repositoryWords() string {
	if e.Repositories > 1 {
		return fmt.Sprintf("the worktrees of repository %d of %d in progress.repositories", e.Repository, e.Repositories)
	}
	return "the repository's worktrees"
}

// reached says where reading had got to when time ran out.
func (e *GitProgressError) reached() string {
	if e.Worktree <= 0 {
		return ""
	}
	return fmt.Sprintf(" (it had reached worktree %d of `git worktree list`)", e.Worktree)
}

// Fix is what a person can do about it, in fixed words.
func (e *GitProgressError) Fix() string {
	switch e.Code {
	case GitWorktreePrunablePresent:
		// Not `git worktree repair` inside the worktree: its .git file is what
		// is missing, so Git does not find a repository there. Run from the
		// repository with the worktree's path, repair recreates that file and
		// still reports the broken one and exits 1.
		return "If that worktree is no longer used, run `git worktree prune` in the repository; if it is still used, run `git worktree repair <the worktree's path>` in the repository (it reports the broken .git file and exits 1 while it recreates it), then check `git worktree list`"
	case GitWorktreeUnreadable:
		return "Make its directory readable (mount its volume); if it is gone for good, run `git worktree unlock` on it and then `git worktree prune` in the repository"
	case GitRepositoryUnreadable:
		return "Check that the configured path is a Git repository and that `git worktree list` works there"
	case GitWorktreeCommandFailed:
		return "Run `git status` and `git log -1` in that worktree to see why; a repository needs at least one commit"
	case GitFileMetadataUnavailable:
		return "Check the permissions of the changed files in that worktree"
	case GitTimedOut:
		return fmt.Sprintf("Check that the repository's volume answers; a check gives each git command at most %d seconds", int(gitTimeout/time.Second))
	case GitReadingUnfinished:
		return "Check that the repository's volume answers, and remove worktrees that are no longer used; a check gives Git at most a minute to read every worktree"
	}
	return "Run `git worktree list` in the repository to see which worktree cannot be read"
}

// ProgressUnavailable is the stored form of a GitProgressError: everything
// in it is fixed words or numbers. At is the check that found it.
type ProgressUnavailable struct {
	At           time.Time `json:"at"`
	Code         string    `json:"code"`
	Repository   int       `json:"repository,omitempty"`
	Repositories int       `json:"repositories,omitempty"`
	Worktree     int       `json:"worktree,omitempty"`
	Text         string    `json:"text"`
	Fix          string    `json:"fix"`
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

// gitProgressName is the record of why the last check could not verify Git
// progress. It is a file of its own, not a field of state.json, so builds
// that do not know it neither drop nor rewrite it; it is shown only while
// its time is the last check's.
const gitProgressName = "git-progress.json"

// SaveProgressUnavailable records u for the check at u.At, or removes the
// record when u is nil (the check verified Git, or did not need to).
func SaveProgressUnavailable(dir string, u *ProgressUnavailable) error {
	path := filepath.Join(dir, gitProgressName)
	if u == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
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

// LoadProgressUnavailable is the record for the check at checkedAt, or nil
// when there is none, it is for another check, or it cannot be read.
// The text and the fix are rebuilt from the code and the positions, never
// taken from the file, and an unknown code or a position out of range is
// refused, so a damaged or edited record cannot put words of its own into
// status or the panel.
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
	GitWorktreeCommandFailed: true, GitFileMetadataUnavailable: true, GitTimedOut: true, GitReadingUnfinished: true}
