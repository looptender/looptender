package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/schedule"
	"github.com/looptender/looptender/internal/sessionopen"
)

func caveatTexts(t *testing.T, p *panelPreview) []string {
	t.Helper()
	out := []string{}
	for _, at := range p.Caveats {
		if at < 0 || at >= len(p.Lines) {
			t.Fatalf("caveat %d is outside the review's %d lines", at, len(p.Lines))
		}
		text := ""
		for _, part := range p.Lines[at] {
			text += part.T
		}
		out = append(out, text)
	}
	return out
}

func wantCaveats(t *testing.T, p *panelPreview, starts ...string) {
	t.Helper()
	got := caveatTexts(t, p)
	if !slices.EqualFunc(got, starts, strings.HasPrefix) {
		t.Fatalf("caveats = %q, want lines starting %q", got, starts)
	}
}

func TestPreviewCaveatsFollowTheMarkedLines(t *testing.T) {
	sent := func(p panelPreview) (panelPreview, string) {
		raw, err := json.Marshal(panelChangeReply{Preview: &p})
		if err != nil {
			t.Fatal(err)
		}
		var reply panelChangeReply
		if err := json.Unmarshal(raw, &reply); err != nil {
			t.Fatal(err)
		}
		return *reply.Preview, string(raw)
	}
	plain, raw := sent(panelPreview{Lines: []dockText{txt("Warning: an ordinary line.")}})
	if plain.Caveats != nil || strings.Contains(raw, "caveat") {
		t.Fatalf("an unmarked line was sent as a caveat: %s", raw)
	}
	marked := []dockText{txt("First."), caveat("Second."), txt("Third."), txt("Fourth: ", caveat("a part."))}
	got, raw := sent(panelPreview{Lines: marked})
	if !slices.Equal(got.Caveats, []int{1, 3}) || strings.Count(raw, "caveat") != 1 {
		t.Fatalf("caveats = %v in %s", got.Caveats, raw)
	}
	again, _ := sent(got)
	if !slices.Equal(again.Caveats, []int{1, 3}) {
		t.Fatalf("a review read and sent again lost its caveats: %v", again.Caveats)
	}
	moved, _ := sent(panelPreview{Lines: []dockText{txt("Context.")}, Details: marked})
	if moved.Caveats != nil {
		t.Fatalf("lines in details were counted: %v", moved.Caveats)
	}
}

func TestStudioScheduleEnableMarksAHeldOccurrenceAsACaveat(t *testing.T) {
	for _, held := range []bool{false, true} {
		t.Run(fmt.Sprint(held), func(t *testing.T) {
			fx := setupStudioSchedulesFixture(t, true, false, true)
			withForm := func(v string) func(*http.Request) {
				return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
			}
			if held {
				dir, err := fx.w.h.studio.schedules.dir()
				if err != nil {
					t.Fatal(err)
				}
				if err := (schedule.Store{Dir: dir}).Update(func(f *schedule.File) error {
					f.Occurrences = append(f.Occurrences, schedule.Occurrence{ID: fx.everyID + "@manual-example", Schedule: fx.everyID, Kind: schedule.KindManual, State: schedule.StateUnknown, Reason: schedule.ReasonExecutorGone, Recorded: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)})
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			var info studioInfo
			if rec := fx.w.request(http.MethodGet, studioAPIPrefix, "", nil); json.Unmarshal(rec.Body.Bytes(), &info) != nil {
				t.Fatalf("info: %s", rec.Body)
			}
			rec := fx.w.request(http.MethodPost, studioSchedulesPrefix+"prepare", fmt.Sprintf(`{"action":"enable","id":%q}`, fx.everyID), withForm(info.Form))
			var reply panelChangeReply
			if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Preview == nil {
				t.Fatalf("prepare: %d %s", rec.Code, rec.Body)
			}
			if held {
				wantCaveats(t, reply.Preview, "Note: this schedule currently has a held or unknown occurrence")
				return
			}
			wantCaveats(t, reply.Preview)
		})
	}
}

func TestStudioRouteReviewsMarkTheirWarningsAsCaveats(t *testing.T) {
	add := func(t *testing.T, fx studioRoutesFixture) *panelPreview {
		t.Helper()
		body := fmt.Sprintf(`{"action":"add","account":%q,"model":"example-codex-model","limit":"grp-codex-added","behavior":"headless"}`, studioRoutesHandle(t, fx, "codex"))
		code, prep, raw := studioRoutesPost(fx, "prepare", body, studioRoutesInfoForm(t, fx))
		if code != http.StatusOK || prep.Preview == nil {
			t.Fatalf("prepare add = %d %s", code, raw)
		}
		return prep.Preview
	}
	fx := setupStudioRoutesFixture(t, true, false, true)
	wantCaveats(t, add(t, fx))
	if err := os.WriteFile(filepath.Join(filepath.Dir(fx.routesPath), routesHistoryName), []byte(`{"route":"std-example`), 0o600); err != nil {
		t.Fatal(err)
	}
	wantCaveats(t, add(t, fx), routesHistoryName+" holds a record cut short")

	ladder := func(t *testing.T) *panelPreview {
		t.Helper()
		body := fmt.Sprintf(`{"action":"ladder","order":["std-codex-secret","std-claude-secret"],"expectedRevision":%q}`, studioRoutesDoc(t, fx).Standard.Revision)
		code, prep, raw := studioRoutesPost(fx, "prepare", body, studioRoutesInfoForm(t, fx))
		if code != http.StatusOK || prep.Preview == nil {
			t.Fatalf("prepare ladder = %d %s", code, raw)
		}
		return prep.Preview
	}
	wantCaveats(t, ladder(t))
	broken := t.TempDir()
	if err := os.WriteFile(filepath.Join(broken, "registry.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	fx.w.h.changes.registry = broken
	wantCaveats(t, ladder(t), "the loop registry could not be read")
}

func TestStopAndPauseReviewsNeverCarryACaveat(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	loop := panelLoop{}
	loop.Name, loop.Phrase = "Example · Coordinator", "Waiting for a turn to finish"
	loop.LastCheck.Text = "Checked; sent nothing"
	for _, action := range []string{"stop", "pause"} {
		for _, ctl := range []control.File{{Enabled: true}, {Enabled: true, Ownership: &control.Ownership{}}} {
			raw, err := json.Marshal(panelPreviewOf(action, loop, ctl, now.Add(time.Minute), now))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), "caveats") || (action == "stop" && !strings.Contains(string(raw), "cannot confirm that the session stopped")) {
				t.Fatalf("%s review: %s", action, raw)
			}
		}
	}
}

func TestOpeningASessionAnUntriedWayIsACaveat(t *testing.T) {
	for _, tried := range []bool{false, true} {
		w := openWay{Way: sessionopen.Way{Label: "Example App", Tried: tried, Evidence: "documented, not tried"}}
		lines := studioOpenLines(w, openReport{Hold: "paused"}, "example-loop")
		p := &panelPreview{Lines: lines, Caveats: caveatPositions(lines)}
		if tried {
			wantCaveats(t, p)
		} else {
			wantCaveats(t, p, "Unverified: documented, not tried")
		}
	}
}
