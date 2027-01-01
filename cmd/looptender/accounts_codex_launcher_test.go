package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/testexec"
)

type codexInstall struct {
	root, home, standalone, launcher string
}

func newCodexInstall(t *testing.T, root string) codexInstall {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Unix launcher layout")
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	useCodexHomebrew(t)
	home := filepath.Join(root, "home")
	c := codexInstall{root: root, home: home, standalone: filepath.Join(home, ".codex", "packages", "standalone"), launcher: filepath.Join(home, ".local", "bin", "codex")}
	if err := os.MkdirAll(filepath.Dir(c.launcher), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(c.standalone, "current", "bin", "codex"), c.launcher); err != nil {
		t.Fatal(err)
	}
	return c
}

func useCodexHomebrew(t *testing.T, prefixes ...string) {
	t.Helper()
	old := accounts.HomebrewPrefixes
	accounts.HomebrewPrefixes = prefixes
	t.Cleanup(func() { accounts.HomebrewPrefixes = old })
}

func (c codexInstall) brew(t *testing.T, prefix, version, body string) (link, path string) {
	t.Helper()
	link, path = filepath.Join(prefix, "bin", "codex"), filepath.Join(prefix, "Caskroom", "codex", version, "bin", "codex")
	for _, d := range []string{filepath.Dir(link), filepath.Dir(path)} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	testexec.Script(t, path, body)
	_ = os.Remove(link)
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	return link, path
}

func (c codexInstall) program(version string) string {
	return filepath.Join(c.standalone, "releases", version+"-aarch64-apple-darwin", "bin", "codex")
}

func (c codexInstall) update(t *testing.T, version, body string) string {
	t.Helper()
	path := c.program(version)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	testexec.Script(t, path, body)
	next := filepath.Join(c.standalone, "current.next")
	if err := os.Symlink(filepath.Dir(filepath.Dir(path)), next); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, filepath.Join(c.standalone, "current")); err != nil {
		t.Fatal(err)
	}
	return path
}

func (c codexInstall) remove(t *testing.T, version string) {
	t.Helper()
	if err := os.RemoveAll(filepath.Dir(filepath.Dir(c.program(version)))); err != nil {
		t.Fatal(err)
	}
}

