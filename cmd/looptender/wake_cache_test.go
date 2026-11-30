//go:build unix

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

// Through the built command against the BB stand-in. Three idle wakes: one
// with no turn end on record (unknown), one four minutes after the previous
// turn ended (warm), one nearly two hours after (cold). Every check wakes as
// before; status counts them in text and JSON and says the labels come from
// turn times; with idle spacing at a max that is longer than the lifetime it
// says so. The fake thread's log carries each event's type and time; only
// those are read.
func TestStatusCountsIdleWakesAgainstThePromptCache(t *testing.T) {
	f := newFixture(t)
	if code, _, errs := f.run("enable"); code != exitOK {
		t.Fatal(errs)
	}
	if code, out, _ := f.run("status", "--now", "2026-11-16T11:59:00Z"); code != exitOK || strings.Contains(out, "prompt cache") {
		t.Fatalf("status before any wake: %s", out)
	}
	if r := f.tickAt("2026-11-16T12:00:00Z"); r["action"] != "wake" {
		t.Fatalf("first check: %v", r)
	}
	at := func(s string) int64 {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v.UnixMilli()
	}
	write(t, filepath.Join(f.bbDir, "thr_primary.log"), fmt.Sprintf(`[
		{"seq":1,"type":"client/turn/requested","createdAt":%d,"data":{"initiator":"user","input":"Fictional private text"}},
		{"seq":2,"type":"turn/started","createdAt":%d,"data":{}},
		{"seq":3,"type":"turn/completed","createdAt":%d,"data":{"status":"completed"}}]`,
		at("2026-11-16T12:00:05Z"), at("2026-11-16T12:00:06Z"), at("2026-11-16T12:01:00Z")), 0o600)
	for _, when := range []string{"2026-11-16T12:05:00Z", "2026-11-16T14:00:00Z"} {
		if r := f.tickAt(when); r["action"] != "wake" || r["reason"] != "idle" {
			t.Fatalf("%s: %v", when, r)
		}
	}
	if n := strings.Count(f.read("thr_primary.told"), "Continue the fictional loop."); n != 3 {
		t.Fatalf("told %d times", n)
	}
	code, out, errs := f.run("status", "--json", "--now", "2026-11-16T14:01:00Z")
	var status statusOut
	if err := json.Unmarshal([]byte(out), &status); err != nil || code != exitOK {
		t.Fatalf("status: %d %s %s", code, out, errs)
	}
	s := status.WakeCache
	if s == nil || s.Availability != "recorded" || *s.Warm != 1 || *s.Cold != 1 || *s.Unknown != 1 || *s.FromTokens != 0 || s.Lifetime != "1h0m0s" ||
		s.LifetimeSource != "default; an assumption, not a provider guarantee" || s.Since != "2026-11-16" || s.SpacingPastLifetime || !s.TimesLeanWarm ||
		len(s.Days) != 1 || s.Days[0] != (state.WakeCacheDay{Day: "2026-11-16", Warm: 1, Cold: 1, Unknown: 1}) {
		t.Fatalf("wakeCache: %+v", s)
	}
	line := "idle wakes and the prompt cache: of 3 idle wake(s) counted on UTC days since 2026-11-16, 1 warm, 1 cold; " +
		"warm and cold labelled from turn times against a lifetime of 1h0m0s, an estimate that leans warm near the lifetime; " +
		"1 unknown (nothing on record to label them from); lifetime 1h0m0s (default; an assumption, not a provider guarantee); none was withheld or moved\n"
	code, text, _ := f.run("status", "--now", "2026-11-16T14:01:00Z")
	if code != exitOK || !strings.Contains(text, line) {
		t.Fatalf("status text: %s", text)
	}
	cfg, _ := config.Load(f.cfg)
	record, err := os.ReadFile(filepath.Join(cfg.Loop.StateDir, state.WakeCacheName))
	if err != nil || strings.Contains(string(record), "Fictional") || strings.Contains(string(record), "thr_") {
		t.Fatalf("record: %s %v", record, err)
	}
	// Idle spacing at its default max of 2h is longer than the 1h lifetime.
	raw, _ := os.ReadFile(f.cfg)
	write(t, f.cfg, string(raw)+"  progress: {idle_spacing: {}}\n", 0o600)
	if code, text, _ := f.run("status", "--now", "2026-11-16T14:01:00Z"); code != exitOK ||
		!strings.Contains(text, "none was withheld or moved; idle_spacing.max 2h0m0s is longer than that lifetime, so its longest waits can come past it and wake cold, depending on how long the turn before ran\n") {
		t.Fatalf("status with spacing: %s", text)
	}
	// A max under a configured lifetime says nothing more; an invalid
	// lifetime is refused.
	write(t, f.cfg, string(raw)+"  progress: {prompt_cache_lifetime: 1h, idle_spacing: {max: 50m}}\n", 0o600)
	if code, text, _ := f.run("status", "--now", "2026-11-16T14:01:00Z"); code != exitOK || strings.Contains(text, "is longer than that lifetime") ||
		!strings.Contains(text, "lifetime 1h0m0s (loop.progress.prompt_cache_lifetime)") {
		t.Fatalf("status with a max under the lifetime: %s", text)
	}
	write(t, f.cfg, string(raw)+"  progress: {prompt_cache_lifetime: 30s}\n", 0o600)
	if code, _, errs := f.run("validate"); code == exitOK || !strings.Contains(errs, "loop.progress.prompt_cache_lifetime must be between 1m and 24h") {
		t.Fatalf("validate: %d %s", code, errs)
	}
	// A record that cannot be read is said to be unavailable, and left.
	write(t, f.cfg, string(raw), 0o600)
	path := filepath.Join(cfg.Loop.StateDir, state.WakeCacheName)
	write(t, path, "{", 0o600)
	if r := f.tickAt("2026-11-16T14:05:00Z"); r["action"] != "wake" {
		t.Fatalf("check with an unreadable record: %v", r)
	}
	if b, _ := os.ReadFile(path); string(b) != "{" {
		t.Fatalf("unreadable record rewritten: %s", b)
	}
	if code, text, _ := f.run("status", "--now", "2026-11-16T14:06:00Z"); code != exitOK || !strings.Contains(text, "idle wakes and the prompt cache: unavailable; the record (wake-cache.json) cannot be read") {
		t.Fatalf("unreadable text: %s", text)
	}
}

