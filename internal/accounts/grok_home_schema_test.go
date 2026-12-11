package accounts

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAGrokHomeEntryPromotesTheCatalogToSchema3(t *testing.T) {
	dir, _ := fixture(t)
	if f, err := Load(dir); err != nil || f.SchemaVersion != 1 {
		t.Fatalf("fixture schema %d %v", f.SchemaVersion, err)
	}
	home := t.TempDir()
	var grok Entry
	if err := Update(dir, func(f *File) error {
		grok = NewEntry(*f, Entry{Label: "Example Grok B", Provider: "cursor", Mode: "explicit_directory", Directory: home}, "", time.Now().UTC(), nil)
		f.Entries = append(f.Entries, grok)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f, err := Load(dir)
	if err != nil || f.SchemaVersion != GrokHomeSchema {
		t.Fatalf("schema %d %v", f.SchemaVersion, err)
	}
	path := filepath.Join(dir, FileName)
	f.SchemaVersion = 2
	raw, _ := json.Marshal(f)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatal("a schema 2 catalog holding a Grok Build account directory was accepted")
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(raw, after) {
		t.Fatal("refused catalog was rewritten")
	}
	f.SchemaVersion = GrokHomeSchema
	raw, _ = json.Marshal(f)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Update(dir, func(f *File) error {
		kept := f.Entries[:0]
		for _, e := range f.Entries {
			if e.ID != grok.ID {
				kept = append(kept, e)
			}
		}
		f.Entries = kept
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if f, err := Load(dir); err != nil || f.SchemaVersion != GrokHomeSchema {
		t.Fatalf("schema 3 must not drop back once written: %d %v", f.SchemaVersion, err)
	}
}

func TestAnOrdinaryCatalogStaysAtItsSchema(t *testing.T) {
	dir, _ := fixture(t)
	if err := Update(dir, func(f *File) error {
		f.Entries = append(f.Entries, NewEntry(*f, Entry{Label: "Example external", Provider: "cursor", Mode: "externally_managed"}, "", time.Now().UTC(), nil))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if f, err := Load(dir); err != nil || f.SchemaVersion != 1 {
		t.Fatalf("schema %d %v", f.SchemaVersion, err)
	}
}
