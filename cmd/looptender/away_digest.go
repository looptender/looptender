package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/report"
)

type awayDigestNotice struct {
	Level    string
	NeedsYou int
	Decided  int
	Failed   int
	Held     int
}

func (n awayDigestNotice) Text() string {
	level := n.Level
	if level != "" {
		level = strings.ToUpper(level[:1]) + level[1:]
	}
	return fmt.Sprintf("So far (%s): %d need you · %d decided · %d failed · %d held", level, n.NeedsYou, n.Decided, n.Failed, n.Held)
}

func (n awayDigestNotice) Data() map[string]any {
	return map[string]any{"digest": true, "level": n.Level, "needsYou": n.NeedsYou, "decided": n.Decided, "failed": n.Failed, "held": n.Held}
}

func awayDigestText(r away.Record) string {
	every := r.DigestEvery()
	if every == away.DigestOff {
		return "digests off; notices push as they happen"
	}
	return fmt.Sprintf("a digest every %s (at most %d); other notices wait for the next one, or push at once when no more are due", every, away.MaxDigests)
}

type awayBatching struct {
	inner report.Reporter
	cfg   *config.Config
}

func (b awayBatching) Report(ctx context.Context, e report.Event) error {
	if awayHoldNotice(b.cfg, e, awayNow().UTC()) {
		return nil
	}
	return b.inner.Report(ctx, e)
}

func (b awayBatching) Dropped(e report.Event) error {
	if d, ok := b.inner.(report.Dropper); ok {
		return d.Dropped(e)
	}
	return nil
}

func awayBatched(inner report.Reporter, cfg *config.Config) report.Reporter {
	if inner == nil || cfg.Loop.Report == nil || cfg.Loop.Report.Format != "bb-push" {
		return inner
	}
	return awayBatching{inner: inner, cfg: cfg}
}

func awayActive(now time.Time) (string, *away.Record) {
	dir, err := awayDir()
	if err != nil {
		return "", nil
	}
	r, err := away.Load(dir)
	if err != nil || r == nil || !r.NoticesWait(now) {
		return "", nil
	}
	return dir, r
}

func awaySelfInScope(cfg *config.Config, r away.Record, loops []awayLoopRef) bool {
	for _, l := range loops {
		if filepath.Clean(l.entry.StateDir) == filepath.Clean(cfg.Loop.StateDir) {
			return r.InScope(l.key, l.entry.Loop)
		}
	}
	_, _, key := awayProjectOf(cfg.Loop)
	return r.InScope(key, cfg.Loop.Name)
}

func awayAllHeld(r away.Record, loops []awayLoopRef) bool {
	scoped := awayInScope(r, loops)
	if len(scoped) == 0 {
		return false
	}
	for _, l := range scoped {
		ctl, err := control.Load(l.entry.StateDir)
		if err != nil {
			continue
		}
		if hold, _ := away.HoldOf(ctl); hold == "" && !ctl.Completed {
			return false
		}
	}
	return true
}

func awayHoldNotice(cfg *config.Config, e report.Event, now time.Time) bool {
	if cfg.Loop.Report == nil || !cfg.Loop.Report.ReportsEvent(e.Type) {
		return false
	}
	dir, r := awayActive(now)
	if r == nil {
		return false
	}
	loops, err := awayLoops("")
	if err != nil || !awaySelfInScope(cfg, *r, loops) {
		return false
	}
	ctl, err := control.Load(cfg.Loop.StateDir)
	if err != nil {
		return false
	}
	hold, _ := away.HoldOf(ctl)
	sendLimit := e.Data["hold"] == "send_limit"
	if away.Immediate(e.Type, hold, sendLimit, awayAllHeld(*r, loops)) {
		return false
	}
	held := false
	_, err = away.Update(dir, func(cur *away.Record, unreadable bool) (away.Change, error) {
		if unreadable || cur == nil || cur.ID != r.ID || !cur.NoticesWait(now) {
			return away.Change{}, nil
		}
		next := away.NoteHeld(*cur, now)
		held = true
		return away.Change{Next: &next}, nil
	})
	return err == nil && held
}

func awayDigestTick(e env, cfg *config.Config) {
	now := awayNow().UTC()
	dir, err := awayDir()
	if err != nil {
		return
	}
	r, err := away.Current(dir, now)
	if err != nil || r == nil || (!r.DigestDue(now) && !r.FlushDue(now)) {
		return
	}
	loops, err := awayLoops("")
	if err != nil {
		e.errf("warning: away digest not sent: the loop registry could not be read: %v", err)
		return
	}
	if !awaySelfInScope(cfg, *r, loops) {
		return
	}
	var claimed *away.Record
	held, flush := 0, false
	_, err = away.Update(dir, func(cur *away.Record, unreadable bool) (away.Change, error) {
		if unreadable || cur == nil || cur.ID != r.ID {
			return away.Change{}, nil
		}
		var next away.Record
		switch {
		case cur.DigestDue(now):
			next = away.NoteDigest(*cur, now)
		case cur.FlushDue(now):
			next, flush = away.NoteFlush(*cur, now), true
		default:
			return away.Change{}, nil
		}
		held = cur.Digest.Held
		claimed = &next
		return away.Change{Next: &next}, nil
	})
	if err != nil {
		e.errf("warning: away digest not sent: %v", err)
		return
	}
	if claimed == nil {
		return
	}
	s, built := awayBuildSummaryWithin(e.ctx, *claimed, "", now)
	if !built {
		e.errf("warning: away digest not sent: the summary could not be read within %s; it is not sent again", awaySummaryLimit)
		awayRestoreHeld(e, dir, claimed.ID, held, now)
		return
	}
	n := awayDigestNotice{Level: claimed.Level, NeedsYou: s.Counts.NeedsYou, Decided: s.Counts.Decided, Failed: s.Counts.Failed, Held: held}
	if !flush {
		if err := away.AppendDigest(dir, away.DigestEntry{ID: claimed.ID, At: now, N: claimed.Digest.Sent, NeedsYou: n.NeedsYou, Decided: n.Decided, Failed: n.Failed, Held: n.Held}); err != nil {
			e.errf("warning: away digest %d was not recorded: %v", claimed.Digest.Sent, err)
		}
	}
	if _, accepted := awayNotify(e.ctx, awayChannels(loops, *claimed), n); !accepted {
		e.errf("warning: no channel accepted an away digest; it is not sent again, and the notices it counted stay counted")
		awayRestoreHeld(e, dir, claimed.ID, held, now)
	}
}

func awayRestoreHeld(e env, dir, id string, held int, now time.Time) {
	if held == 0 {
		return
	}
	if _, err := away.Update(dir, func(cur *away.Record, unreadable bool) (away.Change, error) {
		if unreadable || cur == nil || cur.ID != id || cur.Digest == nil {
			return away.Change{}, nil
		}
		next := away.RestoreHeld(*cur, held, now)
		return away.Change{Next: &next}, nil
	}); err != nil {
		e.errf("warning: %d held notices could not be counted again: %v", held, err)
	}
}
