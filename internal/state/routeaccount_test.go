package state

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestRouteAccountRecord(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	present := at.Add(100 * time.Hour) // the clock when each capture below is written
	if rec, err := LoadRouteAccount(dir); rec != nil || err != nil {
		t.Fatalf("no record: %v %v", rec, err)
	}
	account := filepath.Join(t.TempDir(), "example-account")
	if err := os.Mkdir(account, 0o700); err != nil {
		t.Fatal(err)
	}
	if wrote, err := NoteRouteAccount(dir, "claude-code", account, RouteAccountFromSupervisor, at, present); err != nil || !wrote {
		t.Fatalf("%v %v", wrote, err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, RouteAccountFileName))
	if err != nil || strings.Contains(string(raw), "example-account") || strings.Contains(string(raw), string(filepath.Separator)) {
		t.Fatalf("a path in the record: %s %v", raw, err)
	}
	rec, err := LoadRouteAccount(dir)
	if err != nil {
		t.Fatal(err)
	}
	o, ok := rec.For("claude-code")
	if !ok || o.Selection != "explicit_directory" || o.DirectoryDigest != RouteDirectoryDigest(rec.Key, "claude-code", account) || !o.ObservedAt.Equal(at) {
		t.Fatalf("%+v", o)
	}
	// Another name for the same directory digests alike; another directory,
	// provider or key does not.
	link := filepath.Join(t.TempDir(), "link")
	if os.Symlink(account, link) == nil && RouteDirectoryDigest(rec.Key, "claude-code", link) != o.DirectoryDigest {
		t.Fatal("a link to the directory digests differently")
	}
	for name, other := range map[string]string{
		"directory": RouteDirectoryDigest(rec.Key, "claude-code", account+"-b"),
		"provider":  RouteDirectoryDigest(rec.Key, "codex", account),
		"key":       RouteDirectoryDigest(strings.Repeat("ab", 32), "claude-code", account),
	} {
		if other == "" || other == o.DirectoryDigest {
			t.Fatalf("another %s digests alike", name)
		}
	}
	if RouteDirectoryDigest(rec.Key, "claude-code", "relative") != "" || RouteDirectoryDigest("zz", "claude-code", account) != "" {
		t.Fatal("an unusable input was digested")
	}
	// The newest capture wins. The same capture again (a supervisor's
	// later checks pass its start time every time) writes nothing, however
	// long it goes on, so the observation never looks newer than it is.
	for _, later := range []time.Duration{0, 0, 0} {
		if wrote, err := NoteRouteAccount(dir, "claude-code", account, RouteAccountFromSupervisor, at.Add(later), present); err != nil || wrote {
			t.Fatalf("the same capture was written again: %v %v", wrote, err)
		}
	}
	// One taken in a thread later replaces it, and the supervisor's older
	// capture, of another directory even, does not take it back.
	if wrote, err := NoteRouteAccount(dir, "claude-code", account+"-b", RouteAccountFromThread, at.Add(time.Hour), present); err != nil || !wrote {
		t.Fatalf("%v %v", wrote, err)
	}
	if wrote, err := NoteRouteAccount(dir, "claude-code", account, RouteAccountFromSupervisor, at, present); err != nil || wrote {
		t.Fatalf("an older capture replaced a newer one: %v %v", wrote, err)
	}
	again, err := LoadRouteAccount(dir)
	if err != nil || again.Key != rec.Key || len(again.Observations) != 1 {
		t.Fatalf("%+v %v", again, err)
	}
	if c, _ := again.For("claude-code"); c.Source != RouteAccountFromThread || !c.ObservedAt.Equal(at.Add(time.Hour)) || c.DirectoryDigest != RouteDirectoryDigest(rec.Key, "claude-code", account+"-b") {
		t.Fatalf("%+v", c)
	}
	// A supervisor started after that is a newer capture.
	if wrote, err := NoteRouteAccount(dir, "claude-code", account, RouteAccountFromSupervisor, at.Add(2*time.Hour), present); err != nil || !wrote {
		t.Fatalf("%v %v", wrote, err)
	}
	// A stored capture dated in the future (a clock that jumped forward and
	// was put back) does not block the next one: any capture replaces it.
	// One within a minute ahead still stands.
	future := present.Add(24 * time.Hour)
	if wrote, err := NoteRouteAccount(dir, "claude-code", account+"-b", RouteAccountFromThread, future, future); err != nil || !wrote {
		t.Fatalf("%v %v", wrote, err)
	}
	if wrote, err := NoteRouteAccount(dir, "claude-code", account, RouteAccountFromThread, present, present); err != nil || !wrote {
		t.Fatalf("a capture dated in the future blocked a real one: %v %v", wrote, err)
	}
	if c, _ := mustLoad(t, dir).For("claude-code"); !c.ObservedAt.Equal(present) || c.DirectoryDigest != RouteDirectoryDigest(rec.Key, "claude-code", account) {
		t.Fatalf("%+v", c)
	}
	if wrote, err := NoteRouteAccount(dir, "claude-code", account+"-b", RouteAccountFromSupervisor, present.Add(-time.Hour), present.Add(-30*time.Second)); err != nil || wrote {
		t.Fatalf("a capture half a minute ahead of the clock was treated as future: %v %v", wrote, err)
	}
	// A supervisor started while the clock was fast keeps passing its future
	// start time after the clock is put back; that incoming future capture must
	// not overwrite the real one.
	if wrote, err := NoteRouteAccount(dir, "claude-code", account+"-b", RouteAccountFromSupervisor, future, present.Add(5*time.Minute)); err != nil || wrote {
		t.Fatalf("an incoming future capture replaced a real one: %v %v", wrote, err)
	}
	if c, _ := mustLoad(t, dir).For("claude-code"); !c.ObservedAt.Equal(present) || c.DirectoryDigest != RouteDirectoryDigest(rec.Key, "claude-code", account) {
		t.Fatalf("%+v", c)
	}
	// An unset variable, or a relative path, records nothing.
	for _, bad := range []string{"", "relative"} {
		if wrote, err := NoteRouteAccount(dir, "claude-code", bad, RouteAccountFromSupervisor, at.Add(3*time.Hour), present); err == nil || wrote {
			t.Fatalf("%q was recorded", bad)
		}
	}
	// A record others may read, or that is a link, is not trusted.
	path := filepath.Join(dir, RouteAccountFileName)
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
		if rec, err := LoadRouteAccount(dir); err == nil || rec != nil {
			t.Fatal("a record others may read was trusted")
		}
		_ = os.Chmod(path, 0o600)
	}
	moved := filepath.Join(dir, "moved.json")
	if os.Rename(path, moved) == nil && os.Symlink(moved, path) == nil {
		if rec, err := LoadRouteAccount(dir); err == nil || rec != nil {
			t.Fatal("a link was read as the record")
		}
	}
}

