package accounts

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func explicitClaudeCatalog(t *testing.T) (string, Entry, Entry) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "catalog")
	var main, spare Entry
	err := Update(dir, func(f *File) error {
		main = NewEntry(*f, Entry{Label: "Example main", Provider: "claude-code", Mode: "explicit_directory", Directory: filepath.Join(dir, "main"), CLI: filepath.Join(dir, "cli"), Workdir: dir}, "", time.Now().UTC(), nil)
		spare = NewEntry(*f, Entry{Label: "Example spare", Provider: "claude-code", Mode: "explicit_directory", Directory: filepath.Join(dir, "spare"), CLI: filepath.Join(dir, "cli"), Workdir: dir}, "", time.Now().UTC(), nil)
		f.Entries = append(f.Entries, main, spare)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return dir, main, spare
}

func mark(dir, id string) error {
	return Update(dir, func(f *File) error {
		Find(f, id).DefaultLogin = true
		return nil
	})
}

func TestACatalogWithoutTheDefaultLoginMarkReadsAsBefore(t *testing.T) {
	dir, _, _ := explicitClaudeCatalog(t)
	f, err := Load(dir)
	if err != nil || f.SchemaVersion != 1 || DefaultLoginEntry(f) != nil {
		t.Fatalf("schema %d marked %v err %v", f.SchemaVersion, DefaultLoginEntry(f), err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, FileName))
	if strings.Contains(string(raw), "defaultLogin") {
		t.Fatalf("an unmarked catalog writes the field: %s", raw)
	}
}

func TestTheDefaultLoginMarkPromotesToSchema4AndDropsBackWhenCleared(t *testing.T) {
	dir, main, _ := explicitClaudeCatalog(t)
	if err := mark(dir, main.ID); err != nil {
		t.Fatal(err)
	}
	f, err := Load(dir)
	if err != nil || f.SchemaVersion != DefaultLoginSchema || DefaultLoginEntry(f) == nil || DefaultLoginEntry(f).ID != main.ID {
		t.Fatalf("schema %d err %v", f.SchemaVersion, err)
	}
	if got := Find(&f, main.ID); got.Revision != main.Revision || got.Context != main.Context {
		t.Fatal("marking changed the account's revision or context")
	}
	if err := Update(dir, func(f *File) error {
		DefaultLoginEntry(*f).DefaultLogin = false
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if f, err := Load(dir); err != nil || f.SchemaVersion != GrokHomeSchema || DefaultLoginEntry(f) != nil {
		t.Fatalf("cleared catalog schema %d err %v", f.SchemaVersion, err)
	}
}

func TestOlderSchemasRefuseTheDefaultLoginMark(t *testing.T) {
	dir, main, _ := explicitClaudeCatalog(t)
	if err := mark(dir, main.ID); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, FileName)
	f, _ := Load(dir)
	f.SchemaVersion = GrokHomeSchema
	raw, _ := json.Marshal(f)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatal("a schema 3 catalog holding the default login mark was accepted")
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(raw, after) {
		t.Fatal("refused catalog was rewritten")
	}
}

func TestTheDefaultLoginMarkRules(t *testing.T) {
	cases := []struct {
		name   string
		change func(f *File, main, spare Entry)
		want   error
	}{
		{name: "two marks", change: func(f *File, main, spare Entry) {
			Find(f, main.ID).DefaultLogin = true
			Find(f, spare.ID).DefaultLogin = true
		}, want: ErrInvalid},
		{name: "inherited Claude Code account added while marked", change: func(f *File, main, _ Entry) {
			Find(f, main.ID).DefaultLogin = true
			f.Entries = append(f.Entries, NewEntry(*f, Entry{Label: "Example default", Provider: "claude-code", Mode: "inherited", CLI: main.CLI, Workdir: main.Workdir}, "", time.Now().UTC(), nil))
		}, want: ErrDefaultLoginMarked},
		{name: "mark on an inherited account", change: func(f *File, main, _ Entry) {
			e := NewEntry(*f, Entry{Label: "Example default", Provider: "claude-code", Mode: "inherited", CLI: main.CLI, Workdir: main.Workdir}, "", time.Now().UTC(), nil)
			e.DefaultLogin = true
			f.Entries = append(f.Entries, e)
		}, want: ErrInvalid},
		{name: "mark on a Codex account", change: func(f *File, main, _ Entry) {
			e := NewEntry(*f, Entry{Label: "Example codex", Provider: "codex", Mode: "explicit_directory", Directory: main.Directory + "-codex", CLI: main.CLI, Workdir: main.Workdir}, "", time.Now().UTC(), nil)
			e.DefaultLogin = true
			f.Entries = append(f.Entries, e)
		}, want: ErrInvalid},
		{name: "inherited Codex account beside a mark", change: func(f *File, main, _ Entry) {
			Find(f, main.ID).DefaultLogin = true
			f.Entries = append(f.Entries, NewEntry(*f, Entry{Label: "Example codex", Provider: "codex", Mode: "inherited", CLI: main.CLI, Workdir: main.Workdir}, "", time.Now().UTC(), nil))
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir, main, spare := explicitClaudeCatalog(t)
			before, _ := os.ReadFile(filepath.Join(dir, FileName))
			err := Update(dir, func(f *File) error { c.change(f, main, spare); return nil })
			if !errors.Is(err, c.want) && !(c.want == nil && err == nil) {
				t.Fatalf("err %v, want %v", err, c.want)
			}
			if c.want != nil {
				if after, _ := os.ReadFile(filepath.Join(dir, FileName)); !bytes.Equal(before, after) {
					t.Fatal("a refused change was written")
				}
			}
		})
	}
}

func TestReviseKeepsTheMarkOnlyWhileItStillApplies(t *testing.T) {
	dir, main, _ := explicitClaudeCatalog(t)
	if err := mark(dir, main.ID); err != nil {
		t.Fatal(err)
	}
	f, _ := Load(dir)
	old := *Find(&f, main.ID)
	moved := Revise(f, old, Entry{Label: old.Label, Provider: old.Provider, Mode: "explicit_directory", Directory: old.Directory + "-moved", CLI: old.CLI, Workdir: old.Workdir}, "", time.Now().UTC(), nil)
	if !moved.DefaultLogin {
		t.Fatal("a new folder for the marked account dropped the mark")
	}
	inherited := Revise(f, old, Entry{Label: old.Label, Provider: old.Provider, Mode: "inherited", CLI: old.CLI, Workdir: old.Workdir}, "", time.Now().UTC(), nil)
	if inherited.DefaultLogin {
		t.Fatal("an inherited account kept the mark")
	}
}
