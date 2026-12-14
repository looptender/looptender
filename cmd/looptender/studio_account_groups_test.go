package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/looptender/looptender/internal/accounts"
)

func TestStudioProviderSwitch(t *testing.T) {
	cases := map[string]string{
		"claude-code": studioSwitchStudio,
		"codex":       studioSwitchCLIOnly,
		"antigravity": studioSwitchNone,
		"cursor":      studioSwitchNone,
		"":            studioSwitchNone,
	}
	for provider, want := range cases {
		if got := studioProviderSwitch(provider); got != want {
			t.Errorf("studioProviderSwitch(%q) = %q, want %q", provider, got, want)
		}
	}
}

func TestStudioDefaultRoutesFollowTheLinkWithinEachProvider(t *testing.T) {
	env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)
	cli := filepath.Join(env.root, "example-cli")
	var idA, idB, idX string
	dirs := map[string]string{}
	for _, name := range []string{"a", "b", "x"} {
		dirs[name] = filepath.Join(env.root, "acct-dir-"+name)
		if err := os.MkdirAll(dirs[name], 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := accounts.Update(env.accountsDir, func(f *accounts.File) error {
		eA := accounts.NewEntry(*f, accounts.Entry{Label: "Example A", Provider: "claude-code", Mode: "explicit_directory", Directory: dirs["a"], CLI: cli, Workdir: env.repo}, "person", env.now, []string{"HOME=/example"})
		eB := accounts.NewEntry(*f, accounts.Entry{Label: "Example B", Provider: "claude-code", Mode: "explicit_directory", Directory: dirs["b"], CLI: cli, Workdir: env.repo}, "person", env.now, []string{"HOME=/example"})
		eX := accounts.NewEntry(*f, accounts.Entry{Label: "Example X", Provider: "codex", Mode: "explicit_directory", Directory: dirs["x"], CLI: cli, Workdir: env.repo}, "person", env.now, []string{"HOME=/example"})
		f.Entries = append(f.Entries, eA, eB, eX)
		idA, idB, idX = eA.ID, eB.ID, eX.ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	routesYAML := fmt.Sprintf(`version: 1
routes:
  - id: claude-a
    provider: claude-code
    model: claude-opus-5-5
    effort: high
    group: acct-a
    account: %s
    account_dir: %s
    enter: headless
  - id: codex-x
    provider: codex
    model: gpt-5.3-codex
    group: acct-x
    account: %s
    account_dir: %s
    enter: headless
  - id: claude-b
    provider: claude-code
    model: claude-sonnet-5-5
    effort: medium
    group: acct-b
    account: %s
    account_dir: %s
    enter: headless
    disabled: true
`, idA, dirs["a"], idX, dirs["x"], idB, dirs["b"])
	if err := os.WriteFile(env.routesPath, []byte(routesYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.SetOrder(env.accountsDir, []string{idX, idB, idA}); err != nil {
		t.Fatal(err)
	}
	f, err := accounts.Load(env.accountsDir)
	if err != nil {
		t.Fatal(err)
	}

	unlinked := studioDefaultRoutesOf(f, env.accountsDir)
	if got := []string{unlinked[0].Model, unlinked[1].Model, unlinked[2].Model}; !reflect.DeepEqual(got, []string{"claude-opus-5-5", "gpt-5.3-codex", "claude-sonnet-5-5"}) {
		t.Fatalf("unlinked order = %v, want the file's order", got)
	}

	who := accounts.ReserveChanger{By: "person", Caller: "person", Via: "panel"}
	if _, _, err := accounts.SetDefaultRouteOrder(env.accountsDir, true, who, env.now); err != nil {
		t.Fatal(err)
	}
	got := studioDefaultRoutesOf(f, env.accountsDir)
	want := []studioDefaultRoute{
		{Rank: 1, Account: f.Handle(idB), Provider: "claude-code", ProviderName: "Claude Code", Model: "claude-sonnet-5-5", Effort: "medium", Enter: "headless", Off: true},
		{Rank: 2, Account: f.Handle(idX), Provider: "codex", ProviderName: "Codex", Model: "gpt-5.3-codex", Enter: "headless"},
		{Rank: 3, Account: f.Handle(idA), Provider: "claude-code", ProviderName: "Claude Code", Model: "claude-opus-5-5", Effort: "high", Enter: "headless"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("linked default routes =\n%+v\nwant\n%+v", got, want)
	}
	for _, r := range got {
		if r.Account == idA || r.Account == idB || r.Account == idX {
			t.Fatalf("default routes carry a catalog id instead of a handle: %+v", r)
		}
	}
}
