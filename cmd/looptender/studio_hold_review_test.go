package main

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/supervise"
)

func reviewTexts(lines []dockText) []string {
	out := []string{}
	for _, l := range lines {
		out = append(out, l.render(time.Time{}))
	}
	return out
}

func TestStudioHoldReviewsSayTheirLimitsInTwoLines(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	count := func(n int) *int { return &n }
	stopFirst := "The loop's next check cuts off a running turn; an edit in progress may be left half done. This review cannot confirm that the session stopped."
	for _, tc := range []struct {
		name, action, confirm string
		change                func(*panelLoop, *control.File, *panelPreview)
		lines                 []string
		detail                string
	}{
		{"stop", "stop", "Stop", nil, []string{stopFirst, "Nothing is sent until you resume it. Its lanes, if it has any, keep running."}, ""},
		{"stop with lanes", "stop", "Stop", func(_ *panelLoop, _ *control.File, p *panelPreview) {
			p.Stop = &stopChoices{Immediately: true, Lanes: count(3), Queued: count(2)}
		}, []string{stopFirst, "Nothing is sent until you resume it. 3 of its lanes will keep running, and 2 queued messages may run."}, ""},
		{"stop with no lane running", "stop", "Stop", func(_ *panelLoop, _ *control.File, p *panelPreview) {
			p.Stop = &stopChoices{Immediately: true, Lanes: count(0)}
		}, []string{stopFirst, "Nothing is sent until you resume it. None of its lanes is running now."}, ""},
		{"stop with lanes partly counted", "stop", "Stop", func(_ *panelLoop, _ *control.File, p *panelPreview) {
			p.Stop = &stopChoices{Immediately: true, Lanes: count(1), LanesAtLeast: true}
		}, []string{stopFirst, "Nothing is sent until you resume it. At least 1 of its lanes will keep running."}, ""},
		{"stop with only queued lanes", "stop", "Stop", func(_ *panelLoop, _ *control.File, p *panelPreview) {
			p.Stop = &stopChoices{Immediately: true, Lanes: count(0), Queued: count(4)}
		}, []string{stopFirst, "Nothing is sent until you resume it. None of its lanes is running now, but 4 queued messages may run."}, ""},
		{"stop counts Looptender lanes too", "stop", "Stop", func(l *panelLoop, _ *control.File, p *panelPreview) {
			p.Stop = &stopChoices{Immediately: true, Lanes: count(0)}
			l.nativeLanes = 2
		}, []string{stopFirst, "Nothing is sent until you resume it. 2 of its lanes will keep running."}, ""},
		{"stop of a headless loop with Looptender lanes", "stop", "Stop", func(l *panelLoop, _ *control.File, _ *panelPreview) { l.nativeLanes = 1 }, []string{stopFirst, "Nothing is sent until you resume it. At least 1 of its lanes will keep running."}, ""},
		{"stop of a loop checked by ticks", "stop", "Stop", func(l *panelLoop, _ *control.File, _ *panelPreview) {
			at := now.Add(-4 * time.Minute)
			l.Supervisor, l.CheckedBy.Kind, l.LastCheck.At = "none_recorded", "ticks", &at
		}, []string{"Its scheduler last checked it 4 min ago; its next check cuts off a running turn; an edit in progress may be left half done. This review cannot confirm that the session stopped.", "Nothing is sent until you resume it. Its lanes, if it has any, keep running."}, ""},
		{"stop with Looptender lanes that cannot all be counted", "stop", "Stop", func(l *panelLoop, _ *control.File, p *panelPreview) {
			p.Stop = &stopChoices{Immediately: true, Lanes: count(0)}
			l.nativeUnsure = true
		}, []string{stopFirst, "Nothing is sent until you resume it. Its lanes could not all be read; any running keep running."}, ""},
		{"stop with BB lanes and an unknown Looptender lane", "stop", "Stop", func(l *panelLoop, _ *control.File, p *panelPreview) {
			p.Stop = &stopChoices{Immediately: true, Lanes: count(2)}
			l.nativeUnsure = true
		}, []string{stopFirst, "Nothing is sent until you resume it. At least 2 of its lanes will keep running; others could not be read."}, ""},
		{"stop with nothing on record checking it", "stop", "Stop", func(l *panelLoop, _ *control.File, _ *panelPreview) { l.Supervisor = "none_recorded" }, []string{"No supervisor is answering for this loop, so its next check may not come. If it does, it cuts off a running turn; an edit in progress may be left half done. This review cannot confirm that the session stopped.", "Nothing is sent until you resume it. Its lanes, if it has any, keep running."}, ""},
		{"stop with no supervisor", "stop", "Stop", func(l *panelLoop, _ *control.File, _ *panelPreview) { l.Supervisor = "not_answering" }, []string{"No supervisor is answering for this loop, so its next check may not come. If it does, it cuts off a running turn; an edit in progress may be left half done. This review cannot confirm that the session stopped.", "Nothing is sent until you resume it. Its lanes, if it has any, keep running."}, ""},
		{"stop of an owned loop", "stop", "Stop", func(_ *panelLoop, c *control.File, _ *panelPreview) {
			c.Ownership = &control.Ownership{}
		}, []string{stopFirst, "Nothing is sent until you resume it. Its lanes, if it has any, keep running."}, "it does not tell the conversation why"},
		{"pause", "pause", "Pause", nil, []string{"Nothing is sent until you resume it.", "The session is not stopped: a running turn, a running check and its lanes keep going."}, "Its route, note, other holds and ownership do not change."},
		{"pause checking", "pause", "Pause checking", func(l *panelLoop, _ *control.File, _ *panelPreview) { l.Observed = true }, []string{"looptender stops checking this session until you resume checking.", "The session is not stopped: a running turn, a running check and its lanes keep going."}, ""},
		{"pause checking and wakes", "pause", "Pause checking", func(l *panelLoop, _ *control.File, _ *panelPreview) { l.Observed, l.ObservedWakes = true, true }, []string{"looptender stops checking and idle wakes until you resume checking.", "The session is not stopped: a running turn, a running check and its lanes keep going."}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loop, ctl := panelLoop{}, control.File{Enabled: true}
			loop.Name, loop.Phrase, loop.LastCheck.Text = "Example · Coordinator", "Waiting for a turn to finish", "Checked; sent nothing"
			p := panelPreviewOf(tc.action, loop, ctl, now.Add(2*time.Minute), now)
			p.ExpiresAt = now.Add(2 * time.Minute)
			if tc.change != nil {
				tc.change(&loop, &ctl, &p)
			}
			title, before := p.Title, reviewTexts(p.Lines)
			got := studioHoldReview(p, loop, ctl, supervise.StopCutsTurn, false, now)
			if !slices.Equal(reviewTexts(got.Lines), tc.lines) || got.Confirm != tc.confirm || got.Title != title || !strings.Contains(got.Title, loop.Name) {
				t.Fatalf("lines %q, confirm %q, title %q", reviewTexts(got.Lines), got.Confirm, got.Title)
			}
			details := strings.Join(reviewTexts(got.Details), "\n")
			for _, want := range []string{"Now: Waiting for a turn to finish.", "control record changes before you confirm", "This review expires", tc.detail} {
				if !strings.Contains(details, want) {
					t.Errorf("details lack %q: %s", want, details)
				}
			}
			if caveatPositions(got.Lines) != nil || !slices.Equal(before, reviewTexts(p.Lines)) {
				t.Fatalf("a caveat mark, or the other clients' review changed: %q", reviewTexts(p.Lines))
			}
		})
	}
}

