//go:build unix

package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/coordname"
	"github.com/looptender/looptender/internal/state"
)

func newNamesFixture(t *testing.T) *awayFixture {
	t.Helper()
	tmp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", tmp)
	return newAwayFixture(t, awayT0)
}

func namesProvider(t *testing.T, f *awayFixture) string {
	t.Helper()
	for _, m := range completionMarkers {
		t.Setenv(m, "")
		os.Unsetenv(m)
	}
	old := namesByPerson
	namesByPerson = func() bool { return enrollByPerson() }
	t.Cleanup(func() { namesByPerson = old })
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	_, provider := currentThreadAndProvider(cfg)
	return coordname.ProviderName(provider, "")
}

func namesOld(t *testing.T, dir, project string, n int) string {
	t.Helper()
	name := coordname.Name(project, "Codex", n)
	if err := state.SaveDisplayName(dir, name, state.DisplayNameSet, awayT0); err != nil {
		t.Fatal(err)
	}
	return name
}

func namesRows(t *testing.T, archived bool) nameTidyList {
	t.Helper()
	list, err := nameTidyRows("", archived)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func namesRowFor(list nameTidyList, loop string) (nameTidyRow, bool) {
	for _, r := range list.Rows {
		if r.Loop == loop {
			return r, true
		}
	}
	return nameTidyRow{}, false
}

func TestTheNamesListShowsOnlyCoordinatorsWhoseShownNameWouldChange(t *testing.T) {
	f := newNamesFixture(t)
	provider := namesProvider(t, f)
	bare := f.addNamedLoopIn(t, "bare", "example-coordinator", "example-app")
	chosen := f.addNamedLoopIn(t, "chosen", "example-coordinator-2", "example-app")
	chosenName := namesOld(t, chosen, "Example App", 2)
	tidy := f.addNamedLoopIn(t, "tidy", "example-coordinator-3", "example-app")
	if err := state.SaveDisplayName(tidy, coordname.Name("Example App", provider, 3), state.DisplayNameSet, awayT0); err != nil {
		t.Fatal(err)
	}
	f.addNamedLoopIn(t, "docs", "example-docs", "example-app")
	old := f.addNamedLoopIn(t, "old", "example-old-coordinator", "example-web")
	namesOld(t, old, "Example Web", 1)
	if _, _, err := control.ArchiveLoop(old, "", awayT0, nil); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{bare, chosen, tidy} {
		enableAwayLoop(t, d, nil)
	}
	list := namesRows(t, false)
	if len(list.Rows) != 2 || list.ArchivedLeftOut != 1 {
		t.Fatalf("rows %+v, archived left out %d", list.Rows, list.ArchivedLeftOut)
	}
	b, ok := namesRowFor(list, "example-coordinator")
	if !ok || b.Current != "example-coordinator" || b.Proposed != "" || b.Blocked != nameTidyBlockedProject || b.Chosen || b.Origin != "the loop's ID" || b.Undo != "" {
		t.Fatalf("a coordinator with no confirmed project is offered a folder spelling: %+v", b)
	}
	c, ok := namesRowFor(list, "example-coordinator-2")
	if !ok || c.Current != chosenName || c.Proposed != coordname.Name("Example App", provider, 2) || !c.Chosen || c.Origin != "set at setup or by hand" {
		t.Fatalf("chosen row %+v", c)
	}
	if _, ok := namesRowFor(list, "example-coordinator-3"); ok {
		t.Fatal("a name that already follows the rule is listed")
	}
	if _, ok := namesRowFor(list, "example-docs"); ok {
		t.Fatal("a loop that is not a coordinator is listed")
	}
	all := namesRows(t, true)
	if o, ok := namesRowFor(all, "example-old-coordinator"); !ok || !o.Archived || o.Proposed != coordname.Name("Example Web", provider, 1) || all.ArchivedLeftOut != 0 {
		t.Fatalf("archived row %+v %+v", o, all)
	}
	code, out, errs := f.cmd("names", "--json")
	if code != exitOK {
		t.Fatalf("names --json = %d %s", code, errs)
	}
	var got nameTidyList
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Rows) != 2 {
		t.Fatalf("names --json %s %v", out, err)
	}
	if strings.Contains(out, "\"ticked\"") || strings.Contains(out, "\"selected\"") {
		t.Fatalf("the list carries a pre-ticked choice: %s", out)
	}
}

