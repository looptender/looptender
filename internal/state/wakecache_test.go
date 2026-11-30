package state

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/wakecache"
)

func TestWakeCacheNoteAndRelabel(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	f := &WakeCache{LifetimeNs: int64(time.Hour)}
	f.Note(at, wakecache.Warm, wakecache.FromTimes)
	f.Note(at.Add(time.Minute), wakecache.Cold, wakecache.FromTimes)
	f.Note(at.Add(2*time.Minute), wakecache.Unknown, wakecache.NoSource)
	f.Note(at.Add(3*time.Minute), wakecache.Label("example"), wakecache.FromTimes) // not a label: unknown
	f.Note(at.Add(4*time.Minute), wakecache.Warm, wakecache.NoSource)              // a label with no source: unknown
	if len(f.Days) != 1 || f.Days[0] != (WakeCacheDay{Day: "2026-11-16", Warm: 1, Cold: 1, Unknown: 3}) || f.Last.Label != wakecache.Unknown {
		t.Fatalf("%+v last %+v", f.Days, f.Last)
	}
	// The latest wake, unknown from times, is labelled by its turn's tokens.
	if !f.Relabel(wakecache.Cold) || f.Days[0] != (WakeCacheDay{Day: "2026-11-16", Warm: 1, Cold: 2, Unknown: 2, FromTokens: 1}) || f.Last.Source != wakecache.FromTokens {
		t.Fatalf("relabel: %+v last %+v", f.Days, f.Last)
	}
	// Once labelled from tokens it is not relabelled, and unknown relabels nothing.
	if f.Relabel(wakecache.Warm) {
		t.Fatal("a wake labelled from tokens was relabelled")
	}
	f.Note(at.Add(5*time.Minute), wakecache.Warm, wakecache.FromTimes)
	if f.Relabel(wakecache.Unknown) || f.Relabel(wakecache.Label("example")) {
		t.Fatal("relabelled with no label")
	}
	if !f.Relabel(wakecache.Cold) || f.Days[0] != (WakeCacheDay{Day: "2026-11-16", Warm: 1, Cold: 3, Unknown: 2, FromTokens: 2}) {
		t.Fatalf("times to tokens: %+v", f.Days)
	}
	// A clock that moved back counts into the newest day; days are bounded.
	f.Note(at.AddDate(0, 0, 1), wakecache.Warm, wakecache.FromTimes)
	f.Note(at.AddDate(0, 0, -3), wakecache.Warm, wakecache.FromTimes)
	if len(f.Days) != 2 || f.Days[1] != (WakeCacheDay{Day: "2026-11-17", Warm: 2}) {
		t.Fatalf("%+v", f.Days)
	}
	for i := 2; i < WakeCacheDaysKept+10; i++ {
		f.Note(at.AddDate(0, 0, i), wakecache.Cold, wakecache.FromTimes)
	}
	if len(f.Days) != WakeCacheDaysKept {
		t.Fatalf("kept %d days", len(f.Days))
	}
	// No latest wake: nothing to relabel.
	if (&WakeCache{}).Relabel(wakecache.Warm) {
		t.Fatal("relabelled with no wake")
	}
	dir := t.TempDir()
	if err := SaveWakeCache(dir, f); err != nil {
		t.Fatal(err)
	}
	got, err := LoadWakeCache(dir)
	info, _ := os.Stat(filepath.Join(dir, WakeCacheName))
	if err != nil || got.Version != WakeCacheVersion || len(got.Days) != WakeCacheDaysKept || *got.Last != *f.Last || info.Size() > maxWakeCacheBytes {
		t.Fatalf("loaded %+v %v", got, err)
	}
	if g, err := LoadWakeCache(t.TempDir()); g != nil || err != nil {
		t.Fatalf("missing file: %+v %v", g, err)
	}
}

func TestWakeCacheLoadValidation(t *testing.T) {
	head := `{"version":1,"lifetimeNs":3600000000000,`
	day := `{"day":"2026-11-16","warm":2,"cold":1,"unknown":1,"fromTokens":1}`
	for _, c := range []struct {
		name, raw string
		ok        bool
	}{
		{"counted", head + `"last":{"at":"2026-11-16T12:00:00Z","label":"cold","source":"turn_times"},"days":[` + day + `]}`, true},
		{"no wakes", head + `"days":[]}`, true},
		{"an unknown latest wake", head + `"last":{"at":"2026-11-16T12:00:00Z","label":"unknown"},"days":[` + day + `]}`, true},
		{"a later version", strings.Replace(head, `"version":1`, `"version":2`, 1) + `"days":[]}`, false},
		{"no version", `{"lifetimeNs":3600000000000,"days":[]}`, false},
		{"no lifetime", `{"version":1,"days":[]}`, false},
		{"a negative lifetime", `{"version":1,"lifetimeNs":-1,"days":[]}`, false},
		{"days absent", head[:len(head)-1] + `}`, false},
		{"an unknown field", head + `"note":"private fixture text","days":[]}`, false},
		{"a day that is not a date", head + `"days":[{"day":"2026-13-40","warm":1}]}`, false},
		{"days out of order", head + `"days":[{"day":"2026-11-17","warm":1},{"day":"2026-11-16","warm":1}]}`, false},
		{"a negative count", head + `"days":[{"day":"2026-11-16","cold":-1}]}`, false},
		{"more from tokens than labelled", head + `"days":[{"day":"2026-11-16","warm":1,"unknown":5,"fromTokens":2}]}`, false},
		{"a label that is not one", head + `"last":{"at":"2026-11-16T12:00:00Z","label":"hot","source":"turn_times"},"days":[` + day + `]}`, false},
		{"an unknown wake with a source", head + `"last":{"at":"2026-11-16T12:00:00Z","label":"unknown","source":"turn_times"},"days":[` + day + `]}`, false},
		{"a labelled wake with no source", head + `"last":{"at":"2026-11-16T12:00:00Z","label":"warm"},"days":[` + day + `]}`, false},
		{"a latest wake with no time", head + `"last":{"label":"warm","source":"turn_times"},"days":[` + day + `]}`, false},
		{"malformed", `{`, false},
		{"trailing data", head + `"days":[]}{}`, false},
		{"too large", head + `"days":[]}` + strings.Repeat(" ", maxWakeCacheBytes), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, WakeCacheName), []byte(c.raw), 0o600); err != nil {
				t.Fatal(err)
			}
			f, err := LoadWakeCache(dir)
			if (err == nil) != c.ok || (err == nil) != (f != nil) {
				t.Fatalf("loaded %+v, error %v, want ok=%v", f, err, c.ok)
			}
		})
	}
}
