package main

import (
	"encoding/json"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/prompt"
)

func TestDockCallsADisabledLoopOffLikeStatus(t *testing.T) {
	for name, c := range map[string]*clientControls{
		"disabled and completed": {Enabled: false, Completed: true},
		"disabled and stopped":   {Enabled: false, Stop: true},
		"disabled and paused":    {Enabled: false, Paused: true},
		"disabled and awaiting":  {Enabled: false, AwaitingUser: true},
	} {
		l, _ := projectDockLoop(dockEvidence{controls: c}.input(), dockNow, defaultStaleAfter, false)
		if l.State != "off" || l.Phrase != "Off" {
			t.Errorf("%s: %s %q", name, l.State, l.Phrase)
		}
	}
	for want, c := range map[string]*clientControls{"finished": {Enabled: true, Completed: true}, "stopped": {Enabled: true, Stop: true}, "paused": {Enabled: true, Paused: true}} {
		if l, _ := projectDockLoop(dockEvidence{controls: c}.input(), dockNow, defaultStaleAfter, false); l.State != want {
			t.Errorf("%s: %s", want, l.State)
		}
	}
}

func TestDockLimitWaitCarriesTheDeadlineAndHoldNotes(t *testing.T) {
	reset := dockNow.Add(100 * time.Hour)
	in := dockEvidence{controls: &clientControls{Enabled: true, Paused: true}, status: func(s *statusOut) {
		s.LimitWait = limitWaitStatus{State: "not_subscribed", Target: "primary", ResetsAt: &reset, DetectedAt: &reset, Reason: "limit_no_fallback", ResetAfterDeadline: true, Held: "paused"}
	}}.input()
	l, _ := projectDockLoop(in, dockNow, defaultStaleAfter, false)
	if l.LimitWait == nil || !l.LimitWait.AfterDeadline {
		t.Fatalf("%+v", l.LimitWait)
	}
	note := l.LimitWait.Note.render(dockNow)
	for _, want := range []string{"reset falls after this loop's deadline", "will be held by the deadline", "The loop is held (paused)", "may be out of date"} {
		if !strings.Contains(note, want) {
			t.Errorf("note lacks %q: %s", want, note)
		}
	}
	in = dockEvidence{controls: &clientControls{Enabled: true}, status: func(s *statusOut) {
		s.LimitWait = limitWaitStatus{State: "not_subscribed", Target: "primary", ResetsAt: &reset, DetectedAt: &reset}
	}}.input()
	if l, _ := projectDockLoop(in, dockNow, defaultStaleAfter, false); l.LimitWait == nil || len(l.LimitWait.Note) != 0 || l.LimitWait.AfterDeadline {
		t.Fatalf("%+v", l.LimitWait)
	}
}

