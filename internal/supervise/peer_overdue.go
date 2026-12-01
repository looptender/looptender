package supervise

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/daemoninfo"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/inbox"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	peerOverdueEvent       = "peer_overdue"
	peerDaemonQueryTimeout = 250 * time.Millisecond
)

func resolveRegistryDir(override string) (string, error) {
	if override != "" {
		return override, nil
	}
	if dir, _, err := envvar.RegistryDir.Path(); err != nil {
		return "", err
	} else if dir != "" {
		return dir, nil
	}
	return userdir.Config("registry")
}

func resolveInboxDir(override string) (string, error) {
	if override != "" {
		return override, nil
	}
	return userdir.State()
}

func samePeerPath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	clean := func(p string) string {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return r
		}
		return filepath.Clean(p)
	}
	return clean(a) == clean(b)
}

func loadPeerConfig(entry registry.Entry) (*config.Config, bool) {
	info, err := snapshot.LstatRecord(entry.ConfigPath)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil, false
	}
	cfg, err := config.Load(entry.ConfigPath)
	if err != nil || cfg.Loop.Name != entry.Loop {
		return nil, false
	}
	if !samePeerPath(cfg.Loop.StateDir, entry.StateDir) {
		return nil, false
	}
	return cfg, true
}

func peerDaemonInfo(ctx context.Context, stateDir string) (DaemonInfo, bool) {
	held, err := lock.Held(stateDir, lock.Daemon)
	if err != nil {
		return DaemonInfo{}, false
	}
	if !held {
		return DaemonInfo{}, true
	}
	qCtx, cancel := context.WithTimeout(ctx, peerDaemonQueryTimeout)
	defer cancel()
	snap, qErr := daemoninfo.Query(qCtx, stateDir)
	if qErr != nil {
		// daemon.lock is held by an unresponsive or pre-endpoint daemon: fail
		// closed against raising a spurious peer_overdue alarm.
		return DaemonInfo{}, false
	}
	var info DaemonInfo
	info.StartedAt = snap.StartedAt
	if snap.LastPassAt != nil {
		info.LastPassAt = *snap.LastPassAt
	}
	if snap.LastPassStartedAt != nil {
		info.LastPassStartedAt = *snap.LastPassStartedAt
	}
	if snap.NextCheckAt != nil {
		info.NextCheckAt = *snap.NextCheckAt
	}
	return info, true
}

func peerOverdueSummary(peerLoop string, sch state.Schedule) string {
	dur := state.ShortDuration(sch.For)
	switch sch.Basis {
	case "never_checked":
		return fmt.Sprintf("peer loop %s overdue: no check for %s since enabled or resumed", peerLoop, dur)
	case "usual":
		return fmt.Sprintf("peer loop %s overdue: no check for %s (usual %s)", peerLoop, dur, state.ShortDuration(sch.Usual))
	default:
		return fmt.Sprintf("peer loop %s overdue: no check for %s (threshold %s)", peerLoop, dur, state.ShortDuration(sch.Threshold))
	}
}

// scanPeers inspects registered peer loops read-only to detect dead or stopped
// enabled peers whose checks are overdue with no running check. Claims are
// deduplicated atomically via user-level inbox.jsonl so N live observers emit
// only one inbox item and one report per overdue episode. All registry and
// inbox failures fail open so the observer loop continues uninterrupted.
func (t *tick) scanPeers() {
	if t.opts.DryRun || t.ctx.Err() != nil {
		return
	}
	regDir, err := resolveRegistryDir(t.opts.RegistryDir)
	if err != nil || regDir == "" {
		return
	}
	inboxDir, err := resolveInboxDir(t.opts.InboxDir)
	if err != nil || inboxDir == "" {
		return
	}
	reg, err := registry.Load(regDir)
	if err != nil || len(reg.Entries) == 0 {
		return
	}
	for _, entry := range reg.Entries {
		if t.ctx.Err() != nil || t.left() < minReportTime {
			return
		}
		t.inspectPeer(entry, inboxDir)
	}
}

func (t *tick) clearPeerOverdue(inboxDir string, entry registry.Entry, resumedAt time.Time) {
	if _, err := inbox.Clear(inboxDir, inbox.KindPeerOverdue, entry.ID, resumedAt, t.loop.Name, entry.Loop, t.now); err != nil {
		t.warn("peer overdue inbox clear (%s): %v", entry.Loop, err)
	}
}

