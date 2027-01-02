package main

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNotifyStateDefaultsChoicesAndTheMenusHeartbeat(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	st := readNotifyState(dir, now)
	if !st.Kinds[noticeNeedsYou] || !st.Kinds[noticeLimit] || !st.Kinds[noticeSupervisor] || st.Kinds[noticeDisk] || st.Menu.Notifying || st.Menu.LastRunningAt != nil || st.Browser {
		t.Fatalf("defaults: %+v", st)
	}
	if err := setNotify(dir, noticeDisk, nil, true, now); err != nil {
		t.Fatal(err)
	}
	if err := setNotify(dir, noticeLimit, nil, false, now); err != nil {
		t.Fatal(err)
	}
	yes := true
	if err := setNotify(dir, "", &yes, false, now); err != nil {
		t.Fatal(err)
	}
	if err := setNotify(dir, "not_a_kind", nil, true, now); err == nil {
		t.Error("an unknown kind is refused")
	}
	st = readNotifyState(dir, now)
	if !st.Kinds[noticeDisk] || st.Kinds[noticeLimit] || !st.Kinds[noticeNeedsYou] || !st.Browser {
		t.Fatalf("choices: %+v", st)
	}
	if err := notifyBeat(dir, true, 0, now); err != nil {
		t.Fatal(err)
	}
	if st = readNotifyState(dir, now.Add(time.Minute)); !st.Menu.Notifying || st.Menu.LastRunningAt == nil || !st.Menu.LastRunningAt.Equal(now) {
		t.Errorf("fresh: %+v", st.Menu)
	}
	if st = readNotifyState(dir, now.Add(notifyMenuFresh+time.Second)); st.Menu.Notifying || st.Menu.LastRunningAt == nil {
		t.Errorf("stale: %+v", st.Menu)
	}
	if err := notifyBeat(dir, false, 0, now); err != nil {
		t.Fatal(err)
	}
	if st = readNotifyState(dir, now); st.Menu.Notifying {
		t.Error("a menu that says it is not notifying is not")
	}
	if st = readNotifyState(t.TempDir(), now); !st.Kinds[noticeNeedsYou] {
		t.Error("defaults")
	}
}

func TestPanelListAndTheDockReportCarryTheNotifyState(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	_ = notifyBeat(dir, true, 0, now)
	r := buildDockReport(nil, now, time.Minute, defaultStaleAfter, false, true, 0, true)
	r.Notify = readNotifyState(dir, now)
	b, _ := json.Marshal(buildPanelList(r))
	if !strings.Contains(string(b), `"notify":{"kinds":`) || !strings.Contains(string(b), `"notifying":true`) {
		t.Errorf("%s", b)
	}
}

func TestPanelNotifyCommandWritesTheSharedFilesAndRefusesBadArguments(t *testing.T) {
	base := t.TempDir()
	previous := panelStateBase
	panelStateBase = func() (string, error) { return base, nil }
	defer func() { panelStateBase = previous }()
	run := func(args ...string) (int, string) {
		var out, errs bytes.Buffer
		code := run(context.Background(), append([]string{"panel", "notify"}, args...), &out, &errs)
		return code, errs.String()
	}
	if code, e := run("set", "--kind", "hold", "--on"); code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	if code, _ := run("heartbeat", "--notifying=true"); code != 0 {
		t.Fatal(code)
	}
	st := readNotifyState(panelClientsDir(""), time.Now())
	if !st.Kinds["hold"] || !st.Menu.Notifying {
		t.Errorf("%+v", st)
	}
	for _, bad := range [][]string{{}, {"set"}, {"set", "--kind", "nope", "--on"}, {"set", "--kind", "hold"}, {"set", "--kind", "hold", "--on", "--off"}, {"heartbeat", "extra"}, {"unknown"}} {
		if code, _ := run(bad...); code != exitUsage {
			t.Errorf("%v: %d", bad, code)
		}
	}
}

func notifyBeatRunning(t *testing.T, pids ...int) {
	t.Helper()
	old := notifyBeatAlive
	notifyBeatAlive = func(pid int) bool { return slices.Contains(pids, pid) }
	t.Cleanup(func() { notifyBeatAlive = old })
}

