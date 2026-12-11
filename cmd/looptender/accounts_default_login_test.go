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
	prev := bbDefaultLogins
	bbDefaultLogins = func(refs []bbThreadRef, _ time.Time, _ bool) map[string]time.Time {
		asked = append(asked, refs...)
		return map[string]time.Time{"thr_example_loop-bare": read}
	}
	t.Cleanup(func() { bbDefaultLogins = prev })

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
	var asked []bbThreadRef
	waited := false
	prev := bbDefaultLogins
	bbDefaultLogins = func(refs []bbThreadRef, _ time.Time, wait bool) map[string]time.Time {
		asked, waited = append(asked, refs...), wait
		return map[string]time.Time{"thr_example_codex": now.Add(-time.Minute)}
	}
	t.Cleanup(func() { bbDefaultLogins = prev })
	if uses := buildDockAccountUse(r, catalog, nil, nil, nil, nil, false, now); len(asked) != 0 || len(uses) != 1 || len(uses[0].Loops) != 0 {
		t.Fatalf("a reader that may not ask BB asked %+v: %+v", asked, uses)
	}
	if d := (dockReader{}); d.askBB {
		t.Fatal("a dock reader asks BB by default")
	}
	uses := buildDockAccountUse(r, catalog, nil, nil, nil, nil, true, now)
	if len(asked) != 1 || asked[0].Thread != "thr_example_codex" || waited {
		t.Fatalf("asked %+v, waited %t", asked, waited)
	}
	if len(uses) != 1 || len(uses[0].Loops) != 1 || uses[0].Loops[0].Loop != "loop-codex" || uses[0].Loops[0].ObservedSource != accountuse.SourceBBEnvironment {
		t.Fatalf("uses = %+v", uses)
	}
}

type countingProbe struct {
	machine, threads int
	fail             map[string]bool
}

func (p *countingProbe) Machine(context.Context) error { p.machine++; return nil }
func (p *countingProbe) Thread(_ context.Context, thread string) error {
	p.threads++
	if p.fail[thread] {
		return errors.New("example failure")
	}
	return nil
}

func TestDefaultLoginCacheWaitsOnlyWhenAsked(t *testing.T) {
	probe := &countingProbe{fail: map[string]bool{"thr_example_b": true}}
	prevProbe, prevState := newDefaultLoginProbe, defaultLoginState.snap
	newDefaultLoginProbe = func(string) defaultLoginProbe { return probe }
	defaultLoginState.snap = nil
	t.Cleanup(func() { newDefaultLoginProbe, defaultLoginState.snap = prevProbe, prevState })
	t0 := time.Date(2030, 6, 10, 12, 0, 0, 0, time.UTC)
	refs := []bbThreadRef{{CLI: "bb", Thread: "thr_example_a"}, {CLI: "bb", Thread: "thr_example_b"}}

	got := defaultLoginsFromBB(refs, t0, true)
	if len(got) != 1 || !got["thr_example_a"].Equal(t0) || probe.machine != 1 || probe.threads != 2 {
		t.Fatalf("first read %v, probe %+v", got, probe)
	}
	if got := defaultLoginsFromBB(refs, t0.Add(time.Minute), true); len(got) != 1 || probe.machine != 1 {
		t.Fatalf("cached read %v, probe %+v", got, probe)
	}
	got = defaultLoginsFromBB(refs, t0.Add(5*time.Minute), false)
	if len(got) != 1 || !got["thr_example_a"].Equal(t0) {
		t.Fatalf("a read that does not wait returns the last reading, got %v", got)
	}
	waitForDefaultLoginRead(t, t0.Add(5*time.Minute))
	if probe.machine != 2 {
		t.Fatalf("probe %+v", probe)
	}
	if got := defaultLoginsFromBB(refs, t0.Add(20*time.Minute), false); len(got) != 0 {
		t.Fatalf("a reading older than ten minutes was used: %v", got)
	}
	waitForDefaultLoginRead(t, t0.Add(20*time.Minute))
}

func waitForDefaultLoginRead(t *testing.T, at time.Time) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		defaultLoginState.Lock()
		done := !defaultLoginState.running && defaultLoginState.snap != nil && defaultLoginState.snap.at.Equal(at)
		defaultLoginState.Unlock()
		if done {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the background read did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