func TestDockShowsTheWakePolicyWarningWithoutAPath(t *testing.T) {
	for name, c := range map[string]struct {
		w    *wakePolicyStatus
		want string
	}{
		"hand-edited":       {&wakePolicyStatus{PolicyState: prompt.PolicyState{Source: prompt.PolicyCustom}}, "hand-edited"},
		"not recorded":      {&wakePolicyStatus{PolicyState: prompt.PolicyState{Source: prompt.PolicyGenerated, FileVersion: 4}}, "version 4 but is not recorded as following"},
		"edited after":      {&wakePolicyStatus{PolicyState: prompt.PolicyState{Source: prompt.PolicyGenerated, Recorded: true}}, "edited after it was recorded"},
		"another program":   {&wakePolicyStatus{PolicyState: prompt.PolicyState{Source: prompt.PolicyFollowing}, CommandPrograms: []promptCommandFinding{{Path: "/private/example/old/keepgoing", Verdict: prefixOtherBuild}}}, "not the one installed"},
		"prefix is missing": {&wakePolicyStatus{PolicyState: prompt.PolicyState{Source: prompt.PolicyFollowing}, CommandPrefix: prefixMissing}, "does not exist"},
		"not all checked":   {&wakePolicyStatus{PolicyState: prompt.PolicyState{Source: prompt.PolicyFollowing}, CommandProgramsNotLooked: 3}, "Not every program"},
	} {
		got := dockWakePolicyText(c.w).render(dockNow)
		if !strings.Contains(got, c.want) || strings.Contains(got, "/private/") {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := dockWakePolicyText(&wakePolicyStatus{PolicyState: prompt.PolicyState{Source: prompt.PolicyFollowing}}); len(got) != 0 {
		t.Errorf("a loop that follows updates is warned: %v", got)
	}
	if got := dockWakePolicyText(nil); got != nil {
		t.Error("nil status")
	}
	in := dockEvidence{controls: &clientControls{Enabled: true}, status: func(s *statusOut) {
		s.WakePolicy = &wakePolicyStatus{PolicyState: prompt.PolicyState{Source: prompt.PolicyCustom}}
	}}.input()
	if l, _ := projectDockLoop(in, dockNow, defaultStaleAfter, false); len(l.WakePolicy) == 0 {
		t.Error("the loop view carries no wake-policy warning")
	}
}

func TestDockNoteHidesAbsolutePathsAndAddressesButShowsRelativePaths(t *testing.T) {
	got, hid := dockMaskNote("Read docs/reference/PLAN.md, then /Users/example/work/file.txt, ~/notes.md and http://localhost:8080/x or www.example.com/a")
	if !hid || !strings.Contains(got, "docs/reference/PLAN.md") || strings.Contains(got, "/Users/example") || strings.Contains(got, "localhost") || strings.Contains(got, "~/notes") || strings.Contains(got, "www.example") {
		t.Fatalf("%s", got)
	}
	if js := dockUIText(t, "dock.js"); !strings.Contains(js, `an absolute or home path (a /, ~/, ~name, C:\\ or C:/ or \\ path, with its spaces when each word after the first starts with a capital letter, a digit or a bracket, also one that contains .. or starts with Users, home or root, with / or \\ between its parts, a \\\\server\\share path, and a path with %2F or %5C in it)`) || !strings.Contains(js, "IPv4 or IPv6 address") || !strings.Contains(js, "user name and password before a host") || !strings.Contains(js, `another relative path such as docs/plan.md or docs\\plan.md is shown`) {
		t.Error("the page's copy does not say what is hidden")
	}
}

func TestDockCSSKeepsTheUsageTableAndBannerFromCoveringContent(t *testing.T) {
	css := dockUIText(t, "dock.css")
	for _, want := range []string{".table-wrap { margin-top: 0.75rem; max-inline-size: 100%; min-inline-size: 0; overflow-x: auto; }", ".pane, .panel { min-inline-size: 0; }", "@media (max-width: 34rem) { body.has-banner { padding-bottom: 14rem; } }"} {
		if !strings.Contains(css, want) {
			t.Errorf("dock.css lacks %q", want)
		}
	}
}

func TestDockPageVariantKeysExistInTheLoopJSON(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "dock_page_variant_keys.json"))
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	if err := json.Unmarshal(raw, &keys); err != nil || len(keys) < 20 {
		t.Fatalf("%v %d", err, len(keys))
	}
	for _, path := range keys {
		typ := reflect.TypeOf(dockLoop{})
		for _, part := range strings.Split(path, ".") {
			for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice {
				typ = typ.Elem()
			}
			if typ.Kind() != reflect.Struct {
				t.Errorf("%s: %q is not inside a struct (%s)", path, part, typ)
				break
			}
			var next reflect.Type
			for i := 0; i < typ.NumField(); i++ {
				if name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ","); name == part {
					next = typ.Field(i).Type
				}
			}
			if next == nil {
				t.Errorf("%s: dockLoop's JSON has no field %q", path, part)
				break
			}
			typ = next
		}
	}
}