func (c codexInstall) selection(t *testing.T, cli string) (string, accounts.Entry) {
	t.Helper()
	dir := filepath.Join(c.root, "catalog")
	var e accounts.Entry
	if err := accounts.Update(dir, func(f *accounts.File) error {
		e = accounts.NewEntry(*f, accounts.Entry{Label: "Example workshop", Provider: "codex", Mode: "inherited", CLI: cli, Workdir: c.root}, "thr_example_actual", time.Now().UTC(), os.Environ())
		o := accounts.Observation{Revision: e.Revision, Context: e.Context, At: time.Now().UTC(), Auth: "reported_present", Plan: "pro"}
		e.Last, e.Attempt = &o, &o
		f.Entries = append(f.Entries, e)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return dir, e
}

const codexLauncherReply = `{"rateLimits":{"limitId":"codex","primary":{"usedPercent":12,"windowDurationMins":300,"resetsAt":1922288400}}}`

func codexPrograms(t *testing.T, dir, id string) (checked, read string) {
	t.Helper()
	check := func(_ context.Context, cli string, _, _ []string, _ string) ([]byte, error) {
		checked = cli
		return nil, errors.New("fixture")
	}
	_ = accountCheck(context.Background(), dir, id, "thr_example_actual", check, time.Now().UTC())
	quota := func(_ context.Context, _, cli string, _ []string, _ string) ([]byte, error) {
		read = cli
		return []byte(codexLauncherReply), nil
	}
	if _, err := accountQuotaRefresh(context.Background(), dir, id, nil, quota, os.Environ(), time.Now); err != nil {
		t.Fatalf("quota read: %v", err)
	}
	return checked, read
}

func TestCodexRemovedReleaseFollowsTheCurrentOne(t *testing.T) {
	c := newCodexInstall(t, t.TempDir())
	recorded := c.update(t, "0.163.0", "#!/bin/sh\n")
	dir, e := c.selection(t, recorded)
	before, err := accountQuotaCapture(dir, e.ID, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	current := c.update(t, "0.177.4", "#!/bin/sh\nexit 0\n")
	if checked, read := codexPrograms(t, dir, e.ID); checked != recorded || read != recorded {
		t.Fatalf("an installed release was not kept: checked %q, read %q", checked, read)
	}
	c.remove(t, "0.163.0")
	after, err := accountQuotaCapture(dir, e.ID, os.Environ())
	if err != nil || after.Bound != before.Bound || after.Entry.CLI != recorded {
		t.Fatalf("removed release not followed: %v", err)
	}
	if before.same(after) || accountUsageStamp(before) == accountUsageStamp(after) {
		t.Fatal("an updated build kept the earlier stamp")
	}
	if view := accounts.ReadView(dir, time.Now().UTC()); view.Cards[0].ProgramMissing {
		t.Fatalf("card after the update: %+v", view.Cards[0].Status)
	}
	if checked, read := codexPrograms(t, dir, e.ID); checked != current || read != current {
		t.Fatalf("checked %q and read %q, want %q", checked, read, current)
	}
	f, err := accounts.Load(dir)
	if err != nil || f.Entries[0].CLI != recorded || f.Entries[0].Revision != e.Revision {
		t.Fatalf("the selection was rewritten: %v", err)
	}
}

func TestCodexReadIsNotPublishedWhenTheReleaseChangesUnderIt(t *testing.T) {
	c := newCodexInstall(t, t.TempDir())
	c.update(t, "0.173.0", "#!/bin/sh\n")
	dir, e := c.selection(t, c.launcher)
	first, ran := c.program("0.173.0"), ""
	run := func(_ context.Context, _, cli string, _ []string, _ string) ([]byte, error) {
		ran = cli
		c.update(t, "0.177.4", "#!/bin/sh\nexit 0\n")
		return []byte(codexLauncherReply), nil
	}
	if _, err := accountQuotaRefresh(context.Background(), dir, e.ID, nil, run, os.Environ(), time.Now); !errors.Is(err, accounts.ErrChanged) {
		t.Fatalf("a read across an update was published: %v", err)
	}
	if ran != first {
		t.Fatalf("read %q, want %q", ran, first)
	}
}

func TestSignInCheckUsesOneProgram(t *testing.T) {
	codex := newCodexInstall(t, t.TempDir())
	claude := newClaudeInstall(t)
	for _, tc := range []struct {
		name    string
		first   string
		update  func()
		catalog func() (string, accounts.Entry)
	}{
		{"codex", codex.update(t, "0.173.0", "#!/bin/sh\n"), func() { codex.update(t, "0.177.4", "#!/bin/sh\nexit 0\n") }, func() (string, accounts.Entry) { return codex.selection(t, codex.launcher) }},
		{"claude", claude.update(t, "2.1.334", "#!/bin/sh\n"), func() { claude.update(t, "2.1.341", "#!/bin/sh\nexit 0\n") }, func() (string, accounts.Entry) { return claude.selection(t, claude.launcher) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, e := tc.catalog()
			var ran []string
			run := func(_ context.Context, cli string, args, _ []string, _ string) ([]byte, error) {
				ran = append(ran, cli)
				if args[0] != "--version" {
					return nil, errors.New("fixture")
				}
				tc.update()
				if tc.name == "codex" {
					return []byte("codex-cli 0.173.0\n"), nil
				}
				return []byte("2.1.334 (Claude Code)\n"), nil
			}
			if err := accountCheck(context.Background(), dir, e.ID, "thr_example_actual", run, time.Now().UTC()); !errors.Is(err, accounts.ErrChanged) {
				t.Fatalf("a check across an update was saved: %v", err)
			}
			if len(ran) < 2 {
				t.Fatalf("ran %q", ran)
			}
			for _, cli := range ran {
				if cli != tc.first {
					t.Fatalf("ran %q, want only %q", ran, tc.first)
				}
			}
		})
	}
}

func TestAccountsAddKeepsTheStandaloneCodexLauncher(t *testing.T) {
	c := newCodexInstall(t, t.TempDir())
	target := c.update(t, "0.177.4", "#!/bin/sh\n")
	straight := filepath.Join(c.root, "own-bin", "codex")
	if err := os.MkdirAll(filepath.Dir(straight), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, straight); err != nil {
		t.Fatal(err)
	}
	packaged := filepath.Join(c.root, "npm", "lib", "codex.js")
	linked := filepath.Join(c.root, "npm", "bin", "codex")
	for _, d := range []string{filepath.Dir(packaged), filepath.Dir(linked)} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	testexec.Script(t, packaged, "#!/bin/sh\n")
	if err := os.Symlink(packaged, linked); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ provider, cli, want string }{{"codex", c.launcher, c.launcher}, {"codex", target, target}, {"codex", linked, packaged}, {"codex", straight, target}, {"claude-code", c.launcher, target}} {
		dir := filepath.Join(t.TempDir(), "accounts")
		var out, errs bytes.Buffer
		code := accountsCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, []string{"add", "--directory", dir, "--provider", tc.provider, "--label", "Example", "--cli", tc.cli, "--workdir", c.root}, nil)
		if code != exitOK {
			t.Fatalf("add %s %s: %d %s", tc.provider, tc.cli, code, errs.String())
		}
		f, err := accounts.Load(dir)
		if err != nil || len(f.Entries) != 1 || f.Entries[0].CLI != tc.want {
			t.Fatalf("add %s %s recorded %+v %v", tc.provider, tc.cli, f.Entries, err)
		}
		made, err := accountConnectTemplate(accounts.File{}, accountConnectOptions{provider: tc.provider, cli: tc.cli, workdir: c.root})
		if err != nil || made.CLI != tc.want {
			t.Fatalf("connect %s %s used %q %v", tc.provider, tc.cli, made.CLI, err)
		}
	}
}

func TestStudioUseCurrentCodexRepointsOnlyTheProgram(t *testing.T) {
	w, acctDir, _, handle, _, _, _ := setupStudioAccountCLIFixture(t, true, true)
	c := newCodexInstall(t, filepath.Dir(acctDir))
	c.update(t, "0.173.0", "#!/bin/sh\n")
	signatures := studioSignedClaude(t, false)
	w.h.changes.quotaEnv = []string{"HOME=" + c.home, "PATH=" + filepath.Join(c.root, "empty")}
	var checks atomic.Int64
	w.h.changes.checkRun = func(context.Context, string, []string, []string, string) ([]byte, error) {
		checks.Add(1)
		return nil, errors.New("example")
	}
	gone := filepath.Join(c.root, "opt", "codex", "codex")
	var before accounts.Entry
	if err := accounts.Update(acctDir, func(f *accounts.File) error {
		for i := range f.Entries {
			if f.Handle(f.Entries[i].ID) == handle {
				f.Entries[i].CLI = gone
				before = f.Entries[i]
			}
		}
		return nil
	}); err != nil || before.Provider != "codex" {
		t.Fatalf("fixture: %+v %v", before, err)
	}
	offers := studioLauncherOffers(context.Background(), w.h.changes.quotaEnv)
	if offers["codex"] != (dockLauncher{version: "0.173.0", supported: true}) || offers["claude-code"] != (dockLauncher{}) {
		t.Fatalf("offers = %+v", offers)
	}
	var info studioInfo
	if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); json.Unmarshal(rec.Body.Bytes(), &info) != nil {
		t.Fatal(rec.Body)
	}
	body := fmt.Sprintf(`{"action":"use_current_program","account":%q}`, handle)
	stale := studioPost(t, w, studioAccountsPrefix+"prepare", body, info.Form)
	if stale.Preview == nil {
		t.Fatalf("prepare: %+v", stale.Result)
	}
	c.update(t, "0.177.4", "#!/bin/sh\nexit 0\n")
	if got := studioPost(t, w, studioAccountsPrefix+"confirm", `{"action":"use_current_program"}`, stale.Preview.Form); got.Result == nil || got.Result.Outcome != "review_again" || !strings.HasPrefix(got.Result.Text, "Codex changed") {
		t.Fatalf("confirm after an update: %+v", got.Result)
	}
	stale = studioPost(t, w, studioAccountsPrefix+"prepare", body, info.Form)
	if stale.Preview == nil {
		t.Fatalf("prepare: %+v", stale.Result)
	}
	if err := os.Remove(c.program("0.177.4")); err != nil {
		t.Fatal(err)
	}
	c.update(t, "0.177.4", "#!/bin/sh\nexit 1\n")
	if got := studioPost(t, w, studioAccountsPrefix+"confirm", `{"action":"use_current_program"}`, stale.Preview.Form); got.Result == nil || got.Result.Outcome != "review_again" || checks.Load() != 0 {
		t.Fatalf("confirm after the program was replaced: %+v", got.Result)
	}
	if f, _ := accounts.Load(acctDir); accounts.Find(&f, before.ID).CLI != gone {
		t.Fatal("a refused confirm changed the selection")
	}
	prep := studioPost(t, w, studioAccountsPrefix+"prepare", body, info.Form)
	raw, _ := json.Marshal(prep)
	for _, shown := range []string{"~/.codex/packages/standalone/releases/0.177.4-aarch64-apple-darwin/bin/codex", "~/.local/bin/codex"} {
		if !strings.Contains(string(raw), shown) {
			t.Fatalf("preview does not show %s: %s", shown, raw)
		}
	}
	if prep.Preview == nil || !strings.HasPrefix(prep.Preview.Title, "Use current Codex for ") || prep.Preview.Confirm != "Use current Codex" || !strings.Contains(string(raw), "now 0.177.4") || !strings.Contains(string(raw), "does not check its signature") {
		t.Fatalf("prepare: %s", raw)
	}
	for _, unwanted := range []string{c.root, "Claude", "Anthropic"} {
		if strings.Contains(string(raw), unwanted) {
			t.Fatalf("preview has %q: %s", unwanted, raw)
		}
	}
	conf := studioPost(t, w, studioAccountsPrefix+"confirm", `{"action":"use_current_program"}`, prep.Preview.Form)
	if conf.Result == nil || conf.Result.Outcome != "done" || !strings.Contains(conf.Result.Text, "Codex launcher (0.177.4)") {
		t.Fatalf("confirm: %+v", conf.Result)
	}
	f, _ := accounts.Load(acctDir)
	after := accounts.Find(&f, before.ID)
	if after.CLI != c.launcher || after.Label != before.Label || after.Mode != before.Mode || after.Directory != before.Directory || after.Workdir != before.Workdir || after.Revision == before.Revision {
		t.Fatalf("after = %+v", after)
	}
	if checks.Load() != 1 || signatures.Load() != 0 {
		t.Fatalf("sign-in checks = %d, signature checks = %d", checks.Load(), signatures.Load())
	}
	if same := studioPost(t, w, studioAccountsPrefix+"prepare", body, info.Form); same.Result == nil || same.Result.Outcome != "unchanged" {
		t.Fatalf("second prepare: %+v", same)
	}
}

