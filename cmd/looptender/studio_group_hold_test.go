package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/supervise"
)

func TestStudioGroupHoldReviewsSayTheirLimitsInTwoLines(t *testing.T) {
	count := func(n int) *int { return &n }
	stop := func(now bool) *stopChoices {
		return &stopChoices{Immediately: now, Options: []stopOption{{Label: "Stop the Conversation"}}}
	}
	unsure := " This review cannot confirm that the sessions stopped."
	ends := "Nothing is sent to a stopped loop until you resume it. Lanes keep running."
	expiry := []dockText{txt("If a loop's control record changes."), txt("This review expires soon.")}
	for _, tc := range []struct {
		name, action  string
		items         []panelGroupItem
		first, second string
	}{
		{"all now", "stop", []panelGroupItem{{Fits: true, cutsNow: true, stop: stop(true)}, {Fits: true, cutsNow: true, stop: stop(true)}}, "Running turns are cut off when you confirm, or by a check already running." + unsure, ends},
		{"next checks", "stop", []panelGroupItem{{Fits: true}, {Fits: true}}, "Each loop's next check cuts off a running turn where its agent allows that." + unsure, ends},
		{"mixed", "stop", []panelGroupItem{{Fits: true, cutsNow: true, stop: stop(true)}, {Fits: true}, {why: "already"}, {why: "archived"}}, "Running turns are cut off where the agent allows: 1 loop on confirming, 1 at the next check." + unsure, ends},
		{"left out", "stop", []panelGroupItem{{Fits: true}, {why: "local"}, {why: "local"}, {why: "already"}}, "2 loops are left out, not stopped (under local control). Each loop's next check cuts off a running turn where its agent allows that." + unsure, ends},
		{"no supervisor", "stop", []panelGroupItem{{Fits: true, reach: supervise.StopCutsTurn, loop: dockLoop{Supervisor: "none_recorded"}}, {Fits: true, cutsNow: true, stop: stop(true), loop: dockLoop{Supervisor: "not_answering"}}, {Fits: true, reach: supervise.StopCutsTurn, loop: dockLoop{Supervisor: "answering"}}, {Fits: true, reach: supervise.StopCutsTurn, loop: dockLoop{Supervisor: "none_recorded", CheckedBy: dockCheckedBy{Kind: "ticks"}}}}, "Running turns are cut off where the agent allows: 1 loop on confirming, 3 at the next check. No supervisor is answering for 1 of them, so the next check may not come." + unsure, ends},
		{"queued messages", "stop", []panelGroupItem{{Fits: true, cutsNow: true, stop: &stopChoices{Immediately: true, Queued: count(3)}}, {Fits: true, cutsNow: true, stop: &stopChoices{Immediately: true, Queued: count(1)}}}, "Running turns are cut off when you confirm, or by a check already running." + unsure, "Nothing is sent to a stopped loop until you resume it. Lanes keep running, and 4 queued messages may run."},
		{"pause", "pause", []panelGroupItem{{Fits: true}}, "Nothing is sent to a paused loop until you resume it.", "Sessions are not stopped: running turns, running checks and lanes keep going."},
		{"pause with one left out", "pause", []panelGroupItem{{Fits: true}, {why: "local"}}, "1 loop is left out, not paused (under local control). Nothing is sent to a paused loop until you resume it.", "Sessions are not stopped: running turns, running checks and lanes keep going."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := panelPreview{Action: tc.action, Lines: append([]dockText{txt("The panel's own item line.")}, expiry...)}
			got := studioGroupHoldReview(p, tc.items, "Summary of the loops.")
			lines := reviewTexts(got.Lines)
			if len(lines) != 2 || lines[0] != tc.first || lines[1] != tc.second || caveatPositions(got.Lines) != nil {
				t.Fatalf("lines %q", lines)
			}
			details := strings.Join(reviewTexts(got.Details), "\n")
			for _, want := range []string{"Summary of the loops.", "control record changes", "expires"} {
				if !strings.Contains(details, want) {
					t.Errorf("details lack %q: %s", want, details)
				}
			}
			if strings.Contains(details, "The panel's own item line.") {
				t.Errorf("details repeat the panel's wording: %s", details)
			}
		})
	}
}