func TestOnlyStudioGetsTheShortHoldReview(t *testing.T) {
	w, _, _, _, _, _ := setupStudioAccountsFixture(t, true, true)
	var info studioInfo
	if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); json.Unmarshal(rec.Body.Bytes(), &info) != nil {
		t.Fatalf("info: %s", rec.Body)
	}
	var snap studioSnapshot
	if rec := w.request(http.MethodGet, studioSnapshotPath, "", nil); json.Unmarshal(rec.Body.Bytes(), &snap) != nil || len(snap.Loops) == 0 {
		t.Fatalf("snapshot: %s", rec.Body)
	}
	for _, key := range []string{snap.Loops[0].Key, panelGroupKey} {
		for _, action := range []string{"pause", "stop"} {
			read := func(prefix string) *panelPreview {
				rec := w.request(http.MethodPost, prefix+key+"/prepare", `{"action":"`+action+`"}`, func(r *http.Request) { r.Header.Set(panelFormHeader, info.Form) })
				var reply panelChangeReply
				if json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Preview == nil || reply.Preview.Form == "" {
					t.Fatalf("%s %s%s: %d %s", action, prefix, key, rec.Code, rec.Body)
				}
				return reply.Preview
			}
			short := read(studioLoopsPrefix)
			full := w.h.changes.prepare(w.session, key, action).Preview
			if full == nil {
				t.Fatalf("no full %s review of %s", action, key)
			}
			if len(short.Lines) != 2 || len(short.Details) < 3 {
				t.Errorf("Studio's %s of %s: %q, %q", action, key, reviewTexts(short.Lines), reviewTexts(short.Details))
			}
			if len(full.Lines) < 4 || len(full.Details) != 0 {
				t.Errorf("the full %s review of %s changed: %q, %q", action, key, reviewTexts(full.Lines), reviewTexts(full.Details))
			}
			if short.Title != full.Title {
				t.Errorf("titles differ: %q, %q", short.Title, full.Title)
			}
		}
	}
}

