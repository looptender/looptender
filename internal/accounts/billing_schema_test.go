package accounts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
)

func setBilling(dir, id, basis, source string) error {
	return Update(dir, func(f *File) error {
		e := Find(f, id)
		e.Billing, e.KeySource = basis, source
		return nil
	})
}

func TestACatalogWithoutBillingReadsAndWritesAsBefore(t *testing.T) {
	dir, main, _ := explicitClaudeCatalog(t)
	if err := Update(dir, func(f *File) error { Find(f, main.ID).Label = "Example renamed"; return nil }); err != nil {
		t.Fatal(err)
	}
	f, err := Load(dir)
	if err != nil || f.SchemaVersion != 1 {
		t.Fatalf("schema %d err %v", f.SchemaVersion, err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, FileName))
	if strings.Contains(string(raw), "billing") || strings.Contains(string(raw), "keySource") {
		t.Fatalf("a catalog with no billing writes the fields: %s", raw)
	}
}

func TestBillingPromotesToSchema5AndClearingReturns(t *testing.T) {
	dir, main, spare := explicitClaudeCatalog(t)
	if err := setBilling(dir, main.ID, "metered", KeySourceKeychainHelper); err != nil {
		t.Fatal(err)
	}
	f, err := Load(dir)
	if err != nil || f.SchemaVersion != BillingSchema || Find(&f, main.ID).BillingBasis() != "metered" {
		t.Fatalf("schema %d err %v", f.SchemaVersion, err)
	}
	if err := setBilling(dir, main.ID, "", ""); err != nil {
		t.Fatal(err)
	}
	f, err = Load(dir)
	if err != nil || f.SchemaVersion != 1 {
		t.Fatalf("clearing left schema %d err %v", f.SchemaVersion, err)
	}
	if err := mark(dir, main.ID); err != nil {
		t.Fatal(err)
	}
	if err := setBilling(dir, spare.ID, "local", ""); err != nil {
		t.Fatal(err)
	}
	if f, _ = Load(dir); f.SchemaVersion != BillingSchema {
		t.Fatalf("billing beside a default-login mark gave schema %d", f.SchemaVersion)
	}
	if err := setBilling(dir, spare.ID, "", ""); err != nil {
		t.Fatal(err)
	}
	if f, _ = Load(dir); f.SchemaVersion != DefaultLoginSchema {
		t.Fatalf("clearing billing beside a default-login mark gave schema %d", f.SchemaVersion)
	}
}

func TestBillingEntryRules(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "catalog")
	base := Entry{Label: "example-gateway", Provider: "claude-code", Mode: "explicit_directory", Directory: filepath.Join(dir, "gw"), CLI: filepath.Join(dir, "cli"), Workdir: dir}
	for _, tc := range []struct {
		name string
		edit func(*Entry)
		ok   bool
	}{
		{"metered with a keychain helper", func(e *Entry) { e.Billing, e.KeySource = "metered", KeySourceKeychainHelper }, true},
		{"metered in the tool's own store", func(e *Entry) { e.Billing, e.KeySource = "metered", KeySourceToolStore }, true},
		{"local with no key", func(e *Entry) { e.Billing = "local" }, true},
		{"metered without a key source", func(e *Entry) { e.Billing = "metered" }, false},
		{"environment key source is later", func(e *Entry) { e.Billing, e.KeySource = "metered", "environment" }, false},
		{"key source without billing", func(e *Entry) { e.KeySource = KeySourceKeychainHelper }, false},
		{"subscription spelled out is stored as empty", func(e *Entry) { e.Billing = "subscription" }, false},
		{"codex metered is later", func(e *Entry) {
			e.Provider, e.Billing, e.KeySource = "codex", "metered", KeySourceToolStore
		}, false},
		{"default login is never an API route", func(e *Entry) {
			e.Billing, e.KeySource, e.DefaultLogin = "metered", KeySourceKeychainHelper, true
		}, false},
		{"inherited login", func(e *Entry) {
			e.Mode, e.Directory, e.Billing, e.KeySource = "inherited", "", "metered", KeySourceKeychainHelper
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := base
			tc.edit(&e)
			err := Update(filepath.Join(t.TempDir(), "catalog"), func(f *File) error {
				f.Entries = append(f.Entries, NewEntry(*f, e, "", time.Now().UTC(), nil))
				return nil
			})
			if (err == nil) != tc.ok {
				t.Fatalf("err %v, want ok %v", err, tc.ok)
			}
		})
	}
}

func TestOlderSchemaWithBillingIsRefused(t *testing.T) {
	dir, main, _ := explicitClaudeCatalog(t)
	if err := setBilling(dir, main.ID, "metered", KeySourceKeychainHelper); err != nil {
		t.Fatal(err)
	}
	f, _ := Load(dir)
	f.SchemaVersion = DefaultLoginSchema
	raw, _ := json.Marshal(f)
	if err := os.WriteFile(filepath.Join(dir, FileName), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatal("billing under an older schema was accepted")
	}
}

func TestReviseKeepsBillingUnlessTheEntryCannotHaveIt(t *testing.T) {
	dir, main, _ := explicitClaudeCatalog(t)
	if err := setBilling(dir, main.ID, "metered", KeySourceKeychainHelper); err != nil {
		t.Fatal(err)
	}
	f, _ := Load(dir)
	old := *Find(&f, main.ID)
	same := Entry{Label: "Example relabelled", Provider: old.Provider, Mode: old.Mode, Directory: old.Directory, CLI: old.CLI, Workdir: old.Workdir}
	if got := Revise(f, old, same, "", time.Now().UTC(), nil); got.Billing != "metered" || got.KeySource != KeySourceKeychainHelper {
		t.Fatalf("relabelling dropped billing: %+v", got)
	}
	moved := Entry{Label: "Example inherited", Provider: "claude-code", Mode: "inherited", CLI: old.CLI, Workdir: old.Workdir}
	if got := Revise(f, old, moved, "", time.Now().UTC(), nil); got.Billing != "" || got.KeySource != "" {
		t.Fatalf("an inherited login kept billing: %+v", got)
	}
}

func TestRouteBillingMustMatchTheCatalog(t *testing.T) {
	dir, main, _ := explicitClaudeCatalog(t)
	if err := setBilling(dir, main.ID, "metered", KeySourceKeychainHelper); err != nil {
		t.Fatal(err)
	}
	f, _ := Load(dir)
	route := func(basis string) config.Agent {
		return config.Agent{Adapter: "claude", Provider: "claude-code", Account: main.ID, Billing: basis, Claude: &config.Claude{Workdir: dir, Env: map[string]string{"CLAUDE_CONFIG_DIR": main.Directory}}}
	}
	if r := CheckRoute(&f, route("metered")); r.Check != RouteConsistent || r.Refused {
		t.Fatalf("matching basis: %+v", r)
	}
	for _, basis := range []string{"", "local"} {
		if r := CheckRoute(&f, route(basis)); r.Check != RouteBillingMismatch || !r.Refused {
			t.Fatalf("basis %q: %+v", basis, r)
		}
	}
	v := Project(f, time.Now())
	for _, c := range v.Cards {
		want := map[bool]string{true: "metered", false: "subscription"}[c.ID == main.ID]
		if c.Billing != want {
			t.Fatalf("card %s billing %q", c.Label, c.Billing)
		}
	}
}