func TestStudioGroupDetailsAgreeWithTheLinesInView(t *testing.T) {
	count := func(n int) *int { return &n }
	both := []stopOption{{Label: "Stop the Conversation"}, {Label: "Stop It and Its Lanes", Lanes: true}}
	items := []panelGroupItem{
		{Name: "example-a", Fits: true, reach: supervise.StopCutsTurn, stop: &stopChoices{Options: both}},
		{Name: "example-b", Fits: true, reach: supervise.StopCutsTurn, stop: &stopChoices{Immediately: true, Lanes: count(2), Options: both}, loop: dockLoop{nativeLanes: 1}},
		{Name: "example-c", Fits: true, reach: supervise.StopOnlyNextSend},
		{Name: "example-d", Fits: true, reach: supervise.StopOnlyChecks, loop: dockLoop{Observed: true}},
		{Name: "example-e", Fits: true, reach: supervise.StopCutsTurn, loop: dockLoop{nativeLanes: 1, nativeUnsure: true}},
		{Name: "example-f", why: "already"},
		{Name: "example-g", Fits: true, outside: outsideFolder},
		{Name: "example-h", Fits: true, outside: outsideConfig},
		{Name: "example-i", Fits: true, outside: outsideControls},
	}
	for range 6 {
		items = append(items, panelGroupItem{Name: "example-more", Fits: true, reach: supervise.StopCutsTurn})
	}
	items = append(items, panelGroupItem{Name: "example-local", why: "local"})
	got := studioGroupItemLines(items, "stop")
	want := []string{
		"example-local will not be stopped: it is under a local control record.",
		"example-g will be stopped; that is saved outside its own controls, because looptender does not know which folder holds its state.",
		"example-h will be stopped; that is saved outside its own controls, because its configuration cannot be used now.",
		"example-i will be stopped; that is saved outside its own controls, because its own controls cannot be used now.",
		"example-a will be stopped; its lanes could not be counted from here, and any running keep running.",
		"example-b will be stopped; 3 of its lanes will keep running.",
		"example-c will be sent nothing more; a running turn finishes.",
		"example-d will no longer be checked; its session is never stopped.",
		"example-e will be stopped; at least 1 of its lanes will keep running, and others could not be read.",
		"example-f is already stopped.",
		"example-more will be stopped.",
		"example-more will be stopped.",
		"And 4 more.",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s", strings.Join(got, "\n"))
	}
}

func TestStudioGroupResultsNameEveryLoopThatWasNotStopped(t *testing.T) {
	items := []panelGroupItem{
		{Key: "a", Name: "example-a", Fits: true, reach: supervise.StopCutsTurn},
		{Key: "b", Name: "example-b", Fits: true, loop: dockLoop{Observed: true}},
		{Key: "c", Name: "example-c", Fits: true, reach: supervise.StopOnlyNextSend},
		{Key: "y", Name: "example-y", why: "local"},
		{Key: "z", Name: "example-z", why: "local"},
	}
	var loops []panelLoopTo
	for _, it := range items[:3] {
		loops = append(loops, panelLoopTo{Key: it.Key, Name: it.Name, Outcome: "done", Text: it.Name + ": stop requested; its next check carries it out."})
	}
	got := studioGroupResult("stop", panelGroupTotal("stop", panelGroupResult{Loops: loops}), items)
	if got.Outcome != "partial" || !strings.Contains(got.Text, "1 of them is only observed, so its session was not stopped.") || !strings.Contains(got.Text, "1 of them cannot be stopped mid-turn, so a running turn finishes.") || !strings.HasSuffix(got.Text, "2 loops were left out and not stopped (under local control).") {
		t.Errorf("%s: %s", got.Outcome, got.Text)
	}
	want := []string{
		"example-y: left out, not stopped; it is under a local control record, which only its own coordinator changes.",
		"example-z: left out, not stopped; it is under a local control record, which only its own coordinator changes.",
		"example-a: stop requested; its next check carries it out.",
		"example-b: no longer checked; its session was not stopped.",
		"example-c: sent nothing more; a running turn finishes.",
	}
	if strings.Join(got.Lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("lines:\n%s", strings.Join(got.Lines, "\n"))
	}
	plain := panelGroupTotal("pause", panelGroupResult{Loops: loops[:1]})
	if same := studioGroupResult("pause", plain, items[:1]); same.Outcome != "done" || same.Text != plain.Text {
		t.Errorf("nothing was left out: %+v", same)
	}
}

