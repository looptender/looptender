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
	take := func(hold, channel, loop string, want bool) {
		t.Helper()
		told, err := TakeHoldNotice(dir, hold, channel, loop)
		if err != nil || told != want {
			t.Fatalf("take %s %s %s = %v %v, want %v", hold, channel, loop, told, err, want)
		}
	}
	at := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	record := func(hold, channel string, standing []string, loops ...string) {
		t.Helper()
		if err := RecordHoldNotice(dir, HoldNotice{Hold: hold, Channel: channel, SentAt: at, Expected: loops}, standing); err != nil {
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
	record("one", "chat", []string{"one", "two"}, "site")
	record("three", "chat", []string{"three"}, "docs")
	take("one", "chat", "site", false)
	take("two", "chat", "docs", false)

	held, err := lock.AcquireNamed(dir, holdNoticesLock)
	if err != nil {
		t.Fatal(err)
	}
	if told, err := TakeHoldNotice(dir, "three", "chat", "docs"); told || err == nil {
		t.Fatalf("a busy record answered told=%v err=%v", told, err)
	}
	held.Release()
	if err := os.WriteFile(filepath.Join(dir, HoldNoticesFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if told, err := TakeHoldNotice(dir, "three", "chat", "docs"); told || err == nil {
		t.Fatalf("a damaged record answered told=%v err=%v", told, err)
	}
}
