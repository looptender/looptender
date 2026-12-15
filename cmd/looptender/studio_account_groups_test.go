package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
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
		if got := studioProviderSwitchOn(provider, true); got != want {
			t.Errorf("studioProviderSwitchOn(%q, true) = %q, want %q", provider, got, want)
		}
		if got := studioProviderSwitchOn(provider, false); got != studioSwitchNone {
			t.Errorf("studioProviderSwitchOn(%q, false) = %q, want none", provider, got)
		}
		wantBuilt := want
		if !routerSwitchingBuilt {
			wantBuilt = studioSwitchNone
		}
		if got := studioProviderSwitch(provider); got != wantBuilt {
			t.Errorf("studioProviderSwitch(%q) = %q, want %q", provider, got, wantBuilt)
		}
	}
}

func TestStudioDefaultRoutesAreTheFileLoopsRead(t *testing.T) {
	cliOf := func(o, e *bytes.Buffer) env { return env{context.Background(), o, e} }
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
	f, err := accounts.Load(env.accountsDir)
	if err != nil {
		t.Fatal(err)
	}
	served := func(t *testing.T) ([]string, bool) {
		t.Helper()
		reader := &dockReader{accountsDir: env.accountsDir, directory: t.TempDir(), refresh: 15 * time.Second, now: time.Now}
		snap := buildStudioSnapshot(reader.read(context.Background(), false), "v0.0.0-example")
		std, err := config.LoadRoutes(env.routesPath)
		if err != nil {
			t.Fatal(err)
		}
		var models, file []string
		for _, r := range snap.Accounts.DefaultRoutes {
			models = append(models, r.Model)
			if r.Account == idA || r.Account == idB || r.Account == idX || r.Account == "" {
				t.Fatalf("default route without its account handle: %+v", r)
			}
			if want := map[string]string{"claude-opus-5-5": f.Handle(idA), "claude-sonnet-5-5": f.Handle(idB), "gpt-5.3-codex": f.Handle(idX)}[r.Model]; r.Account != want {
				t.Fatalf("route %s carries account %q, want %q", r.Model, r.Account, want)
			}
		}
		for _, rt := range std.Routes {
			file = append(file, rt.Model)
		}
		if !reflect.DeepEqual(models, file) {
			t.Fatalf("served default routes %v, but loops read %v", models, file)
		}
		return models, snap.Accounts.DefaultRoutesDiffer
	}

	var out, errs bytes.Buffer
	cliEnv := cliOf(&out, &errs)
	if code := accountsCommand(cliEnv, []string{"order", "--directory", env.accountsDir, "--set", idX + "," + idB + "," + idA}, accountExec); code != exitOK {
		t.Fatalf("accounts order: %d %s", code, errs.String())
	}
	if _, differ := served(t); differ {
		t.Fatal("unlinked: the flag is set")
	}

	who := accounts.ReserveChanger{By: "person", Caller: "person", Via: "panel"}
	if _, _, err := accounts.SetDefaultRouteOrder(env.accountsDir, true, who, env.now); err != nil {
		t.Fatal(err)
	}
	if models, differ := served(t); !differ || models[0] != "claude-opus-5-5" {
		t.Fatalf("link turned on without the projection written: %v differ=%v", models, differ)
	}

	write := func(order ...string) {
		t.Helper()
		blocks := map[string]string{}
		for _, part := range strings.Split(strings.TrimPrefix(routesYAML, "version: 1\nroutes:\n"), "  - id: ")[1:] {
			blocks[part[:strings.Index(part, "\n")]] = "  - id: " + part
		}
		text := "version: 1\nroutes:\n"
		for _, id := range order {
			text += blocks[id]
		}
		if err := os.WriteFile(env.routesPath, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("claude-b", "claude-a", "codex-x")
	if _, differ := served(t); differ {
		t.Fatal("a file already in the account order is flagged")
	}
	if code := accountsCommand(cliEnv, []string{"order", "--directory", env.accountsDir, "--set", idX + "," + idA + "," + idB}, accountExec); code != exitOK {
		t.Fatalf("accounts order: %d %s", code, errs.String())
	}
	if models, differ := served(t); !differ || models[0] != "claude-sonnet-5-5" {
		t.Fatalf("after CLI accounts order: %v differ=%v", models, differ)
	}
	write("claude-a", "claude-b", "codex-x")
	if _, differ := served(t); differ {
		t.Fatal("a file in the new account order is flagged")
	}
	out.Reset()
	errs.Reset()
	if code := routesCommand(cliEnv, []string{"move", "claude-b", "--to", "1", "--yes"}); code != exitOK {
		t.Fatalf("routes move: %d %s %s", code, out.String(), errs.String())
	}
	if models, differ := served(t); !differ || models[0] != "claude-sonnet-5-5" {
		t.Fatalf("after a routes move within a provider: %v differ=%v", models, differ)
	}
}

func TestStudioProviderSwitchIsOfferedOnlyWhereRoutingIsBuilt(t *testing.T) {
	offered := studioProviderSwitch("claude-code") == studioSwitchStudio
	if want := runtime.GOOS != "windows"; offered != want {
		t.Fatalf("on %s subscription switching is offered: %v, want %v", runtime.GOOS, offered, want)
	}
}
