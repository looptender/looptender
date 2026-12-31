//go:build darwin || linux

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

func copiedTo(t *testing.T, from, to string) {
	t.Helper()
	if out, err := exec.Command("cp", "-Rp", from, to).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
}

func TestAStopHoldsAgainWhenAnEarlierCopyOfTheControlsIsPutBack(t *testing.T) {
	for name, back := range map[string]func(t *testing.T, dir, backup string){
		"every file": func(t *testing.T, dir, backup string) { copiedTo(t, backup+"/.", dir) },
		"the controls": func(t *testing.T, dir, backup string) {
			copiedTo(t, filepath.Join(backup, control.FileName), filepath.Join(dir, control.FileName))
		},
		"no controls": func(t *testing.T, dir, _ string) {
			if err := os.Remove(filepath.Join(dir, control.FileName)); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := quietLoop(t)
			backup := filepath.Join(t.TempDir(), "backup")
			copiedTo(t, r.dir, backup)
			stoppedOutside(t, r)
			if !heldNow(t, r) {
				t.Fatal("not held")
			}
			back(t, r.dir, backup)
			before := startsOf(t, r)
			if code, text := r.stop("tick"); !holdsOf(t, r.dir).Stop || startsOf(t, r) != before {
				t.Errorf("not held: %d %s", code, text)
			}
			resumed(t, r)
			back(t, r.dir, backup)
			if heldNow(t, r) {
				t.Error("held again after its resume")
			}
		})
	}
}

func TestAStopOfAPlaceThatIsGoneLeavesOutNoLoop(t *testing.T) {
	r := quietLoop(t)
	id := registeredID(t, r.reg)
	moved := movedLoop(t, r, "example-loop")
	registerLoop(t, r, moved)
	if rep, code := applyClientHold(t.Context(), r.reg, id, "stop"); code != exitOK || rep.ControlSave != "confirmed" {
		t.Fatalf("%d %+v", code, rep)
	}
	if h, _, err := loadSavedHold(r.cfg); err != nil || h == nil || len(h.Exempt) != 0 {
		t.Fatalf("%+v %v", h, err)
	}
	if !heldNow(t, moved) {
		t.Error("the loop at its new place is not held")
	}
	resumed(t, moved)
}

func TestAResumeCountsAfterTheDiskGotAnotherNumber(t *testing.T) {
	r := quietLoop(t)
	stoppedOutside(t, r)
	r.stop("tick")
	resumed(t, r)
	file := filepath.Join(r.dir, holdNotesName)
	rewrite := func(change func(n *holdNotes)) {
		t.Helper()
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var n holdNotes
		if err := json.Unmarshal(raw, &n); err != nil {
			t.Fatal(err)
		}
		change(&n)
		if raw, err = json.Marshal(n); err != nil {
			t.Fatal(err)
		}
		write(t, file, string(raw), 0o600)
	}
	rewrite(func(n *holdNotes) { n.File = "987654:" + afterDisk(n.File) })
	if heldNow(t, r) {
		t.Error("held again")
	}
	rewrite(func(n *holdNotes) { n.Folder += "-other" })
	if !heldNow(t, r) {
		t.Error("the resume of a folder elsewhere counts")
	}
}

func TestSavedHoldsThatCannotBeReachedHoldEveryLoop(t *testing.T) {
	for _, above := range []int{0, 1} {
		t.Run(fmt.Sprintf("%d above", above), func(t *testing.T) {
			r := quietLoop(t)
			_, file, err := loadSavedHold(r.cfg)
			if err != nil {
				t.Fatal(err)
			}
			at := filepath.Dir(file)
			for range above {
				at = filepath.Dir(at)
			}
			away := filepath.Join(t.TempDir(), "disk")
			if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
				t.Fatal(err)
			}
			if exists(at) {
				if err := os.Rename(at, away); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Mkdir(away, 0o700); err != nil {
				t.Fatal(err)
			}
			leadTo(t, at, away)
			stoppedOutside(t, r)
			if err := os.Rename(away, away+"-off"); err != nil {
				t.Fatal(err)
			}
			before := startsOf(t, r)
			for _, command := range []string{"tick", "resume", "status"} {
				if code, text := r.stop(command); code != exitFailed || !strings.Contains(text, "cannot be reached") || strings.Contains(text, "mv ") {
					t.Errorf("%s: %d %s", command, code, text)
				}
			}
			if startsOf(t, r) != before {
				t.Error("started")
			}
			if err := os.Rename(away+"-off", away); err != nil {
				t.Fatal(err)
			}
			if !heldNow(t, r) {
				t.Error("not held")
			}
			resumed(t, r)
		})
	}
}