func TestDockNoteMaskingFollowsTheCopyExactly(t *testing.T) {
	hidden := map[string]string{
		"user name and password":                "see user:pass@host.example/path now",
		"user name and password, port":          "see admin:hunter2@db.example:5432 now",
		"a path that goes up":                   "see ../secret/b.txt now",
		"a path that goes up, deeper":           "see docs/../../etc/passwd now",
		"home directory without slash":          "see Users/example/work/x.txt now",
		"home directory, lower case":            "see home/example/x now",
		"root's home":                           "see root/.ssh/id now",
		"a UNC path":                            `see \\server\share\a.txt now`,
		"a bracketed IPv6 address":              "listening on [::1]:80 now",
		"a bare IPv6 address":                   "see fe80::1 now",
		"a full IPv6 address":                   "see 2001:db8:0:0:0:0:0:1 now",
		"a backslash path from the root":        `see \Users\example\work\x.txt now`,
		"a backslash path that goes up":         `see ..\secret\b.txt now`,
		"a backslash path that goes up, deeper": `see docs\..\..\etc\passwd now`,
		"a home directory with backslashes":     `see Users\example\work\x.txt now`,
		"a lower case home with backslashes":    `see home\example\x now`,
		"another user's home":                   "see ~example/work/x.txt now",
		"another user's home, alone":            "cd ~example then",
		"another user's home, backslash":        `see ~example\work now`,
		"a drive path with forward slashes":     "see C:/Users/example/file.txt now",
		"a lower case drive, forward slashes":   "see c:/Users/example now",
		"a drive path with spaces":              `see C:\Program Files\App\x.exe now`,
		"a drive path with a bracket":           `see C:\Program Files (x86)\App\x.exe now`,
		"a path with spaces, forward slashes":   "see /home/example/My Documents/x.txt now",
		"a percent-encoded path":                "see %2Fhome%2Fexample%2Fx now",
		"a percent-encoded path, lower case":    "see %2fhome%2fexample%5cx now",
	}
	for name, note := range hidden {
		got, hid := dockMaskNote(note)
		if !hid || !strings.Contains(got, dockNoteHidden) {
			t.Errorf("%s: %q was not hidden: %q", name, note, got)
			continue
		}
		for _, secret := range []string{"user:", "pass@", "hunter2", "admin", "secret", "passwd", "example/work", "id now", "server", "fe80", "2001", "[::1]", "Program", "Files", "x86", "App", "Documents", "x.txt", "file.txt", "%2F", "%2f"} {
			if strings.Contains(note, secret) && strings.Contains(got, secret) {
				t.Errorf("%s: %q still shows %q: %q", name, note, secret, got)
			}
		}
	}
	shown := []string{
		"see docs/reference/PLAN.md now", "version 1.2.3 and v0.2.0", "at 12:30:45 the check ran", "ratio 3:1 or 10:30",
		"see src/app/main.go and pkg/x", "go to the home page", "ratio a:b and 5:/ ok", "100% sure, 50% done", "root cause", "users like it", "a/b/c",
		`see docs\plan.md and src\app\main.go`, "about ~5 min or ~3 times", "a ~ b and ~ c", "line one\\n and two",
	}
	for _, note := range shown {
		got, hid := dockMaskNote(note)
		if hid {
			t.Errorf("%q was hidden: %q", note, got)
		}
	}
}

