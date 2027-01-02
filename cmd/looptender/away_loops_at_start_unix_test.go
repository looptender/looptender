//go:build darwin || linux

package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/control"
)

func awayEntry(t *testing.T, name string) awayLoopRef {
	t.Helper()
	for _, l := range mustLoops(t) {
		if l.entry.Loop == name {
			return l
		}
	}
	t.Fatalf("no loop %s", name)
	return awayLoopRef{}
}

func TestAnUncertainLoopCountsAsItDidWhenAwayModeStarted(t *testing.T) {
	for name, edit := range editsThatHideTheProject() {
		for project, counts := range map[string]bool{"example-app": true, "example-elsewhere": false} {
			t.Run(name+" "+project, func(t *testing.T) {
				f := newBatchFixture(t)
				dir := f.addProjectLoop(t, "example-other", project)
				path := filepath.Join(f.dir, "example-other", "keepgoing.yaml")
				f.afk(t, "--scope", "project:example-app")
				r := f.record(t)
				if covered, listed := r.AtStart(awayEntry(t, "example-other").entry.ID); !listed || covered != counts || r.Version != away.VersionLoops {
					t.Fatalf("version %d, %+v", r.Version, r.Loops)
				}
				recordedBeforeAnEdit(t, path, dir, configChangedNote)
				edit(t, f, path)
				if _, err := control.Update(dir, func(ctl *control.File) { ctl.AwaitingUser = true }); err != nil {
					t.Fatal(err)
				}
				ref := awayEntry(t, "example-other")
				if !ref.unsure || awayReports(r, ref) != counts {
					t.Errorf("unsure %v, reported %v", ref.unsure, awayReports(r, ref))
				}
				f.digestAt(t, 2*time.Hour)
				if got := f.digests(); len(got) != 1 || strings.Contains(got[0], "1 need") != counts {
					t.Errorf("%q", got)
				}
				if _, out, _ := f.cmd("back"); strings.Contains(out, "example-other: configuration") != counts || strings.Contains(out, "project may be another") || strings.Contains(out, "project is unknown") {
					t.Errorf("%s", out)
				}
			})
		}
	}
}

func nameRepositoryOf(t *testing.T, f *awayFixture, loop, repo string) {
	t.Helper()
	nameRepository(t, filepath.Join(f.dir, loop, "keepgoing.yaml"), repo)
}

func TestALoopAddedOrUncertainAtTheStartIsNotListed(t *testing.T) {
	f := newBatchFixture(t)
	dir := f.addProjectLoop(t, "example-other", "example-elsewhere")
	path := filepath.Join(f.dir, "example-other", "keepgoing.yaml")
	recordedBeforeAnEdit(t, path, dir, configChangedNote)
	nameRepository(t, path, exampleRepository(t))
	f.afk(t, "--scope", "project:example-app")
	added := f.addProjectLoop(t, "example-added", "example-elsewhere")
	write(t, filepath.Join(filepath.Dir(added), "keepgoing.yaml"), "loop: [\n", 0o600)
	r := f.record(t)
	for _, name := range []string{"example-other", "example-added"} {
		ref := awayEntry(t, name)
		if _, listed := r.AtStart(ref.entry.ID); listed || !ref.unsure || !awayReports(r, ref) {
			t.Errorf("%s: listed %v, unsure %v, reported %v", name, listed, ref.unsure, awayReports(r, ref))
		}
	}
	if covered, listed := r.AtStart(awayEntry(t, "example-loop").entry.ID); !listed || !covered {
		t.Errorf("%+v", r.Loops)
	}
}

func TestALoopThatReadsIsDecidedByItsOwnProject(t *testing.T) {
	f := newBatchFixture(t)
	f.addProjectLoop(t, "example-other", "example-elsewhere")
	f.afk(t, "--scope", "project:example-app")
	r := f.record(t)
	nameRepositoryOf(t, f, "example-other", f.repo)
	if ref := awayEntry(t, "example-other"); ref.unsure || !awayReports(r, ref) {
		t.Errorf("moved in: unsure %v, reported %v", ref.unsure, awayReports(r, ref))
	}
	nameRepository(t, f.cfg, exampleRepository(t))
	if ref := awayEntry(t, "example-loop"); ref.unsure || awayReports(r, ref) {
		t.Errorf("moved out: unsure %v, reported %v", ref.unsure, awayReports(r, ref))
	}
}