func nameAnotherLoop(t *testing.T, path string) {
	t.Helper()
	body := "version: 1\nloop:\n  name: example-another-loop\n  state_dir: " + filepath.Join(t.TempDir(), "state") + "\n  adapter: bb\n  provider: example\n  bb: {thread: thr_example, cli: nonexistent-provider-fixture}\n  prompt_file: task.txt\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestHoldingAllFromStudioNeverHidesALoopItLeftOut(t *testing.T) {
	for _, action := range []string{"stop", "pause"} {
		t.Run(action, func(t *testing.T) {
			ownWritableHome(t)
			w, d := newStudioWorld(t, "")
			f, err := registry.Load(d.directory)
			if err != nil {
				t.Fatal(err)
			}
			var open []registry.Entry
			for _, e := range f.Entries {
				if ctl, why := panelReadControl(e.StateDir); why == "" && !ctl.Stop && !ctl.Paused {
					open = append(open, e)
				}
			}
			if len(open) < 5 {
				t.Fatalf("%d loops can be held", len(open))
			}
			busy, broken, unconfigured, local := open[0], open[1], open[2], open[3]
			nameAnotherLoop(t, unconfigured.ConfigPath)
			if err := os.WriteFile(filepath.Join(local.StateDir, control.FileName), []byte(`["`+control.LocalControlTag+`",{}]`), 0o600); err != nil {
				t.Fatal(err)
			}
			held, err := lock.AcquireNamed(busy.StateDir, lock.Control)
			if err != nil {
				t.Fatal(err)
			}
			defer held.Release()
			if err := os.WriteFile(filepath.Join(broken.StateDir, control.FileName), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			c := w.h.changes
			prep := c.prepareAs("example-session", panelGroupKey, action, true)
			if prep.Preview == nil {
				t.Fatalf("%+v", prep.Result)
			}
			done := panelDone[action]
			if first := reviewTexts(prep.Preview.Lines)[0]; !strings.HasPrefix(first, "1 loop is left out, not "+done+" (under local control).") {
				t.Errorf("first line %q", first)
			}
			details := strings.Join(reviewTexts(prep.Preview.Details), "\n")
			got := c.confirm("example-session", panelGroupKey, action, prep.Preview.Form, holdOptions{})
			if got.Result == nil || got.Result.Outcome != "partial" || !strings.Contains(got.Result.Text, "1 loop was left out and not "+done) {
				t.Fatalf("result %+v", got.Result)
			}
			lines := strings.Join(got.Result.Lines, "\n")
			if !strings.Contains(details, local.Loop+" will not be "+done) || !strings.Contains(lines, local.Loop+": left out, not "+done) {
				t.Errorf("%s is not named:\n%s\n%s", local.Loop, details, lines)
			}
			for _, e := range []registry.Entry{busy, broken, unconfigured} {
				if !slices.ContainsFunc(strings.Split(details, "\n"), func(l string) bool {
					return strings.HasPrefix(l, e.Loop) && strings.Contains(l, " will be "+done+"; that is saved outside its own controls")
				}) {
					t.Errorf("details do not name %s:\n%s", e.Loop, details)
				}
				if !strings.Contains(lines, e.Loop+": "+action+" saved outside the loop's own controls") {
					t.Errorf("the result does not name %s: %q", e.Loop, got.Result.Lines)
				}
				if !heldOutside(e, action) {
					t.Errorf("the %s of %s is not saved", action, e.Loop)
				}
			}
			again, _ := panelGroupReview(t.Context(), d.directory, d, action, dockNow)
			for _, it := range again.items {
				if it.ID != local.ID && it.Fits {
					t.Errorf("%s is offered again: %+v", it.Name, it)
				}
			}
			old := c.prepareAs("example-session", panelGroupKey, action, false)
			if old.Preview != nil {
				if r := c.confirm("example-session", panelGroupKey, action, old.Preview.Form, holdOptions{}); strings.Contains(r.Result.Text, "left out") {
					t.Errorf("the panel's result changed: %q", r.Result.Text)
				}
			}
		})
	}
}

func TestARemoteStudioResultNamesTheLoopsItsReviewLeftOut(t *testing.T) {
	h := newRemoteHarness(t)
	h.pairAndSignIn()
	h.rs.reviewGroup, h.rs.applyGroup = remoteGroupWithOneLeftOut()
	for prefix, want := range map[string]bool{"/api/v2/loops/": true, "/api/loops/": false} {
		if text := remoteHoldAll(t, h, prefix); strings.Contains(text, "1 loop was left out and not stopped (under local control).") != want {
			t.Errorf("%s: %q", prefix, text)
		}
	}
	for prefix, want := range map[string]bool{"/api/v2/loops/": true, "/api/loops/": false} {
		h.rs.reviewGroup = func(_ context.Context, _ string, now time.Time) (panelGroupReviewed, *panelResult) {
			p := panelPreview{ExpiresAt: now.Add(time.Minute)}
			return panelGroupReviewed{preview: p, studio: p, items: []panelGroupItem{{Key: "a", Name: "example-a", Fits: true, cutsNow: true}}}, nil
		}
		h.rs.applyGroup = func(_ context.Context, _ string, targets []panelGroupTarget, _ map[string]string, _ bool) panelGroupResult {
			if len(targets) != 1 || targets[0].Now != want {
				t.Errorf("%s: %+v", prefix, targets)
			}
			return panelGroupResult{Outcome: "done", Text: "Stopped 1 loop now."}
		}
		remoteHoldAll(t, h, prefix)
	}
}

func TestTheGroupReviewReadsEachLoopsStateAndReach(t *testing.T) {
	_, d := newStudioWorld(t, "")
	g, refused := panelGroupReview(context.Background(), d.directory, d, "stop", dockNow)
	if refused != nil {
		t.Fatalf("%+v", refused)
	}
	for _, it := range g.items {
		if it.loop.Key != it.Key || (it.Fits && (it.loop.Supervisor == "" || it.reach != supervise.StopCutsTurn)) {
			t.Errorf("%s lacks its loop state: supervisor %q, reach %s", it.Name, it.loop.Supervisor, it.reach)
		}
	}
}

func remoteGroupWithOneLeftOut() (func(context.Context, string, time.Time) (panelGroupReviewed, *panelResult), func(context.Context, string, []panelGroupTarget, map[string]string, bool) panelGroupResult) {
	review := func(_ context.Context, _ string, now time.Time) (panelGroupReviewed, *panelResult) {
		p := panelPreview{ExpiresAt: now.Add(time.Minute)}
		return panelGroupReviewed{preview: p, studio: p, items: []panelGroupItem{{Key: "a", Name: "example-a", Fits: true}, {Key: "y", Name: "example-y", why: "local"}}}, nil
	}
	apply := func(context.Context, string, []panelGroupTarget, map[string]string, bool) panelGroupResult {
		return panelGroupResult{Outcome: "done", Text: "Stopped 1 loop now."}
	}
	return review, apply
}

func remoteHoldAll(t *testing.T, h *remoteHarness, prefix string) string {
	t.Helper()
	rec := h.do(http.MethodPost, prefix+panelGroupKey+"/prepare", map[string]string{"action": "stop"}, nil)
	var reply remotePrepareReply
	if json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Preview == nil {
		t.Fatalf("%s: %d %s", prefix, rec.Code, rec.Body)
	}
	rec = h.do(http.MethodPost, prefix+panelGroupKey+"/confirm", map[string]string{"action": "stop", "form": reply.Preview.Form}, nil)
	reply = remotePrepareReply{}
	if json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Result == nil {
		t.Fatalf("%s: %d %s", prefix, rec.Code, rec.Body)
	}
	return reply.Result.Text
}

func TestStudioStopAllActsAtOnceWhereASingleStopDoes(t *testing.T) {
	targets := []panelGroupTarget{{Key: "bb", Now: true}, {Key: "headless"}, {Key: "process"}}
	items := []panelGroupItem{{Key: "bb", cutsNow: true}, {Key: "headless", cutsNow: true}, {Key: "process", reach: supervise.StopOnlyNextSend}}
	got := studioGroupTargets(targets, items)
	if !got[0].Now || !got[1].Now || got[2].Now || targets[1].Now {
		t.Fatalf("%+v, %+v", got, targets)
	}
}

func TestEveryRefusalOfAHoldIsForeseenByTheGroupReview(t *testing.T) {
	src, err := os.ReadFile("client_hold.go")
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(src), "func applyClientHoldWith(")
	end := strings.Index(string(src)[start:], "\nfunc ") + start
	codes := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?:fail\(|Issues, )"([a-z_]+)"`).FindAllStringSubmatch(string(src)[start:end], -1) {
		codes[m[1]] = true
	}
	foreseen := map[string]string{
		"binding_unavailable":    outsideConfig,
		"local_hold_unavailable": "local",
		"control_unavailable":    outsideControls,
		"busy":                   outsideControls,
	}
	afterReview := map[string]string{
		"cancelled":                           "the request was cut off",
		"registration_changed":                "changed after the review; Details warn of it",
		"binding_changed":                     "changed after the review; Details warn of it",
		"observation_changed":                 "changed after the review; Details warn of it",
		"registry_unavailable":                "the whole review is refused",
		controlLockIssue:                      "says what to remove",
		"control_or_registration_unavailable": "an error no review can foresee",
		"local_staging_cleanup_unconfirmed":   "only after a local hold, which Studio never saves",
		"incident_history_unavailable":        "not a refusal: the hold was saved",
		"run_history_unavailable":             "not a refusal: the hold was saved",
		"stop_now_failed":                     "not a refusal: the stop was saved",
	}
	if len(codes) < 10 {
		t.Fatalf("read only %d refusal codes from client_hold.go: %v", len(codes), codes)
	}
	for code := range codes {
		if foreseen[code] == "" && afterReview[code] == "" {
			t.Errorf("confirm can return %q, and neither the review nor this table accounts for it", code)
		}
	}
	setups := map[string]func(t *testing.T, e registry.Entry) func(){
		"binding_unavailable": func(t *testing.T, e registry.Entry) func() {
			nameAnotherLoop(t, e.ConfigPath)
			return func() {}
		},
		"local_hold_unavailable": func(t *testing.T, e registry.Entry) func() {
			if err := os.WriteFile(filepath.Join(e.StateDir, control.FileName), []byte(`["`+control.LocalControlTag+`",{}]`), 0o600); err != nil {
				t.Fatal(err)
			}
			return func() {}
		},
		"control_unavailable": func(t *testing.T, e registry.Entry) func() {
			if err := os.WriteFile(filepath.Join(e.StateDir, control.FileName), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			return func() {}
		},
		"busy": func(t *testing.T, e registry.Entry) func() {
			held, err := lock.AcquireNamed(e.StateDir, lock.Control)
			if err != nil {
				t.Fatal(err)
			}
			return func() { held.Release() }
		},
	}
	for code, why := range foreseen {
		for _, action := range []string{"stop", "pause"} {
			t.Run(code+"/"+action, func(t *testing.T) {
				ownWritableHome(t)
				_, d := newStudioWorld(t, "")
				f, err := registry.Load(d.directory)
				if err != nil {
					t.Fatal(err)
				}
				var e registry.Entry
				for _, c := range f.Entries {
					if ctl, why := panelReadControl(c.StateDir); why == "" && !ctl.Stop && !ctl.Paused {
						e = c
						break
					}
				}
				release := setups[code](t, e)
				defer release()
				g, refused := panelGroupReview(context.Background(), d.directory, d, action, dockNow)
				if refused != nil {
					t.Fatalf("%+v", refused)
				}
				for _, it := range g.items {
					if it.ID == e.ID && (it.Fits != (why != "local") || it.why+it.outside != why) {
						t.Errorf("review: fits %v, why %q, outside %q, want %q", it.Fits, it.why, it.outside, why)
					}
				}
				r, _ := applyClientHoldWith(context.Background(), d.directory, e.ID, action, panelChangeOrigin, "", holdOptions{})
				if why != "local" {
					if r.ControlSave != "confirmed" || !keptOutside(t, e.ConfigPath) {
						t.Errorf("confirm: %+v, want the %s saved outside the controls", r, action)
					}
					return
				}
				if r.ControlSave == "confirmed" || !slices.Contains(r.Issues, code) {
					t.Errorf("confirm: %+v, want %q", r, code)
				}
			})
		}
	}
}

func TestAGroupReviewCountsArchivedAndHeldLoopsBeforeTheirConfiguration(t *testing.T) {
	d, byName := clientReviewWorld(t)
	var entries []registry.Entry
	for _, e := range byName {
		if ctl, why := panelReadControl(e.StateDir); why == "" && !ctl.Stop && !ctl.Paused {
			entries = append(entries, e)
		}
	}
	slices.SortFunc(entries, func(a, b registry.Entry) int { return strings.Compare(a.ID, b.ID) })
	if len(entries) < 3 {
		t.Fatalf("%d open loops", len(entries))
	}
	archived, held := entries[0], entries[1]
	if r, code := applyClientHold(context.Background(), d.directory, archived.ID, "pause"); code != 0 || r.ControlSave != "confirmed" {
		t.Fatalf("%+v", r)
	}
	if _, _, err := control.ArchiveLoop(archived.StateDir, "fictional note", time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	ctl, err := control.Load(held.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	ctl.Stop = true
	if err := control.Save(held.StateDir, ctl); err != nil {
		t.Fatal(err)
	}
	for _, e := range []registry.Entry{archived, held} {
		nameAnotherLoop(t, e.ConfigPath)
	}
	g, refused := panelGroupReview(context.Background(), d.directory, d, "stop", dockNow)
	if refused != nil {
		t.Fatalf("%+v", refused)
	}
	want := map[string]string{archived.ID: "archived", held.ID: "already"}
	for _, it := range g.items {
		if w, ok := want[it.ID]; ok && it.why != w {
			t.Errorf("%s is counted as %q, want %q", it.Name, it.why, w)
		}
	}
	if first := reviewTexts(g.studio.Lines)[0]; strings.Contains(first, "left out") {
		t.Errorf("an archived or already stopped loop is listed as left out: %q", first)
	}

	var rest []registry.Entry
	for _, e := range byName {
		if ctl, why := panelReadControl(e.StateDir); why == "" && !ctl.Stop && e.ID != archived.ID {
			rest = append(rest, e)
		}
	}
	for _, e := range rest {
		if err := os.WriteFile(filepath.Join(e.StateDir, control.FileName), []byte(`["`+control.LocalControlTag+`",{}]`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_, refused = panelGroupReview(context.Background(), d.directory, d, "stop", dockNow)
	if refused == nil || refused.Retry || !strings.Contains(refused.Text, "cannot be stopped from here while a local control record holds them") {
		t.Fatalf("a refusal Retry cannot fix offers it: %+v", refused)
	}
}

func TestARemoteStudioStopAllActsAtOnceOnlyFromStudio(t *testing.T) {
	for prefix, want := range map[string]bool{"/api/v2/loops/": true, "/api/loops/": false} {
		h := newRemoteHarness(t)
		h.pairAndSignIn()
		h.rs.reviewGroup = func(_ context.Context, _ string, now time.Time) (panelGroupReviewed, *panelResult) {
			p := panelPreview{ExpiresAt: now.Add(time.Minute)}
			return panelGroupReviewed{preview: p, studio: p, items: []panelGroupItem{{Key: "a", Name: "example-a", Fits: true, cutsNow: true}}}, nil
		}
		var got []panelGroupTarget
		h.rs.applyGroup = func(_ context.Context, _ string, targets []panelGroupTarget, _ map[string]string, _ bool) panelGroupResult {
			got = targets
			return panelGroupResult{Outcome: "done", Text: "Stopped 1 loop now."}
		}
		remoteHoldAll(t, h, prefix)
		if len(got) != 1 || got[0].Now != want {
			t.Errorf("%s: targets %+v", prefix, got)
		}
	}
}