func mustLoad(t *testing.T, dir string) *RouteAccount {
	t.Helper()
	rec, err := LoadRouteAccount(dir)
	if err != nil || rec == nil {
		t.Fatalf("%+v %v", rec, err)
	}
	return rec
}

func TestRouteAccountRecordRefusesWhatItDoesNotUnderstand(t *testing.T) {
	key := strings.Repeat("ab", 32)
	digest := strings.Repeat("cd", 16)
	good := `"selection":"explicit_directory","directoryDigest":"` + digest + `","observedAt":"2030-01-01T00:00:00Z","source":"thread_command"`
	one := func(fields string) string {
		return `{"schemaVersion":1,"key":"` + key + `","observations":[{"provider":"claude-code",` + fields + `}]}`
	}
	ok := t.TempDir()
	if err := os.WriteFile(filepath.Join(ok, RouteAccountFileName), []byte(one(good)), 0o600); err != nil {
		t.Fatal(err)
	}
	if rec, err := LoadRouteAccount(ok); err != nil || rec == nil {
		t.Fatalf("the control record is refused: %v", err)
	}
	for name, raw := range map[string]string{
		"not json":         `{`,
		"schema":           `{"schemaVersion":2,"key":"` + key + `","observations":[]}`,
		"short key":        `{"schemaVersion":1,"key":"abcd","observations":[]}`,
		"unknown source":   one(`"selection":"explicit_directory","directoryDigest":"` + digest + `","observedAt":"2030-01-01T00:00:00Z","source":"guess"`),
		"a passed-in dir":  one(`"selection":"explicit_directory","directoryDigest":"` + digest + `","observedAt":"2030-01-01T00:00:00Z","source":"plugin"`),
		"no time":          one(`"selection":"explicit_directory","directoryDigest":"` + digest + `","source":"thread_command"`),
		"explicit, no dir": one(`"selection":"explicit_directory","observedAt":"2030-01-01T00:00:00Z","source":"thread_command"`),
		"a default login":  one(`"selection":"inherited","observedAt":"2030-01-01T00:00:00Z","source":"thread_command"`),
		"provider twice":   `{"schemaVersion":1,"key":"` + key + `","observations":[{"provider":"claude-code",` + good + `},{"provider":"claude-code",` + good + `}]}`,
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, RouteAccountFileName), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if rec, err := LoadRouteAccount(dir); err == nil || rec != nil {
			t.Fatalf("%s: read as %+v", name, rec)
		}
	}
}