func (t *tick) canNotifyPeerOverdue() bool {
	if t.loop.Report == nil || !t.loop.Report.ReportsEvent(peerOverdueEvent) {
		return false
	}
	if _, isNop := t.opts.Reporter.(report.Nop); t.opts.Reporter == nil || isNop {
		return false
	}
	return true
}

func peerResumedAt(st state.File, ctl control.File, now time.Time) time.Time {
	var best time.Time
	for _, cand := range []time.Time{st.CheckedAt, st.CheckFinishedAt, ctl.UpdatedAt} {
		if !cand.IsZero() && !cand.After(now) && cand.After(best) {
			best = cand
		}
	}
	return best
}

func (t *tick) inspectPeer(entry registry.Entry, inboxDir string) {
	if samePeerPath(entry.StateDir, t.loop.StateDir) {
		return
	}
	if cfgPath := t.cfg.Path(); cfgPath != "" && samePeerPath(entry.ConfigPath, cfgPath) {
		return
	}
	cfg, ok := loadPeerConfig(entry)
	if !ok {
		return
	}
	arch, archErr := control.LoadArchive(entry.StateDir)
	if archErr != nil {
		return // fail-closed: unreadable archive counts as archived
	}
	ctl, ctlErr := control.Load(entry.StateDir)
	if ctlErr != nil {
		return
	}
	if control.Archived(arch, ctl) {
		t.clearPeerOverdue(inboxDir, entry, time.Time{})
		return
	}
	gate := ctl.Gate()
	if !gate.Enabled || gate.Paused || gate.AwaitingUser || gate.Completed {
		t.clearPeerOverdue(inboxDir, entry, time.Time{})
		return
	}
	st, stErr := state.Load(entry.StateDir)
	if stErr != nil {
		if os.IsNotExist(stErr) {
			st = state.File{}
		} else {
			return
		}
	}
	if gate.Stop && st.StopRequestedSent {
		t.clearPeerOverdue(inboxDir, entry, time.Time{})
		return
	}
	resumedAt := peerResumedAt(st, ctl, t.now)
	prelim := state.ScheduleOf(st, ScheduleInput(&cfg.Loop, ctl, DaemonInfo{}), t.now)
	if !prelim.Overdue {
		if !resumedAt.IsZero() {
			t.clearPeerOverdue(inboxDir, entry, resumedAt)
		}
		return
	}
	tickBusy, tickErr := lock.Held(entry.StateDir, lock.Tick)
	if tickErr != nil || tickBusy {
		return
	}
	dinfo, dOK := peerDaemonInfo(t.ctx, entry.StateDir)
	if !dOK {
		return
	}
	sch := state.ScheduleOf(st, ScheduleInput(&cfg.Loop, ctl, dinfo), t.now)
	if !sch.Overdue {
		if !resumedAt.IsZero() {
			t.clearPeerOverdue(inboxDir, entry, resumedAt)
		}
		return
	}
	episodeFrom := sch.From
	if resumedAt.After(episodeFrom) {
		episodeFrom = resumedAt
	}
	outcome, err := inbox.Claim(inboxDir, inbox.ClaimRequest{
		Kind:        inbox.KindPeerOverdue,
		Key:         entry.ID,
		EpisodeFrom: episodeFrom,
		SourceLoop:  t.loop.Name,
		SubjectLoop: entry.Loop,
		Summary:     peerOverdueSummary(entry.Loop, sch),
		Severity:    inbox.SeverityWarning,
	}, inbox.ClaimOptions{Now: t.now, WantNotify: t.canNotifyPeerOverdue()})
	if err != nil {
		t.warn("peer overdue inbox (%s): %v", entry.Loop, err)
		return
	}
	if !outcome.Notify {
		return
	}
	data := map[string]any{
		"inboxId":     outcome.Item.ID,
		"kind":        outcome.Item.Kind,
		"subjectLoop": outcome.Item.SubjectLoop,
		"overdueFor":  state.ShortDuration(sch.For),
		"threshold":   state.ShortDuration(sch.Threshold),
		"basis":       sch.Basis,
	}
	if !sch.LastCheckAt.IsZero() {
		data["lastCheckAt"] = sch.LastCheckAt
	}
	t.report(peerOverdueEvent, fmt.Sprintf("%s: %s", t.loop.Name, outcome.Item.Summary), data)
	t.res.PeerOverdue = append(t.res.PeerOverdue, entry.Loop)
}
