package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/accountuse"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

func TestAccountsUsePlacesUnrecordedBBThreadsOnTheDefaultLogin(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	accountsDir, regDir := isolateAccountUseTestUserDir(t, root)
	t.Setenv("BB_THREAD_ID", "")
	now := time.Now().UTC().Truncate(time.Second)
	fakeCLI := filepath.Join(root, "never-exec-claude")
	workdir := filepath.Join(root, "workdir")
	otherDir := filepath.Join(root, "claude-other")
	for _, d := range []string{workdir, otherDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	var def, other accounts.Entry
	if err := accounts.Update(accountsDir, func(f *accounts.File) error {
		def = accounts.NewEntry(*f, accounts.Entry{Label: "Default", Provider: "claude-code", Mode: "inherited", CLI: fakeCLI, Workdir: workdir}, "", now.Add(-time.Hour), nil)
		other = accounts.NewEntry(*f, accounts.Entry{Label: "Other", Provider: "claude-code", Mode: "explicit_directory", CLI: fakeCLI, Directory: otherDir, Workdir: workdir}, "", now.Add(-time.Hour), nil)
		f.Entries = append(f.Entries, def, other)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, l := range []struct{ name, account string }{{"loop-bare", ""}, {"loop-stated", other.ID}} {
		cfgPath, stateDir := writeTestLoopConfig(t, filepath.Join(root, "loops", l.name), l.name, l.account)
		if _, err := registry.Add(regDir, l.name, cfgPath, stateDir); err != nil {
			t.Fatal(err)
		}
	}

	var asked []bbThreadRef
	read := now.Add(-time.Minute)
	prev := bbLoginSettings
	bbLoginSettings = func(refs []bbThreadRef, _ time.Time, _ bool) map[string]accountuse.BBSettings {
		asked = append(asked, refs...)
		return map[string]accountuse.BBSettings{"thr_example_loop-bare": {At: read, Readable: true, Folder: workdir}}
	}
	t.Cleanup(func() { bbLoginSettings = prev })

	rep := collectAccountUse(accountsDir, regDir, nil, now)
	if len(asked) != 1 || asked[0].Thread != "thr_example_loop-bare" || asked[0].CLI != "bb" {
		t.Fatalf("asked BB about %+v", asked)
	}
	placed := map[string]accountuse.LoopUse{}
	for _, a := range rep.Accounts {
		for _, l := range a.Loops {
			placed[a.Label+"/"+l.Loop] = l
		}
	}
	got, ok := placed["Default/loop-bare"]
	if !ok || got.ObservedSource != accountuse.SourceBBEnvironment {
		t.Fatalf("loop-bare not on the default login: %+v", rep.Accounts)
	}
	if _, ok := placed["Other/loop-stated"]; !ok {
		t.Fatalf("stated loop moved: %+v", rep.Accounts)
	}
	cfg, err := config.Load(filepath.Join(root, "loops", "loop-bare", "looptender.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	asked = nil
	if share := statusAccountShareFrom(cfg, state.File{}, accountsDir, regDir, nil, now); share != nil || len(asked) != 0 {
		t.Fatalf("status asked BB about %+v (share %+v)", asked, share)
	}
	var text strings.Builder
	writeAccountUseText(&text, rep)
	if !strings.Contains(text.String(), "loop-bare (observed 1 min ago, from BB's settings)") {
		t.Fatalf("text output:\n%s", text.String())
	}
}

func TestDockAsksBBOnlyWhenAllowedAndNeverWaits(t *testing.T) {
	now := time.Date(2030, 6, 10, 12, 0, 0, 0, time.UTC)
	catalog := &accounts.File{Entries: []accounts.Entry{{ID: "acct-codex", Label: "Codex Default", Provider: "codex", Mode: "inherited"}}}
	entry := func(thread string, observed *observedAccount) dockChainEntry {
		return dockChainEntry{Current: true, ObservedAccount: observed, acct: dockAccountFacts{provider: "codex", selection: "bb_thread", bb: bbThreadRef{CLI: "bb", Thread: thread}}}
	}
	r := dockReport{Loops: []dockLoop{
		{Name: "loop-codex", Chain: dockChain{Entries: []dockChainEntry{entry("thr_example_codex", nil)}}},
		{Name: "loop-stale", Chain: dockChain{Entries: []dockChainEntry{entry("thr_example_stale", &observedAccount{State: observedUnknown, Reason: "stale"})}}},
	}}
	folder := t.TempDir()
	var asked []bbThreadRef
	waited := false
	prev := bbLoginSettings
	bbLoginSettings = func(refs []bbThreadRef, _ time.Time, wait bool) map[string]accountuse.BBSettings {
		asked, waited = append(asked, refs...), wait
		return map[string]accountuse.BBSettings{"thr_example_codex": {At: now.Add(-time.Minute), Readable: true, Folder: folder}}
	}
	t.Cleanup(func() { bbLoginSettings = prev })
	if uses := buildDockAccountUse(r, catalog, nil, nil, nil, nil, false, now); len(asked) != 0 || len(uses) != 1 || len(uses[0].Loops) != 0 {
		t.Fatalf("a reader that may not ask BB asked %+v: %+v", asked, uses)
	}
	if d := (dockReader{}); d.askBB {
		t.Fatal("a dock reader asks BB by default")
	}
	uses := buildDockAccountUse(r, catalog, nil, nil, nil, nil, true, now)
	if len(asked) != 2 || waited {
		t.Fatalf("asked %+v, waited %t", asked, waited)
	}
	if len(uses) != 1 || len(uses[0].Loops) != 1 || uses[0].Loops[0].Loop != "loop-codex" || uses[0].Loops[0].ObservedSource != accountuse.SourceBBEnvironment {
		t.Fatalf("uses = %+v", uses)
	}
}

type countingProbe struct {
	folder           string
	machine, threads int
	fail             map[string]bool
	names            map[string][]string
}

func (p *countingProbe) Machine(context.Context) error { p.machine++; return nil }
func (p *countingProbe) Thread(_ context.Context, thread string) ([]string, error) {
	p.threads++
	if p.fail[thread] {
		return nil, errors.New("example failure")
	}
	return p.names[thread], nil
}

func (p *countingProbe) ThreadFolder(thread string) string {
	if p.fail[thread] {
		return ""
	}
	return p.folder
}

func TestBBSettingsCacheWaitsOnlyWhenAsked(t *testing.T) {
	probe := &countingProbe{fail: map[string]bool{"thr_example_b": true}, names: map[string][]string{"thr_example_c": {"CODEX_HOME"}}}
	prevProbe, prevState := newBBSettingsProbe, bbSettingsState.snap
	newBBSettingsProbe = func(string) bbSettingsProbe { return probe }
	bbSettingsState.snap = nil
	t.Cleanup(func() { newBBSettingsProbe, bbSettingsState.snap = prevProbe, prevState })
	t0 := time.Date(2030, 6, 10, 12, 0, 0, 0, time.UTC)
	refs := []bbThreadRef{{CLI: "bb", Thread: "thr_example_a"}, {CLI: "bb", Thread: "thr_example_b"}, {CLI: "bb", Thread: "thr_example_c"}}

	got := bbLoginSettingsFromBB(refs, t0, true)
	if !got["thr_example_a"].Readable || got["thr_example_b"].Readable || !got["thr_example_c"].Readable || len(got["thr_example_c"].Names) != 1 || !got["thr_example_a"].At.Equal(t0) || probe.machine != 1 || probe.threads != 3 {
		t.Fatalf("first read %+v, probe %+v", got, probe)
	}
	if got := bbLoginSettingsFromBB(refs, t0.Add(time.Minute), true); !got["thr_example_a"].Readable || probe.machine != 1 {
		t.Fatalf("cached read %+v, probe %+v", got, probe)
	}
	got = bbLoginSettingsFromBB(refs, t0.Add(150*time.Second), false)
	if !got["thr_example_a"].Readable || !got["thr_example_a"].At.Equal(t0) {
		t.Fatalf("a read that does not wait returns the last reading, got %+v", got)
	}
	waitForBBSettingsRead(t, t0.Add(150*time.Second))
	if probe.machine != 2 {
		t.Fatalf("probe %+v", probe)
	}
	got = bbLoginSettingsFromBB(refs, t0.Add(10*time.Minute), false)
	if got["thr_example_a"].Readable {
		t.Fatalf("a reading older than three minutes was used: %+v", got)
	}
	waitForBBSettingsRead(t, t0.Add(10*time.Minute))
	got = bbLoginSettingsFromBB([]bbThreadRef{{CLI: "bb", Thread: "thr_example_new"}}, t0.Add(10*time.Minute), false)
	if bs, ok := got["thr_example_new"]; !ok || bs.Readable {
		t.Fatalf("a thread not read yet must be unverified: %+v", got)
	}
	waitForBBSettingsRead(t, t0.Add(10*time.Minute))
}

func waitForBBSettingsRead(t *testing.T, at time.Time) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		bbSettingsState.Lock()
		done := !bbSettingsState.running && bbSettingsState.snap != nil && bbSettingsState.snap.at.Equal(at)
		bbSettingsState.Unlock()
		if done {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the background read did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestBBProjectSettingsThatChooseALoginAreFound(t *testing.T) {
	ClaudeManaged := accounts.ClaudeManagedSettings
	accounts.ClaudeManagedSettings = func() []string { return nil }
	t.Cleanup(func() { accounts.ClaudeManagedSettings = ClaudeManaged })
	write := func(dir, name, body string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	plain := t.TempDir()
	write(plain, ".claude/settings.json", `{"model":"example"}`)
	write(plain, ".codex/config.toml", "model = \"example\"\n")
	claude := t.TempDir()
	write(claude, ".claude/settings.local.json", `{"apiKeyHelper":"/example/helper"}`)
	parent := t.TempDir()
	write(parent, ".codex/config.toml", "model_provider = \"example\"\n")
	child := filepath.Join(parent, "worktree")
	if err := os.MkdirAll(child, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, provider, folder string
		found                  bool
	}{
		{"plain Claude project", "claude-code", plain, false},
		{"plain Codex project", "codex", plain, false},
		{"a Claude key helper in the project", "claude-code", claude, true},
		{"a Codex provider in a folder above", "codex", child, true},
		{"no folder", "claude-code", "", true},
	} {
		got := bbProjectLoginSetting(c.provider, accountuse.BBSettings{Readable: true, Folder: c.folder})
		if (got != "") != c.found {
			t.Errorf("%s: %q", c.name, got)
		}
	}
}
