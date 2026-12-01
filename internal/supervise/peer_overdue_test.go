package supervise

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/inbox"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/userdir"
	"gopkg.in/yaml.v3"
)

func isolateSuperviseUserDir(t *testing.T, root string) (regDir, inboxDir string) {
	t.Helper()
	home := filepath.Join(root, "home")
	xdgCfg := filepath.Join(root, "xdg-cfg")
	xdgState := filepath.Join(root, "xdg-state")
	appData := filepath.Join(root, "appdata")
	localAppData := filepath.Join(root, "localappdata")
	regOverride := filepath.Join(root, "registry-env")
	for _, d := range []string{home, xdgCfg, xdgState, appData, localAppData, regOverride} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", xdgCfg)
	t.Setenv("XDG_STATE_HOME", xdgState)
	t.Setenv("APPDATA", appData)
	t.Setenv("LOCALAPPDATA", localAppData)
	t.Setenv("LOOPTENDER_REGISTRY_DIR", regOverride)
	t.Setenv("KEEPGOING_REGISTRY_DIR", "")

	cfgHome, err := userdir.Config()
	if err != nil {
		t.Fatalf("userdir.Config: %v", err)
	}
	stHome, err := userdir.State()
	if err != nil {
		t.Fatalf("userdir.State: %v", err)
	}
	for _, p := range []string{cfgHome, stHome} {
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			t.Fatalf("userdir path %q escaped test root %q", p, root)
		}
	}
	return regOverride, stHome
}

