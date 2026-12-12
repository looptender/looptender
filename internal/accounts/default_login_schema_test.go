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

func TestTheDefaultLoginMarkPromotesToSchema4AndClearingReachesV040(t *testing.T) {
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
	if f, err := Load(dir); err != nil || f.SchemaVersion != 1 || DefaultLoginEntry(f) != nil {
		t.Fatalf("cleared catalog schema %d err %v", f.SchemaVersion, err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, FileName))
	if !readableByV040(t, raw) {
		t.Fatalf("a cleared catalog is not readable under v0.4.0's rule: %s", raw)
	}
}

type v040Observation struct {
	PlanReason string     `json:"planReason,omitempty"`
	PlanAt     *time.Time `json:"planObservedAt,omitempty"`
	Revision   string     `json:"revision"`
	Context    string     `json:"context"`
	At         time.Time  `json:"observedAt"`
	Auth       string     `json:"auth"`
	Reason     string     `json:"reason"`
	Version    string     `json:"cliVersion"`
	Plan       string     `json:"plan"`
	Caller     string     `json:"caller"`
}

type v040Entry struct {
	ID        string           `json:"id"`
	Label     string           `json:"label"`
	Provider  string           `json:"provider"`
	Mode      string           `json:"selection"`
	CLI       string           `json:"executable"`
	Directory string           `json:"accountDirectory"`
	Workdir   string           `json:"workdir"`
	Revision  string           `json:"revision"`
	Context   string           `json:"context"`
	UpdatedAt time.Time        `json:"updatedAt"`
	UpdatedBy string           `json:"updatedBy"`
	Last      *v040Observation `json:"lastObservation"`
	Attempt   *v040Observation `json:"lastAttempt"`
}