func TestDockStateWordAgreesWithStatusForEveryControlCombination(t *testing.T) {
	want := map[string]string{"disabled": "off", "stop requested": "stopped", "paused": "paused", "awaiting user": "waiting_for_you", "completed": "finished"}
	for bits := 0; bits < 32; bits++ {
		c := &clientControls{Enabled: bits&1 != 0, Paused: bits&2 != 0, Stop: bits&4 != 0, AwaitingUser: bits&8 != 0, Completed: bits&16 != 0}
		word := control.File{Enabled: c.Enabled, Paused: c.Paused, Stop: c.Stop, AwaitingUser: c.AwaitingUser, Completed: c.Completed}.Summary()
		in := dockEvidence{controls: c}.input()
		l, need := projectDockLoop(in, dockNow, defaultStaleAfter, false)
		wantNeed := c.Enabled && !c.Stop && !c.Completed && c.AwaitingUser
		if (need != nil) != wantNeed {
			t.Errorf("%+v: needs-you membership is %v, want %v", *c, need != nil, wantNeed)
		}
		r := buildDockReport([]dockInput{in}, dockNow, time.Minute, defaultStaleAfter, false, true, 0, true)
		if (len(r.NeedsYou) == 1) != wantNeed || buildPanelList(r).Loops[0].NeedsYou != wantNeed {
			t.Errorf("%+v: the report lists %d needs and panel list says %v, want %v", *c, len(r.NeedsYou), buildPanelList(r).Loops[0].NeedsYou, wantNeed)
		}
		if c.Enabled && c.Paused && !c.Stop && !c.Completed && c.AwaitingUser {
			if l.State != "paused" || l.Phrase != "Paused \u00B7 also waiting for you" || l.AlsoWaiting == "" || !strings.Contains(l.Detail, "Also waiting for you: ") {
				t.Errorf("%+v: paused and waiting reads %s %q %q", *c, l.State, l.Phrase, l.AlsoWaiting)
			}
		} else if l.AlsoWaiting != "" {
			t.Errorf("%+v: also waiting where it is not paused and waiting", *c)
		}
		if c.Enabled && !c.Stop && !c.Paused && c.AwaitingUser && c.Completed {
			if l.State != "finished" || need != nil {
				t.Errorf("%+v: completed with an awaiting flag reads %s", *c, l.State)
			}
			continue
		}
		if w, ok := want[word]; ok {
			if l.State != w {
				t.Errorf("%+v: status says %q, the panel says %s (%q)", *c, word, l.State, l.Phrase)
			}
		} else if l.State == "off" || l.State == "stopped" || l.State == "paused" || l.State == "finished" || l.State == "waiting_for_you" {
			t.Errorf("%+v: status says %q, the panel says %s", *c, word, l.State)
		}
	}
	if l, _ := projectDockLoop(dockEvidence{controls: &clientControls{Enabled: true, Completed: true, Paused: true}}.input(), dockNow, defaultStaleAfter, false); l.State != "paused" {
		t.Errorf("completed and paused reads %s", l.State)
	}
	in := dockEvidence{controls: &clientControls{Enabled: true}}.input()
	in.Client.Snapshot.ControlState = "superseded"
	if l, _ := projectDockLoop(in, dockNow, defaultStaleAfter, false); l.Phrase != "Superseded" || l.State != "off" {
		t.Errorf("superseded reads %s %q", l.State, l.Phrase)
	}
	rSup := buildDockReport([]dockInput{in}, dockNow, time.Minute, defaultStaleAfter, false, true, 0, true)
	if !buildPanelList(rSup).Loops[0].Superseded {
		t.Errorf("panel list superseded = false, want true")
	}
	arch := dockEvidence{controls: &clientControls{Enabled: false}}.input()
	arch.Client.Snapshot.Archived = &archiveView{At: dockNow, ContinuedIn: &continuedRef{Key: "l0123456789ab"}}
	plain := dockEvidence{controls: &clientControls{Enabled: true}}.input()
	rArch := buildDockReport([]dockInput{arch, plain}, dockNow, time.Minute, defaultStaleAfter, false, true, 0, true)
	pl := buildPanelList(rArch)
	if !pl.Loops[0].Superseded && !pl.Loops[1].Superseded {
		t.Errorf("archived continued loop not marked superseded: %+v", pl.Loops)
	}
	var gotArch, gotPlain bool
	for _, row := range pl.Loops {
		if row.State == "archived" {
			gotArch = row.Superseded
		} else {
			gotPlain = row.Superseded
		}
	}
	if !gotArch || gotPlain {
		t.Errorf("gotArch=%v (want true), gotPlain=%v (want false)", gotArch, gotPlain)
	}
}

func TestDockPausedAndWaitingSortsWithTheLoopsThatNeedYou(t *testing.T) {
	waiting := dockEvidence{controls: &clientControls{Enabled: true, Paused: true, AwaitingUser: true}}.input()
	waiting.Entry.ID, waiting.Entry.Loop = "loop_00000000000000000000000000000001", "zz-paused-and-waiting"
	fine := dockEvidence{controls: &clientControls{Enabled: true}}.input()
	fine.Entry.ID, fine.Entry.Loop = "loop_00000000000000000000000000000002", "aa-supervising"
	r := buildDockReport([]dockInput{fine, waiting}, dockNow, time.Minute, defaultStaleAfter, false, true, 0, true)
	if r.Loops[0].Name != "zz-paused-and-waiting" || len(r.NeedsYou) != 1 {
		t.Fatalf("%q first, %d needs", r.Loops[0].Name, len(r.NeedsYou))
	}
}

