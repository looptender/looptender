package accounts

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/lock"
)

func usageToken(c string) string { return strings.Repeat(c, 32) }

func TestUsageRefreshRecord(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := LoadUsageRefresh(dir)
	if err != nil || f.Off || len(f.AccountsOff)+len(f.Granted)+len(f.Stopped)+len(f.Reads) != 0 {
		t.Fatalf("missing file is not the default: %+v %v", f, err)
	}
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	a, b := usageToken("a"), usageToken("b")
	err = UpdateUsageRefresh(dir, func(f *UsageRefresh) error {
		f.AccountsOff = append(f.AccountsOff, a)
		f.Granted = append(f.Granted, UsageDefaultGrant{ID: b, Grant: usageToken("c")})
		f.Stopped = append(f.Stopped, UsageStopped{ID: b, Grant: usageToken("c"), Reason: "schema_unavailable", At: at})
		for i := range MaxUsageReads + 9 {
			f.Reads = append(f.Reads, UsageRead{At: at.Add(time.Duration(i) * time.Minute), ID: b, Default: true, Outcome: UsageReadReported})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	f, err = LoadUsageRefresh(dir)
	if err != nil || !f.AccountOff(a) || f.AccountOff(b) || !f.DefaultGrant(b, usageToken("c")) || f.DefaultGrant(b, usageToken("d")) || f.DefaultGrant(a, usageToken("c")) {
		t.Fatalf("%+v %v", f, err)
	}
	if s, ok := f.StoppedFor(b, usageToken("c")); !ok || s.Reason != "schema_unavailable" {
		t.Fatalf("stopped %+v %v", s, ok)
	}
	if _, ok := f.StoppedFor(b, usageToken("d")); ok {
		t.Fatal("a stop for another grant matched")
	}
	// Bounded: the newest reads are kept.
	if len(f.Reads) != MaxUsageReads || !f.Reads[0].At.Equal(at.Add(9*time.Minute)) {
		t.Fatalf("reads %d from %v", len(f.Reads), f.Reads[0].At)
	}
	// Private, and it holds no path, label or provider text.
	raw, err := os.ReadFile(filepath.Join(dir, UsageRefreshName))
	st, _ := os.Stat(filepath.Join(dir, UsageRefreshName))
	if err != nil || !config.PrivateFile(st) || strings.Contains(string(raw), "/") {
		t.Fatalf("file %v %s", st.Mode(), raw)
	}
	// The polling record is not touched by any of this.
	if _, err := os.Stat(filepath.Join(dir, UsagePollingName)); !os.IsNotExist(err) {
		t.Fatalf("usage-polling.json written: %v", err)
	}
}

// A record this build cannot use is refused whole, so nothing is granted or
// read by default while it is there.
func TestUsageRefreshRecordValidation(t *testing.T) {
	a, g := usageToken("a"), usageToken("c")
	head := `{"schemaVersion":1,"accountsOff":[],"granted":[],"stopped":[],"reads":[]}`
	with := func(field, value string) string {
		return strings.Replace(head, `"`+field+`":[]`, `"`+field+`":`+value, 1)
	}
	for _, c := range []struct {
		name, raw string
		ok        bool
	}{
		{"empty", head, true},
		{"device off", strings.Replace(head, `{`, `{"off":true,`, 1), true},
		{"a field in another letter case", strings.Replace(head, `{`, `{"Off":true,`, 1), false},
		{"an account off", with("accountsOff", `["`+a+`"]`), true},
		{"a default grant", with("granted", `[{"id":"`+a+`","grant":"`+g+`"}]`), true},
		{"a stop", with("stopped", `[{"id":"`+a+`","grant":"`+g+`","reason":"timeout","at":"2026-11-16T12:00:00Z"}]`), true},
		{"a read", with("reads", `[{"at":"2026-11-16T12:00:00Z","id":"`+a+`","default":true,"outcome":"reported"}]`), true},
		{"a failed read", with("reads", `[{"at":"2026-11-16T12:00:00Z","id":"`+a+`","outcome":"failed","reason":"timeout"}]`), true},
		{"another version", strings.Replace(head, `"schemaVersion":1`, `"schemaVersion":2`, 1), false},
		{"a list absent", `{"schemaVersion":1,"accountsOff":[],"granted":[],"stopped":[]}`, false},
		{"an unknown field", strings.Replace(head, `{`, `{"note":"private fixture text",`, 1), false},
		{"an account that is not an ID", with("accountsOff", `["Example workshop"]`), false},
		{"an account twice", with("accountsOff", `["`+a+`","`+a+`"]`), false},
		{"a grant that is not a token", with("granted", `[{"id":"`+a+`","grant":"example"}]`), false},
		{"a stop with no reason", with("stopped", `[{"id":"`+a+`","grant":"`+g+`","reason":"","at":"2026-11-16T12:00:00Z"}]`), false},
		{"a stop whose reason is prose", with("stopped", `[{"id":"`+a+`","grant":"`+g+`","reason":"Provider said no","at":"2026-11-16T12:00:00Z"}]`), false},
		{"a read with an unknown outcome", with("reads", `[{"at":"2026-11-16T12:00:00Z","id":"`+a+`","outcome":"zero"}]`), false},
		{"a reported read with a reason", with("reads", `[{"at":"2026-11-16T12:00:00Z","id":"`+a+`","outcome":"reported","reason":"timeout"}]`), false},
		{"a failed read with no reason", with("reads", `[{"at":"2026-11-16T12:00:00Z","id":"`+a+`","outcome":"failed"}]`), false},
		{"a read with no time", with("reads", `[{"id":"`+a+`","outcome":"reported"}]`), false},
		{"malformed", `{`, false},
		{"trailing data", head + `{}`, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Chmod(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, UsageRefreshName), []byte(c.raw), 0o600); err != nil {
				t.Fatal(err)
			}
			f, err := LoadUsageRefresh(dir)
			if (err == nil) != c.ok {
				t.Fatalf("loaded %+v, error %v, want ok=%v", f, err, c.ok)
			}
			// A refused record is never rewritten by an update.
			if !c.ok {
				if err := UpdateUsageRefresh(dir, func(f *UsageRefresh) error { f.Off = true; return nil }); err == nil {
					t.Fatal("updated over a refused record")
				}
				if raw, _ := os.ReadFile(filepath.Join(dir, UsageRefreshName)); string(raw) != c.raw {
					t.Fatalf("refused record rewritten: %s", raw)
				}
			}
		})
	}
}

// ReplaceUsageRefreshOff writes "off" over a record that cannot be read, and
// over one that can; it waits for nobody and refuses while the record is
// being written.
func TestReplaceUsageRefreshOff(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, UsageRefreshName)
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadUsageRefresh(dir); !errors.Is(err, ErrInvalid) {
		t.Fatalf("fixture readable: %v", err)
	}
	if err := UpdateUsageRefresh(dir, func(f *UsageRefresh) error { f.Off = true; return nil }); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an update wrote over an unreadable record: %v", err)
	}
	held, err := lock.AcquireNamed(dir, "usage-refresh")
	if err != nil {
		t.Fatal(err)
	}
	if err := ReplaceUsageRefreshOff(dir); !errors.Is(err, lock.ErrHeld) {
		t.Fatalf("replaced under a writer: %v", err)
	}
	held.Release()
	if err := ReplaceUsageRefreshOff(dir); err != nil {
		t.Fatal(err)
	}
	f, err := LoadUsageRefresh(dir)
	if err != nil || !f.Off || len(f.AccountsOff)+len(f.Granted)+len(f.Stopped)+len(f.Reads) != 0 {
		t.Fatalf("%+v %v", f, err)
	}
	if info, err := os.Stat(path); err != nil || !config.PrivateFile(info) {
		t.Fatalf("%v %v", info, err)
	}
}
