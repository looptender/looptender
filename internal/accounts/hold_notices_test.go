package accounts

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/lock"
)

func TestHoldNoticeIsTakenOncePerExpectedLoop(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "accounts")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	take := func(hold, channel, loop string, want bool) {
		t.Helper()
		told, err := TakeHoldNotice(dir, hold, channel, loop, at.Add(time.Minute), time.Time{})
		if err != nil || told != want {
			t.Fatalf("take %s %s %s = %v %v, want %v", hold, channel, loop, told, err, want)
		}
	}
	record := func(hold, channel string, standing []string, loops ...string) {
		t.Helper()
		if err := RecordHoldNotice(dir, HoldNotice{Hold: hold, Channel: channel, SentAt: at, Expected: loops}, "export", standing); err != nil {
			t.Fatal(err)
		}
	}
	take("one", "chat", "docs", false)
	record("one", "chat", []string{"one"}, "docs", "site")
	take("two", "chat", "docs", false)
	take("one", "other", "docs", false)
	take("one", "chat", "lab", false)
	take("one", "chat", "docs", true)
	take("one", "chat", "docs", false)
	record("two", "chat", []string{"one", "two"}, "docs")
	take("one", "chat", "site", true)
	record("one", "chat", []string{"one", "two"}, "site", "docs", "lab")
	take("one", "chat", "site", false)
	take("one", "chat", "docs", false)
	record("three", "chat", []string{"three"}, "docs")
	take("one", "chat", "lab", false)
	take("two", "chat", "docs", false)

	held, err := lock.AcquireNamed(dir, holdNoticesLock)
	if err != nil {
		t.Fatal(err)
	}
	if told, err := TakeHoldNotice(dir, "three", "chat", "docs", at.Add(time.Minute), time.Time{}); told || err == nil {
		t.Fatalf("a busy record answered told=%v err=%v", told, err)
	}
	held.Release()
	if err := os.WriteFile(filepath.Join(dir, HoldNoticesFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if told, err := TakeHoldNotice(dir, "three", "chat", "docs", at.Add(time.Minute), time.Time{}); told || err == nil {
		t.Fatalf("a damaged record answered told=%v err=%v", told, err)
	}
}

func TestHoldNoticeStopsCoveringALoop(t *testing.T) {
	at := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	for name, c := range map[string]struct {
		now, resumed time.Time
		want         bool
	}{
		"just before it expires":      {now: at.Add(HoldNoticeFor - time.Second), want: true},
		"expired":                     {now: at.Add(HoldNoticeFor)},
		"resumed before the notice":   {now: at.Add(time.Minute), resumed: at.Add(-time.Minute), want: true},
		"resumed after the notice":    {now: at.Add(time.Minute), resumed: at.Add(time.Second)},
		"a notice sent in the future": {now: at.Add(-time.Second)},
	} {
		dir := filepath.Join(t.TempDir(), "accounts")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := RecordHoldNotice(dir, HoldNotice{Hold: "one", Channel: "chat", SentAt: at, Expected: []string{"docs"}}, "export", []string{"one"}); err != nil {
			t.Fatal(err)
		}
		if told, err := TakeHoldNotice(dir, "one", "chat", "docs", c.now, c.resumed); err != nil || told != c.want {
			t.Errorf("%s: told=%v err=%v, want %v", name, told, err, c.want)
		}
	}
}

func TestLoopsThatReportedTogetherAreNotExpectedAgain(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "accounts")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	for loop, other := range map[string]string{"docs": "site", "site": "docs"} {
		if err := RecordHoldNotice(dir, HoldNotice{Hold: "one", Channel: "chat", SentAt: at, Expected: []string{other, "lab"}}, loop, []string{"one"}); err != nil {
			t.Fatal(err)
		}
	}
	for loop, want := range map[string]bool{"docs": false, "site": false, "lab": true} {
		if told, err := TakeHoldNotice(dir, "one", "chat", loop, at.Add(time.Minute), time.Time{}); err != nil || told != want {
			t.Errorf("%s: told=%v err=%v, want %v", loop, told, err, want)
		}
	}
}
