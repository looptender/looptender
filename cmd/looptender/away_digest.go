package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/state"
)

type awayDigestNotice struct {
	Level    string
	NeedsYou int
	Decided  int
	Failed   int
	Held     int
	Unread   int
	Unknown  bool
	Ended    string
	Notes    int
	Loops    int
}

func (n awayDigestNotice) Text() string {
	return "away digest"
}

func (n awayDigestNotice) Data() map[string]any {
	out := map[string]any{"digest": true, "level": n.Level, "held": n.Held}
	if n.Ended != "" {
		out["ended"] = n.Ended
	}
	if !n.Unknown {
		out["needsYou"], out["decided"], out["failed"], out["unread"] = n.NeedsYou, n.Decided, n.Failed, n.Unread
	}
	if n.Notes > 0 {
		out["notes"], out["noteLoops"] = n.Notes, n.Loops
	}
	return out
}

func awayDigestText(r away.Record) string {
	every := r.DigestEvery()
	if every == away.DigestOff {
		return "digests off; notices push as they happen"
	}
	return fmt.Sprintf("a digest every %s (at most %d); other notices wait for the next one, or push at once when no more are due", every, away.MaxDigests)
}

type awayNeedsNotice struct {
	Level   string
	Needs   string
	Waiting int
}

func (n awayNeedsNotice) Text() string {
	return "away notice"
}

func (n awayNeedsNotice) Data() map[string]any {
	out := map[string]any{"level": n.Level, "needs": n.Needs}
	if n.Needs == "urgent" {
		out["waiting"] = n.Waiting
	}
	return out
}

type awayBatching struct {
	inner report.Reporter
	cfg   *config.Config
	hold  bool
}

func (b awayBatching) Report(ctx context.Context, e report.Event) error {
	if b.hold && awayHoldNotice(b.cfg, e, awayNow().UTC()) {
		return nil
	}
	err := b.inner.Report(ctx, e)
	if _, unsent := b.inner.(unsentReport); unsent || b.cfg.Loop.Report == nil || b.cfg.Loop.Report.Format != "telegram" {
		awayForward(ctx, b.cfg, e)
	}
	return err
}

var awayForwardTypes = map[string]bool{"await_user": true, "complete": true, "refusal_streak": true}

func awayForward(parent context.Context, cfg *config.Config, e report.Event) {
	if !awayForwardTypes[e.Type] {
		return
	}
	tg, state, ok := awayTelegramForward()
	if !ok {
		return
	}
	now := awayNow().UTC()
	dir, err := awayDir()
	if err != nil {
		return
	}
	r, err := away.Current(dir, now)
	if err != nil || r == nil || !r.Active() {
		return
	}
	loops, err := awayLoops("")
	if err != nil || !awayReportsSelf(cfg, *r, loops) {
		return
	}
	code := awayNeedsCode(cfg, e, *r, loops)
	if code == "" || code == "all_held" && !awaySelfInScope(cfg, *r, loops) {
		return
	}
	print := ""
	if code == "all_held" {
		print = awayAllHeldPrint(*r, loops)
		if r.AllHeldSent(print) {
			return
		}
	}
	if state.CannotSend() {
		awayNoteUnsent(dir, r.ID, now)
		return
	}
	claimed := true
	_, err = away.Update(dir, func(cur *away.Record, unreadable bool) (away.Change, error) {
		if unreadable || cur == nil || cur.ID != r.ID || !cur.Active() {
			return away.Change{}, nil
		}
		next, ok := away.ClaimForward(*cur, code == "refused" || code == "spend", now)
		if !ok && print != "" {
			next.Forwards.AllHeld = print
		}
		claimed = ok
		return away.Change{Next: &next}, nil
	})
	if err != nil {
		_ = away.NoteUnrecorded(dir, r.ID, now)
	} else if !claimed {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	failed := tg.Send(ctx, awayNeedsNotice{Level: r.Level, Needs: code}) != nil
	if !failed && print == "" {
		return
	}
	_, _ = away.Update(dir, func(cur *away.Record, unreadable bool) (away.Change, error) {
		if unreadable || cur == nil || cur.ID != r.ID || !cur.Active() {
			return away.Change{}, nil
		}
		var next away.Record
		if failed {
			next = away.NoteForwardFailed(*cur, now)
		} else {
			next = away.NoteAllHeld(*cur, print, now)
		}
		return away.Change{Next: &next}, nil
	})
}

func awayNoteUnsent(dir, absence string, now time.Time) bool {
	counted := false
	_, err := away.Update(dir, func(cur *away.Record, unreadable bool) (away.Change, error) {
		if unreadable || cur == nil || cur.ID != absence || !cur.Standing(now) {
			return away.Change{}, nil
		}
		next := away.NoteForwardFailed(*cur, now)
		counted = true
		return away.Change{Next: &next}, nil
	})
	return err == nil && counted
}

func awayAllHeldPrint(r away.Record, loops []awayLoopRef) string {
	var parts []string
	for _, l := range awayInScope(r, loops) {
		ctl, err := control.Load(l.entry.StateDir)
		if err != nil {
			parts = append(parts, l.entry.StateDir+"|unreadable")
			continue
		}
		hold, _ := away.HoldOf(ctl)
		parts = append(parts, fmt.Sprintf("%s|%s|%t|%d", filepath.Clean(l.entry.StateDir), hold, ctl.Completed, ctl.UpdatedAt.UnixNano()))
	}
	sort.Strings(parts)
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:])
}