func TestTheNotesKeepOnlyStopsThatAreStillThere(t *testing.T) {
	r := quietLoop(t)
	var gone string
	for i := range 2 {
		stoppedOutside(t, r)
		r.stop("tick")
		resumed(t, r)
		h, file, err := loadSavedHold(r.cfg)
		if err != nil {
			t.Fatal(err)
		}
		if n := readHoldNotes(r.dir); !slices.Equal(n.Resumed, []string{h.ID}) {
			t.Errorf("%d: %+v, want %s after %s", i, n, h.ID, gone)
		}
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
		gone = h.ID
	}
	file := filepath.Join(r.dir, holdNotesName)
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := noteResumed(r.dir, []string{strings.Repeat("a", savedHoldLimit)}); err == nil {
		t.Error("written although it cannot be read again")
	}
	if after, err := os.ReadFile(file); err != nil || string(after) != string(before) {
		t.Errorf("changed: %v", err)
	}
}

func TestStatusNamesTheNewestHoldAndHowManyAreEarlier(t *testing.T) {
	r := quietLoop(t)
	for range 3 {
		stoppedOutside(t, r)
	}
	h, _, err := loadSavedHold(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, when := range []string{"before its check", "after its check"} {
		_, text := r.stop("status")
		if strings.Count(text, "saved for example-loop") != 1 || !strings.Contains(text, "and 2 earlier (stop)") || !strings.Contains(text, h.ID) {
			t.Errorf("%s: %s", when, text)
		}
		r.stop("tick")
	}
	resumed(t, r)
}

func TestAResumeSaysWhichLoopStaysStoppedAndHowToResumeIt(t *testing.T) {
	r := quietLoop(t)
	other := copyOfLoop(t, r, "example-other")
	registerLoop(t, r, other)
	_, back := nameTheConfigurationOf(t, r, other)
	open := shutControls(t, other.dir, "locked by another process")
	code, text := r.stop("stop")
	open()
	if code != exitOK {
		t.Fatalf("%d %s", code, text)
	}
	back()
	if !heldNow(t, r) {
		t.Fatal("not held")
	}
	code, text = r.stop("resume")
	for _, want := range []string{"this resume ends that for example-loop", "The stop saved for example-other stays", "resume -c " + commandQuote(other.cfg)} {
		if code != exitOK || !strings.Contains(text, want) {
			t.Errorf("%q: %d %s", want, code, text)
		}
	}
	if strings.Contains(text, "resume -c "+commandQuote(r.cfg)) {
		t.Errorf("%s", text)
	}
	if heldNow(t, r) || !heldNow(t, other) {
		t.Error("one resume ends one loop's stop")
	}
}

func TestAStopWithLanesSavedOutsideReachesControlsThatHoldAStop(t *testing.T) {
	for _, first := range []string{"running", "stopped", "stopped with lanes"} {
		for _, by := range []string{"command", "client"} {
			t.Run(first+" "+by, func(t *testing.T) {
				r := quietLoop(t)
				if first != "running" {
					args := []string{"stop"}
					if first == "stopped with lanes" {
						args = append(args, "--lanes")
					}
					if code, text := r.stop(args...); code != exitOK {
						t.Fatalf("%d %s", code, text)
					}
				}
				open := shutControls(t, r.dir, "locked by another process")
				if by == "client" {
					rep, code := applyClientHoldWith(t.Context(), r.reg, registeredID(t, r.reg), "stop", "", "", holdOptions{Lanes: true, DropQueued: true})
					if code != exitOK || rep.ControlSave != "confirmed" {
						t.Errorf("%d %+v", code, rep)
					}
				} else if code, text := r.stop("stop", "--lanes", "--drop-queued"); code != exitOK {
					t.Errorf("%d %s", code, text)
				}
				open()
				h, _, err := loadSavedHold(r.cfg)
				if err != nil || h == nil || h.StopLanesAt == nil {
					t.Fatalf("%+v %v", h, err)
				}
				r.stop("tick")
				got := holdsOf(t, r.dir)
				if !got.Stop || got.StopLanesAt == nil || !got.StopLanesAt.Equal(*h.StopLanesAt) || !got.StopLanesDropQueued {
					t.Errorf("the lane stop is not in the controls: %+v, want %s", got, h.StopLanesAt)
				}
				if st, err := state.Load(r.dir); err != nil || st.LaneStop == nil || !st.LaneStop.For.Equal(*h.StopLanesAt) {
					t.Errorf("not carried out: %+v %v", st.LaneStop, err)
				}
				resumed(t, r)
			})
		}
	}
}

func TestAnEarlierLaneStopLeavesALaterOneInTheControls(t *testing.T) {
	r := quietLoop(t)
	open := shutControls(t, r.dir, "locked by another process")
	code, text := r.stop("stop", "--lanes")
	open()
	h, _, err := loadSavedHold(r.cfg)
	if code != exitOK || err != nil || h == nil || h.StopLanesAt == nil {
		t.Fatalf("%d %s %+v %v", code, text, h, err)
	}
	later := h.StopLanesAt.Add(time.Minute)
	if _, err := control.UpdateChecked(r.dir, func(f *control.File) error {
		f.StopLanesAt, f.StopLanesDropQueued = &later, true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r.stop("tick")
	if got := holdsOf(t, r.dir); !got.Stop || got.StopLanesAt == nil || !got.StopLanesAt.Equal(later) || !got.StopLanesDropQueued {
		t.Errorf("%+v, want %s", got, later)
	}
	resumed(t, r)
}

func TestACheckThatReadAHoldBeforeItsResumeDoesNotPutItBack(t *testing.T) {
	r := quietLoop(t)
	cfg := mustLoad(t, r.cfg)
	stoppedOutside(t, r)
	found, err := holdsFor(r.cfg, cfg)
	if err != nil || len(found) != 1 || found[0].settled {
		t.Fatalf("%+v %v", found, err)
	}
	resumed(t, r)
	if err := moveHoldIntoControls(t.Context(), r.cfg, ownFolderNow(r.cfg, cfg), cfg, found[0].savedHold); err != nil {
		t.Error(err)
	}
	if holdsOf(t, r.dir).Stop || heldNow(t, r) {
		t.Error("held again after its resume")
	}
}

func TestAHoldThatCannotBeReadSaysWhichLoopThePrintedCommandStops(t *testing.T) {
	r := quietLoop(t)
	other, third := copyOfLoop(t, r, "example-other"), copyOfLoop(t, r, "example-third")
	registerLoop(t, r, other)
	registerLoop(t, r, third)
	stoppedOutside(t, r)
	_, file, err := loadSavedHold(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, file, "{", 0o600)
	stops := "names example-other now, so that command stops example-other"
	if _, text := third.stop("tick"); strings.Contains(text, stops) {
		t.Error(text)
	}
	_, back := nameTheConfigurationOf(t, r, other)
	for _, at := range []*runningTurn{r, third} {
		if _, text := at.stop("tick"); !strings.Contains(text, "stop -c "+commandQuote(r.cfg)) || !strings.Contains(text, stops) {
			t.Error(text)
		}
	}
	if code, text := r.stop("stop"); code != exitOK {
		t.Fatalf("%d %s", code, text)
	}
	back()
	if !heldNow(t, r) || !heldNow(t, other) || heldNow(t, third) {
		t.Error("the command holds what its message says")
	}
}