func TestCodexFollowsAHomebrewUpgrade(t *testing.T) {
	c := newCodexInstall(t, t.TempDir())
	prefix := filepath.Join(c.root, "homebrew")
	useCodexHomebrew(t, prefix)
	link, recorded := c.brew(t, prefix, "0.173.0", "#!/bin/sh\n")
	for _, cli := range []string{link, recorded} {
		made, err := accountConnectTemplate(accounts.File{}, accountConnectOptions{provider: "codex", cli: cli, workdir: c.root})
		if err != nil || made.CLI != cli {
			t.Fatalf("%s recorded as %q %v", cli, made.CLI, err)
		}
	}
	dir, e := c.selection(t, recorded)
	before, err := accountQuotaCapture(dir, e.ID, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	_, current := c.brew(t, prefix, "0.180.0", "#!/bin/sh\nexit 0\n")
	if checked, read := codexPrograms(t, dir, e.ID); checked != recorded || read != recorded {
		t.Fatalf("an installed version was not kept: checked %q, read %q", checked, read)
	}
	if err := os.RemoveAll(filepath.Dir(filepath.Dir(recorded))); err != nil {
		t.Fatal(err)
	}
	if checked, read := codexPrograms(t, dir, e.ID); checked != current || read != current {
		t.Fatalf("checked %q and read %q, want %q", checked, read, current)
	}
	after, err := accountQuotaCapture(dir, e.ID, os.Environ())
	if err != nil || after.Bound != before.Bound || after.Entry.CLI != recorded || after.Entry.Revision != e.Revision {
		t.Fatalf("the selection changed: %v", err)
	}
}

func TestStudioOffersTheHomebrewCodex(t *testing.T) {
	w, acctDir, _, handle, _, _, _ := setupStudioAccountCLIFixture(t, true, true)
	c := newCodexInstall(t, filepath.Dir(acctDir))
	prefix := filepath.Join(c.root, "homebrew")
	useCodexHomebrew(t, prefix)
	link, path := c.brew(t, prefix, "0.180.0", "#!/bin/sh\n")
	w.h.changes.quotaEnv = []string{"HOME=" + c.home, "PATH=" + filepath.Join(c.root, "empty")}
	w.h.changes.checkRun = func(context.Context, string, []string, []string, string) ([]byte, error) {
		return nil, errors.New("example")
	}
	if got := studioCodexLauncherOffer(w.h.changes.quotaEnv); got != (dockLauncher{version: "0.180.0", supported: true}) {
		t.Fatalf("offer = %+v", got)
	}
	var info studioInfo
	if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); json.Unmarshal(rec.Body.Bytes(), &info) != nil {
		t.Fatal(rec.Body)
	}
	body := fmt.Sprintf(`{"action":"use_current_program","account":%q}`, handle)
	prep := studioPost(t, w, studioAccountsPrefix+"prepare", body, info.Form)
	raw, _ := json.Marshal(prep)
	if prep.Preview == nil || !strings.Contains(string(raw), path) || !strings.Contains(string(raw), link) || strings.Contains(string(raw), "tandalone") {
		t.Fatalf("prepare: %s", raw)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	c.brew(t, prefix, "0.180.0", "#!/bin/sh\nexit 1\n")
	if got := studioPost(t, w, studioAccountsPrefix+"confirm", `{"action":"use_current_program"}`, prep.Preview.Form); got.Result == nil || got.Result.Outcome != "review_again" {
		t.Fatalf("confirm after the program was replaced: %+v", got.Result)
	}
	prep = studioPost(t, w, studioAccountsPrefix+"prepare", body, info.Form)
	if prep.Preview == nil {
		t.Fatalf("prepare: %+v", prep.Result)
	}
	if got := studioPost(t, w, studioAccountsPrefix+"confirm", `{"action":"use_current_program"}`, prep.Preview.Form); got.Result == nil || got.Result.Outcome != "done" {
		t.Fatalf("confirm: %+v", got.Result)
	}
	f, _ := accounts.Load(acctDir)
	for _, e := range f.Entries {
		if f.Handle(e.ID) == handle && e.CLI != link {
			t.Fatalf("recorded %q", e.CLI)
		}
	}
}

func TestStudioUseCurrentCodexNeedsTheStandaloneLauncher(t *testing.T) {
	useCodexHomebrew(t)
	w, _, _, handle, _, _, _ := setupStudioAccountCLIFixture(t, true, true)
	w.h.changes.quotaEnv = []string{"HOME=" + t.TempDir()}
	var info studioInfo
	if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); json.Unmarshal(rec.Body.Bytes(), &info) != nil {
		t.Fatal(rec.Body)
	}
	got := studioPost(t, w, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"use_current_program","account":%q}`, handle), info.Form)
	if got.Preview != nil || got.Result == nil || got.Result.Outcome != "refused" || !strings.Contains(got.Result.Text, "accounts update --cli") {
		t.Fatalf("offered without a launcher: %+v", got)
	}
	for _, c := range []struct {
		launcher    dockLauncher
		action, fix string
	}{
		{dockLauncher{version: "0.177.4", supported: true}, studioActionAccountUseLauncher, ""},
		{dockLauncher{}, "", "accounts update --cli"},
	} {
		action, fix := studioFixFor("off", "program_missing", accounts.Status{}, studioFixContext{provider: "codex", launcherVersion: c.launcher.version, launcherSupported: c.launcher.supported})
		if action != c.action || !strings.Contains(fix, c.fix) {
			t.Fatalf("%+v offers %q %q", c.launcher, action, fix)
		}
	}
}
