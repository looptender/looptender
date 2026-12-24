package state

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const UnreadName = "git-unread.json"

const maxLeaveOut = 7

type UnreadEntry struct {
	UnreadTree
	Since    time.Time `json:"since"`
	Checks   int       `json:"checks"`
	Timeouts int       `json:"timeouts,omitempty"`
	LeaveOut int       `json:"leaveOut,omitempty"`
}

type UnreadRecord struct {
	Version   int                     `json:"version"`
	At        time.Time               `json:"at"`
	StartAt   string                  `json:"startAt,omitempty"`
	Lists     map[string]RecordedList `json:"lists,omitempty"`
	Deferred  int                     `json:"deferred,omitempty"`
	Worktrees []UnreadEntry           `json:"worktrees,omitempty"`
}

var ErrUnreadRecord = errors.New("the record of unread worktrees (git-unread.json) cannot be read")

func LoadUnread(dir string) (*UnreadRecord, error) {
	b, err := snapshot.ReadRecord(filepath.Join(dir, UnreadName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var r UnreadRecord
	if err != nil || len(b) > 8<<20 || json.Unmarshal(b, &r) != nil || r.Version != 1 || r.Deferred < 0 {
		return nil, ErrUnreadRecord
	}
	for _, e := range r.Worktrees {
		if e.Key == "" || e.Checks < 1 || e.Timeouts < 0 || e.LeaveOut < 0 || e.LeaveOut > maxLeaveOut {
			return nil, ErrUnreadRecord
		}
	}
	for _, l := range r.Lists {
		if l.Timeouts < 0 || l.LeaveOut < 0 || l.LeaveOut > maxLeaveOut || len(l.Trees) > maxRecordedTrees {
			return nil, ErrUnreadRecord
		}
		for _, t := range l.Trees {
			if t.Path == "" || len(t.Path) > maxRecordedPath || t.Place < 1 {
				return nil, ErrUnreadRecord
			}
		}
	}
	return &r, nil
}

func SaveUnread(dir string, r *UnreadRecord) error {
	path := filepath.Join(dir, UnreadName)
	if r == nil {
		if err := snapshot.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return saveAllowance(dir, UnreadName, b)
}

func (r *UnreadRecord) Plan() ReadPlan {
	if r == nil {
		return ReadPlan{}
	}
	plan := ReadPlan{LeaveOut: map[string]bool{}, StartAt: r.StartAt, Lists: r.Lists}
	for _, e := range r.Worktrees {
		if e.LeaveOut > 0 {
			plan.LeaveOut[e.Key] = true
		}
	}
	return plan
}

func (r *UnreadRecord) ShortestRun() int {
	if r == nil || len(r.Worktrees) == 0 {
		return 0
	}
	shortest := r.Worktrees[0].Checks
	for _, e := range r.Worktrees[1:] {
		shortest = min(shortest, e.Checks)
	}
	return shortest
}

func NextUnread(previous *UnreadRecord, read []UnreadTree, now time.Time) UnreadRecord {
	before := map[string]UnreadEntry{}
	next := UnreadRecord{Version: 1, At: now}
	if previous != nil {
		next.Deferred = previous.Deferred
		for _, e := range previous.Worktrees {
			before[e.Key] = e
		}
	}
	for _, u := range read {
		e := UnreadEntry{UnreadTree: u, Since: now, Checks: 1}
		if was, ok := before[u.Key]; ok {
			e.Since, e.Checks, e.Timeouts = was.Since, was.Checks+1, was.Timeouts
			if u.Code == GitBackedOff {
				e.Code, e.LeaveOut = was.Code, max(0, was.LeaveOut-1)
				if e.Code == GitBackedOff {
					e.Code = GitTimedOut
				}
			}
		}
		switch u.Code {
		case GitBackedOff:
		case GitTimedOut:
			e.Timeouts++
			e.LeaveOut = min(1<<min(e.Timeouts-1, 3)-1, maxLeaveOut)
		default:
			e.LeaveOut = 0
		}
		next.Worktrees = append(next.Worktrees, e)
	}
	return next
}