func TestDockSaysHowALoopIsCheckedWhateverItsHolds(t *testing.T) {
	at := func(c *clientControls, daemon daemonStatus, sch scheduleStatus, service string) dockCheckedBy {
		in := dockEvidence{controls: c, status: func(s *statusOut) { s.Schedule = sch }}.input()
		in.Client.Snapshot.Daemon = daemon
		in.ServiceFile = service
		l, _ := projectDockLoop(in, dockNow, defaultStaleAfter, false)
		return l.CheckedBy
	}
	ago := func(d time.Duration) *time.Time { x := dockNow.Add(-d); return &x }
	none, notRec := daemonStatus{State: "not_recorded"}, daemonStatus{State: "not_recorded"}
	for name, held := range map[string]*clientControls{"paused": {Enabled: true, Paused: true}, "awaiting": {Enabled: true, AwaitingUser: true}, "stopped": {Enabled: true, Stop: true}, "finished": {Enabled: true, Completed: true}, "off": {Enabled: false}, "running": {Enabled: true}} {
		for label, sch := range map[string]scheduleStatus{
			"a cadence known and a recent check":      {CheckedBy: "ticks", LastCheckAt: ago(9 * time.Minute)},
			"a weekly cadence, checked two hours ago": {CheckedBy: "ticks", LastCheckAt: ago(2 * time.Hour)},
		} {
			if got := at(held, notRec, sch, ""); got.Kind != "ticks" || !strings.Contains(got.Text, "Checked by ticks from a scheduler not on record") {
				t.Errorf("%s, %s: %+v", name, label, got)
			}
		}
		for label, sch := range map[string]scheduleStatus{
			"one manual tick 20 minutes ago (no cadence)":      {LastCheckAt: ago(20 * time.Minute)},
			"a 5-minute scheduler that stopped 25 minutes ago": {LastCheckAt: ago(25 * time.Minute), GapsSeen: 5},
			"a check long ago": {LastCheckAt: ago(5 * time.Hour)},
		} {
			if got := at(held, notRec, sch, ""); got.Kind != "none" || got.Text != "Nothing on record checks it." {
				t.Errorf("%s, %s: %+v", name, label, got)
			}
		}
		if got := at(held, none, scheduleStatus{}, ""); got.Kind != "none" || got.Text != "Not checked yet." {
			t.Errorf("%s never checked, in the grace period: %+v", name, got)
		}
		if got := at(held, none, scheduleStatus{Overdue: true}, ""); got.Kind != "none" || got.Text != "Nothing on record checks it." {
			t.Errorf("%s never checked, overdue: %+v", name, got)
		}
		if got := at(held, daemonStatus{State: "responsive"}, scheduleStatus{CheckedBy: "ticks"}, ""); got.Kind != "daemon" || got.Text != "Checked by its daemon." {
			t.Errorf("%s with a daemon: %+v", name, got)
		}
		if got := at(held, daemonStatus{State: "responsive"}, scheduleStatus{}, "same_file"); got.Kind != "service" {
			t.Errorf("%s with a service: %+v", name, got)
		}
		if got := at(held, daemonStatus{State: "skipped"}, scheduleStatus{}, ""); got.Kind != "unknown" || got.Text != "Its scheduler was not asked." {
			t.Errorf("%s offline: %+v", name, got)
		}
		if got := at(held, daemonStatus{State: "unavailable"}, scheduleStatus{CheckedBy: "ticks"}, ""); got.Kind != "unknown" || got.Text != "Its scheduler did not answer." {
			t.Errorf("%s with a scheduler that did not answer: %+v", name, got)
		}
	}
	if l, _ := projectDockLoop(dockEvidence{controls: &clientControls{Enabled: true}, noSnap: true}.input(), dockNow, defaultStaleAfter, false); l.CheckedBy.Kind != "unknown" || l.CheckedBy.Text != "How it is checked is unknown." {
		t.Errorf("an unread loop: %+v", l.CheckedBy)
	}
}

func TestDockCheckedLineAndNextCheckNeverContradict(t *testing.T) {
	now := dockNow
	started := now.Add(-48 * time.Hour)
	for _, daemon := range []string{"not_recorded", "responsive", "skipped", "unavailable"} {
		for _, cadence := range []string{"known", "unknown"} {
			for _, last := range []string{"fresh", "stale", "none"} {
				var st state.File
				switch last {
				case "fresh":
					st.CheckedAt = now.Add(-9 * time.Minute)
				case "stale":
					st.CheckedAt = now.Add(-5 * time.Hour)
				}
				if cadence == "known" {
					st.ScheduleGaps = []time.Duration{5 * time.Minute, 5 * time.Minute, 5 * time.Minute, 5 * time.Minute, 5 * time.Minute}
				}
				d := &daemonStatus{State: daemon}
				if daemon == "responsive" {
					d.StartedAt = &started
				}
				loop := &config.Loop{}
				sch := describeSchedule(loop, st, control.File{Enabled: true}, d, now)
				out := &statusOut{Schedule: sch}
				snap := &clientSnapshot{Daemon: *d}
				checked := dockCheckedByOf(snap, out, "")
				next := dockNextCheck(snap, out, now)
				claimsTicks := strings.Contains(next.Detail, "(ticks)") || strings.Contains(next.Detail, "are ticks from")
				name := daemon + "/" + cadence + "/" + last
				if claimsTicks != (checked.Kind == "ticks") {
					t.Errorf("%s: Checked says %q (%s) but the Next check sentence says %q", name, checked.Kind, checked.Text, next.Detail)
				}
				if daemon == "not_recorded" && (checked.Kind == "ticks") != (sch.CheckedBy == "ticks") {
					t.Errorf("%s: ticks is %v where status says %q", name, checked.Kind == "ticks", sch.CheckedBy)
				}
				if daemon == "responsive" && (checked.Kind != "daemon" || claimsTicks) {
					t.Errorf("%s: %+v %q", name, checked, next.Detail)
				}
				if daemon == "not_recorded" && checked.Kind == "none" && strings.Contains(next.Detail, "Checks come from") {
					t.Errorf("%s: %q", name, next.Detail)
				}
			}
		}
	}
}

