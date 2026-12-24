package away

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func oneNotice(t *testing.T, dir string, now time.Time) PermissionNotice {
	t.Helper()
	all, err := PermissionNotices(dir, "aw-7f3c", now)
	if err != nil || len(all) != 1 {
		t.Fatalf("notices = %+v %v", all, err)
	}
	return all[0]
}

func TestANoticeWithNoRecordedOutcomeCountsAsUnconfirmed(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "away")
	p, _, err := AskPermission(dir, permissionAsk("int_example", true), []byte("x"), t0)
	if err != nil {
		t.Fatal(err)
	}
	if n := oneNotice(t, dir, t0.Add(10*time.Second)); n.Undelivered() || !n.Sending {
		t.Fatalf("a notice being sent = %+v", n)
	}
	later := t0.Add(2 * time.Minute)
	if n := oneNotice(t, dir, later); n.State != NoticeUnknown || !n.Due(later) {
		t.Fatalf("after a crash = %+v", n)
	}
	if err := StartNoticeRetry(dir, p.Absence, p.Ref, later); err != nil {
		t.Fatal(err)
	}
	if err := StartNoticeRetry(dir, p.Absence, p.Ref, later); !errors.Is(err, ErrNoticeNotDue) {
		t.Fatalf("a second retry at once = %v", err)
	}
	if n := oneNotice(t, dir, later.Add(24*time.Hour)); !n.Final() || n.Tries != 2 || n.Unknowns != 2 {
		t.Fatalf("after two crashes = %+v", n)
	}
}

func TestAnAnsweredPromptIsNeverDueAgain(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "away")
	p, _, err := AskPermission(dir, permissionAsk("int_example", true), []byte("x"), t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := SettleNotice(dir, p, NoticeUnknown, time.Time{}, t0); err != nil {
		t.Fatal(err)
	}
	claim, err := ClaimPermission(dir, p.Absence, p.Ref, AnswerAllow, t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := SettlePermission(dir, claim, false, t0); err != nil {
		t.Fatal(err)
	}
	later := t0.Add(time.Hour)
	if n := oneNotice(t, dir, later); n.Undelivered() || n.Due(later) {
		t.Fatalf("an answer with an unknown outcome = %+v", n)
	}
	if err := StartNoticeRetry(dir, p.Absence, p.Ref, later); !errors.Is(err, ErrNoticeNotDue) {
		t.Fatalf("retry = %v", err)
	}
	if _, state, err := FindPermission(dir, p.Absence, p.Ref); err != nil || state != PermissionUnknown {
		t.Fatalf("state = %q %v", state, err)
	}
}

func TestAPromptAskedByAnOlderBuildIsNotSentAgain(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "away")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	old := permissionAsk("int_example", true)
	old.Event, old.Ref, old.At = PermissionAsked, "0123456789", t0
	if err := appendPermission(dir, old); err != nil {
		t.Fatal(err)
	}
	if n := oneNotice(t, dir, t0.Add(time.Hour)); n.Undelivered() || n.Due(t0.Add(time.Hour)) {
		t.Fatalf("notice = %+v", n)
	}
}

func TestNoticeOutcomesUseEventsAnOlderBuildSkips(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "away")
	p, _, err := AskPermission(dir, permissionAsk("int_example", true), []byte("x"), t0)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range []string{NoticeFailed, NoticeUnknown, NoticeSent, NoticeChanged, NoticeClosed} {
		if err := SettleNotice(dir, p, event, time.Time{}, t0); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, PermissionsName))
	if err != nil {
		t.Fatal(err)
	}
	olderEvents := []string{"asked", "claimed", "answered", "unknown"}
	kept := 0
	sc := bufio.NewScanner(strings.NewReader(string(raw)))
	for sc.Scan() {
		var line struct {
			Event string `json:"event"`
		}
		if err := json.Unmarshal(sc.Bytes(), &line); err != nil {
			t.Fatal(err)
		}
		if slices.Contains(olderEvents, line.Event) {
			kept++
		}
	}
	if kept != 1 {
		t.Fatalf("an older build would read %d entries for one prompt", kept)
	}
	if all, err := Permissions(dir, p.Absence); err != nil || len(all) != 1 {
		t.Fatalf("permissions = %+v %v", all, err)
	}
}

func TestAGapIsKeptPerThreadAndClearedWhenEmpty(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "away")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	a := PermissionGap{Loop: "example-loop", Thread: "thr_a", Waiting: 1, Since: t0, At: t0}
	b := PermissionGap{Loop: "example-other", Thread: "thr_b", Unlisted: true, Since: t0, At: t0}
	for _, g := range []PermissionGap{a, b} {
		if err := SetPermissionGap(dir, "aw-7f3c", g); err != nil {
			t.Fatal(err)
		}
	}
	a.Since, a.At = t0.Add(time.Minute), t0.Add(time.Minute)
	if err := SetPermissionGap(dir, "aw-7f3c", a); err != nil {
		t.Fatal(err)
	}
	got, err := PermissionGaps(dir, "aw-7f3c")
	if err != nil || len(got) != 2 || got[1].Thread != "thr_a" || !got[1].Since.Equal(t0) {
		t.Fatalf("gaps = %+v", got)
	}
	a.Waiting = 0
	if err := SetPermissionGap(dir, "aw-7f3c", a); err != nil {
		t.Fatal(err)
	}
	if got, err := PermissionGaps(dir, "aw-7f3c"); err != nil || len(got) != 1 || got[0].Thread != "thr_b" {
		t.Fatalf("gaps = %+v", got)
	}
	if got, err := PermissionGaps(dir, "aw-0e01"); got != nil || err != nil {
		t.Fatalf("another absence = %+v", got)
	}
}
