package inbox

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/userdir"
)

func isolateInboxUserDir(t *testing.T, root string) string {
	t.Helper()
	home := filepath.Join(root, "home")
	xdgCfg := filepath.Join(root, "xdg-cfg")
	xdgState := filepath.Join(root, "xdg-state")
	appData := filepath.Join(root, "appdata")
	localAppData := filepath.Join(root, "localappdata")
	regDir := filepath.Join(root, "registry")
	for _, d := range []string{home, xdgCfg, xdgState, appData, localAppData, regDir} {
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
	t.Setenv("LOOPTENDER_REGISTRY_DIR", regDir)
	t.Setenv("KEEPGOING_REGISTRY_DIR", "")

	cfgHome, err := userdir.Config()
	if err != nil {
		t.Fatalf("userdir.Config: %v", err)
	}
	if !withinTestRoot(root, cfgHome) {
		t.Fatalf("userdir.Config() %q escaped test root %q", cfgHome, root)
	}
	stHome, err := userdir.State()
	if err != nil {
		t.Fatalf("userdir.State: %v", err)
	}
	if !withinTestRoot(root, stHome) {
		t.Fatalf("userdir.State() %q escaped test root %q", stHome, root)
	}
	return stHome
}

func withinTestRoot(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func TestClaimDeduplicationCooldownAndConcurrentObservers(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := isolateInboxUserDir(t, root)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	req := ClaimRequest{
		Kind:        KindPeerOverdue,
		Key:         "loop_0123456789abcdef0123456789abcdef",
		EpisodeFrom: t0.Add(-45 * time.Minute),
		SourceLoop:  "observer-a",
		SubjectLoop: "peer-one",
		Summary:     "peer loop peer-one overdue: no check for 45m (usual 5m)",
		Severity:    SeverityWarning,
	}

	// Sequential & concurrent observers contend for the same episode: exactly one wins.
	const observers = 6
	var wins atomic.Int32
	var wg sync.WaitGroup
	errs := make(chan error, observers)
	for i := 0; i < observers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			r := req
			r.SourceLoop = fmt.Sprintf("observer-%d", idx)
			res, err := Claim(dir, r, ClaimOptions{Now: t0.Add(time.Duration(idx) * time.Second), WantNotify: true})
			if err != nil {
				errs <- err
				return
			}
			if res.Recorded && res.Notify {
				wins.Add(1)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("Claim error: %v", err)
	}
	if wins.Load() != 1 {
		t.Fatalf("expected 1 winning claim across %d observers, got %d", observers, wins.Load())
	}

	// Within cooldown, another claim deduplicates cleanly.
	if res, err := Claim(dir, req, ClaimOptions{Now: t0.Add(DefaultCooldown - time.Minute), WantNotify: true}); err != nil || res.Recorded || res.Notify {
		t.Fatalf("expected deduplicated claim within cooldown, got res=%+v err=%v", res, err)
	}
	// After cooldown expires, a fresh reminder claim succeeds.
	res2, err := Claim(dir, req, ClaimOptions{Now: t0.Add(DefaultCooldown + time.Minute), WantNotify: true})
	if err != nil || !res2.Recorded || !res2.Notify || res2.Item.ID == "" {
		t.Fatalf("expected new claim after cooldown, got res=%+v err=%v", res2, err)
	}

	active, err := List(dir, false)
	if err != nil || len(active) != 1 || active[0].ID != res2.Item.ID {
		t.Fatalf("expected 1 active item (%s), got %+v err=%v", res2.Item.ID, active, err)
	}
}

func TestClearOnRecoveryAndRapidReOverdue(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := isolateInboxUserDir(t, root)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	// Missing inbox.jsonl: Clear returns false without creating files or locks.
	if cleared, err := Clear(dir, KindPeerOverdue, "loop_0123456789abcdef0123456789abcdef", t0, "observer-a", "peer-one", t0); err != nil || cleared {
		t.Fatalf("expected no-op clear on missing inbox, got cleared=%v err=%v", cleared, err)
	}
	if _, err := os.Stat(filepath.Join(dir, FileName)); !os.IsNotExist(err) {
		t.Fatalf("Clear unexpectedly created inbox.jsonl")
	}
	if _, err := os.Stat(filepath.Join(dir, LockName+".lock")); !os.IsNotExist(err) {
		t.Fatalf("Clear unexpectedly created inbox.lock")
	}

	key := "loop_0123456789abcdef0123456789abcdef"
	req := ClaimRequest{
		Kind:        KindPeerOverdue,
		Key:         key,
		EpisodeFrom: t0.Add(-30 * time.Minute),
		SourceLoop:  "observer-a",
		SubjectLoop: "peer-one",
		Summary:     "peer loop peer-one overdue: no check for 30m (usual 5m)",
		Severity:    SeverityWarning,
	}
	res, err := Claim(dir, req, ClaimOptions{Now: t0, WantNotify: true})
	if err != nil || !res.Recorded || !res.Notify {
		t.Fatalf("Claim: res=%+v err=%v", res, err)
	}
	item := res.Item

	// Older checkedAt does NOT clear the active episode.
	if cleared, err := Clear(dir, KindPeerOverdue, key, t0.Add(-time.Minute), "observer-a", "peer-one", t0.Add(time.Minute)); err != nil || cleared {
		t.Fatalf("older check must not clear active item: cleared=%v err=%v", cleared, err)
	}

	// Fresh checkedAt strictly after item.At clears the episode.
	resumedAt := item.At.Add(2 * time.Minute)
	if cleared, err := Clear(dir, KindPeerOverdue, key, resumedAt, "observer-b", "peer-one", t0.Add(3*time.Minute)); err != nil || !cleared {
		t.Fatalf("fresh check must clear episode: cleared=%v err=%v", cleared, err)
	}
	if active, err := List(dir, false); err != nil || len(active) != 0 {
		t.Fatalf("expected 0 active items after clear, got %+v err=%v", active, err)
	}
	if all, err := List(dir, true); err != nil || len(all) != 1 || !all[0].Cleared || all[0].ClearedAt == nil {
		t.Fatalf("expected 1 cleared item in history, got %+v err=%v", all, err)
	}

	// Subsequent overdue episode after clearing claims immediately even inside DefaultCooldown.
	res2, err := Claim(dir, ClaimRequest{
		Kind:        KindPeerOverdue,
		Key:         key,
		EpisodeFrom: resumedAt,
		SourceLoop:  "observer-b",
		SubjectLoop: "peer-one",
		Summary:     "peer loop peer-one overdue again: no check for 20m (usual 5m)",
		Severity:    SeverityWarning,
	}, ClaimOptions{Now: t0.Add(25 * time.Minute), WantNotify: true})
	if err != nil || !res2.Recorded || !res2.Notify || res2.Item.ID == item.ID {
		t.Fatalf("expected new claim after clear: res=%+v err=%v", res2, err)
	}

	// Rapid recovery + second overdue without intervening Clear: EpisodeFrom > prev.At wins.
	res3, err := Claim(dir, ClaimRequest{
		Kind:        KindPeerOverdue,
		Key:         key,
		EpisodeFrom: res2.Item.At.Add(5 * time.Minute),
		SourceLoop:  "observer-a",
		SubjectLoop: "peer-one",
		Summary:     "peer loop peer-one overdue after unpaused check: no check for 15m",
		Severity:    SeverityWarning,
	}, ClaimOptions{Now: t0.Add(50 * time.Minute), WantNotify: true})
	if err != nil || !res3.Recorded || !res3.Notify || res3.Item.ID == res2.Item.ID {
		t.Fatalf("expected new claim when EpisodeFrom > prev.At: res=%+v err=%v", res3, err)
	}
}

func TestInboxPruningAndMalformedResilience(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := isolateInboxUserDir(t, root)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	// Write > MaxItems alternating cleared + open items to verify bounded pruning preserves active items.
	for i := 0; i < MaxItems+12; i++ {
		key := fmt.Sprintf("loop_%032x", i)
		req := ClaimRequest{
			Kind:        KindPeerOverdue,
			Key:         key,
			SourceLoop:  "observer-a",
			SubjectLoop: fmt.Sprintf("peer-%d", i),
			Summary:     fmt.Sprintf("peer loop peer-%d overdue: no check for 20m", i),
			Severity:    SeverityWarning,
		}
		at := t0.Add(time.Duration(i) * time.Minute)
		if res, err := Claim(dir, req, ClaimOptions{Now: at, WantNotify: true}); err != nil || !res.Recorded {
			t.Fatalf("claim %d: res=%+v err=%v", i, res, err)
		}
		if i < MaxItems {
			if _, err := Clear(dir, KindPeerOverdue, key, at.Add(time.Second), "observer-a", req.SubjectLoop, at.Add(2*time.Second)); err != nil {
				t.Fatalf("clear %d: %v", i, err)
			}
		}
	}

	info, err := os.Lstat(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > MaxBytes {
		t.Fatalf("inbox.jsonl size %d exceeds MaxBytes %d", info.Size(), MaxBytes)
	}
	items, err := List(dir, true)
	if err != nil || len(items) > MaxItems {
		t.Fatalf("expected <= %d items after pruning, got %d (err=%v)", MaxItems, len(items), err)
	}
	active, err := List(dir, false)
	if err != nil || len(active) != 12 {
		t.Fatalf("expected all 12 active items retained after pruning oldest cleared items, got %d (err=%v)", len(active), err)
	}

	// Malformed lines in inbox.jsonl are ignored while valid records stay protected.
	f, err := os.OpenFile(filepath.Join(dir, FileName), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("{corrupt truncated json\n{\"version\":99,\"kind\":\"bad\"}\n{\"version\":1,\"op\":\"item\",\"id\":\"inbox_0123456789abcdef0123456789abcdef\",\"kind\":\"peer_overdue\",\"key\":\"bad\",\"at\":\"2026-12-01T10:00:00Z\",\"sourceLoop\":\"a\",\"subjectLoop\":\"b\",\"summary\":\"/Users/secret/path\",\"severity\":\"warning\"}\n")
	_ = f.Close()

	activeAfter, err := List(dir, false)
	if err != nil || len(activeAfter) != 12 {
		t.Fatalf("malformed lines affected valid items: %d err=%v", len(activeAfter), err)
	}
}

func TestInboxValidationAndUnsafeFileRejection(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := isolateInboxUserDir(t, root)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	badSummaries := []string{
		"",
		"bad\nline",
		"path /private/example/loop.yaml",
		`windows C:\example\state`,
		"user@example.com",
		strings.Repeat("a", maxSummaryBytes+1),
	}
	for _, s := range badSummaries {
		res, err := Claim(dir, ClaimRequest{
			Kind:        KindPeerOverdue,
			Key:         "loop_0123456789abcdef0123456789abcdef",
			SourceLoop:  "observer-a",
			SubjectLoop: "peer-one",
			Summary:     s,
			Severity:    SeverityWarning,
		}, ClaimOptions{Now: t0, WantNotify: true})
		if err == nil || res.Recorded || res.Notify {
			t.Errorf("expected rejection for summary %q, got res=%+v err=%v", s, res, err)
		}
	}

	// Symlinked inbox.jsonl refuses without following or writing target.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "outside.jsonl")
	_ = os.WriteFile(outside, []byte("KEEP\n"), 0o600)
	symPath := filepath.Join(dir, FileName)
	if err := os.Symlink(outside, symPath); err == nil {
		if _, err := List(dir, true); err == nil {
			t.Fatal("List accepted symlinked inbox.jsonl")
		}
		if res, err := Claim(dir, ClaimRequest{
			Kind:        KindPeerOverdue,
			Key:         "loop_0123456789abcdef0123456789abcdef",
			SourceLoop:  "observer-a",
			SubjectLoop: "peer-one",
			Summary:     "peer loop peer-one overdue: no check for 20m",
			Severity:    SeverityWarning,
		}, ClaimOptions{Now: t0, WantNotify: true}); err == nil || res.Recorded {
			t.Fatalf("Claim wrote through symlink: res=%+v err=%v", res, err)
		}
		if raw, _ := os.ReadFile(outside); string(raw) != "KEEP\n" {
			t.Fatalf("symlink target modified: %q", string(raw))
		}
	} else if runtime.GOOS != "windows" {
		t.Fatal(err)
	}

	// Symlinked state directory refuses cleanly.
	symDir := filepath.Join(root, "sym-dir")
	realTarget := filepath.Join(root, "real-dir")
	_ = os.MkdirAll(realTarget, 0o700)
	if err := os.Symlink(realTarget, symDir); err == nil {
		if res, err := Claim(symDir, ClaimRequest{
			Kind:        KindPeerOverdue,
			Key:         "loop_0123456789abcdef0123456789abcdef",
			SourceLoop:  "observer-a",
			SubjectLoop: "peer-one",
			Summary:     "peer loop peer-one overdue: no check for 20m",
			Severity:    SeverityWarning,
		}, ClaimOptions{Now: t0, WantNotify: true}); err == nil || res.Recorded {
			t.Fatalf("Claim accepted symlinked state directory: res=%+v err=%v", res, err)
		}
	} else if runtime.GOOS != "windows" {
		t.Fatal(err)
	}
}

func TestProjectPreservesClearedAtAfterSubsequentOpenEpisode(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := isolateInboxUserDir(t, root)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	key := "loop_0123456789abcdef0123456789abcdef"

	// Claim and clear an initial episode, then compact so inbox.jsonl stores a
	// pre-compacted Cleared:true item record with its original ClearedAt.
	res1, err := Claim(dir, ClaimRequest{
		Kind:        KindPeerOverdue,
		Key:         key,
		EpisodeFrom: t0.Add(-30 * time.Minute),
		SourceLoop:  "observer-a",
		SubjectLoop: "peer-one",
		Summary:     "peer loop peer-one overdue: first episode",
		Severity:    SeverityWarning,
	}, ClaimOptions{Now: t0, WantNotify: true})
	if err != nil || !res1.Recorded {
		t.Fatalf("Claim 1: res=%+v err=%v", res1, err)
	}
	clearAt1 := t0.Add(5 * time.Minute)
	if cleared, err := Clear(dir, KindPeerOverdue, key, t0.Add(2*time.Minute), "observer-a", "peer-one", clearAt1); err != nil || !cleared {
		t.Fatalf("Clear 1: cleared=%v err=%v", cleared, err)
	}
	// Claim a second episode on the same key and clear it at a later time.
	res2, err := Claim(dir, ClaimRequest{
		Kind:        KindPeerOverdue,
		Key:         key,
		EpisodeFrom: t0.Add(10 * time.Minute),
		SourceLoop:  "observer-a",
		SubjectLoop: "peer-one",
		Summary:     "peer loop peer-one overdue: second episode",
		Severity:    SeverityWarning,
	}, ClaimOptions{Now: t0.Add(30 * time.Minute), WantNotify: true})
	if err != nil || !res2.Recorded || res2.Item.ID == res1.Item.ID {
		t.Fatalf("Claim 2: res=%+v err=%v", res2, err)
	}
	clearAt2 := t0.Add(35 * time.Minute)
	if cleared, err := Clear(dir, KindPeerOverdue, key, t0.Add(32*time.Minute), "observer-b", "peer-one", clearAt2); err != nil || !cleared {
		t.Fatalf("Clear 2: cleared=%v err=%v", cleared, err)
	}

	all, err := List(dir, true)
	if err != nil || len(all) != 2 {
		t.Fatalf("expected 2 history items, got %+v err=%v", all, err)
	}
	if !all[0].Cleared || all[0].ClearedAt == nil || !all[0].ClearedAt.Equal(clearAt1) {
		t.Fatalf("first item ClearedAt corrupted after second clear: got %v want %v (item=%+v)", all[0].ClearedAt, clearAt1, all[0])
	}
	if !all[1].Cleared || all[1].ClearedAt == nil || !all[1].ClearedAt.Equal(clearAt2) {
		t.Fatalf("second item ClearedAt mismatch: got %v want %v (item=%+v)", all[1].ClearedAt, clearAt2, all[1])
	}
}

func TestClaimSeparatesRecordingFromNotification(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := isolateInboxUserDir(t, root)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	req := ClaimRequest{
		Kind:        KindPeerOverdue,
		Key:         "loop_0123456789abcdef0123456789abcdef",
		EpisodeFrom: t0.Add(-30 * time.Minute),
		SourceLoop:  "observer-unsubscribed",
		SubjectLoop: "peer-one",
		Summary:     "peer loop peer-one overdue: no check for 30m (usual 5m)",
		Severity:    SeverityWarning,
	}

	// Non-reporting observer records the episode without consuming Notify.
	r1, err := Claim(dir, req, ClaimOptions{Now: t0, WantNotify: false})
	if err != nil || !r1.Recorded || r1.Notify || r1.Item.Notified {
		t.Fatalf("expected Recorded=true Notify=false on WantNotify=false, got %+v err=%v", r1, err)
	}

	// Second non-reporting observer deduplicates without consuming Notify.
	req.SourceLoop = "observer-unsubscribed-2"
	r2, err := Claim(dir, req, ClaimOptions{Now: t0.Add(time.Minute), WantNotify: false})
	if err != nil || r2.Recorded || r2.Notify {
		t.Fatalf("expected deduplicated non-notifying claim, got %+v err=%v", r2, err)
	}

	// Subscribed observer claims notification on the open unnotified episode.
	req.SourceLoop = "observer-subscribed"
	r3, err := Claim(dir, req, ClaimOptions{Now: t0.Add(2 * time.Minute), WantNotify: true})
	if err != nil || r3.Recorded || !r3.Notify || !r3.Item.Notified || r3.Item.ID != r1.Item.ID {
		t.Fatalf("expected existing episode notification win, got %+v err=%v", r3, err)
	}

	// Another subscribed observer in the same episode does not double-notify.
	req.SourceLoop = "observer-subscribed-2"
	r4, err := Claim(dir, req, ClaimOptions{Now: t0.Add(3 * time.Minute), WantNotify: true})
	if err != nil || r4.Recorded || r4.Notify {
		t.Fatalf("expected second subscribed observer to deduplicate, got %+v err=%v", r4, err)
	}

	// After cooldown expires, superseding reminder starts unnotified until WantNotify:true.
	r5, err := Claim(dir, req, ClaimOptions{Now: t0.Add(DefaultCooldown + time.Minute), WantNotify: false})
	if err != nil || !r5.Recorded || r5.Notify || r5.Item.Notified || r5.Item.ID == r1.Item.ID {
		t.Fatalf("expected unnotified reminder episode after cooldown, got %+v err=%v", r5, err)
	}
	r6, err := Claim(dir, req, ClaimOptions{Now: t0.Add(DefaultCooldown + 2*time.Minute), WantNotify: true})
	if err != nil || r6.Recorded || !r6.Notify || !r6.Item.Notified || r6.Item.ID != r5.Item.ID {
		t.Fatalf("expected subscribed observer to notify on reminder episode, got %+v err=%v", r6, err)
	}
}