func readableByV040(t *testing.T, raw []byte) bool {
	t.Helper()
	var f struct {
		SchemaVersion int         `json:"schemaVersion"`
		Salt          string      `json:"salt"`
		Entries       []v040Entry `json:"entries"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&f) != nil {
		return false
	}
	var plain File
	if json.Unmarshal(raw, &plain) != nil {
		return false
	}
	return (f.SchemaVersion == 1 || f.SchemaVersion == 2) && !(f.SchemaVersion == 1 && needsPlanSchema(plain))
}

func TestClearingTheMarkWritesTheLowestSchemaTheCatalogNeeds(t *testing.T) {
	cases := []struct {
		name   string
		extra  func(f *File, dir string)
		want   int
		v040ok bool
	}{
		{name: "plain catalog", want: 1, v040ok: true},
		{name: "plan evidence", extra: func(f *File, _ string) {
			now := time.Now().UTC()
			e := &f.Entries[0]
			e.Last = &Observation{Revision: e.Revision, Context: e.Context, At: now, Auth: "reported_present", Plan: "max", PlanAt: &now}
		}, want: 2, v040ok: true},
		{name: "Grok Build home", extra: func(f *File, dir string) {
			f.Entries = append(f.Entries, NewEntry(*f, Entry{Label: "Example Grok", Provider: "cursor", Mode: "explicit_directory", Directory: filepath.Join(dir, "grok")}, "", time.Now().UTC(), nil))
		}, want: GrokHomeSchema, v040ok: false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir, main, _ := explicitClaudeCatalog(t)
			if c.extra != nil {
				if err := Update(dir, func(f *File) error { c.extra(f, dir); return nil }); err != nil {
					t.Fatal(err)
				}
			}
			if err := mark(dir, main.ID); err != nil {
				t.Fatal(err)
			}
			if f, _ := Load(dir); f.SchemaVersion != DefaultLoginSchema {
				t.Fatalf("marked schema %d", f.SchemaVersion)
			}
			if err := Update(dir, func(f *File) error { DefaultLoginEntry(*f).DefaultLogin = false; return nil }); err != nil {
				t.Fatal(err)
			}
			f, err := Load(dir)
			if err != nil || f.SchemaVersion != c.want {
				t.Fatalf("cleared schema %d err %v, want %d", f.SchemaVersion, err, c.want)
			}
			raw, _ := os.ReadFile(filepath.Join(dir, FileName))
			if readableByV040(t, raw) != c.v040ok {
				t.Fatalf("v0.4.0 readable = %v, want %v", !c.v040ok, c.v040ok)
			}
		})
	}
}

func TestAnAccountAtTheDefaultFolderIsRefusedBesideTheMark(t *testing.T) {
	home := t.TempDir()
	prev := markHome
	markHome = func() (string, error) { return home, nil }
	t.Cleanup(func() { markHome = prev })
	dir, main, _ := explicitClaudeCatalog(t)
	if err := mark(dir, main.ID); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(dir, FileName))
	err := Update(dir, func(f *File) error {
		f.Entries = append(f.Entries, NewEntry(*f, Entry{Label: "Example at default", Provider: "claude-code", Mode: "explicit_directory", Directory: filepath.Join(home, ".claude") + "/", CLI: main.CLI, Workdir: main.Workdir}, "", time.Now().UTC(), nil))
		return nil
	})
	if !errors.Is(err, ErrDefaultLoginMarked) {
		t.Fatalf("an account at the default folder beside the mark: %v", err)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, FileName)); !bytes.Equal(before, after) {
		t.Fatal("a refused change was written")
	}
	if err := Update(dir, func(f *File) error {
		f.Entries = append(f.Entries, NewEntry(*f, Entry{Label: "Example elsewhere", Provider: "claude-code", Mode: "explicit_directory", Directory: filepath.Join(home, "other"), CLI: main.CLI, Workdir: main.Workdir}, "", time.Now().UTC(), nil))
		return nil
	}); err != nil {
		t.Fatalf("another folder beside the mark: %v", err)
	}
}

func TestSettingAMarkWhileOneExistsIsRefused(t *testing.T) {
	dir, main, spare := explicitClaudeCatalog(t)
	if err := mark(dir, main.ID); err != nil {
		t.Fatal(err)
	}
	if err := mark(dir, spare.ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a second mark: %v", err)
	}
	if err := Update(dir, func(f *File) error {
		Find(f, main.ID).DefaultLogin = false
		Find(f, spare.ID).DefaultLogin = true
		return nil
	}); err != nil {
		t.Fatalf("moving the mark in one write: %v", err)
	}
	if f, _ := Load(dir); DefaultLoginEntry(f).ID != spare.ID {
		t.Fatal("the mark did not move")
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

func TestAGrokHomeRemovedWhileMarkedNoLongerKeepsSchema3(t *testing.T) {
	dir, main, _ := explicitClaudeCatalog(t)
	var grok string
	if err := Update(dir, func(f *File) error {
		e := NewEntry(*f, Entry{Label: "Example Grok", Provider: "cursor", Mode: "explicit_directory", Directory: filepath.Join(dir, "grok")}, "", time.Now().UTC(), nil)
		grok = e.ID
		f.Entries = append(f.Entries, e)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if f, _ := Load(dir); f.SchemaVersion != GrokHomeSchema {
		t.Fatalf("with a Grok Build home: schema %d", f.SchemaVersion)
	}
	if err := mark(dir, main.ID); err != nil {
		t.Fatal(err)
	}
	if err := Update(dir, func(f *File) error {
		kept := f.Entries[:0]
		for _, e := range f.Entries {
			if e.ID != grok {
				kept = append(kept, e)
			}
		}
		f.Entries = kept
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if f, _ := Load(dir); f.SchemaVersion != DefaultLoginSchema {
		t.Fatalf("still marked: schema %d", f.SchemaVersion)
	}
	if err := Update(dir, func(f *File) error { DefaultLoginEntry(*f).DefaultLogin = false; return nil }); err != nil {
		t.Fatal(err)
	}
	f, err := Load(dir)
	if err != nil || f.SchemaVersion != 1 {
		t.Fatalf("cleared after the Grok Build home was removed: schema %d err %v, want 1", f.SchemaVersion, err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, FileName))
	if !readableByV040(t, raw) {
		t.Fatal("v0.4.0 cannot read the cleared catalog")
	}
}
