//go:build unix

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/coordname"
	"github.com/looptender/looptender/internal/state"
)

func namesRowByDir(t *testing.T, archived bool, stateDir string) (nameTidyRow, bool) {
	t.Helper()
	for _, r := range namesRows(t, archived).Rows {
		if r.stateDir == stateDir {
			return r, true
		}
	}
	return nameTidyRow{}, false
}

func namesNoRecords(t *testing.T, dir string) {
	t.Helper()
	for _, name := range []string{state.DisplayNameName, state.DisplayNamePreviousName, state.DisplayNameLockName} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("%s was written in %s: %v", name, dir, err)
		}
	}
}

func namesUnchanged(t *testing.T, dir, name string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(dir, state.DisplayNamePreviousName)); !os.IsNotExist(err) {
		t.Fatalf("an undo record was written in %s: %v", dir, err)
	}
	if dn, err := state.LoadDisplayName(dir); err != nil || dn == nil || dn.Name != name {
		t.Fatalf("the name in %s changed to %+v %v", dir, dn, err)
	}
}

func namesRedirect(t *testing.T, dir, target string) func() {
	t.Helper()
	if err := os.Rename(dir, dir+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, dir); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := os.Remove(dir); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(dir+".real", dir); err != nil {
			t.Fatal(err)
		}
	}
}

