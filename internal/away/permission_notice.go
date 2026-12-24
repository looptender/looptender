package away

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/snapshot"
)

const (
	NoticeSent    = "notice_sent"
	NoticeFailed  = "notice_failed"
	NoticeUnknown = "notice_unknown"
	NoticeRetry   = "notice_retry"
	NoticeChanged = "notice_changed"
	NoticeClosed  = "notice_closed"

	MaxNoticeTries    = 6
	MaxNoticeUnknowns = 2
	MaxGapPrompts     = 100
	PermissionGapName = "permission-gaps.json"

	noticeSettleTime = time.Minute
	maxGaps          = 64
)

var noticeEvents = []string{NoticeSent, NoticeFailed, NoticeUnknown, NoticeRetry, NoticeChanged, NoticeClosed}

var noticeSpacing = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour}

var ErrPermissionGapsDamaged = errors.New(PermissionGapName + " could not be read, so which permission prompts have not reached the phone is unknown")

var ErrNoticeNotDue = errors.New("this permission prompt notice is not due to be sent again")

type PermissionNotice struct {
	Asked    PermissionEntry
	State    string
	Tries    int
	Unknowns int
	LastAt   time.Time
	RetryAt  time.Time
	Sending  bool
}

func (n PermissionNotice) Undelivered() bool {
	return !n.Sending && slices.Contains([]string{NoticeFailed, NoticeUnknown, NoticeChanged}, n.State)
}

func (n PermissionNotice) Final() bool {
	return n.Undelivered() && n.RetryAt.IsZero()
}

func (n PermissionNotice) Due(now time.Time) bool {
	return n.Undelivered() && !n.RetryAt.IsZero() && !now.Before(n.RetryAt)
}

func PermissionNotices(dir, absence string, now time.Time) ([]PermissionNotice, error) {
	all, err := permissionLines(dir, absence)
	if err != nil {
		return nil, err
	}
	var out []PermissionNotice
	at := map[string]int{}
	for _, p := range all {
		key := p.Absence + "/" + p.Ref
		i, ok := at[key]
		if p.Event == PermissionAsked {
			if !ok {
				at[key] = len(out)
				out = append(out, PermissionNotice{Asked: p, State: NoticeRetry, Tries: 1, LastAt: p.At})
			}
			continue
		}
		if ok {
			out[i].apply(p)
		}
	}
	for i := range out {
		out[i].settle(now)
	}
	return out, nil
}

func (n *PermissionNotice) apply(p PermissionEntry) {
	if n.State == NoticeClosed {
		return
	}
	switch p.Event {
	case NoticeSent, NoticeChanged:
		n.State = p.Event
	case NoticeFailed:
		n.State, n.RetryAt = p.Event, p.RetryAt
	case NoticeUnknown:
		n.State, n.RetryAt = p.Event, time.Time{}
		n.Unknowns++
	case NoticeRetry:
		if n.State == NoticeRetry {
			n.Unknowns++
		}
		n.State, n.RetryAt = p.Event, time.Time{}
		n.Tries++
	default:
		n.State = NoticeClosed
		return
	}
	n.LastAt = p.At
}

func (n *PermissionNotice) settle(now time.Time) {
	if n.State == NoticeRetry {
		if !n.Asked.Tracked {
			n.State = NoticeSent
			return
		}
		n.State = NoticeUnknown
		n.Unknowns++
		n.Sending = now.Sub(n.LastAt) < noticeSettleTime
	}
	if (n.State != NoticeFailed && n.State != NoticeUnknown) || n.Tries >= MaxNoticeTries || n.Unknowns >= MaxNoticeUnknowns {
		n.RetryAt = time.Time{}
		return
	}
	if next := n.LastAt.Add(noticeSpacing[n.Tries-1]); n.RetryAt.Before(next) {
		n.RetryAt = next
	}
}

func StartNoticeRetry(dir, absence, ref string, now time.Time) error {
	return changeNotice(dir, func() (PermissionEntry, error) {
		all, err := PermissionNotices(dir, absence, now)
		if err != nil {
			return PermissionEntry{}, err
		}
		for _, n := range all {
			if n.Asked.Ref == ref && n.Due(now) {
				return n.Asked.notice(NoticeRetry, time.Time{}, now), nil
			}
		}
		return PermissionEntry{}, ErrNoticeNotDue
	})
}