func namesSnapshot(t *testing.T, stateDir string, dirs ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, d := range dirs {
		err := filepath.WalkDir(d, func(path string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if e.IsDir() {
				out[path] = "dir"
				return nil
			}
			base := filepath.Base(path)
			if filepath.Dir(path) == stateDir && (base == state.DisplayNameName || base == state.DisplayNamePreviousName || base == state.DisplayNameLockName) {
				return nil
			}
			info, err := e.Info()
			if err != nil {
				return err
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			out[path] = info.ModTime().String() + "\x00" + string(b)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func TestARenameFromTheListChangesOnlyTheShownNameAndCanBeUndone(t *testing.T) {
	f := newNamesFixture(t)
	provider := namesProvider(t, f)
	dir := f.addNamedLoopIn(t, "coord", "example-coordinator", "example-app")
	oldName := namesOld(t, dir, "Example App", 1)
	enableAwayLoop(t, dir, nil)
	if code, out, errs := f.cmd("away", "phone-scope", "--scope", "loop:example-coordinator"); code != exitOK {
		t.Fatalf("phone scope = %d %s %s", code, out, errs)
	}
	f.afk(t, "--level", "quiet", "--for", "2h", "--scope", "phone")
	phoneBefore, err := os.ReadFile(filepath.Join(f.awayDir, "phone-scope.json"))
	if err != nil {
		t.Fatal(err)
	}
	inScope := func() bool {
		loops, err := awayLoops("")
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range awayInScope(f.record(t), loops) {
			if l.entry.Loop == "example-coordinator" {
				return true
			}
		}
		return false
	}
	if !inScope() {
		t.Fatal("the absence does not cover the loop before the rename")
	}
	recordBefore := f.record(t)
	cfgDir := filepath.Join(f.dir, "coord")
	before := namesSnapshot(t, dir, dir, cfgDir, f.awayDir, filepath.Join(f.dir, "registry"))
	ctlBefore, err := control.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := coordname.Name("Example App", provider, 1)
	if code, _, errs := f.cmd("names", "rename", "example-coordinator", "--from", "something else", "--to", want); code == exitOK || !strings.Contains(errs, "changed since the list was shown") {
		t.Fatalf("a stale rename = %d %s", code, errs)
	}
	code, out, errs := f.cmd("names", "rename", "example-coordinator", "--from", oldName, "--to", want)
	if code != exitOK || !strings.Contains(out, "nothing was sent to it") {
		t.Fatalf("rename = %d %s %s", code, out, errs)
	}
	undoLine := regexp.MustCompile(`(?m)^To undo: looptender names undo (l[0-9a-f]{12}) --rename (r[0-9a-f]{16})$`).FindStringSubmatch(out)
	if undoLine == nil {
		t.Fatalf("no undo command with only a key and a rename id: %s", out)
	}
	cfg, err := config.Load(filepath.Join(cfgDir, "keepgoing.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if got := namingForConfig(cfg).DisplayName; got != want || cfg.Loop.Name != "example-coordinator" {
		t.Fatalf("shown %q, loop name %q", got, cfg.Loop.Name)
	}
	if after := namesSnapshot(t, dir, dir, cfgDir, f.awayDir, filepath.Join(f.dir, "registry")); !mapsEqual(before, after) {
		t.Fatalf("a rename changed more than the shown name:\nbefore %v\nafter %v", keysOf(before), keysOf(after))
	}
	ctlAfter, err := control.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if ctlAfter.Enabled != ctlBefore.Enabled || ctlAfter.Paused != ctlBefore.Paused || ctlAfter.Stop != ctlBefore.Stop {
		t.Fatalf("control changed: %+v -> %+v", ctlBefore, ctlAfter)
	}
	phoneAfter, err := os.ReadFile(filepath.Join(f.awayDir, "phone-scope.json"))
	if err != nil || !bytes.Equal(phoneBefore, phoneAfter) {
		t.Fatalf("phone scope changed: %v", err)
	}
	if r := f.record(t); r.ID != recordBefore.ID || r.Generation != recordBefore.Generation || !inScope() {
		t.Fatalf("the absence changed or stopped covering the renamed loop: %+v", r)
	}
	p, err := away.LoadPhoneScope(f.awayDir)
	if err != nil || p == nil || len(p.Scope) != 1 || p.Scope[0] != "loop:example-coordinator" {
		t.Fatalf("phone scope %+v %v", p, err)
	}
	if code, out, errs := f.cmd("afk", "--level", "quiet", "--for", "2h", "--scope", "phone"); code != exitOK {
		t.Fatalf("the saved phone scope no longer starts an absence after the rename: %d %s %s", code, out, errs)
	}
	if !inScope() {
		t.Fatal("an absence from the phone scope does not cover the renamed loop")
	}
	row, ok := namesRowFor(namesRows(t, false), "example-coordinator")
	if !ok || row.Proposed != "" || row.Undo != oldName || row.Current != want {
		t.Fatalf("after rename row %+v", row)
	}
	if row.RenameID != undoLine[2] || row.Key != undoLine[1] {
		t.Fatalf("the list's rename %q is not the printed one %q", row.RenameID, undoLine[2])
	}
	if code, _, errs := f.cmd("names", "undo", undoLine[1], "--rename", "r0000000000000000"); code == exitOK || !strings.Contains(errs, "not the loop's latest") {
		t.Fatalf("an undo of another rename = %d %s", code, errs)
	}
	if code, out, errs := f.cmd("names", "undo", undoLine[1], "--rename", undoLine[2]); code != exitOK || !strings.Contains(out, strconvQuote(oldName)+" again") {
		t.Fatalf("undo = %d %s %s", code, out, errs)
	}
	if dn, err := state.LoadDisplayName(dir); err != nil || dn == nil || dn.Name != oldName || dn.Source != state.DisplayNameSet || !dn.At.Equal(awayT0) {
		t.Fatalf("undo did not restore the earlier record %+v %v", dn, err)
	}
	if _, err := os.Lstat(filepath.Join(dir, state.DisplayNamePreviousName)); !os.IsNotExist(err) {
		t.Fatalf("undo left the previous name: %v", err)
	}
	if got := namingForConfig(cfg).DisplayName; got != oldName {
		t.Fatalf("after undo shown %q", got)
	}
	if code, _, errs := f.cmd("names", "undo", undoLine[1], "--rename", undoLine[2]); code == exitOK {
		t.Fatalf("a second undo = %d %s", code, errs)
	}
}

func TestUndoRestoresAChosenNameWithItsSourceAndTime(t *testing.T) {
	f := newNamesFixture(t)
	namesProvider(t, f)
	dir := f.addNamedLoopIn(t, "coord", "example-coordinator", "example-app")
	at := awayT0.Add(-time.Hour)
	if err := state.SaveDisplayName(dir, coordname.Name("Example App", "Codex", 1), state.DisplayNameSet, at); err != nil {
		t.Fatal(err)
	}
	row, ok := namesRowFor(namesRows(t, false), "example-coordinator")
	if !ok || !row.Chosen {
		t.Fatalf("row %+v", row)
	}
	renamed, _, err := nameTidyRename("", row.Key, row.Current, row.Proposed, awayT0)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := nameTidyUndo("", row.Key, renamed.RenameID); err != nil {
		t.Fatal(err)
	}
	dn, err := state.LoadDisplayName(dir)
	if err != nil || dn == nil || dn.Name != coordname.Name("Example App", "Codex", 1) || dn.Source != state.DisplayNameSet || !dn.At.Equal(at) {
		t.Fatalf("restored %+v %v", dn, err)
	}
}

func TestARenameFromAnAgentSessionIsRefused(t *testing.T) {
	f := newNamesFixture(t)
	namesProvider(t, f)
	coord := f.addNamedLoopIn(t, "coord", "example-coordinator", "example-app")
	oldName := namesOld(t, coord, "Example App", 1)
	for _, marker := range completionMarkers {
		t.Run(marker, func(t *testing.T) {
			t.Setenv(marker, "thr_example1")
			row, _ := namesRowFor(namesRows(t, false), "example-coordinator")
			code, _, errs := f.cmd("names", "rename", "example-coordinator", "--from", row.Current, "--to", row.Proposed)
			if code == exitOK || !strings.Contains(errs, "a person's action") {
				t.Fatalf("rename with %s = %d %s", marker, code, errs)
			}
			namesUnchanged(t, coord, oldName)
		})
	}
}

func TestARenameByALoopNameTwoLoopsShareIsRefused(t *testing.T) {
	f := newNamesFixture(t)
	namesProvider(t, f)
	api := f.addNamedLoopIn(t, "api", "example-coordinator", "example-api")
	namesOld(t, api, "Example API", 1)
	namesOld(t, f.addNamedLoopIn(t, "web", "example-coordinator", "example-web"), "Example Web", 1)
	list := namesRows(t, false)
	var apiRow nameTidyRow
	for _, r := range list.Rows {
		if r.stateDir == api {
			apiRow = r
		}
	}
	if apiRow.Key == "" {
		t.Fatalf("rows %+v", list.Rows)
	}
	code, _, errs := f.cmd("names", "rename", "example-coordinator", "--from", apiRow.Current, "--to", apiRow.Proposed)
	if code == exitOK || !strings.Contains(errs, "more than one listed loop") {
		t.Fatalf("rename by a shared name = %d %s", code, errs)
	}
	if code, out, errs := f.cmd("names", "rename", apiRow.Key, "--from", apiRow.Current, "--to", apiRow.Proposed); code != exitOK {
		t.Fatalf("rename by key = %d %s %s", code, out, errs)
	}
	if dn, _ := state.LoadDisplayName(api); dn == nil || dn.Name != apiRow.Proposed {
		t.Fatalf("api name %+v", dn)
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func keysOf(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