func TestAStudioStopOverItsAPIDoesWhatItsReviewSays(t *testing.T) {
	w, _, _, _, _, _ := setupStudioAccountsFixture(t, true, true)
	var info studioInfo
	if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); json.Unmarshal(rec.Body.Bytes(), &info) != nil {
		t.Fatalf("info: %s", rec.Body)
	}
	var snap studioSnapshot
	if rec := w.request(http.MethodGet, studioSnapshotPath, "", nil); json.Unmarshal(rec.Body.Bytes(), &snap) != nil || len(snap.Loops) == 0 {
		t.Fatalf("snapshot: %s", rec.Body)
	}
	ask := func(step, form string) panelChangeReply {
		rec := w.request(http.MethodPost, studioLoopsPrefix+snap.Loops[0].Key+"/"+step, `{"action":"stop"}`, func(r *http.Request) { r.Header.Set(panelFormHeader, form) })
		var reply panelChangeReply
		if json.Unmarshal(rec.Body.Bytes(), &reply) != nil {
			t.Fatalf("%s: %d %s", step, rec.Code, rec.Body)
		}
		return reply
	}
	prep := ask("prepare", info.Form)
	if prep.Preview == nil || !strings.HasPrefix(reviewTexts(prep.Preview.Lines)[0], "Confirming cuts off a running turn;") {
		t.Fatalf("review: %+v", prep)
	}
	done := ask("confirm", prep.Preview.Form)
	if done.Result == nil || done.Result.Outcome != "done" || done.Result.Text != "Stopped now: no running turn was seen, so none was cut off." {
		t.Fatalf("result: %+v", done.Result)
	}
}

func TestRemoteStudioGetsTheShortHoldReview(t *testing.T) {
	h := newRemoteHarness(t)
	h.pairAndSignIn()
	h.rs.review = func(_ context.Context, key, action string, now time.Time) (panelReviewed, *panelResult) {
		return panelReviewed{preview: panelPreview{Title: "full", ExpiresAt: now.Add(time.Minute)}, studio: panelPreview{Title: "short", ExpiresAt: now.Add(time.Minute)}, loop: "example-loop", digest: strings.Repeat("d", 64)}, nil
	}
	h.rs.reviewGroup = func(_ context.Context, action string, now time.Time) (panelGroupReviewed, *panelResult) {
		return panelGroupReviewed{preview: panelPreview{Title: "full", ExpiresAt: now.Add(time.Minute)}, studio: panelPreview{Title: "short", ExpiresAt: now.Add(time.Minute)}}, nil
	}
	for prefix, want := range map[string]string{"/api/v2/loops/": "short", "/api/loops/": "full"} {
		for _, key := range []string{"example-loop", panelGroupKey} {
			rec := h.do(http.MethodPost, prefix+key+"/prepare", map[string]string{"action": "stop"}, nil)
			var reply remotePrepareReply
			if json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Preview == nil || reply.Preview.Title != want || reply.Preview.Form == "" {
				t.Errorf("%s%s: %d %s", prefix, key, rec.Code, rec.Body)
			}
		}
	}
}

func TestAStudioStopReviewSaysWhatHappensToARunningTurn(t *testing.T) {
	for reach, want := range map[supervise.StopReach]string{
		supervise.StopCutsTurn:     "next check cuts off a running turn; an edit in progress may be left half done. This review cannot confirm",
		supervise.StopOnlyNextSend: "A running turn is not cut off",
		supervise.StopOnlyChecks:   "It never stops the session itself",
		supervise.StopReachUnknown: "cuts off a running turn if its agent allows that. This review cannot confirm",
	} {
		if got := studioStopEffect(reach, dockLoop{Supervisor: "answering"}, false, time.Now()); !strings.Contains(got, want) {
			t.Errorf("%s: %q", reach, got)
		}
	}
}
