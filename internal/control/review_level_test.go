package control

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReviewLevelLowers(t *testing.T) {
	for _, c := range []struct {
		from, to ReviewLevel
		lowers   bool
	}{
		{ReviewThorough, ReviewStandard, true},
		{ReviewThorough, ReviewLight, true},
		{ReviewStandard, ReviewLight, true},
		{ReviewLight, ReviewStandard, false},
		{ReviewStandard, ReviewThorough, false},
		{ReviewLight, ReviewLight, false},
		{ReviewStandard, ReviewStandard, false},
		{"", ReviewLight, true}, // an unknown level counts as standard
	} {
		if got := ReviewLevelLowers(c.from, c.to); got != c.lowers {
			t.Errorf("%q -> %q: lowers %v, want %v", c.from, c.to, got, c.lowers)
		}
	}
	for _, s := range []string{"", "Light", "strict", "none"} {
		if _, ok := ParseReviewLevel(s); ok {
			t.Errorf("ParseReviewLevel(%q) accepted", s)
		}
	}
}

func TestReviewLevelRecordRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if r, err := LoadReviewLevel(dir); r != nil || err != nil {
		t.Fatalf("none: %v %v", r, err)
	}
	at := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := SaveReviewLevel(dir, ReviewLevelRecord{Level: "strict", By: "person", SetAt: at}); err == nil {
		t.Fatal("saved an unknown level")
	}
	if err := SaveReviewLevel(dir, ReviewLevelRecord{Level: ReviewLight, By: "person", SetAt: at}); err != nil {
		t.Fatal(err)
	}
	r, err := LoadReviewLevel(dir)
	if err != nil || r == nil || r.Level != ReviewLight || r.By != "person" || !r.SetAt.Equal(at) {
		t.Fatalf("load: %+v %v", r, err)
	}
	if info, _ := os.Stat(filepath.Join(dir, ReviewLevelFileName)); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode())
	}
	// A record naming an unknown level is unreadable, never a level.
	os.WriteFile(filepath.Join(dir, ReviewLevelFileName), []byte(`{"version":1,"level":"off","by":"person","setAt":"2030-01-02T03:04:05Z"}`), 0o600)
	if r, err := LoadReviewLevel(dir); r != nil || err != ErrReviewLevelUnreadable {
		t.Fatalf("unknown level: %v %v", r, err)
	}
	if err := ClearReviewLevel(dir); err != nil {
		t.Fatal(err)
	}
	if err := ClearReviewLevel(dir); err != nil {
		t.Fatalf("clearing none: %v", err)
	}
}
