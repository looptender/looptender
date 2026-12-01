package accounts

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func orderFixture(t *testing.T, n int) (string, []string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "catalog")
	var ids []string
	err := Update(dir, func(f *File) error {
		for i := 0; i < n; i++ {
			e := NewEntry(*f, Entry{Label: "Example " + string(rune('A'+i)), Provider: "codex", Mode: "inherited", CLI: filepath.Join(dir, "cli"), Workdir: dir}, "thr_example_owner", time.Now().UTC(), []string{"HOME=/example"})
			f.Entries = append(f.Entries, e)
			ids = append(ids, e.ID)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return dir, ids
}

// Changing the display order never writes the catalog: every entry keeps its
// revision, binding and evidence byte for byte.
func TestSetOrderLeavesTheCatalogUnchanged(t *testing.T) {
	dir, ids := orderFixture(t, 4)
	before, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	got, err := SetOrder(dir, []string{ids[2], ids[0]})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{ids[2], ids[0], ids[1], ids[3]}; !slices.Equal(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	after, _ := os.ReadFile(filepath.Join(dir, FileName))
	if !bytes.Equal(before, after) {
		t.Fatal("setting the display order rewrote the catalog")
	}
	saved, err := LoadOrder(dir)
	if err != nil || !slices.Equal(saved, got) {
		t.Fatalf("saved = %v, %v", saved, err)
	}
	f, _ := Load(dir)
	v := ReadView(dir, time.Now())
	var shown []string
	for _, c := range v.Cards {
		shown = append(shown, c.ID)
	}
	if !slices.Equal(shown, got) || !slices.Equal(Ordered(f, saved), got) {
		t.Fatalf("cards shown %v, want %v", shown, got)
	}
	// A later move keeps the earlier order for the rest.
	if got, err = SetOrder(dir, []string{ids[3]}); err != nil || !slices.Equal(got, []string{ids[3], ids[2], ids[0], ids[1]}) {
		t.Fatalf("second order = %v, %v", got, err)
	}
	if err := ResetOrder(dir); err != nil {
		t.Fatal(err)
	}
	if saved, err := LoadOrder(dir); err != nil || saved != nil {
		t.Fatalf("after reset: %v, %v", saved, err)
	}
}

func TestSetOrderRefusesUnknownAndRepeatedIDs(t *testing.T) {
	dir, ids := orderFixture(t, 2)
	for name, in := range map[string][]string{
		"repeated":  {ids[0], ids[0]},
		"unknown":   {ids[0], "00000000000000000000000000000000"},
		"malformed": {"not-an-id"},
	} {
		if _, err := SetOrder(dir, in); !errors.Is(err, ErrChanged) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, OrderFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a refused order was saved")
	}
}

// Entries removed after the order was saved are ignored; entries added after
// it show last, in catalog order.
func TestOrderedSkipsRemovedAndAppendsNew(t *testing.T) {
	dir, ids := orderFixture(t, 3)
	if _, err := SetOrder(dir, []string{ids[2], ids[1], ids[0]}); err != nil {
		t.Fatal(err)
	}
	if _, err := Remove(dir, ids[1], ""); err != nil {
		t.Fatal(err)
	}
	var added string
	if err := Update(dir, func(f *File) error {
		e := NewEntry(*f, Entry{Label: "Example later", Provider: "codex", Mode: "inherited", CLI: filepath.Join(dir, "cli"), Workdir: dir}, "thr_example_owner", time.Now().UTC(), nil)
		f.Entries = append(f.Entries, e)
		added = e.ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f, _ := Load(dir)
	saved, _ := LoadOrder(dir)
	if got, want := Ordered(f, saved), []string{ids[2], ids[0], added}; !slices.Equal(got, want) {
		t.Fatalf("ordered = %v, want %v", got, want)
	}
}

func TestLoadOrderRefusesUnsafeOrMalformedFiles(t *testing.T) {
	for name, body := range map[string]string{
		"corrupt":  "{",
		"unknown":  `{"schemaVersion":1,"ids":[],"extra":true}`,
		"version":  `{"schemaVersion":2,"ids":[]}`,
		"repeated": `{"schemaVersion":1,"ids":["aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"]}`,
		"null":     `{"schemaVersion":1,"ids":null}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir, _ := orderFixture(t, 1)
			if err := os.WriteFile(filepath.Join(dir, OrderFileName), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadOrder(dir); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v", err)
			}
			// An unreadable order never hides cards: they show in catalog order.
			if v := ReadView(dir, time.Now()); len(v.Cards) != 1 {
				t.Fatalf("cards = %d", len(v.Cards))
			}
		})
	}
}
