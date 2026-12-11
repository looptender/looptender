package supervise

import (
	"fmt"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

type UnreadNote struct {
	Repository   int    `json:"repository,omitempty"`
	Repositories int    `json:"repositories,omitempty"`
	Worktree     int    `json:"worktree"`
	Code         string `json:"code"`
	Checks       int    `json:"checks"`
}

func (t *tick) readProgress(previous string) (string, error) {
	if !t.unreadLoaded {
		t.unreadLoaded = true
		t.unreadPrevious, t.unreadErr = state.LoadUnread(t.loop.StateDir)
	}
	r, err := t.opts.ReadProgress(t.loop.Progress.Repositories, t.unreadPrevious.Plan())
	if err != nil {
		t.keepUnreadRecord(r.Lists)
		return "", err
	}
	next := state.NextUnread(t.unreadPrevious, r.Unread, t.now)
	next.StartAt, next.Lists = r.NextStart, r.Lists
	for _, repo := range r.FromRecord {
		where := "the repository"
		if r.Repos > 1 {
			where = fmt.Sprintf("repository %d of %d in progress.repositories", repo, r.Repos)
		}
		t.warn("%s did not list its worktrees in time (a worktree may be on a volume that does not answer); this check used the list from the last check whose listing succeeded, so a worktree added since is not seen until a listing succeeds", where)
	}
	t.unreadNext = &next
	t.res.UnreadWorktrees = nil
	for _, e := range next.Worktrees {
		t.res.UnreadWorktrees = append(t.res.UnreadWorktrees, UnreadNote{Repository: e.Repository, Repositories: e.Repositories, Worktree: e.Worktree, Code: e.Code, Checks: e.Checks})
	}
	if n := len(next.Worktrees); n > 0 {
		first := next.Worktrees[0].Problem().Sentence()
		if n > 1 {
			first += fmt.Sprintf(", and %d more", n-1)
		}
		t.warn("%s of progress.repositories could not be read by Git at this check and count as unchanged, neither progress nor its absence: %s; see status", worktreeWords(n), first)
	}
	return state.CarryUnread(previous, r.Fingerprint, r.Unread), nil
}

func (t *tick) keepUnreadRecord(lists map[string]state.RecordedList) {
	next := state.UnreadRecord{Version: 1}
	if p := t.unreadPrevious; p != nil {
		next = *p
	}
	next.At = t.now
	merged := map[string]state.RecordedList{}
	for k, v := range next.Lists {
		merged[k] = v
	}
	for k, v := range lists {
		merged[k] = v
	}
	if len(merged) == 0 {
		merged = nil
	}
	next.Lists = merged
	t.unreadNext = &next
}

func (t *tick) unreadRecordUnknown() bool {
	return t.unreadErr != nil || (t.unreadPrevious == nil && t.progressExisted)
}

func (t *tick) resetUnreadDeferrals() {
	if n := t.unreadNext; n != nil {
		n.Deferred = decide.UnreadDeferrals(decide.UnreadInput{Deferred: n.Deferred, GitMoved: t.gitMoved, Bound: t.loop.Progress.UnreadChecksAllowed(), RecordUnknown: t.unreadRecordUnknown()})
	}
}

func (t *tick) unreadVerdict(p state.Progress, timeout time.Duration) decide.UnreadVerdict {
	reached := p.Reached(t.now, timeout)
	n := t.unreadNext
	if n == nil {
		return decide.UnreadHold(decide.UnreadInput{Reached: reached, GitMoved: t.gitMoved})
	}
	v := decide.UnreadHold(decide.UnreadInput{Reached: reached, Unread: len(n.Worktrees), ShortestRun: n.ShortestRun(), Deferred: n.Deferred,
		GitMoved: t.gitMoved, Bound: t.loop.Progress.UnreadChecksAllowed(), RecordUnknown: t.unreadRecordUnknown()})
	n.Deferred = v.Deferred
	return v
}

func worktreeWords(n int) string {
	if n == 1 {
		return "1 worktree"
	}
	return fmt.Sprintf("%d worktrees", n)
}