func TestARenameOrUndoNeverWritesThroughARedirectedStateFolder(t *testing.T) {
	f := newNamesFixture(t)
	namesProvider(t, f)
	dir := f.addNamedLoopIn(t, "coord", "example-coordinator", "example-app")
	namesOld(t, dir, "Example App", 1)
	checkout := filepath.Join(t.TempDir(), "example-checkout")
	target := filepath.Join(checkout, "state")
	if err := os.MkdirAll(filepath.Join(checkout, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	row, ok := namesRowByDir(t, false, dir)
	if !ok || row.Proposed == "" {
		t.Fatalf("row %+v", row)
	}
	restore := namesRedirect(t, dir, target)
	if _, ok := namesRowByDir(t, false, dir); ok {
		t.Fatal("a loop whose state folder is a link is offered")
	}
	if _, _, err := nameTidyRename("", row.Key, row.Current, row.Proposed, awayT0); err == nil {
		t.Fatal("a rename went through a link put in place after the list was shown")
	}
	namesNoRecords(t, target)
	restore()
	renamed, _, err := nameTidyRename("", row.Key, row.Current, row.Proposed, awayT0)
	if err != nil {
		t.Fatal(err)
	}
	restore = namesRedirect(t, dir, target)
	if _, _, err := nameTidyUndo("", row.Key, renamed.RenameID); err == nil {
		t.Fatal("an undo went through a link put in place after the rename")
	}
	namesNoRecords(t, target)
	restore()
	if dn, _ := state.LoadDisplayName(dir); dn == nil || dn.Name != row.Proposed {
		t.Fatalf("the pinned folder lost its rename: %+v", dn)
	}
	inside := f.addNamedLoopIn(t, "inside", "example-docs-coordinator", "example-docs")
	namesOld(t, inside, "Example Docs", 1)
	before, ok := namesRowByDir(t, false, inside)
	if !ok || before.Proposed == "" {
		t.Fatalf("row %+v", before)
	}
	if err := os.MkdirAll(filepath.Join(inside, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if after, ok := namesRowByDir(t, false, inside); !ok || after.Blocked != nameTidyBlockedFolder || after.Proposed != "" {
		t.Fatalf("a state folder inside a checkout is offered: %+v %v", after, ok)
	}
	if recs, err := nameTidyOpen(before); err == nil {
		recs.Close()
		t.Fatal("a state folder inside a checkout was opened for writing")
	}
	if _, _, err := nameTidyRename("", before.Key, before.Current, before.Proposed, awayT0); err == nil {
		t.Fatal("a rename wrote into a state folder inside a checkout")
	}
	for _, name := range []string{state.DisplayNamePreviousName} {
		if _, err := os.Lstat(filepath.Join(inside, name)); !os.IsNotExist(err) {
			t.Fatalf("%s was written inside the checkout: %v", name, err)
		}
	}
}

func TestTheUndoCommandCarriesOnlyAKeyAndARenameID(t *testing.T) {
	f := newNamesFixture(t)
	namesProvider(t, f)
	dir := f.addNamedLoopIn(t, "coord", "example-coordinator", "example-app")
	hostile := "-x $(touch pwned) `id` \"q\" 'q' \\ ; | & ${HOME}"
	if err := state.SaveDisplayName(dir, hostile+" · Coordinator (Codex)", state.DisplayNameSet, awayT0); err != nil {
		t.Fatal(err)
	}
	row, ok := namesRowByDir(t, false, dir)
	if !ok || !strings.HasPrefix(row.Proposed, "-x $(touch pwned)") {
		t.Fatalf("row %+v", row)
	}
	code, out, errs := f.cmd("names", "rename", row.Key, "--from", row.Current, "--to", row.Proposed)
	if code != exitOK {
		t.Fatalf("rename = %d %s %s", code, out, errs)
	}
	var undo []string
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "names undo") {
			undo = append(undo, line)
		}
	}
	if len(undo) != 1 || !regexp.MustCompile(`^To undo: looptender names undo l[0-9a-f]{12} --rename r[0-9a-f]{16}$`).MatchString(undo[0]) {
		t.Fatalf("undo lines %q", undo)
	}
}

func TestACoordinatorWithoutAProjectOrNumberIsListedAsBlocked(t *testing.T) {
	f := newNamesFixture(t)
	namesProvider(t, f)
	lead := f.addNamedLoopIn(t, "lead", "example-lead", "example-app")
	if err := state.SaveLoopRole(lead, state.LoopRole{Role: state.RoleCoordinator}, awayT0); err != nil {
		t.Fatal(err)
	}
	named := f.addNamedLoopIn(t, "named", "example-lead-2", "example-web")
	if err := state.SaveLoopRole(named, state.LoopRole{Role: state.RoleCoordinator}, awayT0); err != nil {
		t.Fatal(err)
	}
	if err := state.SaveDisplayName(named, "Example Web · Coordinator (Codex)", state.DisplayNameSet, awayT0); err != nil {
		t.Fatal(err)
	}
	row, ok := namesRowByDir(t, false, lead)
	if !ok || row.Blocked != nameTidyBlockedFacts || row.Proposed != "" {
		t.Fatalf("a coordinator without a project or number: %+v %v", row, ok)
	}
	if r, ok := namesRowByDir(t, false, named); !ok || r.Proposed == "" || r.Blocked != "" {
		t.Fatalf("a coordinator whose name gives its project and number: %+v %v", r, ok)
	}
	code, out, _ := f.cmd("names")
	if code != exitOK || !strings.Contains(out, "Can't propose a name:") || !strings.Contains(out, "example-lead ") {
		t.Fatalf("names = %d %s", code, out)
	}
	if _, _, err := nameTidyRename("", row.Key, row.Current, "Example App · Coordinator (Claude Code)", awayT0); err == nil {
		t.Fatal("a blocked row was renamed")
	}
}

func TestNoTwoLoopsAreOfferedTheSameNameOrOneAlreadyShown(t *testing.T) {
	f := newNamesFixture(t)
	provider := namesProvider(t, f)
	a := f.addNamedLoopIn(t, "a", "example-a", "example-app")
	b := f.addNamedLoopIn(t, "b", "example-b", "example-app")
	for _, d := range []string{a, b} {
		if err := state.SaveDisplayName(d, "Example App · Coordinator (Codex)", state.DisplayNameSet, awayT0); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{a, b} {
		if r, ok := namesRowByDir(t, false, d); !ok || r.Proposed != "" || !strings.Contains(r.Blocked, "already shown for loop") {
			t.Fatalf("a shared proposal: %+v %v", r, ok)
		}
	}
	c := f.addNamedLoopIn(t, "c", "example-c", "example-site")
	if err := state.SaveDisplayName(c, "Example Site · Coordinator 2 (Codex)", state.DisplayNameSet, awayT0); err != nil {
		t.Fatal(err)
	}
	held := f.addNamedLoopIn(t, "held", "example-held", "example-site")
	if err := state.SaveDisplayName(held, coordname.Name("Example Site", provider, 2), state.DisplayNameSet, awayT0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := control.ArchiveLoop(held, "", awayT0, nil); err != nil {
		t.Fatal(err)
	}
	if r, ok := namesRowByDir(t, false, c); !ok || r.Proposed != "" || !strings.Contains(r.Blocked, "already shown for loop example-held") {
		t.Fatalf("a name an archived loop shows: %+v %v", r, ok)
	}
	long := strings.Repeat("x", 80)
	first := f.addNamedLoopIn(t, "long1", "example-long-1", long)
	full := coordname.ProjectFromName(long)
	if err := state.SaveDisplayName(first, coordname.Name(full, provider, 1), state.DisplayNameSet, awayT0); err != nil {
		t.Fatal(err)
	}
	second := f.addNamedLoopIn(t, "long2", "example-long-coordinator", long)
	if err := state.SaveDisplayName(second, coordname.Name(full, "Codex", 1), state.DisplayNameSet, awayT0); err != nil {
		t.Fatal(err)
	}
	if r, ok := namesRowByDir(t, false, second); !ok || r.Proposed != "" || !strings.Contains(r.Blocked, "already shown for loop example-long-1") {
		t.Fatalf("a clipped project's number offered again: %+v %v", r, ok)
	}
	holder := f.addNamedLoopIn(t, "lab1", "example-lab-1", "example-lab")
	namesSetProvider(t, f, "lab1", "codex")
	namesOld(t, holder, "Example Lab", 1)
	enableAwayLoop(t, holder, nil)
	other := f.addNamedLoopIn(t, "lab2", "example-lab-2", "example-lab")
	if err := state.SaveDisplayName(other, "Example Lab · Coordinator (Old)", state.DisplayNameSet, awayT0); err != nil {
		t.Fatal(err)
	}
	if r, ok := namesRowByDir(t, false, holder); ok {
		t.Fatalf("a fitting name on another provider is listed: %+v", r)
	}
	if r, ok := namesRowByDir(t, false, other); !ok || r.Proposed != "" || !strings.Contains(r.Blocked, "number 1 of Example Lab is already shown for loop example-lab-1") {
		t.Fatalf("a number held under another provider: %+v %v", r, ok)
	}
	p := f.addNamedLoopIn(t, "kit1", "example-kit-1", "example-kit")
	q := f.addNamedLoopIn(t, "kit2", "example-kit-2", "example-kit")
	namesSetProvider(t, f, "kit2", "codex")
	for _, d := range []string{p, q} {
		if err := state.SaveLoopRole(d, state.LoopRole{Role: state.RoleCoordinator, Project: "Example Kit", Number: 1}, awayT0); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{p, q} {
		if r, ok := namesRowByDir(t, false, d); !ok || r.Proposed != "" || !strings.Contains(r.Blocked, "Another listed loop would get coordinator number 1 of Example Kit") {
			t.Fatalf("two proposals with one number under different providers: %+v %v", r, ok)
		}
	}
}

func namesSetProvider(t *testing.T, f *awayFixture, folder, provider string) {
	t.Helper()
	path := filepath.Join(f.dir, folder, "keepgoing.yaml")
	b, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(b), "provider: claude-code") {
		t.Fatalf("config %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(b), "provider: claude-code", "provider: "+provider, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestUndoNamesTheExactRenameAndReportsTheNameItShows(t *testing.T) {
	f := newNamesFixture(t)
	namesProvider(t, f)
	dir := f.addNamedLoopIn(t, "coord", "example-coordinator", "example-app")
	namesOld(t, dir, "Example App", 1)
	row, _ := namesRowByDir(t, false, dir)
	first, _, err := nameTidyRename("", row.Key, row.Current, row.Proposed, awayT0)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := nameTidyUndo("", row.Key, first.RenameID); err != nil {
		t.Fatal(err)
	}
	if err := state.SaveDisplayName(dir, "Example App · Coordinator (Manual)", state.DisplayNameSet, awayT0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	row, _ = namesRowByDir(t, false, dir)
	second, _, err := nameTidyRename("", row.Key, row.Current, row.Proposed, awayT0.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := nameTidyUndo("", row.Key, first.RenameID); err == nil {
		t.Fatal("an old rename's undo was accepted after a newer rename")
	}
	if err := state.SaveDisplayName(dir, row.Proposed, state.DisplayNameSet, awayT0.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := nameTidyUndo("", row.Key, second.RenameID); err == nil {
		t.Fatal("an undo was accepted after the name was set again by hand")
	}
	titled := f.addNamedLoopIn(t, "titled", "example-docs-coordinator", "example-docs")
	if err := state.SaveLoopRole(titled, state.LoopRole{Role: state.RoleCoordinator, Project: "Example Docs", Number: 1}, awayT0); err != nil {
		t.Fatal(err)
	}
	if err := state.NoteThreadTitle(titled, "thr_primary", "Example first coordinator", nil, awayT0); err != nil {
		t.Fatal(err)
	}
	if err := state.NoteThreadTitle(titled, "thr_primary", "Example second coordinator", nil, awayT0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	tr, ok := namesRowByDir(t, false, titled)
	if !ok || tr.Current != "Example second coordinator" {
		t.Fatalf("titled row %+v", tr)
	}
	renamed, _, err := nameTidyRename("", tr.Key, tr.Current, tr.Proposed, awayT0.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if after, _ := namesRowByDir(t, false, titled); after.Undo != "Example second coordinator" {
		t.Fatalf("the list says undo shows %q", after.Undo)
	}
	_, shown, err := nameTidyUndo("", tr.Key, renamed.RenameID)
	if err != nil || shown != "Example second coordinator" {
		t.Fatalf("undo reported %q %v", shown, err)
	}
}

func TestRenameAndUndoUseTheProductionPersonCheck(t *testing.T) {
	f := newNamesFixture(t)
	for _, m := range completionMarkers {
		t.Setenv(m, "")
		os.Unsetenv(m)
	}
	for _, goos := range []string{"windows", "plan9", "freebsd"} {
		if namesPersonCheckFor(goos) {
			t.Fatalf("%s accepts a rename it cannot check", goos)
		}
	}
	dir := f.addNamedLoopIn(t, "coord", "example-coordinator", "example-app")
	oldName := namesOld(t, dir, "Example App", 1)
	row, _ := namesRowByDir(t, false, dir)
	stubMessagesChain(t, true)
	if code, _, errs := f.cmd("names", "rename", row.Key, "--from", row.Current, "--to", row.Proposed); code == exitOK || !strings.Contains(errs, "a person's action") {
		t.Fatalf("rename under an agent = %d %s", code, errs)
	}
	namesUnchanged(t, dir, oldName)
	stubMessagesChain(t, false)
	code, out, errs := f.cmd("names", "rename", row.Key, "--from", row.Current, "--to", row.Proposed)
	if code != exitOK {
		t.Fatalf("rename by a person = %d %s %s", code, out, errs)
	}
	id := regexp.MustCompile(`--rename (r[0-9a-f]{16})`).FindStringSubmatch(out)
	if id == nil {
		t.Fatalf("no rename id: %s", out)
	}
	stubMessagesChain(t, true)
	if code, _, errs := f.cmd("names", "undo", row.Key, "--rename", id[1]); code == exitOK || !strings.Contains(errs, "a person's action") {
		t.Fatalf("undo under an agent = %d %s", code, errs)
	}
	stubMessagesChain(t, false)
	if code, out, errs := f.cmd("names", "undo", row.Key, "--rename", id[1]); code != exitOK {
		t.Fatalf("undo by a person = %d %s %s", code, out, errs)
	}
}

func TestACheckoutSwappedInAtTheMomentOfOpenIsNeverWritten(t *testing.T) {
	f := newNamesFixture(t)
	namesProvider(t, f)
	dir := f.addNamedLoopIn(t, "coord", "example-coordinator", "example-app")
	oldName := namesOld(t, dir, "Example App", 1)
	row, ok := namesRowByDir(t, false, dir)
	if !ok || row.Proposed == "" {
		t.Fatalf("row %+v", row)
	}
	loop := filepath.Dir(dir)
	swaps := map[string]func(t *testing.T) (string, func()){
		"the state folder": func(t *testing.T) (string, func()) {
			repo := filepath.Join(t.TempDir(), "example-repo")
			if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o700); err != nil {
				t.Fatal(err)
			}
			namesOld(t, repo, "Example App", 1)
			return dir, namesSwap(t, dir, repo)
		},
		"a parent folder": func(t *testing.T) (string, func()) {
			repo := filepath.Join(t.TempDir(), "example-repo")
			if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o700); err != nil {
				t.Fatal(err)
			}
			inner := filepath.Join(repo, "state")
			if err := os.MkdirAll(inner, 0o700); err != nil {
				t.Fatal(err)
			}
			namesOld(t, inner, "Example App", 1)
			undo := namesSwap(t, loop, repo)
			return dir, undo
		},
	}
	for what, swap := range swaps {
		t.Run(what, func(t *testing.T) {
			var swapped string
			var restore func()
			t.Cleanup(func() { nameTidyBeforeOpen = func(string) {} })
			nameTidyBeforeOpen = func(string) { swapped, restore = swap(t) }
			_, _, err := nameTidyRename("", row.Key, row.Current, row.Proposed, awayT0)
			if err == nil {
				t.Fatal("a rename wrote into a checkout swapped in at the moment of open")
			}
			nameTidyBeforeOpen = func(string) {}
			namesUnchanged(t, swapped, oldName)
			restore()
			namesUnchanged(t, dir, oldName)
		})
	}
	renamed, _, err := nameTidyRename("", row.Key, row.Current, row.Proposed, awayT0)
	if err != nil {
		t.Fatal(err)
	}
	for what, swap := range swaps {
		t.Run("undo with "+what, func(t *testing.T) {
			var swapped string
			var restore func()
			t.Cleanup(func() { nameTidyBeforeOpen = func(string) {} })
			nameTidyBeforeOpen = func(string) { swapped, restore = swap(t) }
			_, _, err := nameTidyUndo("", row.Key, renamed.RenameID)
			if err == nil {
				t.Fatal("an undo wrote into a checkout swapped in at the moment of open")
			}
			nameTidyBeforeOpen = func(string) {}
			namesUnchanged(t, swapped, oldName)
			restore()
			if dn, _ := state.LoadDisplayName(dir); dn == nil || dn.Name != row.Proposed {
				t.Fatalf("the real folder lost its rename: %+v", dn)
			}
		})
	}
}

func namesSwap(t *testing.T, path, with string) func() {
	t.Helper()
	aside := path + ".aside"
	if err := os.Rename(path, aside); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(with, path); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := os.Rename(path, with); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(aside, path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestABlockedRowStillShowsItsUndo(t *testing.T) {
	f := newNamesFixture(t)
	namesProvider(t, f)
	dir := f.addNamedLoopIn(t, "coord", "example-coordinator", "example-app")
	oldName := namesOld(t, dir, "Example App", 2)
	row, ok := namesRowByDir(t, false, dir)
	if !ok || row.Proposed == "" {
		t.Fatalf("row %+v", row)
	}
	renamed, _, err := nameTidyRename("", row.Key, row.Current, row.Proposed, awayT0)
	if err != nil {
		t.Fatal(err)
	}
	holder := f.addNamedLoopIn(t, "other", "example-other-coordinator", "example-app")
	namesSetProvider(t, f, "other", "codex")
	namesOld(t, holder, "Example App", 2)
	enableAwayLoop(t, holder, nil)
	namesSetProvider(t, f, "coord", "codex")
	blocked, ok := namesRowByDir(t, false, dir)
	if !ok || !strings.Contains(blocked.Blocked, "already shown for loop example-other-coordinator") || blocked.Undo != oldName || blocked.RenameID != renamed.RenameID {
		t.Fatalf("a blocked row hides its undo: %+v %v", blocked, ok)
	}
	code, out, errs := f.cmd("names")
	if code != exitOK || !strings.Contains(out, "undo: back to "+oldName) || !strings.Contains(out, "--rename "+renamed.RenameID) {
		t.Fatalf("names = %d %s %s", code, out, errs)
	}
	code, out, errs = f.cmd("names", "--json")
	if code != exitOK || !strings.Contains(out, `"undo":`+strconvQuote(oldName)) || !strings.Contains(out, renamed.RenameID) {
		t.Fatalf("names --json = %d %s %s", code, out, errs)
	}
}

func TestAClippedNumberIsReservedWhicheverSpellingIsShorter(t *testing.T) {
	full := strings.Repeat("X", 80)
	for _, codexFirst := range []bool{true, false} {
		t.Run(fmt.Sprintf("codex first %v", codexFirst), func(t *testing.T) {
			f := newNamesFixture(t)
			namesProvider(t, f)
			add := map[bool]func() string{
				true: func() string {
					d := f.addNamedLoopIn(t, "held", "example-held", "example-wide")
					namesSetProvider(t, f, "held", "codex")
					if err := state.SaveDisplayName(d, coordname.Name(full, "Codex", 1), state.DisplayNameSet, awayT0); err != nil {
						t.Fatal(err)
					}
					return d
				},
				false: func() string {
					d := f.addNamedLoopIn(t, "wide", "example-wide-coordinator", "example-wide")
					if err := state.SaveDisplayName(d, coordname.Name(full, "Antigravity", 1), state.DisplayNameSet, awayT0); err != nil {
						t.Fatal(err)
					}
					return d
				},
			}
			got := map[bool]string{}
			got[codexFirst] = add[codexFirst]()
			got[!codexFirst] = add[!codexFirst]()
			wide := got[false]
			if r, ok := namesRowByDir(t, false, wide); !ok || r.Proposed != "" || !strings.Contains(r.Blocked, "already shown for loop example-held") {
				t.Fatalf("a number held under a longer clipped spelling was offered again: %+v %v", r, ok)
			}
		})
	}
}

func TestAnAutomaticNameIsJudgedByTheTitleShownNow(t *testing.T) {
	f := newNamesFixture(t)
	namesProvider(t, f)
	dir := f.addNamedLoopIn(t, "auto", "example-auto", "example-app")
	if err := state.NoteThreadTitle(dir, "thr_primary", "Example Old · Coordinator (Codex)", nil, awayT0); err != nil {
		t.Fatal(err)
	}
	if err := state.NoteThreadTitle(dir, "thr_primary", "Example New · Coordinator (Codex)", nil, awayT0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	r, ok := namesRowByDir(t, false, dir)
	if !ok || r.Current != "Example New · Coordinator (Codex)" || r.Proposed != "Example New · Coordinator (Claude Code)" {
		t.Fatalf("the automatic name's first title decided the proposal: %+v %v", r, ok)
	}
	if err := state.NoteThreadTitle(dir, "thr_primary", "Example plain title", nil, awayT0.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	r, ok = namesRowByDir(t, false, dir)
	if !ok || r.Proposed != "" || r.Blocked != nameTidyBlockedProject {
		t.Fatalf("a title that no longer gives the project still got a proposal: %+v %v", r, ok)
	}
}