func SettleNotice(dir string, asked PermissionEntry, event string, retryAt, now time.Time) error {
	return changeNotice(dir, func() (PermissionEntry, error) {
		if !slices.Contains(noticeEvents, event) || event == NoticeRetry {
			return PermissionEntry{}, errors.New("refusing to record an unknown notice outcome")
		}
		return asked.notice(event, retryAt, now), nil
	})
}

func (p PermissionEntry) notice(event string, retryAt, now time.Time) PermissionEntry {
	p.Event, p.Answer, p.By, p.At, p.RetryAt = event, "", "", now, retryAt
	return p
}

func changeNotice(dir string, fn func() (PermissionEntry, error)) error {
	if err := checkDir(dir, false); err != nil {
		return err
	}
	l, err := acquire(dir)
	if err != nil {
		return err
	}
	defer l.Release()
	p, err := fn()
	if err != nil {
		return err
	}
	return appendPermission(dir, p)
}

type PermissionGap struct {
	Loop     string    `json:"loop"`
	Thread   string    `json:"thread"`
	Waiting  int       `json:"waiting,omitempty"`
	Capped   int       `json:"capped,omitempty"`
	Unlisted bool      `json:"unlisted,omitempty"`
	First    []string  `json:"first,omitempty"`
	Last     []string  `json:"last,omitempty"`
	Since    time.Time `json:"since"`
	At       time.Time `json:"at"`
}

func (g PermissionGap) Empty() bool {
	return !g.Undelivered() && len(g.First) == 0 && len(g.Last) == 0
}

func (g PermissionGap) Undelivered() bool {
	return g.Waiting > 0 || g.Capped > 0 || g.Unlisted
}

func (g PermissionGap) valid() bool {
	if !config.ValidLoopName(g.Loop) || g.Thread == "" || len(g.Thread) > 128 || g.Waiting < 0 || g.Capped < 0 || g.Since.IsZero() || g.At.IsZero() {
		return false
	}
	return len(g.First) <= MaxGapPrompts && len(g.Last) <= MaxGapPrompts
}

type permissionGaps struct {
	ID   string          `json:"id"`
	Gaps []PermissionGap `json:"gaps"`
}

func PermissionGaps(dir, absence string) ([]PermissionGap, error) {
	b, err := snapshot.ReadRecord(filepath.Join(dir, PermissionGapName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var all permissionGaps
	if err != nil || len(b) > historyTail || json.Unmarshal(b, &all) != nil || !ValidID(all.ID) {
		return nil, ErrPermissionGapsDamaged
	}
	if all.ID != absence {
		return nil, nil
	}
	if slices.ContainsFunc(all.Gaps, func(g PermissionGap) bool { return !g.valid() }) {
		return nil, ErrPermissionGapsDamaged
	}
	return all.Gaps, nil
}

func SetPermissionGap(dir, absence string, g PermissionGap) error {
	if !ValidID(absence) || !g.valid() {
		return errors.New("refusing to record an invalid permission gap")
	}
	if err := checkDir(dir, false); err != nil {
		return err
	}
	l, err := acquire(dir)
	if err != nil {
		return err
	}
	defer l.Release()
	before, err := PermissionGaps(dir, absence)
	if err != nil {
		return err
	}
	next := permissionGaps{ID: absence}
	for _, old := range before {
		if old.Thread != g.Thread {
			next.Gaps = append(next.Gaps, old)
			continue
		}
		if old.Undelivered() && g.Undelivered() {
			g.Since = old.Since
		}
	}
	if !g.Empty() {
		next.Gaps = append(next.Gaps, g)
	}
	if len(next.Gaps) > maxGaps {
		next.Gaps = next.Gaps[len(next.Gaps)-maxGaps:]
	}
	b, err := json.Marshal(next)
	if err != nil {
		return err
	}
	return snapshot.WriteFileAtomic(filepath.Join(dir, PermissionGapName), append(b, '\n'), 0o600, true)
}
