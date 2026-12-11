package factory

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

func TestPolledAntigravityBuckets(t *testing.T) {
	at := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	reset := at.Add(time.Hour)
	entry := accounts.Entry{ID: "acct-example", Provider: "antigravity", Mode: "inherited", Revision: "r1", Context: "c1"}
	details := func(used float64) *accounts.QuotaDetails {
		return &accounts.QuotaDetails{Buckets: []accounts.QuotaBucket{{Key: "gemini-5h", Windows: []accounts.QuotaMeter{{Name: "primary", UsedPercent: used, ResetsAt: &reset}}}}}
	}
	quota := func(q accounts.QuotaEntry) accounts.QuotaFile {
		return accounts.QuotaFile{Entries: []accounts.QuotaEntry{q}}
	}
	ok := accounts.QuotaEntry{ID: "acct-example", Revision: "r1", Context: "c1", Success: &accounts.QuotaAttempt{At: at, Details: details(40)}}
	with := func(f func(*accounts.QuotaEntry)) accounts.QuotaEntry {
		q := ok
		s := *ok.Success
		s.Details = details(40)
		q.Success = &s
		f(&q)
		return q
	}
	for name, tc := range map[string]struct {
		catalog accounts.Entry
		q       accounts.QuotaEntry
		want    bool
	}{
		"inherited login with room":   {entry, ok, true},
		"another catalog revision":    {entry, with(func(q *accounts.QuotaEntry) { q.Revision = "r2" }), false},
		"another context":             {entry, with(func(q *accounts.QuotaEntry) { q.Context = "c2" }), false},
		"no success":                  {entry, with(func(q *accounts.QuotaEntry) { q.Success = nil }), false},
		"partial reading":             {entry, with(func(q *accounts.QuotaEntry) { q.Success.Details.Partial = true }), false},
		"a window at 100% is re-read": {entry, with(func(q *accounts.QuotaEntry) { q.Success.Details = details(100) }), false},
		"explicit directory account":  {func() accounts.Entry { e := entry; e.Mode = "explicit_directory"; return e }(), ok, false},
		"another provider":            {func() accounts.Entry { e := entry; e.Provider = "codex"; return e }(), ok, false},
	} {
		t.Run(name, func(t *testing.T) {
			got, buckets, found := PolledAntigravityBuckets(accounts.File{Entries: []accounts.Entry{tc.catalog}}, quota(tc.q))
			if found != tc.want {
				t.Fatalf("found %v", found)
			}
			if found && (!got.Equal(at) || len(buckets) != 1 || buckets[0].ID != "gemini-5h" || buckets[0].Remaining != 0.6 || !buckets[0].Resets.Equal(reset)) {
				t.Fatalf("%v %+v", got, buckets)
			}
		})
	}
	if AntigravityPolledUsage(map[string]string{"HOME": "/example"}, t.TempDir()) != nil {
		t.Fatal("a route with its own environment reused the device's polled reading")
	}
	if at, _, found := AntigravityPolledUsage(nil, t.TempDir())(); found || !at.IsZero() {
		t.Fatal("an empty accounts directory gave a reading")
	}
}

func TestAntigravityUsageBindingFollowsTheRoutesProgramEnvAndLogin(t *testing.T) {
	bin := t.TempDir()
	for _, name := range []string{"agy-example", "agy-other"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	t.Setenv("HOME", t.TempDir())
	catalog := t.TempDir()
	base := AntigravityUsageBinding("agy-example", map[string]string{"AGY_PROFILE": "one"}, "/work/example", catalog)()
	if len(base) != 64 || base != AntigravityUsageBinding("agy-example", map[string]string{"AGY_PROFILE": "one"}, "/work/example", catalog)() {
		t.Fatalf("binding %q is not a stable digest", base)
	}
	for name, got := range map[string]string{
		"another cli":      AntigravityUsageBinding("agy-other", map[string]string{"AGY_PROFILE": "one"}, "/work/example", catalog)(),
		"another env name": AntigravityUsageBinding("agy-example", map[string]string{"AGY_PROFILE": "one", "AGY_EXTRA": "x"}, "/work/example", catalog)(),
		"another login":    AntigravityUsageBinding("agy-example", map[string]string{"AGY_PROFILE": "two"}, "/work/example", catalog)(),
	} {
		if got == base {
			t.Fatalf("%s kept the binding", name)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "agy-example"), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && AntigravityUsageBinding("agy-example", map[string]string{"AGY_PROFILE": "one"}, "/work/example", catalog)() == base {
		t.Fatal("a replaced program kept the binding")
	}
	t.Setenv("HOME", t.TempDir())
	if AntigravityUsageBinding("agy-example", map[string]string{"AGY_PROFILE": "one"}, "/work/example", catalog)() == base {
		t.Fatal("another home kept the binding")
	}
}
