//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/coordname"
	"github.com/looptender/looptender/internal/state"
)

func successionWorld(t *testing.T) (*fixture, string, *config.Config, *config.Config) {
	t.Helper()
	f := newFixture(t)
	old := secondLoop(t, f, "example-old", nil)
	if code, _, errs := runWith("display-name", "-c", old, "Example line of work"); code != exitOK {
		t.Fatal(errs)
	}
	handOff(t, old)
	if code, _, errs := f.run("enable", "--allow-second-loop"); code != exitOK {
		t.Fatal(errs)
	}
	oldCfg, err := config.Load(old)
	if err != nil {
		t.Fatal(err)
	}
	newCfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	return f, old, oldCfg, newCfg
}

func TestDeclaredSuccessionArchivesThePredecessorAfterTheFirstCheck(t *testing.T) {
	f, old, oldCfg, newCfg := successionWorld(t)
	code, out, errs := runWith("archive", "-c", old, "--succeeded-by", f.cfg)
	if code != exitOK || !strings.Contains(out, "Recorded: loop example-loop continues loop example-old") {
		t.Fatalf("declare: %d %s %s", code, out, errs)
	}
	if a, _ := control.LoadArchive(oldCfg.Loop.StateDir); a != nil {
		t.Fatal("archived before the successor's check")
	}
	if n := namingOf(newCfg.Loop, "", ""); n.DisplayName != "Example line of work" || n.NameSource != state.DisplayNameInherited {
		t.Fatalf("name: %+v", n)
	}
	seedPersonClaim(t, oldCfg.Loop.StateDir)
	if r := f.tick(); r["outcome"] == "failed" {
		t.Fatalf("tick: %v", r)
	}
	claimReleasedByArchive(t, oldCfg.Loop.StateDir)
	a, _ := control.LoadArchive(oldCfg.Loop.StateDir)
	if a == nil || a.ContinuedIn == nil || a.ContinuedIn.Loop != "example-loop" || !strings.Contains(a.Note, "continued in loop example-loop") || a.Hold != "awaiting user" {
		t.Fatalf("archive: %+v", a)
	}
	if ctl, _ := control.Load(oldCfg.Loop.StateDir); !ctl.AwaitingUser {
		t.Fatal("the predecessor's hold changed")
	}
	_, js, _ := f.run("status", "--json")
	var st struct {
		ContinuedFrom *continuedFromView `json:"continuedFrom"`
		Lineage       []lineageStep      `json:"lineage"`
		Naming        loopNaming         `json:"naming"`
	}
	if json.Unmarshal([]byte(js), &st) != nil || st.ContinuedFrom == nil || st.ContinuedFrom.Loop != "example-old" || st.ContinuedFrom.ArchivedAt == nil || len(st.Lineage) != 1 || st.Naming.DisplayName != "Example line of work" {
		t.Fatalf("successor status: %s", js)
	}
	if _, text, _ := runWith("status", "-c", old); !strings.Contains(text, "continued in: Example line of work (loop example-loop)") {
		t.Fatalf("predecessor status: %s", text)
	}
	_, oldJS, _ := runWith("status", "-c", old, "--json")
	var oldSt struct {
		Archived *archiveView `json:"archived"`
	}
	if json.Unmarshal([]byte(oldJS), &oldSt) != nil || oldSt.Archived == nil || oldSt.Archived.ContinuedIn == nil || oldSt.Archived.ContinuedIn.Loop != "example-loop" || oldSt.Archived.ContinuedIn.DisplayName != "Example line of work" {
		t.Fatalf("predecessor status names its successor by ID only: %s", oldJS)
	}
	if err := state.NoteThreadTitle(newCfg.Loop.StateDir, "thr_primary", "Something else", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if n := namingOf(newCfg.Loop, "", ""); n.DisplayName != "Example line of work" {
		t.Fatalf("renamed: %+v", n)
	}
}

func TestSuccessionWaitsForAHeldPredecessorAndNeedsItsOwner(t *testing.T) {
	f, old, oldCfg, _ := successionWorld(t)
	if code, _, errs := runWith("resume", "-c", old); code != exitOK {
		t.Fatal(errs)
	}
	if code, _, errs := runWith("archive", "-c", old, "--succeeded-by", f.cfg); code != exitOK {
		t.Fatal(errs)
	}
	f.tick()
	if a, _ := control.LoadArchive(oldCfg.Loop.StateDir); a != nil {
		t.Fatal("a supervising predecessor was archived")
	}
	_, text, _ := f.run("status")
	if !strings.Contains(text, "continues: loop example-old") || !strings.Contains(text, "not archived yet: the predecessor is still supervising") {
		t.Fatalf("status: %s", text)
	}
	g := newFixture(t)
	older := secondLoop(t, g, "example-older", nil)
	t.Setenv("BB_THREAD_ID", "thr_exampleowner")
	for _, args := range [][]string{{"enable", "-c", older, "--allow-second-loop"}, {"pause", "-c", older}} {
		if code, _, errs := runWith(args...); code != exitOK {
			t.Fatalf("%v: %s", args, errs)
		}
	}
	t.Setenv("BB_THREAD_ID", "thr_exampleother")
	if code, _, errs := runWith("archive", "-c", older, "--succeeded-by", g.cfg); code != exitFailed || !strings.Contains(errs, "different thread from the predecessor's owner") {
		t.Fatalf("declare by another thread: %d %s", code, errs)
	}
}

func TestSupersedeRecordsTheSuccessorLoop(t *testing.T) {
	f, old, oldCfg, newCfg := successionWorld(t)
	dir := os.Getenv(registryDirEnv)
	for _, c := range []string{old, f.cfg} {
		if code, out, errs := registryRun(t, dir, "add", "-c", c); code != exitOK && !strings.Contains(out+errs, "already") {
			t.Fatal(out, errs)
		}
	}
	var out bytes.Buffer
	supersedeSuccession(env{context.Background(), &out, &out}, oldCfg, "thr_primary", time.Now())
	s, err := control.LoadSuccession(newCfg.Loop.StateDir)
	if err != nil || s == nil || s.Source != "supersede" || s.From.Loop != "example-old" || s.From.RegistryID == "" {
		t.Fatalf("%+v %v %s", s, err, out.String())
	}
}

func TestListsCarryOnlyTheLineageCountAndKey(t *testing.T) {
	at := dockNow.Add(-time.Hour)
	succ := dockEvidence{controls: &clientControls{Enabled: true}}.input()
	succ.Client.Snapshot.Lineage = &listLineage{Count: 3, From: "l0123456789ab"}
	pred := dockEvidence{controls: &clientControls{Enabled: true, Paused: true}}.input()
	pred.Entry.ID, pred.Entry.Loop = "loop_0123456789abcdef0123456789abcde2", "example-old"
	pred.Client.Snapshot.Archived = &archiveView{At: at, Hold: "paused", ContinuedIn: &continuedRef{Loop: "example-loop", Thread: "thr_example1", Key: "l0123456789ab", At: &at}}
	list := buildPanelList(buildDockReport([]dockInput{succ, pred}, dockNow, 15*time.Second, 30*time.Minute, false, true, 0, true))
	b, _ := json.Marshal(list)
	if !strings.Contains(string(b), `"lineage":{"count":3,"from":"l0123456789ab"}`) || !strings.Contains(string(b), `"continuedIn":{"key":"l0123456789ab"}`) || strings.Contains(string(b), "thr_") {
		t.Fatalf("%s", b)
	}
}

func successionOf(t *testing.T, cfg *config.Config) *control.Succession {
	t.Helper()
	s, err := control.LoadSuccession(cfg.Loop.StateDir)
	if err != nil || s == nil {
		t.Fatalf("record: %+v %v", s, err)
	}
	return s
}

func notArchived(t *testing.T, c *config.Config) {
	t.Helper()
	if a, _ := control.LoadArchive(c.Loop.StateDir); a != nil {
		t.Fatalf("archived: %+v", a)
	}
}

func TestForgedSuccessionRecordArchivesNothing(t *testing.T) {
	f, _, oldCfg, newCfg := successionWorld(t)
	if err := control.SaveSuccession(newCfg.Loop.StateDir, control.Succession{From: control.LoopRef{Loop: "example-old", StateDir: oldCfg.Loop.StateDir, At: time.Now()},
		Source: "declared", By: "person", DeclaredAt: time.Now().Add(-time.Minute), FromHeld: true}); err != nil {
		t.Fatal(err)
	}
	f.tick()
	notArchived(t, oldCfg)
	if s := successionOf(t, newCfg); s.CancelledAt == nil || !strings.Contains(s.Cancelled, "no matching mark") {
		t.Fatalf("%+v", s)
	}
}

func TestSuccessionIsCancelledWhenThePredecessorsOwnerChanges(t *testing.T) {
	f, old, oldCfg, newCfg := successionWorld(t)
	if code, _, errs := runWith("archive", "-c", old, "--succeeded-by", f.cfg); code != exitOK {
		t.Fatal(errs)
	}
	t.Setenv("BB_THREAD_ID", "thr_examplenewowner")
	if code, _, errs := runWith("enable", "-c", old, "--take-over", "--allow-second-loop"); code != exitOK {
		t.Fatal(errs)
	}
	t.Setenv("BB_THREAD_ID", "")
	f.tick()
	notArchived(t, oldCfg)
	if s := successionOf(t, newCfg); s.CancelledAt == nil || !strings.Contains(s.Cancelled, "owner changed") {
		t.Fatalf("%+v", s)
	}
}

func TestSuccessionIsCancelledWhenThePredecessorIsResumed(t *testing.T) {
	f, old, oldCfg, newCfg := successionWorld(t)
	if code, _, errs := runWith("archive", "-c", old, "--succeeded-by", f.cfg); code != exitOK {
		t.Fatal(errs)
	}
	for _, c := range []string{"resume", "pause"} {
		if code, _, errs := runWith(c, "-c", old); code != exitOK {
			t.Fatal(errs)
		}
	}
	f.tick()
	notArchived(t, oldCfg)
	if s := successionOf(t, newCfg); s.CancelledAt == nil || !strings.Contains(s.Cancelled, "no person overrode that hold (paused)") {
		t.Fatalf("%+v", s)
	}
	if _, text, _ := f.run("status"); !strings.Contains(text, "continues: loop example-old") || !strings.Contains(text, ", cancelled ") {
		t.Fatalf("status: %s", text)
	}
	_, js, _ := f.run("status", "--json")
	if strings.Contains(js, `"lineage"`) {
		t.Fatalf("a cancelled succession is in the lineage: %s", js)
	}
}

func TestPendingSuccessionExpires(t *testing.T) {
	f, old, oldCfg, newCfg := successionWorld(t)
	if code, _, errs := runWith("resume", "-c", old); code != exitOK {
		t.Fatal(errs)
	}
	if code, _, errs := runWith("archive", "-c", old, "--succeeded-by", f.cfg); code != exitOK {
		t.Fatal(errs)
	}
	s := successionOf(t, newCfg)
	s.DeclaredAt = s.DeclaredAt.Add(-successionPendingMax - time.Hour)
	if err := control.SaveSuccession(newCfg.Loop.StateDir, *s); err != nil {
		t.Fatal(err)
	}
	f.tick()
	notArchived(t, oldCfg)
	if s := successionOf(t, newCfg); s.CancelledAt == nil || !strings.Contains(s.Cancelled, "within") {
		t.Fatalf("%+v", s)
	}
}

func TestSuccessionRefusesACycleAndASecondSuccessor(t *testing.T) {
	f, old, oldCfg, _ := successionWorld(t)
	if code, _, errs := runWith("archive", "-c", old, "--succeeded-by", f.cfg); code != exitOK {
		t.Fatal(errs)
	}
	if code, _, errs := f.run("pause"); code != exitOK {
		t.Fatal(errs)
	}
	if code, _, errs := runWith("archive", "-c", f.cfg, "--succeeded-by", old); code != exitFailed || !strings.Contains(errs, "already an earlier loop") {
		t.Fatalf("cycle: %d %s", code, errs)
	}
	if code, _, errs := f.run("resume"); code != exitOK {
		t.Fatal(errs)
	}
	f.tick()
	if a, _ := control.LoadArchive(oldCfg.Loop.StateDir); a == nil || a.ContinuedIn == nil {
		t.Fatal("not archived")
	}
	third := secondLoop(t, f, "example-third", nil)
	if code, _, errs := runWith("archive", "-c", old, "--succeeded-by", third); code != exitFailed || !strings.Contains(errs, "already continued in loop example-loop") {
		t.Fatalf("second successor: %d %s", code, errs)
	}
	if _, _, err := control.ArchiveLoopFor(oldCfg.Loop.StateDir, "", time.Now(), nil, &control.LoopRef{Loop: "example-third", StateDir: "/fictional/other"}); err != control.ErrContinuedElsewhere {
		t.Fatalf("re-archive for another successor: %v", err)
	}
}

func TestAutoInheritedNameFollowsSuccessorTitle(t *testing.T) {
	f, old, oldCfg, newCfg := successionWorld(t)
	now := time.Now().UTC()
	if err := state.SaveDisplayName(oldCfg.Loop.StateDir, "Example task (Claude)", state.DisplayNameThreadTitle, now); err != nil {
		t.Fatal(err)
	}
	if err := state.NoteThreadTitle(oldCfg.Loop.StateDir, bbThreadOf(oldCfg), "Example task (Claude)", nil, now); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := runWith("archive", "-c", old, "--succeeded-by", f.cfg); code != exitOK {
		t.Fatal(errs)
	}
	if n := namingOf(newCfg.Loop, "thr_primary", ""); n.DisplayName != "Example task" || n.NameSource != state.DisplayNameInheritedTitle {
		t.Fatalf("inherited %+v", n)
	}
	if err := state.NoteThreadTitle(newCfg.Loop.StateDir, "thr_primary", "Successor task (Codex)", nil, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if n := namingOf(newCfg.Loop, "thr_primary", ""); n.DisplayName != "Successor task (Codex)" || n.NameSource != state.DisplayNameThreadTitle {
		t.Fatalf("successor %+v", n)
	}
	if n := namingOf(newCfg.Loop, "thr_another", ""); n.DisplayName != "Example task" || n.NameSource != state.DisplayNameInheritedTitle || n.ThreadTitle != "" {
		t.Fatalf("wrong target %+v", n)
	}
}

func TestAutoInheritanceStripsQualifiersBeforeDisplayBound(t *testing.T) {
	task := "Validate fictional parser boundaries and verify recovery behavior"
	for _, tc := range []struct{ name, task, suffix string }{
		{"bracket crosses display bound", task, " (Claude Sonnet high)"},
		{"separated qualifier crosses display bound", task, " · Claude Sonnet high"},
		{"task itself needs bounding", strings.Repeat("x", 85), " (Codex high)"},
	} {
		for _, source := range []string{"", state.DisplayNameThreadTitle, state.DisplayNameTitleTrimmed, state.DisplayNameInheritedTitle, state.DisplayNameSet, state.DisplayNameInherited} {
			t.Run(tc.name+"/"+source, func(t *testing.T) {
				f := newFixture(t)
				cfg, err := config.Load(f.cfg)
				if err != nil {
					t.Fatal(err)
				}
				title := tc.task + tc.suffix
				if len([]rune(title)) <= state.MaxDisplayName || len([]rune(title)) > state.MaxLaneTitle {
					t.Fatal("fixture must cross display bound within title-cache bound")
				}
				if clean, trimmed := state.DisplayNameFromTitle(title, cfg.RouteLabels()); clean != tc.task || !trimmed {
					t.Fatalf("qualifier fixture %q %t", clean, trimmed)
				}
				if err := state.NoteThreadTitle(cfg.Loop.StateDir, "thr_primary", title, nil, time.Now()); err != nil {
					t.Fatal(err)
				}
				if source == "" {
					if err := os.Remove(filepath.Join(cfg.Loop.StateDir, state.DisplayNameName)); err != nil {
						t.Fatal(err)
					}
				} else {
					if err := state.SaveDisplayName(cfg.Loop.StateDir, title, source, time.Now()); err != nil {
						t.Fatal(err)
					}
				}
				want, wantSource := state.CleanDisplayName(tc.task), state.DisplayNameInheritedTitle
				if source == state.DisplayNameSet || source == state.DisplayNameInherited {
					want, wantSource = state.CleanDisplayName(title), state.DisplayNameInherited
				}
				got, gotSource := inheritedName(cfg)
				if got != want || gotSource != wantSource {
					t.Fatalf("inherited %q (%s), want %q (%s)", got, gotSource, want, wantSource)
				}
				if current := namingForConfig(cfg); current.DisplayName != state.CleanDisplayName(title) {
					t.Fatalf("current title changed: %+v", current)
				}
			})
		}
	}
}

func TestListLineageLeavesOutACancelledSuccession(t *testing.T) {
	at := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	from := &continuedFromView{lineageStep: lineageStep{Loop: "example-earlier", Key: "l0123456789ab"}}
	if got := listLineageOf(nil, from); got == nil || got.From != "l0123456789ab" {
		t.Fatalf("live succession: %+v", got)
	}
	from.CancelledAt = &at
	if got := listLineageOf(nil, from); got != nil {
		t.Fatalf("cancelled succession listed: %+v", got)
	}
	if got := listLineageOf(nil, nil); got != nil {
		t.Fatalf("no succession: %+v", got)
	}
}

func archivedSuccessorName(t *testing.T, old string) (text string, name string) {
	t.Helper()
	_, text, _ = runWith("status", "-c", old)
	_, js, _ := runWith("status", "-c", old, "--json")
	var st struct {
		Archived *archiveView `json:"archived"`
	}
	if json.Unmarshal([]byte(js), &st) != nil || st.Archived == nil || st.Archived.ContinuedIn == nil || st.Archived.ContinuedIn.Loop != "example-loop" {
		t.Fatalf("predecessor status: %s", js)
	}
	return text, st.Archived.ContinuedIn.DisplayName
}

func TestAnArchivedLoopNamesItsSuccessorAsTheSuccessorsOwnStatusDoes(t *testing.T) {
	f, old, _, newCfg := successionWorld(t)
	if code, _, errs := runWith("archive", "-c", old, "--succeeded-by", f.cfg); code != exitOK {
		t.Fatal(errs)
	}
	if r := f.tick(); r["outcome"] == "failed" {
		t.Fatalf("tick: %v", r)
	}
	if code, _, errs := f.run("display-name", "Example later work"); code != exitOK {
		t.Fatal(errs)
	}
	text, name := archivedSuccessorName(t, old)
	if name != "Example later work" || !strings.Contains(text, "continued in: Example later work (loop example-loop)") || !strings.Contains(text, "Example line of work") {
		t.Fatalf("the successor's own name is not the one shown: %q\n%s", name, text)
	}
	roleDir, err := filepath.EvalSymlinks(newCfg.Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	if roleDir != newCfg.Loop.StateDir {
		raw, err := os.ReadFile(f.cfg)
		if err != nil || strings.Count(string(raw), "  state_dir: state\n") != 1 {
			t.Fatalf("the fixture's configuration does not name its state folder as expected: %v", err)
		}
		if err := os.WriteFile(f.cfg, []byte(strings.Replace(string(raw), "  state_dir: state\n", "  state_dir: "+roleDir+"\n", 1)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	current, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	stored := coordname.Name("Example Notes", "Oldprovider", 1)
	if err := state.SaveDisplayName(roleDir, stored, state.DisplayNameSet, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := state.SaveLoopRole(roleDir, state.LoopRole{Role: state.RoleCoordinator, Project: "Example Notes", Number: 1}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	own := namingForConfig(current).DisplayName
	if own == stored || strings.Contains(own, "Oldprovider") {
		t.Fatalf("the fixture does not show a changed route: %q", own)
	}
	_, ownJS, _ := f.run("status", "--json")
	var ownSt struct {
		Naming loopNaming `json:"naming"`
	}
	if json.Unmarshal([]byte(ownJS), &ownSt) != nil || ownSt.Naming.DisplayName != own {
		t.Fatalf("the successor's own status shows %q, not %q", ownSt.Naming.DisplayName, own)
	}
	text, name = archivedSuccessorName(t, old)
	if name != own || !strings.Contains(text, "continued in: "+own+" (loop example-loop)") {
		t.Fatalf("the successor is shown as %q where its own status shows %q\n%s", name, own, text)
	}
}

func TestAThreadAHandoffNamedShowsTheNameWithoutItsToken(t *testing.T) {
	for _, tc := range []struct{ title, shown, inherited string }{
		{"Example Notes · Coordinator (Claude Code) · continued 0a1b2c3d", "Example Notes · Coordinator (Claude Code)", "Example Notes · Coordinator"},
		{"From “Repair the example index” · keepgoing: example-loop (continued, 0a1b2c3d)", "Repair the example index", "Repair the example index"},
	} {
		f := newFixture(t)
		cfg, err := config.Load(f.cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := state.NoteThreadTitle(cfg.Loop.StateDir, "thr_primary", tc.title, nil, time.Now()); err != nil {
			t.Fatal(err)
		}
		n := namingForConfig(cfg)
		if n.DisplayName != tc.shown || n.TitleDiffers || n.ThreadTitle != tc.title {
			t.Errorf("%q is shown as %+v", tc.title, n)
		}
		if got, source := inheritedName(cfg); got != tc.inherited || source != state.DisplayNameInheritedTitle {
			t.Errorf("%q is inherited as %q (%s)", tc.title, got, source)
		}
	}
}
