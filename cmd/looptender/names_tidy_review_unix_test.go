//go:build unix

package main

import (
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
	namesNoRecords(t, inside)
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
		if r, ok := namesRowByDir(t, false, d); !ok || r.Proposed != "" || !strings.Contains(r.Blocked, "Another listed loop would get the same name") {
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
	r, ok := namesRowByDir(t, false, second)
	if !ok {
		t.Fatal("the second coordinator of a long project is not listed")
	}
	if r.Proposed == coordname.Name(full, provider, 1) || (r.Proposed == "" && r.Blocked == "") {
		t.Fatalf("a clipped project's name offered again: %+v", r)
	}
}

func TestUndoNamesTheExactRenameAndReportsTheNameItShows(t *testing.T) {
	f := newNamesFixture(t)
	namesProvider(t, f)
	dir := f.addNamedLoopIn(t, "coord", "example-coordinator", "example-app")
	row, _ := namesRowByDir(t, false, dir)
	first, _, err := nameTidyRename("", row.Key, row.Current, row.Proposed, awayT0)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := nameTidyUndo("", row.Key, first.RenameID); err != nil {
		t.Fatal(err)
	}
	if err := state.SaveDisplayName(dir, "Example manual coordinator", state.DisplayNameSet, awayT0.Add(time.Minute)); err != nil {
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
	row, _ := namesRowByDir(t, false, dir)
	stubMessagesChain(t, true)
	if code, _, errs := f.cmd("names", "rename", row.Key, "--from", row.Current, "--to", row.Proposed); code == exitOK || !strings.Contains(errs, "a person's action") {
		t.Fatalf("rename under an agent = %d %s", code, errs)
	}
	namesNoRecords(t, dir)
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
