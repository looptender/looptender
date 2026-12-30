package control

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const (
	progressHoldsName    = "progress-holds.json"
	maxProgressHolds     = 64
	maxProgressHoldBytes = 8 << 10
	progressClockSlack   = time.Minute
)

type progressHold struct {
	From  time.Time `json:"from"`
	Until time.Time `json:"until"`
}

func (f File) holdsProgress() bool {
	return f.Gate().Enabled && !f.Stop && !f.Completed && (f.Paused || f.AwaitingUser) && !f.UpdatedAt.IsZero()
}

func progressHolds(dir string, through time.Time) []progressHold {
	path := filepath.Join(dir, progressHoldsName)
	info, err := snapshot.LstatRecord(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxProgressHoldBytes {
		return nil
	}
	file, err := snapshot.OpenRecord(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	if opened, err := file.Stat(); err != nil || !os.SameFile(info, opened) {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(file, maxProgressHoldBytes+1))
	var spans []progressHold
	if err != nil || len(b) > maxProgressHoldBytes || json.Unmarshal(b, &spans) != nil {
		return nil
	}
	return usableProgressHolds(spans, through)
}

func usableProgressHolds(spans []progressHold, through time.Time) []progressHold {
	if len(spans) > maxProgressHolds {
		return nil
	}
	var last time.Time
	for i, s := range spans {
		if s.From.IsZero() || s.From.Before(last) || !s.Until.After(s.From) {
			return nil
		}
		if s.Until.After(through) {
			return spans[:i]
		}
		last = s.Until
	}
	return spans
}

func (f File) recordProgressHold(dir string, until time.Time) {
	if b := f.nextProgressHolds(until, func(through time.Time) []progressHold { return progressHolds(dir, through) }); b != nil {
		_ = writeAtomic(filepath.Join(dir, progressHoldsName), b, 0600)
	}
}

func (f File) nextProgressHolds(until time.Time, read func(time.Time) []progressHold) []byte {
	if !f.holdsProgress() || !until.After(f.UpdatedAt) {
		return nil
	}
	spans := read(f.UpdatedAt)
	if n := len(spans); n > 0 && spans[n-1].Until.Equal(f.UpdatedAt) {
		spans[n-1].Until = until
	} else {
		spans = append(spans, progressHold{From: f.UpdatedAt, Until: until})
	}
	b, err := json.Marshal(spans[max(0, len(spans)-maxProgressHolds):])
	if err != nil {
		return nil
	}
	return append(b, '\n')
}

func (f File) ProgressHeld(dir string, since, until, now time.Time) time.Duration {
	if !until.After(since) || f.UpdatedAt.IsZero() || f.UpdatedAt.After(now.Add(progressClockSlack)) {
		return 0
	}
	var held time.Duration
	if f.UpdatedAt.After(since) {
		for _, s := range progressHolds(dir, f.UpdatedAt) {
			if s.From.Before(since) {
				s.From = since
			}
			if s.Until.After(until) {
				s.Until = until
			}
			if s.Until.After(s.From) {
				held += s.Until.Sub(s.From)
			}
		}
	}
	if f.holdsProgress() && until.After(f.UpdatedAt) {
		held += min(until.Sub(f.UpdatedAt), until.Sub(since))
	}
	return held
}