func TestDockPausedAndWaitingIsNotListedAgainForFailedLanes(t *testing.T) {
	lanes := runsLoop{Blocker: runsBlocker{Availability: blockerListed, Children: []runsChild{{Ref: "child:example1", Status: "error"}}}}
	waiting := dockEvidence{controls: &clientControls{Enabled: true, Paused: true, AwaitingUser: true}}.input()
	waiting.Entry.ID, waiting.Entry.Loop = "loop_00000000000000000000000000000001", "example-paused-and-waiting"
	waiting.RunsKnown, waiting.Runs = true, lanes
	plain := dockEvidence{controls: &clientControls{Enabled: true, Paused: true}}.input()
	plain.Entry.ID, plain.Entry.Loop = "loop_00000000000000000000000000000002", "example-paused"
	plain.RunsKnown, plain.Runs = true, lanes
	held := dockEvidence{controls: &clientControls{Enabled: true, AwaitingUser: true}}.input()
	held.Entry.ID, held.Entry.Loop = "loop_00000000000000000000000000000003", "example-held"
	held.RunsKnown, held.Runs = true, lanes
	r := buildDockReport([]dockInput{waiting, plain, held}, dockNow, 15*time.Second, 30*time.Minute, false, true, 0, true)
	if l := dockLoopNamed(t, r, "example-paused-and-waiting"); l.State != "paused" || l.AlsoWaiting == "" || l.LanesFailed == "" {
		t.Fatalf("%+v", l)
	}
	listed := map[string]bool{}
	for _, w := range r.Worth {
		listed[w.Loop] = true
	}
	if listed["example-paused-and-waiting"] || listed["example-held"] {
		t.Errorf("a loop under Needs you is listed again for its failed lane: %+v", r.Worth)
	}
	if !listed["example-paused"] {
		t.Errorf("a paused loop with a failed lane is not listed: %+v", r.Worth)
	}
}

func TestDockTestingAndRouteWordingKnowAPausedLoopIsAlsoWaiting(t *testing.T) {
	in := dockEvidence{controls: &clientControls{Enabled: true, Paused: true, AwaitingUser: true}}.input()
	l, _ := projectDockLoop(in, dockNow, defaultStaleAfter, false)
	if l.State != "paused" || l.AlsoWaiting == "" {
		t.Fatalf("%+v", l)
	}
	if got := dockUse(l, in.Status).Phrase; got != "Current route, loop paused and waiting for you" {
		t.Errorf("route phrase: %q", got)
	}
	if got := dockTestingOf(dockNoteState(l), in.Status, nil).notWhile; got != "while the loop is paused and held for a person" {
		t.Errorf("test wording: %q", got)
	}
	plain, _ := projectDockLoop(dockEvidence{controls: &clientControls{Enabled: true, Paused: true}}.input(), dockNow, defaultStaleAfter, false)
	if got := dockTestingOf(dockNoteState(plain), nil, nil).notWhile; got != "while the loop is paused" {
		t.Errorf("plain paused: %q", got)
	}
	if got := dockUse(plain, in.Status).Phrase; got != "Current route, loop paused" {
		t.Errorf("plain paused route: %q", got)
	}
}

func TestDockNoteKeepsProseAfterAPathAndStopsAtALowerCaseWord(t *testing.T) {
	got, _ := dockMaskNote(`first C:\a\b and then do it, see /tmp/x and now Done`)
	for _, want := range []string{"and then do it", "and now Done"} {
		if !strings.Contains(got, want) {
			t.Errorf("prose lost: %q", got)
		}
	}
	got, hid := dockMaskNote(`see C:\Documents and Settings\x now`)
	if !hid || strings.Contains(got, "C:") || !strings.Contains(got, "now") {
		t.Errorf("%q", got)
	}
}
