package notesource

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

const (
	Source       = "notes"
	MaxNotes     = 500
	stampLayout  = "2006-01-02T15:04:05"
	folderRecord = "folder"
	noteRecord   = "note"
)

var ErrListing = errors.New("the answer from Notes was not in the form looptender asked for")

type Listed struct {
	ID          string
	Modified    time.Time
	Attachments int
	Shared      bool
	Locked      bool
}

type Listing struct {
	FolderShared bool
	Notes        []Listed
}

type Mark struct {
	Modified time.Time `json:"modified"`
	Settled  bool      `json:"settled,omitempty"`
}

type Action string

const (
	Read        Action = "read"
	SkipShared  Action = "shared"
	SkipLocked  Action = "locked"
	SkipSettled Action = "settled"
	SkipWaiting Action = "waiting"
)

type Step struct {
	Note   Listed
	Action Action
}

func Stamp(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

func parseFlag(s string) (bool, bool) {
	switch s {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	return false, false
}

func ParseListing(out string, loc *time.Location) (Listing, error) {
	var l Listing
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(out, "\r", "\n"), "\n"), "\n")
	if len(lines) == 0 || len(lines) > MaxNotes+1 {
		return Listing{}, ErrListing
	}
	head := strings.Split(lines[0], "\t")
	if len(head) != 2 || head[0] != folderRecord {
		return Listing{}, ErrListing
	}
	shared, ok := parseFlag(head[1])
	if !ok {
		return Listing{}, ErrListing
	}
	l.FolderShared = shared
	seen := map[string]bool{}
	for _, line := range lines[1:] {
		f := strings.Split(line, "\t")
		if len(f) != 6 || f[0] != noteRecord || strings.TrimSpace(f[1]) == "" || seen[f[1]] {
			return Listing{}, ErrListing
		}
		at, err := time.ParseInLocation(stampLayout, f[2], loc)
		if err != nil {
			return Listing{}, ErrListing
		}
		count, err := strconv.Atoi(f[3])
		if err != nil || count < 0 {
			return Listing{}, ErrListing
		}
		noteShared, ok1 := parseFlag(f[4])
		locked, ok2 := parseFlag(f[5])
		if !ok1 || !ok2 {
			return Listing{}, ErrListing
		}
		seen[f[1]] = true
		l.Notes = append(l.Notes, Listed{ID: f[1], Modified: at.UTC(), Attachments: count, Shared: noteShared, Locked: locked})
	}
	return l, nil
}

func Plan(marks map[string]Mark, l Listing, now time.Time, quiet time.Duration) []Step {
	if l.FolderShared {
		return nil
	}
	steps := make([]Step, 0, len(l.Notes))
	for _, n := range l.Notes {
		s := Step{Note: n, Action: Read}
		m, known := marks[n.ID]
		switch {
		case n.Shared:
			s.Action = SkipShared
		case n.Locked:
			s.Action = SkipLocked
		case !known || !m.Modified.Equal(n.Modified):
		case m.Settled:
			s.Action = SkipSettled
		case now.Sub(n.Modified) < quiet:
			s.Action = SkipWaiting
		}
		steps = append(steps, s)
	}
	return steps
}

func After(n Listed, now time.Time, quiet time.Duration, waitsForQuiet bool) Mark {
	return Mark{Modified: n.Modified, Settled: !waitsForQuiet || now.Sub(n.Modified) >= quiet}
}

func Keep(marks map[string]Mark, l Listing) map[string]Mark {
	kept := map[string]Mark{}
	for _, n := range l.Notes {
		if m, ok := marks[n.ID]; ok {
			kept[n.ID] = m
		}
	}
	return kept
}

type Again string

const (
	AgainStands     Again = "stands"
	AgainRemoved    Again = "removed"
	AgainUnreadable Again = "unreadable"
	AgainRead       Again = "read"
)

func Recheck(l Listing, id, stamp string, confirming bool) (Listed, Again) {
	if l.FolderShared {
		return Listed{}, AgainUnreadable
	}
	for _, n := range l.Notes {
		if n.ID != id {
			continue
		}
		switch {
		case n.Shared || n.Locked:
			return n, AgainUnreadable
		case !confirming && Stamp(n.Modified) == stamp:
			return n, AgainStands
		}
		return n, AgainRead
	}
	return Listed{}, AgainRemoved
}
