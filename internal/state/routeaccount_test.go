package state

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRouteAccountRecord(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	if rec, err := LoadRouteAccount(dir); rec != nil || err != nil {
		t.Fatalf("no record: %v %v", rec, err)
	}
	account := filepath.Join(t.TempDir(), "example-account")
	if err := os.Mkdir(account, 0o700); err != nil {
		t.Fatal(err)
	}
	if wrote, err := NoteRouteAccount(dir, "claude-code", account, RouteAccountFromSupervisor, at); err != nil || !wrote {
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
	// Unchanged and recent: not rewritten. After ten minutes: a new time.
	if wrote, err := NoteRouteAccount(dir, "claude-code", account, RouteAccountFromSupervisor, at.Add(5*time.Minute)); err != nil || wrote {
		t.Fatalf("rewrote an unchanged observation: %v %v", wrote, err)
	}
	if wrote, err := NoteRouteAccount(dir, "claude-code", account, RouteAccountFromSupervisor, at.Add(11*time.Minute)); err != nil || !wrote {
		t.Fatalf("%v %v", wrote, err)
	}
	// The inherited login for another provider sits beside it, under the same key.
	if _, err := NoteRouteAccount(dir, "codex", "", RouteAccountFromPlugin, at.Add(12*time.Minute)); err != nil {
		t.Fatal(err)
	}
	again, err := LoadRouteAccount(dir)
	if err != nil || again.Key != rec.Key || len(again.Observations) != 2 {
		t.Fatalf("%+v %v", again, err)
	}
	if c, _ := again.For("codex"); c.Selection != "inherited" || c.DirectoryDigest != "" || c.Source != RouteAccountFromPlugin {
		t.Fatalf("%+v", c)
	}
	if c, _ := again.For("claude-code"); !c.ObservedAt.Equal(at.Add(11 * time.Minute)) {
		t.Fatalf("%+v", c)
	}
	// A changed directory replaces the observation at once.
	if wrote, err := NoteRouteAccount(dir, "claude-code", account+"-b", RouteAccountFromSupervisor, at.Add(13*time.Minute)); err != nil || !wrote {
		t.Fatalf("%v %v", wrote, err)
	}
	if _, err := NoteRouteAccount(dir, "claude-code", "relative", RouteAccountFromSupervisor, at); err == nil {
		t.Fatal("a relative directory was recorded")
	}
}

func TestRouteAccountRecordRefusesWhatItDoesNotUnderstand(t *testing.T) {
	key := strings.Repeat("ab", 32)
	digest := strings.Repeat("cd", 16)
	for name, raw := range map[string]string{
		"not json":         `{`,
		"schema":           `{"schemaVersion":2,"key":"` + key + `","observations":[]}`,
		"short key":        `{"schemaVersion":1,"key":"abcd","observations":[]}`,
		"unknown source":   `{"schemaVersion":1,"key":"` + key + `","observations":[{"provider":"codex","selection":"inherited","observedAt":"2030-01-01T00:00:00Z","source":"guess"}]}`,
		"no time":          `{"schemaVersion":1,"key":"` + key + `","observations":[{"provider":"codex","selection":"inherited","source":"plugin"}]}`,
		"explicit, no dir": `{"schemaVersion":1,"key":"` + key + `","observations":[{"provider":"codex","selection":"explicit_directory","observedAt":"2030-01-01T00:00:00Z","source":"plugin"}]}`,
		"inherited + dir":  `{"schemaVersion":1,"key":"` + key + `","observations":[{"provider":"codex","selection":"inherited","directoryDigest":"` + digest + `","observedAt":"2030-01-01T00:00:00Z","source":"plugin"}]}`,
		"provider twice":   `{"schemaVersion":1,"key":"` + key + `","observations":[{"provider":"codex","selection":"inherited","observedAt":"2030-01-01T00:00:00Z","source":"plugin"},{"provider":"codex","selection":"inherited","observedAt":"2030-01-01T00:00:00Z","source":"plugin"}]}`,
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