// A turn whose turn/completed event carries no time, or one after the check
// that reads it, has no end on record: the wake after it is unknown, never
// warm. Through the built command against the BB stand-in.
func TestStatusLeavesAWakeUnknownWhenTheTurnEndHasNoUsableTime(t *testing.T) {
	for name, createdAt := range map[string]string{
		"no createdAt":            ``,
		"a createdAt years ahead": `"createdAt":1900000000000,`,
		"an unreadable createdAt": `"createdAt":"yesterday",`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			if code, _, errs := f.run("enable"); code != exitOK {
				t.Fatal(errs)
			}
			started := time.Date(2026, 11, 16, 11, 58, 0, 0, time.UTC).UnixMilli()
			write(t, filepath.Join(f.bbDir, "thr_primary.log"), fmt.Sprintf(`[
				{"seq":1,"type":"client/turn/requested","createdAt":%[1]d,"data":{"initiator":"user"}},
				{"seq":2,"type":"turn/started","createdAt":%[1]d,"data":{}},
				{"seq":3,"type":"turn/completed",%[2]s"data":{"status":"completed"}}]`, started, createdAt), 0o600)
			if r := f.tickAt("2026-11-16T12:00:00Z"); r["action"] != "wake" {
				t.Fatalf("check: %v", r)
			}
			code, out, errs := f.run("status", "--json", "--now", "2026-11-16T12:01:00Z")
			var status statusOut
			if err := json.Unmarshal([]byte(out), &status); err != nil || code != exitOK {
				t.Fatalf("status: %d %s %s", code, out, errs)
			}
			if s := status.WakeCache; s == nil || *s.Warm != 0 || *s.Cold != 0 || *s.Unknown != 1 || s.TimesLeanWarm {
				t.Fatalf("wakeCache: %+v", s)
			}
		})
	}
}
