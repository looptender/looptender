package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
)

type unreadWorktreeOut struct {
	Repository   int       `json:"repository,omitempty"`
	Repositories int       `json:"repositories,omitempty"`
	Worktree     int       `json:"worktree"`
	Code         string    `json:"code"`
	Text         string    `json:"text"`
	Checks       int       `json:"checks"`
	Since        time.Time `json:"since"`
	LastCheck    time.Time `json:"lastCheck"`
	path         string
	pipe         string
}

func loadUnreadWorktrees(dir string) ([]unreadWorktreeOut, error) {
	rec, err := state.LoadUnread(dir)
	if err != nil || rec == nil {
		return nil, err
	}
	var out []unreadWorktreeOut
	for _, e := range rec.Worktrees {
		out = append(out, unreadWorktreeOut{Repository: e.Repository, Repositories: e.Repositories, Worktree: e.Worktree, Code: e.Code,
			Text: e.Problem().Sentence(), Checks: e.Checks, Since: e.Since, LastCheck: rec.At, path: e.Path, pipe: e.Pipe})
	}
	return out, nil
}

func (u unreadWorktreeOut) line() string {
	return fmt.Sprintf("%s, unread for %s in a row since %s (last %s); count as unchanged: %s", u.Text, checksWords(u.Checks), when(u.Since), when(u.LastCheck), u.place())
}

func (u unreadWorktreeOut) place() string {
	if u.pipe == "" {
		return u.path
	}
	return fmt.Sprintf("%s (the pipe is %q in it)", u.path, u.pipe)
}

func checksWords(n int) string {
	if n == 1 {
		return "1 check"
	}
	return fmt.Sprintf("%d checks", n)
}

func doctorUnreadWorktrees(r *doctorReport, l config.Loop) {
	if len(l.Progress.Repositories) == 0 {
		return
	}
	trees, err := loadUnreadWorktrees(l.StateDir)
	if err != nil {
		r.add("progress.worktree_unread", "warning", "The record of worktrees Git could not read (git-unread.json) cannot be read, so a no-progress hold is not deferred for an unread worktree.", "Remove "+snapshot.FileWords(state.UnreadName, state.UnreadName)+" from the loop's state directory; the next check writes it again.")
		return
	}
	bound := l.Progress.UnreadChecksAllowed()
	var long []string
	for _, u := range trees {
		if u.Checks >= bound {
			long = append(long, u.place()+" ("+u.Text+", for "+checksWords(u.Checks)+" in a row)")
		}
	}
	if len(long) == 0 {
		r.add("progress.worktree_unread", "ok", "Git answered for every worktree of progress.repositories, or not for fewer than "+checksWords(bound)+" in a row.", "")
		return
	}
	r.add("progress.worktree_unread", "warning",
		fmt.Sprintf("Git could not read %d worktree(s) of progress.repositories for %s or more in a row; checks count them as unchanged, so work there is not seen as progress: %s.", len(long), checksWords(bound), strings.Join(long, "; ")),
		"Check that the worktree's volume is mounted and answers (`git -C <path> status`); remove a named pipe it names; move a worktree on a slow or busy disk to a faster one; remove one no longer used with `git worktree remove <path>`.")
}
