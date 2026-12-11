package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/accountuse"
	"github.com/looptender/looptender/internal/registry"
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
	bbDefaultLogins = func(refs []bbThreadRef, _ time.Time) map[string]time.Time {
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
	var text strings.Builder
	writeAccountUseText(&text, rep)
	if !strings.Contains(text.String(), "loop-bare (observed 1 min ago, from BB's settings)") {
		t.Fatalf("text output:\n%s", text.String())
	}
}