func makeRegisteredPeer(t *testing.T, root, regDir, name string, interval time.Duration, mutateCtl func(*control.File), st state.File) (registry.Entry, string, string) {
	t.Helper()
	loopDir := filepath.Join(root, "loops", name)
	stateDir := filepath.Join(loopDir, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(loopDir, config.FileName)
	doc := map[string]any{
		"version": 1,
		"loop": map[string]any{
			"name":        name,
			"state_dir":   stateDir,
			"adapter":     "bb",
			"provider":    "codex",
			"prompt_file": "prompt.md",
			"daemon":      map[string]any{"interval": interval.String()},
			"bb":          map[string]any{"cli": "bb", "thread": "thr_example_" + name},
		},
	}
	b, err := yaml.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(loopDir, "prompt.md"), []byte("Keep going."), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := control.Update(stateDir, mutateCtl); err != nil {
		t.Fatal(err)
	}
	if err := state.Save(stateDir, st); err != nil {
		t.Fatal(err)
	}
	entry, err := registry.Add(regDir, name, cfgPath, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	return entry, cfgPath, stateDir
}

func newObserverWorld(t *testing.T, root, regDir, inboxDir, name string) *world {
	t.Helper()
	loopDir := filepath.Join(root, "loops", name)
	stateDir := filepath.Join(loopDir, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Version: 1,
		Loop: config.Loop{
			Name:     name,
			StateDir: stateDir,
			Prompt:   "Keep going.",
			Agent:    config.Agent{Adapter: "bb", Provider: "codex", Group: "codex", BB: &config.BB{Thread: "thr_" + name}},
			Progress: config.Progress{StallAfter: config.Duration{Duration: 30 * time.Minute}, MinWakeInterval: config.Duration{Duration: time.Hour}},
			Errors:   config.ErrorRules{MaxReprompts: 2, Backoff: config.Duration{Duration: 10 * time.Minute}},
			Report:   &config.Report{Events: config.DefaultReportEvents},
		},
	}
	cfgPath := filepath.Join(loopDir, config.FileName)
	b, _ := yaml.Marshal(map[string]any{
		"version": 1,
		"loop": map[string]any{
			"name":        name,
			"state_dir":   stateDir,
			"adapter":     "bb",
			"provider":    "codex",
			"prompt_file": "prompt.md",
			"bb":          map[string]any{"cli": "bb", "thread": "thr_" + name},
		},
	})
	_ = os.WriteFile(cfgPath, b, 0o600)
	_ = os.WriteFile(filepath.Join(loopDir, "prompt.md"), []byte("Keep going."), 0o600)
	if _, err := control.Update(stateDir, func(f *control.File) { f.Enabled = true }); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Add(regDir, name, cfgPath, stateDir); err != nil {
		t.Fatal(err)
	}
	w := &world{cfg: cfg, dir: stateDir, sessions: filepath.Join(root, "sessions-"+name), adapters: map[string]*fakeAdapter{}, probeOK: map[string]bool{}}
	w.primary(decide.Observation{State: decide.Active})
	return w
}

func TestPeerOverdueDeduplicatedAcrossLiveObserversAndRecovers(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	regDir, inboxDir := isolateSuperviseUserDir(t, root)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	peerEntry, _, peerState := makeRegisteredPeer(t, root, regDir, "peer-quiet", 5*time.Minute, func(f *control.File) {
		f.Enabled = true
		f.UpdatedAt = now.Add(-2 * time.Hour)
	}, state.File{
		CheckedAt:    now.Add(-45 * time.Minute),
		ScheduleGaps: []time.Duration{5 * time.Minute, 5 * time.Minute, 5 * time.Minute},
	})

	obsA := newObserverWorld(t, root, regDir, inboxDir, "observer-a")
	obsB := newObserverWorld(t, root, regDir, inboxDir, "observer-b")

	// Observer A detects overdue peer -> claims inbox item + emits 1 peer_overdue report.
	resA, err := Tick(context.Background(), obsA.cfg, obsA.optsWithUserDirs(now, regDir, inboxDir))
	if err != nil {
		t.Fatalf("obsA tick: %v", err)
	}
	if len(resA.PeerOverdue) != 1 || resA.PeerOverdue[0] != "peer-quiet" {
		t.Fatalf("expected peer-quiet reported by obsA, got %+v", resA.PeerOverdue)
	}
	if countEvent(obsA.reports, peerOverdueEvent) != 1 {
		t.Fatalf("expected 1 peer_overdue report from obsA, got %+v", obsA.reports)
	}

	// Observer B scans the same registry right after -> deduplicated (0 reports).
	resB, err := Tick(context.Background(), obsB.cfg, obsB.optsWithUserDirs(now.Add(time.Minute), regDir, inboxDir))
	if err != nil {
		t.Fatalf("obsB tick: %v", err)
	}
	if len(resB.PeerOverdue) != 0 || countEvent(obsB.reports, peerOverdueEvent) != 0 {
		t.Fatalf("expected obsB deduplicated, got peerOverdue=%v reports=%+v", resB.PeerOverdue, obsB.reports)
	}

	// Peer state and controls were never mutated by observers.
	ctlAfter, _ := control.Load(peerState)
	stAfter, _ := state.Load(peerState)
	if !ctlAfter.Enabled || ctlAfter.Paused || !stAfter.CheckedAt.Equal(now.Add(-45*time.Minute)) {
		t.Fatalf("observer unexpectedly mutated peer loop")
	}

	// Verify 1 open inbox item with safe structured content (no paths).
	items, err := inbox.List(inboxDir, false)
	if err != nil || len(items) != 1 || items[0].Key != peerEntry.ID || items[0].SubjectLoop != "peer-quiet" {
		t.Fatalf("unexpected inbox items: %+v err=%v", items, err)
	}

	// Peer checks resume at t+10m -> observer B clears the episode.
	resumedAt := now.Add(10 * time.Minute)
	if err := state.Save(peerState, state.File{
		CheckedAt:    resumedAt,
		ScheduleGaps: []time.Duration{5 * time.Minute, 5 * time.Minute, 5 * time.Minute},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := Tick(context.Background(), obsB.cfg, obsB.optsWithUserDirs(now.Add(11*time.Minute), regDir, inboxDir)); err != nil {
		t.Fatalf("obsB recovery tick: %v", err)
	}
	if active, _ := inbox.List(inboxDir, false); len(active) != 0 {
		t.Fatalf("expected cleared episode after peer recovery, got %+v", active)
	}

	// Peer stops again at t+50m (40m since resumedAt) -> new episode claimed and reported once.
	resB2, err := Tick(context.Background(), obsB.cfg, obsB.optsWithUserDirs(now.Add(50*time.Minute), regDir, inboxDir))
	if err != nil {
		t.Fatalf("obsB second episode tick: %v", err)
	}
	if len(resB2.PeerOverdue) != 1 || countEvent(obsB.reports, peerOverdueEvent) != 1 {
		t.Fatalf("expected new episode reported after recovery, got peerOverdue=%v reports=%+v", resB2.PeerOverdue, obsB.reports)
	}
}

func TestPeerOverdueExcludesHeldArchivedUnreadableAndRunningPeers(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	regDir, inboxDir := isolateSuperviseUserDir(t, root)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	staleCheck := now.Add(-2 * time.Hour)
	gaps := []time.Duration{5 * time.Minute, 5 * time.Minute, 5 * time.Minute}

	cases := []struct {
		name      string
		st        state.File
		setup     func(*control.File)
		postWrite func(string)
	}{
		{"disabled", state.File{CheckedAt: staleCheck, ScheduleGaps: gaps}, func(f *control.File) { f.Enabled = false }, nil},
		{"paused", state.File{CheckedAt: staleCheck, ScheduleGaps: gaps}, func(f *control.File) { f.Enabled = true; f.Paused = true }, nil},
		{"awaiting-user", state.File{CheckedAt: staleCheck, ScheduleGaps: gaps}, func(f *control.File) { f.Enabled = true; f.AwaitingUser = true }, nil},
		{"completed", state.File{CheckedAt: staleCheck, ScheduleGaps: gaps}, func(f *control.File) { f.Enabled = true; f.Completed = true }, nil},
		{"stop-sent", state.File{CheckedAt: staleCheck, ScheduleGaps: gaps, StopRequestedSent: true}, func(f *control.File) { f.Enabled = true; f.Stop = true }, nil},
		{"recent-check", state.File{CheckedAt: now.Add(-10 * time.Minute), ScheduleGaps: gaps}, func(f *control.File) { f.Enabled = true }, nil},
		{"unreadable-archive", state.File{CheckedAt: staleCheck, ScheduleGaps: gaps}, func(f *control.File) { f.Enabled = true }, func(dir string) {
			if err := os.WriteFile(filepath.Join(dir, control.ArchiveFileName), []byte("{corrupt"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"archived", state.File{CheckedAt: staleCheck, ScheduleGaps: gaps}, func(f *control.File) { f.Enabled = false }, func(dir string) {
			if err := os.WriteFile(filepath.Join(dir, control.ArchiveFileName), []byte(`{"version":1,"at":"2026-12-01T08:00:00Z","hold":"paused"}`), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
	}

	var lockedTickDir, lockedDaemonDir string
	for _, tc := range cases {
		_, _, dir := makeRegisteredPeer(t, root, regDir, tc.name, 5*time.Minute, func(f *control.File) {
			f.UpdatedAt = staleCheck
			tc.setup(f)
		}, tc.st)
		if tc.postWrite != nil {
			tc.postWrite(dir)
		}
	}

	_, _, lockedTickDir = makeRegisteredPeer(t, root, regDir, "tick-busy", 5*time.Minute, func(f *control.File) {
		f.Enabled = true
		f.UpdatedAt = staleCheck
	}, state.File{CheckedAt: staleCheck, ScheduleGaps: gaps})
	tickLock, err := lock.Acquire(lockedTickDir)
	if err != nil {
		t.Fatal(err)
	}
	defer tickLock.Release()

	_, _, lockedDaemonDir = makeRegisteredPeer(t, root, regDir, "daemon-busy", 5*time.Minute, func(f *control.File) {
		f.Enabled = true
		f.UpdatedAt = staleCheck
	}, state.File{CheckedAt: staleCheck, ScheduleGaps: gaps})
	daemonLock, err := lock.AcquireNamed(lockedDaemonDir, lock.Daemon)
	if err != nil {
		t.Fatal(err)
	}
	defer daemonLock.Release()

	obs := newObserverWorld(t, root, regDir, inboxDir, "observer")
	res, err := Tick(context.Background(), obs.cfg, obs.optsWithUserDirs(now, regDir, inboxDir))
	if err != nil {
		t.Fatalf("observer tick: %v", err)
	}
	if len(res.PeerOverdue) != 0 || countEvent(obs.reports, peerOverdueEvent) != 0 {
		t.Fatalf("expected 0 excluded peers reported, got peerOverdue=%v reports=%+v", res.PeerOverdue, obs.reports)
	}
	if _, err := os.Stat(filepath.Join(inboxDir, inbox.FileName)); !os.IsNotExist(err) {
		t.Fatalf("inbox.jsonl should not be created when no peer is overdue")
	}
}

func TestPeerOverdueFailsOpenOnBrokenRegistryOrInbox(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	regDir, inboxDir := isolateSuperviseUserDir(t, root)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	makeRegisteredPeer(t, root, regDir, "peer-overdue", 5*time.Minute, func(f *control.File) {
		f.Enabled = true
		f.UpdatedAt = now.Add(-2 * time.Hour)
	}, state.File{
		CheckedAt:    now.Add(-45 * time.Minute),
		ScheduleGaps: []time.Duration{5 * time.Minute, 5 * time.Minute, 5 * time.Minute},
	})

	// Plant a symlinked inbox.jsonl: Claim must fail safely while the observer tick succeeds.
	obs := newObserverWorld(t, root, regDir, inboxDir, "observer")
	if err := os.MkdirAll(inboxDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "outside.jsonl"), filepath.Join(inboxDir, inbox.FileName)); err != nil && runtime.GOOS != "windows" {
		t.Fatal(err)
	}
	res, err := Tick(context.Background(), obs.cfg, obs.optsWithUserDirs(now, regDir, inboxDir))
	if err != nil {
		t.Fatalf("observer tick must fail open on broken inbox: %v", err)
	}
	if len(res.PeerOverdue) != 0 {
		t.Fatalf("expected no claim on unsafe inbox: %+v", res.PeerOverdue)
	}

	// Corrupt registry.json: observer tick still succeeds cleanly.
	if err := os.WriteFile(filepath.Join(regDir, registry.FileName), []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Tick(context.Background(), obs.cfg, obs.optsWithUserDirs(now.Add(time.Minute), regDir, inboxDir)); err != nil {
		t.Fatalf("observer tick must fail open on corrupt registry: %v", err)
	}
}

func TestPeerOverdueNonReportingObserverDoesNotSwallowNotification(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	regDir, inboxDir := isolateSuperviseUserDir(t, root)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	makeRegisteredPeer(t, root, regDir, "peer-quiet", 5*time.Minute, func(f *control.File) {
		f.Enabled = true
		f.UpdatedAt = now.Add(-2 * time.Hour)
	}, state.File{
		CheckedAt:    now.Add(-45 * time.Minute),
		ScheduleGaps: []time.Duration{5 * time.Minute, 5 * time.Minute, 5 * time.Minute},
	})

	obsNoCfg := newObserverWorld(t, root, regDir, inboxDir, "observer-no-cfg")
	obsNoCfg.cfg.Loop.Report = nil
	optsNoCfg := obsNoCfg.optsWithUserDirs(now, regDir, inboxDir)
	optsNoCfg.Reporter = report.Nop{}

	obsUnsub := newObserverWorld(t, root, regDir, inboxDir, "observer-unsub")
	obsUnsub.cfg.Loop.Report = &config.Report{Events: []string{"error"}}

	obsNop := newObserverWorld(t, root, regDir, inboxDir, "observer-nop")
	optsNop := obsNop.optsWithUserDirs(now.Add(30*time.Second), regDir, inboxDir)
	optsNop.Reporter = report.Nop{}

	obsSub1 := newObserverWorld(t, root, regDir, inboxDir, "observer-sub-1")
	obsSub2 := newObserverWorld(t, root, regDir, inboxDir, "observer-sub-2")

	// Non-reporting / unsubscribed observers tick first: episode is recorded
	// with Notified=false, leaving the single report claim unclaimed.
	if res, err := Tick(context.Background(), obsNoCfg.cfg, optsNoCfg); err != nil || len(res.PeerOverdue) != 0 {
		t.Fatalf("obsNoCfg: res=%+v err=%v", res, err)
	}
	if res, err := Tick(context.Background(), obsUnsub.cfg, obsUnsub.optsWithUserDirs(now.Add(15*time.Second), regDir, inboxDir)); err != nil || len(res.PeerOverdue) != 0 || countEvent(obsUnsub.reports, peerOverdueEvent) != 0 {
		t.Fatalf("obsUnsub: res=%+v reports=%+v err=%v", res, obsUnsub.reports, err)
	}
	if res, err := Tick(context.Background(), obsNop.cfg, optsNop); err != nil || len(res.PeerOverdue) != 0 {
		t.Fatalf("obsNop: res=%+v err=%v", res, err)
	}
	active, err := inbox.List(inboxDir, false)
	if err != nil || len(active) != 1 || active[0].Notified {
		t.Fatalf("expected 1 unnotified open item, got %+v err=%v", active, err)
	}

	// Subscribed observer claims and sends the single report, then second subscribed deduplicates.
	res1, err := Tick(context.Background(), obsSub1.cfg, obsSub1.optsWithUserDirs(now.Add(time.Minute), regDir, inboxDir))
	if err != nil || len(res1.PeerOverdue) != 1 || countEvent(obsSub1.reports, peerOverdueEvent) != 1 {
		t.Fatalf("obsSub1 should win notification: res=%+v reports=%+v err=%v", res1, obsSub1.reports, err)
	}
	res2, err := Tick(context.Background(), obsSub2.cfg, obsSub2.optsWithUserDirs(now.Add(2*time.Minute), regDir, inboxDir))
	if err != nil || len(res2.PeerOverdue) != 0 || countEvent(obsSub2.reports, peerOverdueEvent) != 0 {
		t.Fatalf("obsSub2 should deduplicate after obsSub1 notified: res=%+v reports=%+v err=%v", res2, obsSub2.reports, err)
	}
}

func TestPeerOverdueRecoveryWithCheckFinishedAtTickLockAndInactivePeers(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	regDir, inboxDir := isolateSuperviseUserDir(t, root)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	gaps := []time.Duration{5 * time.Minute, 5 * time.Minute, 5 * time.Minute}
	stale := now.Add(-2 * time.Hour)

	peerNames := []string{"recover-finished-at", "paused", "disabled", "awaiting-user", "completed", "stop-sent", "archived"}
	dirs := make(map[string]string, len(peerNames))
	for _, name := range peerNames {
		_, _, dir := makeRegisteredPeer(t, root, regDir, name, 5*time.Minute, func(f *control.File) {
			f.Enabled = true
			f.UpdatedAt = stale
		}, state.File{CheckedAt: stale, ScheduleGaps: gaps})
		dirs[name] = dir
	}

	obs := newObserverWorld(t, root, regDir, inboxDir, "observer")
	res1, err := Tick(context.Background(), obs.cfg, obs.optsWithUserDirs(now, regDir, inboxDir))
	if err != nil || len(res1.PeerOverdue) != len(peerNames) {
		t.Fatalf("expected all %d overdue peers claimed, got %+v err=%v", len(peerNames), res1.PeerOverdue, err)
	}
	if active, err := inbox.List(inboxDir, false); err != nil || len(active) != len(peerNames) {
		t.Fatalf("expected %d active items, got %d err=%v", len(peerNames), len(active), err)
	}

	// Recover "recover-finished-at" with a recent CheckedAt + CheckFinishedAt strictly
	// after open.At while holding tick.lock (preliminary ScheduleOf skips lock checks
	// and clears using max(CheckedAt, CheckFinishedAt)).
	if err := state.Save(dirs["recover-finished-at"], state.File{
		CheckedAt:       now.Add(-2 * time.Minute),
		CheckFinishedAt: now.Add(2 * time.Minute),
		ScheduleGaps:    gaps,
	}); err != nil {
		t.Fatal(err)
	}
	tickLock, err := lock.Acquire(dirs["recover-finished-at"])
	if err != nil {
		t.Fatal(err)
	}
	defer tickLock.Release()

	// Move each remaining peer into a non-judgeable state without advancing its CheckedAt.
	for name, mutate := range map[string]func(*control.File){
		"paused":        func(f *control.File) { f.Paused = true },
		"disabled":      func(f *control.File) { f.Enabled = false },
		"awaiting-user": func(f *control.File) { f.AwaitingUser = true },
		"completed":     func(f *control.File) { f.Completed = true },
		"stop-sent":     func(f *control.File) { f.Stop = true },
		"archived":      func(f *control.File) { f.Enabled = false },
	} {
		if _, err := control.Update(dirs[name], mutate); err != nil {
			t.Fatal(err)
		}
	}
	if err := state.Save(dirs["stop-sent"], state.File{CheckedAt: stale, StopRequestedSent: true, ScheduleGaps: gaps}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirs["archived"], control.ArchiveFileName), []byte(`{"version":1,"at":"2026-12-01T12:03:00Z","hold":"paused"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := Tick(context.Background(), obs.cfg, obs.optsWithUserDirs(now.Add(5*time.Minute), regDir, inboxDir)); err != nil {
		t.Fatalf("observer cleanup tick: %v", err)
	}
	if active, err := inbox.List(inboxDir, false); err != nil || len(active) != 0 {
		t.Fatalf("expected all %d open items cleared after recovery/hold/archive, got %+v err=%v", len(peerNames), active, err)
	}
}

func (w *world) optsWithUserDirs(now time.Time, regDir, inboxDir string) Options {
	o := w.opts(now)
	o.RegistryDir = regDir
	o.InboxDir = inboxDir
	return o
}

func countEvent(events []report.Event, typ string) int {
	n := 0
	for _, e := range events {
		if e.Type == typ {
			n++
		}
	}
	return n
}