func TestAMenuThatDoesNotNotifyReplacesTheBeatOfAMenuThatIsGone(t *testing.T) {
	now := time.Date(2027, 1, 2, 15, 37, 46, 0, time.UTC)
	for _, tc := range []struct {
		name     string
		earlier  notifyMenuBeat
		running  []int
		replaced bool
	}{
		{"weeks old, its process gone", notifyMenuBeat{Version: 1, At: now.Add(-39 * 24 * time.Hour), PID: 100}, []int{200}, true},
		{"weeks old, its process id in use again", notifyMenuBeat{Version: 1, At: now.Add(-39 * 24 * time.Hour), PID: 100}, []int{100, 200}, true},
		{"a moment old, its process gone", notifyMenuBeat{Version: 1, At: now.Add(-time.Second), Notifying: true, PID: 100}, []int{200}, true},
		{"just past fresh, still running", notifyMenuBeat{Version: 1, At: now.Add(-notifyMenuFresh), Notifying: true, PID: 100}, []int{100, 200}, true},
		{"dated more than a minute ahead, still running", notifyMenuBeat{Version: 1, At: now.Add(61 * time.Second), Notifying: true, PID: 100}, []int{100, 200}, true},
		{"dated a little ahead, still running", notifyMenuBeat{Version: 1, At: now.Add(30 * time.Second), Notifying: true, PID: 100}, []int{100, 200}, false},
		{"no process id", notifyMenuBeat{Version: 1, At: now.Add(-time.Second), Notifying: true}, []int{200}, true},
		{"fresh and still running", notifyMenuBeat{Version: 1, At: now.Add(-time.Second), Notifying: true, PID: 100}, []int{100, 200}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			notifyBeatRunning(t, tc.running...)
			if err := notifyWrite(dir, notifyMenuFile, tc.earlier); err != nil {
				t.Fatal(err)
			}
			if err := notifyBeat(dir, false, 200, now); err != nil {
				t.Fatal(err)
			}
			var got notifyMenuBeat
			if !notifyRead(dir, notifyMenuFile, &got) {
				t.Fatal("no beat")
			}
			if replaced := got.PID == 200 && got.At.Equal(now); replaced != tc.replaced {
				t.Fatalf("%+v, want replaced %v", got, tc.replaced)
			}
		})
	}
}

func TestAQuittingMenuCannotRetractTheMenuThatReplacedIt(t *testing.T) {
	notifyBeatRunning(t, 100, 200)
	dir := t.TempDir()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	_ = notifyBeat(dir, true, 100, now)
	_ = notifyBeat(dir, true, 200, now.Add(2*time.Second))
	_ = notifyBeat(dir, false, 100, now.Add(3*time.Second))
	if st := readNotifyState(dir, now.Add(4*time.Second)); !st.Menu.Notifying {
		t.Error("the old menu's late quit retracted the new menu's beat")
	}
	_ = notifyBeat(dir, false, 200, now.Add(5*time.Second))
	if st := readNotifyState(dir, now.Add(6*time.Second)); st.Menu.Notifying {
		t.Error("a menu that quits retracts its own beat")
	}
}

func TestHostIsAKindThatIsOnByDefaultAndCanBeSwitched(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	if st := readNotifyState(dir, now); !st.Kinds[noticeHost] {
		t.Fatalf("host is on by default: %+v", st.Kinds)
	}
	if err := setNotify(dir, noticeHost, nil, false, now); err != nil {
		t.Fatal(err)
	}
	if st := readNotifyState(dir, now); st.Kinds[noticeHost] {
		t.Error("host cannot be turned off")
	}
	if !notifyKindKnown("host") {
		t.Error("host is not a known kind")
	}
}

func TestTheHeartbeatsOwnershipCheckAndWriteAreOneStepAgainstAConcurrentBeat(t *testing.T) {
	notifyBeatRunning(t, 100, 200)
	dir := t.TempDir()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	_ = notifyBeat(dir, true, 100, now)
	held, err := notifyBeatLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- notifyBeat(dir, false, 100, now.Add(time.Second)) }()
	time.Sleep(100 * time.Millisecond)
	if err := notifyWrite(dir, notifyMenuFile, notifyMenuBeat{Version: 1, At: now.Add(time.Second), Notifying: true, PID: 200}); err != nil {
		t.Fatal(err)
	}
	held.Release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	var beat notifyMenuBeat
	if !notifyRead(dir, notifyMenuFile, &beat) || beat.PID != 200 || !beat.Notifying {
		t.Errorf("the old menu's retraction landed over the new menu's beat: %+v", beat)
	}
	held2, _ := notifyBeatLock(dir)
	defer held2.Release()
	start := time.Now()
	if err := notifyBeat(dir, false, 200, now.Add(time.Minute)); err == nil {
		t.Error("a beat wrote without the lock")
	}
	if time.Since(start) > 5*time.Second {
		t.Error("a beat waited too long for the lock")
	}
	if !notifyRead(dir, notifyMenuFile, &beat) || !beat.Notifying {
		t.Error("an unguarded write changed the beat")
	}
}