func awayNeedsCode(cfg *config.Config, e report.Event, r away.Record, loops []awayLoopRef) string {
	hold := ""
	if ctl, err := control.Load(cfg.Loop.StateDir); err == nil {
		hold, _ = away.HoldOf(ctl)
	}
	if h, _ := e.Data["hold"].(string); h == away.HoldRefused || h == away.HoldRestricted || h == away.HoldSpend {
		hold = h
	}
	switch {
	case e.Type == "complete":
		return "complete"
	case e.Type == "refusal_streak", hold == away.HoldRefused, hold == away.HoldRestricted:
		return "refused"
	case hold == away.HoldSpend:
		return "spend"
	case e.Data["hold"] == "send_limit":
		return "send_limit"
	case e.Data["hold"] == configChangedReason:
		return configChangedReason
	case awayAllHeld(r, loops, cfg.Loop.StateDir, e.Data["pendingInteraction"] == true):
		return "all_held"
	}
	return ""
}

func (b awayBatching) Dropped(e report.Event) error {
	if d, ok := b.inner.(report.Dropper); ok {
		return d.Dropped(e)
	}
	return nil
}

func awayBatched(inner report.Reporter, cfg *config.Config) report.Reporter {
	if inner == nil {
		return inner
	}
	hold := cfg.Loop.Report != nil && (cfg.Loop.Report.Format == "bb-push" || cfg.Loop.Report.Format == "telegram")
	return awayBatching{inner: inner, cfg: cfg, hold: hold}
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

func awayReportsSelf(cfg *config.Config, r away.Record, loops []awayLoopRef) bool {
	for _, l := range loops {
		if filepath.Clean(l.entry.StateDir) == filepath.Clean(cfg.Loop.StateDir) {
			return awayReports(r, l)
		}
	}
	return awaySelfInScope(cfg, r, loops) || slices.ContainsFunc(loops, func(l awayLoopRef) bool {
		return l.entry.Loop == cfg.Loop.Name && awayReports(r, l)
	})
}

func awayAllHeld(r away.Record, loops []awayLoopRef, self string, selfWaits bool) bool {
	scoped := awayInScope(r, loops)
	if len(scoped) == 0 {
		return false
	}
	for _, l := range scoped {
		ctl, err := control.Load(l.entry.StateDir)
		if err != nil {
			continue
		}
		if hold, _ := away.HoldOf(ctl); hold != "" || ctl.Completed || (selfWaits && l.entry.StateDir == self) {
			continue
		}
		if st, err := state.Load(l.entry.StateDir); err == nil && !st.AwaitingReported {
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
	if h, _ := e.Data["hold"].(string); h == away.HoldRefused || h == away.HoldRestricted || h == away.HoldSpend {
		hold = h
	}
	sendLimit := e.Data["hold"] == "send_limit"
	if away.Immediate(e.Type, hold, sendLimit, awayAllHeld(*r, loops, cfg.Loop.StateDir, e.Data["pendingInteraction"] == true)) {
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
	if !awayReportsSelf(cfg, *r, loops) {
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
	n := awayDigestNotice{Level: claimed.Level, Held: held, Unknown: !built || s.UnreadLoops < 0, Ended: claimed.EndedBy}
	n.Notes, n.Loops = claimed.NotesSent()
	if built {
		n.NeedsYou, n.Decided, n.Failed, n.Unread = s.Counts.NeedsYou, s.Counts.Decided, s.Counts.Failed, s.UnreadLoops
	} else {
		e.errf("warning: the away digest carries no counts: the summary could not be read within %s", awaySummaryLimit)
	}
	for _, name := range awayUnusedReports(loops, *claimed) {
		e.errf("warning: away digest: %s", awayUnusedLine(name))
	}
	_, accepted := awayNotify(e.ctx, awayChannels(loops, *claimed), n)
	if !flush && !n.Unknown {
		if err := away.AppendDigest(dir, away.DigestEntry{ID: claimed.ID, At: now, N: claimed.Digest.Sent, NeedsYou: n.NeedsYou, Decided: n.Decided, Failed: n.Failed, Held: n.Held, Accepted: accepted}); err != nil {
			e.errf("warning: away digest %d was not recorded: %v", claimed.Digest.Sent, err)
		}
	}
	if !accepted {
		e.errf("warning: no channel accepted an away digest; it is not sent again, and the notices it counted stay counted")
		return
	}
	if held == 0 {
		return
	}
	if _, err := away.Update(dir, func(cur *away.Record, unreadable bool) (away.Change, error) {
		if unreadable || cur == nil || cur.ID != claimed.ID || cur.Digest == nil {
			return away.Change{}, nil
		}
		next := away.NoteAccepted(*cur, held, now)
		return away.Change{Next: &next}, nil
	}); err != nil {
		e.errf("warning: the away digest went out, but its %d held notices stay counted: %v", held, err)
	}
}
