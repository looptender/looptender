package goalinbox

import (
	"strings"
	"testing"
	"time"
)

var noon = time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)

func TestTheNumbersAreTheDesigns(t *testing.T) {
	for _, c := range []struct {
		name      string
		got, want int64
	}{
		{"quiet minutes", int64(QuietWait / time.Minute), 10},
		{"minutes to answer", int64(ReviewLifetime / time.Minute), 60},
		{"reviews a day", ReviewsPerDay, 12},
		{"reviews per goal with the phrase", ReviewsPerGoalWithPhrase, 3},
		{"reviews per goal without the phrase", ReviewsPerGoalWithoutPhrase, 1},
		{"open reviews per device", OpenReviewsPerDevice, 1},
		{"goal bytes", MaxGoalBytes, 65536},
		{"characters shown whole", WholeGoalChars, 1500},
		{"shortest phrase", MinPhraseChars, 2},
		{"longest phrase", MaxPhraseChars, 40},
		{"id bits", IDBytes * 8, 256},
	} {
		if c.got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, c.got, c.want)
		}
	}
	if DefaultPhrase != "build it" {
		t.Errorf("default phrase %q", DefaultPhrase)
	}
}

func TestNormalPhrase(t *testing.T) {
	for _, c := range []struct {
		name, in, want string
		ok             bool
	}{
		{"the default", "build it", "build it", true},
		{"spaces around", "  ready to build \t", "ready to build", true},
		{"two characters", "go", "go", true},
		{"forty characters", strings.Repeat("a", 40), strings.Repeat("a", 40), true},
		{"forty accented characters", strings.Repeat("é", 40), strings.Repeat("é", 40), true},
		{"one character", "g", "", false},
		{"forty-one characters", strings.Repeat("a", 41), "", false},
		{"empty", "", "", false},
		{"only spaces", "   ", "", false},
		{"two lines", "build\nit", "", false},
		{"a carriage return inside", "build\rit", "", false},
		{"a control character", "build\x07it", "", false},
		{"not text", "build\xffit", "", false},
	} {
		got, ok := NormalPhrase(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: got %q %v, want %q %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

func TestSplitGoal(t *testing.T) {
	for _, c := range []struct {
		name, text, phrase, goal string
		has                      bool
	}{
		{"phrase last", "Add a page.\nbuild it", "build it", "Add a page.", true},
		{"phrase then a newline", "Add a page.\nbuild it\n", "build it", "Add a page.", true},
		{"phrase then blank lines", "Add a page.\n\nbuild it\n\n  \n", "build it", "Add a page.", true},
		{"windows line ends", "Add a page.\r\nbuild it\r\n", "build it", "Add a page.", true},
		{"capitals", "Add a page.\nBuild It", "build it", "Add a page.", true},
		{"spaces around the line", "Add a page.\n   build it  ", "build it", "Add a page.", true},
		{"a final full stop", "Add a page.\nbuild it.", "build it", "Add a page.", true},
		{"a final exclamation mark", "Add a page.\nBuild it!", "build it", "Add a page.", true},
		{"two final marks", "Add a page.\nbuild it!!", "build it", "Add a page.\nbuild it!!", false},
		{"a space before the mark", "Add a page.\nbuild it .", "build it", "Add a page.\nbuild it .", false},
		{"words before it", "Add a page.\nnow build it", "build it", "Add a page.\nnow build it", false},
		{"a list marker", "Add a page.\n- build it", "build it", "Add a page.\n- build it", false},
		{"phrase not last", "build it\nAdd a page.", "build it", "build it\nAdd a page.", false},
		{"phrase earlier and last", "build it\nAdd a page.\nbuild it", "build it", "build it\nAdd a page.", true},
		{"only the phrase", "build it\n", "build it", "", true},
		{"empty", "", "build it", "", false},
		{"only blank lines", "\n \n\n", "build it", "\n \n\n", false},
		{"another phrase", "Add a page.\n/go", "/go", "Add a page.", true},
		{"a phrase that ends in a mark", "Add a page.\nship it!", "ship it!", "Add a page.", true},
		{"the default when another is chosen", "Add a page.\nbuild it", "/go", "Add a page.\nbuild it", false},
		{"a phrase that is not allowed", "Add a page.\nx", "x", "Add a page.\nx", false},
		{"inner blank lines stay", "One.\n\nTwo.\nbuild it", "build it", "One.\n\nTwo.", true},
	} {
		goal, has := SplitGoal(c.text, c.phrase)
		if goal != c.goal || has != c.has {
			t.Errorf("%s: got %q %v, want %q %v", c.name, goal, has, c.goal, c.has)
		}
	}
}

func TestDecide(t *testing.T) {
	m := time.Minute
	for _, c := range []struct {
		name string
		in   Seen
		want Ready
	}{
		{"phrase last, just saved", Seen{Text: "Add a page.\nbuild it", Phrase: "build it", UnchangedSince: noon, Now: noon}, Ready{ReadyPhrase, NoWait, "Add a page."}},
		{"phrase last, no times at all", Seen{Text: "Add a page.\nbuild it", Phrase: "build it"}, Ready{ReadyPhrase, NoWait, "Add a page."}},
		{"phrase last, two reviews so far", Seen{Text: "Add a page.\nbuild it", Phrase: "build it", ReviewsWithPhrase: 2}, Ready{ReadyPhrase, NoWait, "Add a page."}},
		{"phrase last, three reviews so far", Seen{Text: "Add a page.\nbuild it", Phrase: "build it", ReviewsWithPhrase: 3}, Ready{NotReady, WaitGoalCap, ""}},
		{"phrase last after the one question", Seen{Text: "Add a page.\nbuild it", Phrase: "build it", ReviewsWithoutPhrase: 1}, Ready{ReadyPhrase, NoWait, "Add a page."}},
		{"only the phrase", Seen{Text: "build it", Phrase: "build it"}, Ready{NotReady, WaitEmpty, ""}},
		{"empty", Seen{Text: " \n", Phrase: "build it", UnchangedSince: noon, Now: noon.Add(20 * m)}, Ready{NotReady, WaitEmpty, ""}},
		{"no phrase, nine minutes quiet", Seen{Text: "Add a page.", Phrase: "build it", UnchangedSince: noon, Now: noon.Add(9*m + 59*time.Second)}, Ready{NotReady, WaitQuiet, ""}},
		{"no phrase, ten minutes quiet", Seen{Text: "Add a page.", Phrase: "build it", UnchangedSince: noon, Now: noon.Add(10 * m)}, Ready{ReadyQuiet, NoWait, "Add a page."}},
		{"no phrase, asked once already", Seen{Text: "Add a page.", Phrase: "build it", UnchangedSince: noon, Now: noon.Add(3 * time.Hour), ReviewsWithoutPhrase: 1}, Ready{NotReady, WaitAskedOnce, ""}},
		{"no phrase, three phrase reviews do not stop the one question", Seen{Text: "Add a page.", Phrase: "build it", UnchangedSince: noon, Now: noon.Add(10 * m), ReviewsWithPhrase: 3}, Ready{ReadyQuiet, NoWait, "Add a page."}},
		{"no phrase, no time seen", Seen{Text: "Add a page.", Phrase: "build it", Now: noon}, Ready{NotReady, WaitClockWrong, ""}},
		{"no phrase, no time now", Seen{Text: "Add a page.", Phrase: "build it", UnchangedSince: noon}, Ready{NotReady, WaitClockWrong, ""}},
		{"no phrase, the clock went back", Seen{Text: "Add a page.", Phrase: "build it", UnchangedSince: noon, Now: noon.Add(-m)}, Ready{NotReady, WaitClockWrong, ""}},
		{"a phrase that is not allowed", Seen{Text: "Add a page.\nx", Phrase: "x", UnchangedSince: noon, Now: noon.Add(time.Hour)}, Ready{NotReady, WaitBadPhrase, ""}},
	} {
		if got := Decide(c.in); got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestAdmit(t *testing.T) {
	on := Settings{SourceOn: true, ProjectEnabled: true}
	offer := func(content string, r Readiness) Offer {
		return Offer{Source: "file", Device: "example-mac", Project: "example-app", Content: []byte(content), Phrase: "build it", Readiness: r}
	}
	atCap := strings.Repeat("a", MaxGoalBytes-len("\nbuild it")) + "\nbuild it"
	for _, c := range []struct {
		name string
		o    Offer
		s    Settings
		goal string
		want Refusal
	}{
		{"with the phrase", offer("Add a page.\nbuild it", ReadyPhrase), on, "Add a page.", Accepted},
		{"after the quiet wait", offer("Add a page.", ReadyQuiet), on, "Add a page.", Accepted},
		{"eleven reviews today", offer("Add a page.\nbuild it", ReadyPhrase), Settings{SourceOn: true, ProjectEnabled: true, ReviewsToday: 11}, "Add a page.", Accepted},
		{"twelve reviews today", offer("Add a page.\nbuild it", ReadyPhrase), Settings{SourceOn: true, ProjectEnabled: true, ReviewsToday: 12}, "", RefusedDayCap},
		{"exactly the size cap", offer(atCap, ReadyPhrase), on, atCap[:len(atCap)-len("\nbuild it")], Accepted},
		{"one byte over the cap", offer("a"+atCap, ReadyPhrase), on, "", RefusedTooLarge},
		{"not text", Offer{Source: "file", Device: "example-mac", Project: "example-app", Content: []byte("Add\xff\nbuild it"), Phrase: "build it", Readiness: ReadyPhrase}, on, "", RefusedNotText},
		{"only the phrase", offer("build it\n", ReadyPhrase), on, "", RefusedEmpty},
		{"only spaces", offer(" \n\t\n", ReadyQuiet), on, "", RefusedEmpty},
		{"the source is off", offer("Add a page.\nbuild it", ReadyPhrase), Settings{ProjectEnabled: true}, "", RefusedSourceOff},
		{"paused", offer("Add a page.\nbuild it", ReadyPhrase), Settings{SourceOn: true, ProjectEnabled: true, Paused: true}, "", RefusedPaused},
		{"off and paused says off", offer("Add a page.\nbuild it", ReadyPhrase), Settings{Paused: true, ProjectEnabled: true}, "", RefusedSourceOff},
		{"the project is not enabled", offer("Add a page.\nbuild it", ReadyPhrase), Settings{SourceOn: true}, "", RefusedProject},
		{"paused wins over the day cap", offer("Add a page.\nbuild it", ReadyPhrase), Settings{SourceOn: true, ProjectEnabled: true, Paused: true, ReviewsToday: 12}, "", RefusedPaused},
		{"no source name", Offer{Device: "example-mac", Project: "example-app", Content: []byte("Add.\nbuild it"), Phrase: "build it", Readiness: ReadyPhrase}, on, "", RefusedIncomplete},
		{"no device name", Offer{Source: "file", Project: "example-app", Content: []byte("Add.\nbuild it"), Phrase: "build it", Readiness: ReadyPhrase}, on, "", RefusedIncomplete},
		{"no project key", Offer{Source: "file", Device: "example-mac", Content: []byte("Add.\nbuild it"), Phrase: "build it", Readiness: ReadyPhrase}, on, "", RefusedIncomplete},
		{"offered as not ready", offer("Add a page.\nbuild it", NotReady), on, "", RefusedNotReady},
		{"offered with no readiness", offer("Add a page.\nbuild it", ""), on, "", RefusedNotReady},
		{"says phrase, has none", offer("Add a page.", ReadyPhrase), on, "", RefusedNotReady},
		{"says quiet, has the phrase", offer("Add a page.\nbuild it", ReadyQuiet), on, "", RefusedNotReady},
	} {
		goal, got := Admit(c.o, c.s)
		if got != c.want || goal != c.goal {
			t.Errorf("%s: got %q and a goal of %d bytes, want %q and %d bytes", c.name, got, len(goal), c.want, len(c.goal))
		}
	}
}

func TestReviewsSince(t *testing.T) {
	h := time.Hour
	opened := []time.Time{noon.Add(-25 * h), noon.Add(-24 * h), noon.Add(-24*h + time.Second), noon.Add(-h), noon, noon.Add(h), {}}
	if got := ReviewsSince(opened, noon); got != 3 {
		t.Errorf("got %d, want 3", got)
	}
	if got := ReviewsSince(nil, noon); got != 0 {
		t.Errorf("none: got %d", got)
	}
}

func TestDecideOpen(t *testing.T) {
	for _, c := range []struct {
		name                 string
		waiting, open, today int
		paused               bool
		want                 Opening
	}{
		{"one waiting, nothing open", 1, 0, 0, false, OpenNow},
		{"several waiting, nothing open", 4, 0, 11, false, OpenNow},
		{"one review is open", 1, 1, 0, false, OpenWaits},
		{"twelve today", 1, 0, 12, false, OpenDayCap},
		{"open and at the cap waits", 1, 1, 12, false, OpenWaits},
		{"paused", 1, 0, 0, true, OpenPaused},
		{"paused wins over an open review", 1, 1, 12, true, OpenPaused},
		{"nothing waiting", 0, 0, 0, false, OpenNothing},
		{"nothing waiting while paused", 0, 1, 12, true, OpenNothing},
	} {
		if got := DecideOpen(c.waiting, c.open, c.today, c.paused); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestStepCoversEveryStateAndEvent(t *testing.T) {
	states := []State{Offered, Reviewing, Confirmed, Started, Unknown, Failed, Declined, Expired, Void}
	events := []Event{ReviewOpened, ReviewChanged, Confirm, Decline, Expire, Voided, LaunchStarted, LaunchUnknown, LaunchFailed}
	allowed := map[State]map[Event]State{
		Offered:   {ReviewOpened: Reviewing, Voided: Void},
		Reviewing: {Confirm: Confirmed, Decline: Declined, Expire: Expired, Voided: Void, ReviewChanged: Offered},
		Confirmed: {LaunchStarted: Started, LaunchUnknown: Unknown, LaunchFailed: Failed},
	}
	for _, s := range states {
		for _, e := range events {
			got, ok := Step(s, e)
			want, wantOK := allowed[s][e]
			if !wantOK {
				want = s
			}
			if got != want || ok != wantOK {
				t.Errorf("%s on %s: got %s %v, want %s %v", s, e, got, ok, want, wantOK)
			}
		}
	}
	if got, ok := Step(Offered, Event("start")); ok || got != Offered {
		t.Errorf("an event that does not exist moved the offer to %s", got)
	}
}

func TestNothingStartsWithoutAConfirmation(t *testing.T) {
	for _, s := range []State{Offered, Reviewing, Started, Unknown, Failed, Declined, Expired, Void} {
		for _, e := range []Event{LaunchStarted, LaunchUnknown, LaunchFailed} {
			if got, ok := Step(s, e); ok {
				t.Errorf("%s on %s moved to %s without a confirmation", s, e, got)
			}
		}
	}
	for _, e := range []Event{ReviewOpened, ReviewChanged, Confirm, Decline, Expire, Voided, LaunchStarted, LaunchUnknown, LaunchFailed} {
		if got, ok := Step(Unknown, e); ok {
			t.Errorf("an unknown outcome moved to %s on %s; it holds and is never retried", got, e)
		}
	}
}

func TestStatesClosedKeptAndHeld(t *testing.T) {
	for _, c := range []struct {
		s                   State
		closed, keeps, held bool
	}{
		{Offered, false, true, false},
		{Reviewing, false, true, false},
		{Confirmed, false, true, false},
		{Started, true, true, false},
		{Unknown, true, true, true},
		{Failed, true, false, false},
		{Declined, true, false, false},
		{Expired, true, false, false},
		{Void, true, false, false},
		{State("other"), false, false, false},
	} {
		if Closed(c.s) != c.closed || KeepsGoal(c.s) != c.keeps || HoldsForPerson(c.s) != c.held {
			t.Errorf("%s: closed %v, keeps %v, held %v", c.s, Closed(c.s), KeepsGoal(c.s), HoldsForPerson(c.s))
		}
	}
}

func TestValidVoidReason(t *testing.T) {
	for r, want := range map[VoidReason]bool{VoidChanged: true, VoidRemoved: true, VoidSourceOff: true, "": false, "expired": false} {
		if ValidVoidReason(r) != want {
			t.Errorf("%q: got %v", r, !want)
		}
	}
}

func TestDecideConfirm(t *testing.T) {
	good := func() Confirmation {
		return Confirmation{State: Reviewing, Surface: SurfaceTerminal, IDPresented: true, IDMatches: true, Now: noon, Expires: noon.Add(time.Minute), SourceOn: true, ProjectEnabled: true, Standing: Stands, DigestMatches: true}
	}
	with := func(change func(*Confirmation)) Confirmation {
		c := good()
		change(&c)
		return c
	}
	for _, c := range []struct {
		name string
		in   Confirmation
		want Verdict
	}{
		{"everything holds", good(), Verdict{Answer: AnswerStart, Event: Confirm}},
		{"from an agent's session", with(func(c *Confirmation) { c.FromAgentSession = true }), Verdict{Answer: AnswerAgentSession}},
		{"confirmed in Studio", with(func(c *Confirmation) { c.Surface = SurfaceStudio }), Verdict{Answer: AnswerStart, Event: Confirm}},
		{"confirmed by a tap in Telegram", with(func(c *Confirmation) { c.Surface = SurfaceTelegram }), Verdict{Answer: AnswerStart, Event: Confirm}},
		{"a click in the menu is not allowed by the rules", with(func(c *Confirmation) { c.Surface = SurfaceMenu }), Verdict{Answer: AnswerSurface}},
		{"a notification is not allowed by the rules", with(func(c *Confirmation) { c.Surface = SurfaceNotification }), Verdict{Answer: AnswerSurface}},
		{"the ready phrase alone confirms nothing", with(func(c *Confirmation) { c.Surface = SurfaceReadyPhrase }), Verdict{Answer: AnswerSurface}},
		{"the ready phrase with the switch on still confirms nothing", with(func(c *Confirmation) { c.Surface, c.StartWithoutAsking = SurfaceReadyPhrase, true }), Verdict{Answer: AnswerSurface}},
		{"no surface named", with(func(c *Confirmation) { c.Surface = "" }), Verdict{Answer: AnswerSurface}},
		{"a surface that does not exist", with(func(c *Confirmation) { c.Surface = "email" }), Verdict{Answer: AnswerSurface}},
		{"a surface that is not allowed learns nothing about the review", with(func(c *Confirmation) { c.Surface, c.State, c.IDMatches = SurfaceMenu, Void, false }), Verdict{Answer: AnswerSurface}},
		{"no id given", with(func(c *Confirmation) { c.IDPresented = false }), Verdict{Answer: AnswerNoSuchReview}},
		{"another id", with(func(c *Confirmation) { c.IDMatches = false }), Verdict{Answer: AnswerNoSuchReview}},
		{"already started", with(func(c *Confirmation) { c.State = Started }), Verdict{Answer: AnswerAlreadyClosed}},
		{"already confirmed", with(func(c *Confirmation) { c.State = Confirmed }), Verdict{Answer: AnswerAlreadyClosed}},
		{"already declined", with(func(c *Confirmation) { c.State = Declined }), Verdict{Answer: AnswerAlreadyClosed}},
		{"already void", with(func(c *Confirmation) { c.State = Void }), Verdict{Answer: AnswerAlreadyClosed}},
		{"outcome unknown is never retried", with(func(c *Confirmation) { c.State = Unknown }), Verdict{Answer: AnswerAlreadyClosed}},
		{"not yet under review", with(func(c *Confirmation) { c.State = Offered }), Verdict{Answer: AnswerAlreadyClosed}},
		{"at the expiry", with(func(c *Confirmation) { c.Expires = noon }), Verdict{Answer: AnswerExpired, Event: Expire}},
		{"after the expiry", with(func(c *Confirmation) { c.Expires = noon.Add(-time.Hour) }), Verdict{Answer: AnswerExpired, Event: Expire}},
		{"no expiry recorded", with(func(c *Confirmation) { c.Expires = time.Time{} }), Verdict{Answer: AnswerClock}},
		{"no time now", with(func(c *Confirmation) { c.Now = time.Time{} }), Verdict{Answer: AnswerClock}},
		{"paused", with(func(c *Confirmation) { c.Paused = true }), Verdict{Answer: AnswerPaused}},
		{"the source was turned off", with(func(c *Confirmation) { c.SourceOn = false }), Verdict{Answer: AnswerSourceOff, Event: Voided, Reason: VoidSourceOff}},
		{"the project is no longer enabled", with(func(c *Confirmation) { c.ProjectEnabled = false }), Verdict{Answer: AnswerProject}},
		{"the project has a standing stop", with(func(c *Confirmation) { c.ProjectStopped = true }), Verdict{Answer: AnswerProjectStopped}},
		{"the goal changed", with(func(c *Confirmation) { c.Standing = StandsChanged }), Verdict{Answer: AnswerGoalChanged, Event: Voided, Reason: VoidChanged}},
		{"the goal is gone", with(func(c *Confirmation) { c.Standing = StandsRemoved }), Verdict{Answer: AnswerGoalRemoved, Event: Voided, Reason: VoidRemoved}},
		{"the goal could not be read", with(func(c *Confirmation) { c.Standing = StandsUnknown }), Verdict{Answer: AnswerGoalUnread}},
		{"the source gave no answer", with(func(c *Confirmation) { c.Standing = "" }), Verdict{Answer: AnswerGoalUnread}},
		{"the review would differ now", with(func(c *Confirmation) { c.DigestMatches = false }), Verdict{Answer: AnswerReviewChanged, Event: ReviewChanged}},
		{"an agent's session wins over everything", Confirmation{FromAgentSession: true, State: Reviewing, Surface: SurfaceMenu, IDPresented: true, IDMatches: true, Now: noon, Expires: noon.Add(time.Minute), SourceOn: true, ProjectEnabled: true, Standing: Stands, DigestMatches: true, Paused: true}, Verdict{Answer: AnswerAgentSession}},
		{"a wrong id learns nothing about the review", with(func(c *Confirmation) { c.IDMatches, c.State, c.Paused = false, Void, true }), Verdict{Answer: AnswerNoSuchReview}},
		{"paused wins over a changed goal", with(func(c *Confirmation) { c.Paused, c.Standing = true, StandsChanged }), Verdict{Answer: AnswerPaused}},
		{"paused wins over a source turned off", with(func(c *Confirmation) { c.Paused, c.SourceOn = true, false }), Verdict{Answer: AnswerPaused}},
		{"a standing stop wins over a changed goal", with(func(c *Confirmation) { c.ProjectStopped, c.Standing = true, StandsChanged }), Verdict{Answer: AnswerProjectStopped}},
		{"expired wins over paused", with(func(c *Confirmation) { c.Paused, c.Expires = true, noon }), Verdict{Answer: AnswerExpired, Event: Expire}},
		{"a changed goal wins over a changed review", with(func(c *Confirmation) { c.Standing, c.DigestMatches = StandsChanged, false }), Verdict{Answer: AnswerGoalChanged, Event: Voided, Reason: VoidChanged}},
	} {
		got := DecideConfirm(c.in)
		if got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
		if got.Event != "" {
			if _, ok := Step(c.in.State, got.Event); !ok {
				t.Errorf("%s: event %s cannot be applied to %s", c.name, got.Event, c.in.State)
			}
		}
		if got.Event == Voided != ValidVoidReason(got.Reason) {
			t.Errorf("%s: void reason %q with event %q", c.name, got.Reason, got.Event)
		}
	}
}

func TestOnlyOneAnswerStarts(t *testing.T) {
	flags := []func(*Confirmation){
		func(c *Confirmation) { c.FromAgentSession = true },
		func(c *Confirmation) { c.Surface = SurfaceReadyPhrase },
		func(c *Confirmation) { c.StartWithoutAsking = true },
		func(c *Confirmation) { c.IDPresented = false },
		func(c *Confirmation) { c.IDMatches = false },
		func(c *Confirmation) { c.State = Offered },
		func(c *Confirmation) { c.Expires = noon },
		func(c *Confirmation) { c.Paused = true },
		func(c *Confirmation) { c.SourceOn = false },
		func(c *Confirmation) { c.ProjectEnabled = false },
		func(c *Confirmation) { c.ProjectStopped = true },
		func(c *Confirmation) { c.Standing = StandsUnknown },
		func(c *Confirmation) { c.DigestMatches = false },
	}
	for mask := 0; mask < 1<<len(flags); mask++ {
		c := Confirmation{State: Reviewing, Surface: SurfaceTerminal, IDPresented: true, IDMatches: true, Now: noon, Expires: noon.Add(time.Minute), SourceOn: true, ProjectEnabled: true, Standing: Stands, DigestMatches: true}
		for i, f := range flags {
			if mask&(1<<i) != 0 {
				f(&c)
			}
		}
		got := DecideConfirm(c)
		starts := mask&^(1<<2) == 0
		if (got.Answer == AnswerStart) != starts || (got.Event == Confirm) != starts {
			t.Fatalf("mask %b: got %+v", mask, got)
		}
	}
}

func TestReviewExpired(t *testing.T) {
	for _, c := range []struct {
		name         string
		s            State
		now, expires time.Time
		want         bool
	}{
		{"before", Reviewing, noon, noon.Add(time.Second), false},
		{"at", Reviewing, noon, noon, true},
		{"after", Reviewing, noon.Add(time.Hour), noon, true},
		{"not under review", Offered, noon.Add(time.Hour), noon, false},
		{"already started", Started, noon.Add(time.Hour), noon, false},
		{"no expiry", Reviewing, noon, time.Time{}, false},
		{"no time now", Reviewing, time.Time{}, noon, false},
	} {
		if got := ReviewExpired(c.s, c.now, c.expires); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestPlainText(t *testing.T) {
	for _, c := range []struct {
		name, in, want string
		removed        int
	}{
		{"plain", "Add a page.\n\t1. Link it.", "Add a page.\n\t1. Link it.", 0},
		{"windows line ends", "One.\r\nTwo.\r\n", "One.\nTwo.\n", 0},
		{"a lone carriage return", "One.\rTwo.", "One.Two.", 1},
		{"an escape sequence", "One.\x1b[31mTwo.", "One.[31mTwo.", 1},
		{"a null and a bell", "A\x00B\x07C", "ABC", 2},
		{"a direction override", "abc\u202Edef", "abcdef", 1},
		{"an isolate pair", "\u2066abc\u2069", "abc", 2},
		{"accents and other scripts stay", "Café 日本語", "Café 日本語", 0},
		{"markup stays as text", "<b>[link](https://example.com)</b>", "<b>[link](https://example.com)</b>", 0},
	} {
		got, removed := PlainText(c.in)
		if got != c.want || removed != c.removed {
			t.Errorf("%s: got %q and %d, want %q and %d", c.name, got, removed, c.want, c.removed)
		}
	}
}

func TestView(t *testing.T) {
	line := strings.Repeat("a", 99)
	twenty := strings.TrimSuffix(strings.Repeat(line+"\n", 20), "\n")
	for _, c := range []struct {
		name string
		goal string
		want GoalView
	}{
		{"short", "Add a page.\nAdd a test.", GoalView{Whole: true, Shown: "Add a page.\nAdd a test.", ShownLines: 2, Lines: 2, Chars: 23}},
		{"trailing blank lines are not shown", "Add a page.\n\n\n", GoalView{Whole: true, Shown: "Add a page.", ShownLines: 1, Lines: 1, Chars: 11}},
		{"empty", "", GoalView{Whole: true}},
		{"exactly 1,500 characters", strings.Repeat("b", 1500), GoalView{Whole: true, Shown: strings.Repeat("b", 1500), ShownLines: 1, Lines: 1, Chars: 1500}},
		{"1,500 accented characters", strings.Repeat("é", 1500), GoalView{Whole: true, Shown: strings.Repeat("é", 1500), ShownLines: 1, Lines: 1, Chars: 1500}},
		{"1,501 characters on one line", strings.Repeat("b", 1501), GoalView{Shown: strings.Repeat("b", 1500), ShownLines: 1, Lines: 1, Chars: 1501}},
		{"twenty lines of 99", twenty, GoalView{Shown: strings.TrimSuffix(strings.Repeat(line+"\n", 12), "\n"), ShownLines: 12, Lines: 20, Chars: 1999}},
		{"a long second line is left out whole", "First.\n" + strings.Repeat("c", 1600), GoalView{Shown: "First.", ShownLines: 1, Lines: 2, Chars: 1607}},
		{"control characters are counted", "Add\x1b a page.\x00", GoalView{Whole: true, Shown: "Add a page.", ShownLines: 1, Lines: 1, Chars: 11, ControlRemoved: 2}},
	} {
		if got := View(c.goal); got != c.want {
			t.Errorf("%s: got whole %v, %d shown lines, %d lines, %d chars, %d removed, %d shown bytes; want whole %v, %d, %d, %d, %d, %d",
				c.name, got.Whole, got.ShownLines, got.Lines, got.Chars, got.ControlRemoved, len(got.Shown),
				c.want.Whole, c.want.ShownLines, c.want.Lines, c.want.Chars, c.want.ControlRemoved, len(c.want.Shown))
		}
	}
}

func TestDigests(t *testing.T) {
	if got := GoalDigest("Add a page."); len(got) != 64 || got != GoalDigest("Add a page.") || got == GoalDigest("Add a page") {
		t.Errorf("goal digest %q", got)
	}
	base := ReviewFacts{Source: "file", Device: "example-mac", Project: "example-app", Route: "claude", Preset: "standard", Limits: "40 sends", Goal: "Add a page."}
	want := ReviewDigest(base)
	if want != ReviewDigest(base) || len(want) != 64 {
		t.Fatalf("review digest is not stable: %q", want)
	}
	for name, change := range map[string]func(*ReviewFacts){
		"source":  func(f *ReviewFacts) { f.Source = "notes" },
		"device":  func(f *ReviewFacts) { f.Device = "example-laptop" },
		"project": func(f *ReviewFacts) { f.Project = "example-site" },
		"route":   func(f *ReviewFacts) { f.Route = "codex" },
		"preset":  func(f *ReviewFacts) { f.Preset = "local" },
		"limits":  func(f *ReviewFacts) { f.Limits = "41 sends" },
		"goal":    func(f *ReviewFacts) { f.Goal = "Add a page!" },
		"text moved between fields": func(f *ReviewFacts) {
			f.Source, f.Device = "fileexample", "-mac"
		},
	} {
		f := base
		change(&f)
		if ReviewDigest(f) == want {
			t.Errorf("a changed %s left the review digest the same", name)
		}
	}
}

func TestValidID(t *testing.T) {
	for _, c := range []struct {
		name, id string
		want     bool
	}{
		{"64 hex characters", strings.Repeat("0a", 32), true},
		{"63 characters", strings.Repeat("a", 63), false},
		{"65 characters", strings.Repeat("a", 65), false},
		{"capitals", strings.Repeat("A", 64), false},
		{"not hex", strings.Repeat("g", 64), false},
		{"a path", "../" + strings.Repeat("a", 61), false},
		{"empty", "", false},
	} {
		if got := ValidID(c.id); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}
