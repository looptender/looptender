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
		{"spaces around", "  ready to build \t", "", false},
		{"spaces around, no tab", "  ready to build  ", "ready to build", true},
		{"runs of spaces inside", "ready  to   build", "ready to build", true},
		{"a non-breaking space inside", "build\u00a0it", "build it", true},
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
		{"a zero-width space inside", "build\u200bit", "", false},
		{"a soft hyphen inside", "build\u00adit", "", false},
		{"a direction mark", "\u202ebuild it", "", false},
		{"a byte-order mark in front", "\ufeffbuild it", "", false},
		{"a tag character", "build it\U000E0041", "", false},
		{"a line separator", "build\u2028it", "", false},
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
		{"wide spaces around the line", "Add a page.\n\u2003build it\u00a0", "build it", "Add a page.", true},
		{"two spaces inside the line", "Add a page.\nbuild  it", "build it", "Add a page.", true},
		{"a non-breaking space inside the line", "Add a page.\nbuild\u00a0it", "build it", "Add a page.", true},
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
		{"only blank lines", "\n \n\n", "build it", "", false},
		{"another phrase", "Add a page.\n/go", "/go", "Add a page.", true},
		{"a phrase that ends in a mark", "Add a page.\nship it!", "ship it!", "Add a page.", true},
		{"a phrase that ends in a mark, with one more", "Add a page.\nship it!!", "ship it!", "Add a page.", true},
		{"a phrase that ends in a mark, written without it", "Add a page.\nship it", "ship it!", "Add a page.\nship it", false},
		{"a phrase in another script", "Add a page.\nZRÓB TO", "zrób to", "Add a page.", true},
		{"the default when another is chosen", "Add a page.\nbuild it", "/go", "Add a page.\nbuild it", false},
		{"a phrase that is not allowed", "Add a page.\nx", "x", "Add a page.\nx", false},
		{"inner blank lines stay", "One.\n\nTwo.\nbuild it", "build it", "One.\n\nTwo.", true},
		{"a last line of only invisible characters", "Add a page.\nbuild it\n\u200b\u200b\ufeff", "build it", "Add a page.", true},
		{"invisible characters inside the phrase line", "Add a page.\nbu\u200bild it", "build it", "Add a page.", true},
		{"a line separator before the phrase", "Add a page.\u2028build it", "build it", "Add a page.", true},
		{"leading blank lines go, with or without the phrase", "\n \nAdd a page.\n", "build it", "Add a page.", false},
		{"leading blank lines go with the phrase", "\n \nAdd a page.\nbuild it", "build it", "Add a page.", true},
		{"the first line keeps its indent", "\n  Add a page.\nbuild it", "build it", "  Add a page.", true},
		{"invisible characters leave the goal", "Add\u200b a\u00ad page.\U000E0041\nbuild it", "build it", "Add a page.", true},
	} {
		goal, has := SplitGoal(c.text, c.phrase)
		if goal != c.goal || has != c.has {
			t.Errorf("%s: got %q %v, want %q %v", c.name, goal, has, c.goal, c.has)
		}
	}
}

func TestOneTextHasOneDigest(t *testing.T) {
	withPhrase, _ := SplitGoal("\nAdd a page.\r\n\nbuild it\n", "build it")
	without, _ := SplitGoal("Add a page.\n\n\n", "build it")
	if withPhrase != without || GoalDigest(withPhrase) != GoalDigest(without) {
		t.Errorf("%q and %q", withPhrase, without)
	}
}

func TestGoalKey(t *testing.T) {
	for _, c := range []struct {
		k    GoalKey
		want bool
	}{
		{GoalKey{Source: "file", Identity: "plan.txt"}, true},
		{GoalKey{Source: "file"}, false},
		{GoalKey{Identity: "plan.txt"}, false},
		{GoalKey{Source: " ", Identity: "plan.txt"}, false},
		{GoalKey{}, false},
	} {
		if c.k.Valid() != c.want {
			t.Errorf("%+v: got %v", c.k, !c.want)
		}
	}
	if (GoalKey{Source: "file", Identity: "plan.txt"}) != (GoalKey{Source: "file", Identity: "plan.txt"}) {
		t.Error("the same file is not the same goal")
	}
}

func TestDecide(t *testing.T) {
	m := time.Minute
	const goal, text = "Add a page.", "Add a page.\nbuild it"
	for _, c := range []struct {
		name string
		in   Seen
		want Ready
	}{
		{"phrase last, just saved", Seen{Text: text, Phrase: "build it", UnchangedSince: noon, Now: noon}, Ready{Readiness: ReadyPhrase, Goal: goal}},
		{"phrase last, no times at all", Seen{Text: text, Phrase: "build it"}, Ready{Readiness: ReadyPhrase, Goal: goal}},
		{"phrase last, two reviews so far", Seen{Text: text, Phrase: "build it", ReviewsWithPhrase: 2}, Ready{Readiness: ReadyPhrase, Goal: goal}},
		{"phrase last, three reviews so far", Seen{Text: text, Phrase: "build it", ReviewsWithPhrase: 3}, Ready{Readiness: NotReady, Wait: WaitGoalCap}},
		{"phrase last after the one question", Seen{Text: text, Phrase: "build it", ReviewsWithoutPhrase: 1}, Ready{Readiness: ReadyPhrase, Goal: goal}},
		{"invisible characters are removed and counted", Seen{Text: "Add\u200b a page.\u202e\nbuild it", Phrase: "build it"}, Ready{Readiness: ReadyPhrase, Goal: goal, Removed: 2}},
		{"only the phrase", Seen{Text: "build it", Phrase: "build it"}, Ready{Readiness: NotReady, Wait: WaitEmpty}},
		{"only invisible characters and the phrase", Seen{Text: "\u200b\ufeff\nbuild it", Phrase: "build it"}, Ready{Readiness: NotReady, Wait: WaitEmpty}},
		{"empty", Seen{Text: " \n", Phrase: "build it", UnchangedSince: noon, Now: noon.Add(20 * m)}, Ready{Readiness: NotReady, Wait: WaitEmpty}},
		{"no phrase, nine minutes quiet", Seen{Text: goal, Phrase: "build it", UnchangedSince: noon, Now: noon.Add(9*m + 59*time.Second)}, Ready{Readiness: NotReady, Wait: WaitQuiet}},
		{"no phrase, ten minutes quiet", Seen{Text: goal, Phrase: "build it", UnchangedSince: noon, Now: noon.Add(10 * m)}, Ready{Readiness: ReadyQuiet, Goal: goal}},
		{"no phrase, asked once already", Seen{Text: goal, Phrase: "build it", UnchangedSince: noon, Now: noon.Add(3 * time.Hour), ReviewsWithoutPhrase: 1}, Ready{Readiness: NotReady, Wait: WaitAskedOnce}},
		{"no phrase, three phrase reviews do not stop the one question", Seen{Text: goal, Phrase: "build it", UnchangedSince: noon, Now: noon.Add(10 * m), ReviewsWithPhrase: 3}, Ready{Readiness: ReadyQuiet, Goal: goal}},
		{"no phrase, no time seen", Seen{Text: goal, Phrase: "build it", Now: noon}, Ready{Readiness: NotReady, Wait: WaitClockWrong}},
		{"no phrase, no time now", Seen{Text: goal, Phrase: "build it", UnchangedSince: noon}, Ready{Readiness: NotReady, Wait: WaitClockWrong}},
		{"no phrase, the clock went back", Seen{Text: goal, Phrase: "build it", UnchangedSince: noon, Now: noon.Add(-m)}, Ready{Readiness: NotReady, Wait: WaitClockWrong}},
		{"a phrase that is not allowed", Seen{Text: "Add a page.\nx", Phrase: "x", UnchangedSince: noon, Now: noon.Add(time.Hour)}, Ready{Readiness: NotReady, Wait: WaitBadPhrase}},
		{"a phrase with an invisible character", Seen{Text: text, Phrase: "build\u200b it"}, Ready{Readiness: NotReady, Wait: WaitBadPhrase}},
		{"the last start's outcome is unknown", Seen{Text: text, Phrase: "build it", LastEnd: Unknown}, Ready{Readiness: NotReady, Wait: WaitUnknown, Held: true}},
		{"unknown, and the goal changed since", Seen{Text: text, Phrase: "build it", LastEnd: Unknown, ChangedSinceLast: true}, Ready{Readiness: ReadyPhrase, Goal: goal, NeedsPerson: true, EarlierUnknown: true}},
		{"the last start failed", Seen{Text: text, Phrase: "build it", LastEnd: Failed}, Ready{Readiness: NotReady, Wait: WaitFailed}},
		{"failed, and the goal changed since", Seen{Text: text, Phrase: "build it", LastEnd: Failed, ChangedSinceLast: true}, Ready{Readiness: ReadyPhrase, Goal: goal, NeedsPerson: true}},
		{"failed, changed, no phrase, ten minutes quiet", Seen{Text: goal, Phrase: "build it", LastEnd: Failed, ChangedSinceLast: true, UnchangedSince: noon, Now: noon.Add(10 * m)}, Ready{Readiness: ReadyQuiet, Goal: goal, NeedsPerson: true}},
		{"already started", Seen{Text: text, Phrase: "build it", LastEnd: Started}, Ready{Readiness: NotReady, Wait: WaitStarted}},
		{"already started, changed since", Seen{Text: text, Phrase: "build it", LastEnd: Started, ChangedSinceLast: true}, Ready{Readiness: NotReady, Wait: WaitStarted}},
		{"declined before", Seen{Text: text, Phrase: "build it", LastEnd: Declined, ReviewsWithPhrase: 1}, Ready{Readiness: ReadyPhrase, Goal: goal}},
		{"expired before", Seen{Text: text, Phrase: "build it", LastEnd: Expired, ReviewsWithPhrase: 1}, Ready{Readiness: ReadyPhrase, Goal: goal}},
		{"void before", Seen{Text: text, Phrase: "build it", LastEnd: Void, ReviewsWithPhrase: 1}, Ready{Readiness: ReadyPhrase, Goal: goal}},
		{"an offer is still waiting", Seen{Text: text, Phrase: "build it", LastEnd: Offered}, Ready{Readiness: NotReady, Wait: WaitUnfinished}},
		{"a review is still open", Seen{Text: text, Phrase: "build it", LastEnd: Reviewing}, Ready{Readiness: NotReady, Wait: WaitUnfinished}},
		{"confirmed with no outcome recorded", Seen{Text: text, Phrase: "build it", LastEnd: Confirmed, ChangedSinceLast: true}, Ready{Readiness: NotReady, Wait: WaitUnfinished}},
		{"a state that does not exist", Seen{Text: text, Phrase: "build it", LastEnd: "done"}, Ready{Readiness: NotReady, Wait: WaitBadRecord}},
	} {
		if got := Decide(c.in); got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestAdmit(t *testing.T) {
	on := Settings{SourceOn: true, ProjectEnabled: true}
	offer := func(content string) Offer {
		return Offer{Goal: GoalKey{Source: "file", Identity: "plan.txt"}, Device: "example-mac", Project: "example-app", Content: []byte(content), Phrase: "build it", UnchangedSince: noon, Now: noon.Add(time.Minute)}
	}
	with := func(content string, change func(*Offer)) Offer {
		o := offer(content)
		change(&o)
		return o
	}
	const text = "Add a page.\nbuild it"
	atCap := strings.Repeat("a", MaxGoalBytes-len("\nbuild it")) + "\nbuild it"
	for _, c := range []struct {
		name string
		o    Offer
		s    Settings
		want Admission
	}{
		{"with the phrase", offer(text), on, Admission{Goal: "Add a page.", Readiness: ReadyPhrase}},
		{"after the quiet wait", with("Add a page.", func(o *Offer) { o.Now = noon.Add(10 * time.Minute) }), on, Admission{Goal: "Add a page.", Readiness: ReadyQuiet}},
		{"no phrase, before the quiet wait", offer("Add a page."), on, Admission{Refusal: RefusedNotReady, Wait: WaitQuiet}},
		{"no phrase, no times given", with("Add a page.", func(o *Offer) { o.UnchangedSince, o.Now = time.Time{}, time.Time{} }), on, Admission{Refusal: RefusedNotReady, Wait: WaitClockWrong}},
		{"no phrase, asked once already", with("Add a page.", func(o *Offer) { o.Now, o.ReviewsWithoutPhrase = noon.Add(time.Hour), 1 }), on, Admission{Refusal: RefusedNotReady, Wait: WaitAskedOnce}},
		{"three reviews with the phrase already", with(text, func(o *Offer) { o.ReviewsWithPhrase = 3 }), on, Admission{Refusal: RefusedNotReady, Wait: WaitGoalCap}},
		{"invisible characters leave the goal and are counted", offer("Add\u200b a page.\U000E0041\nbuild it"), on, Admission{Goal: "Add a page.", Removed: 2, Readiness: ReadyPhrase}},
		{"eleven reviews today", offer(text), Settings{SourceOn: true, ProjectEnabled: true, ReviewsToday: 11}, Admission{Goal: "Add a page.", Readiness: ReadyPhrase}},
		{"twelve reviews today", offer(text), Settings{SourceOn: true, ProjectEnabled: true, ReviewsToday: 12}, Admission{Refusal: RefusedDayCap}},
		{"not ready says so before the day cap", offer("Add a page."), Settings{SourceOn: true, ProjectEnabled: true, ReviewsToday: 12}, Admission{Refusal: RefusedNotReady, Wait: WaitQuiet}},
		{"exactly the size cap", offer(atCap), on, Admission{Goal: atCap[:len(atCap)-len("\nbuild it")], Readiness: ReadyPhrase}},
		{"one byte over the cap", offer("a" + atCap), on, Admission{Refusal: RefusedTooLarge}},
		{"not text", offer("Add\xff\nbuild it"), on, Admission{Refusal: RefusedNotText}},
		{"only the phrase", offer("build it\n"), on, Admission{Refusal: RefusedEmpty, Wait: WaitEmpty}},
		{"only spaces", offer(" \n\t\n"), on, Admission{Refusal: RefusedEmpty, Wait: WaitEmpty}},
		{"a phrase that is not allowed", with(text, func(o *Offer) { o.Phrase = "x" }), on, Admission{Refusal: RefusedBadPhrase, Wait: WaitBadPhrase}},
		{"no phrase chosen", with(text, func(o *Offer) { o.Phrase = "" }), on, Admission{Refusal: RefusedBadPhrase, Wait: WaitBadPhrase}},
		{"the source is off", offer(text), Settings{ProjectEnabled: true}, Admission{Refusal: RefusedSourceOff}},
		{"paused", offer(text), Settings{SourceOn: true, ProjectEnabled: true, Paused: true}, Admission{Refusal: RefusedPaused}},
		{"off and paused says off", offer(text), Settings{Paused: true, ProjectEnabled: true}, Admission{Refusal: RefusedSourceOff}},
		{"the project is not enabled", offer(text), Settings{SourceOn: true}, Admission{Refusal: RefusedProject}},
		{"paused wins over the day cap", offer(text), Settings{SourceOn: true, ProjectEnabled: true, Paused: true, ReviewsToday: 12}, Admission{Refusal: RefusedPaused}},
		{"no source name", with(text, func(o *Offer) { o.Goal.Source = "" }), on, Admission{Refusal: RefusedIncomplete}},
		{"no file identity", with(text, func(o *Offer) { o.Goal.Identity = "" }), on, Admission{Refusal: RefusedIncomplete}},
		{"no device name", with(text, func(o *Offer) { o.Device = "" }), on, Admission{Refusal: RefusedIncomplete}},
		{"no project key", with(text, func(o *Offer) { o.Project = "" }), on, Admission{Refusal: RefusedIncomplete}},
		{"the last start's outcome is unknown", with(text, func(o *Offer) { o.LastEnd = Unknown }), on, Admission{Refusal: RefusedNotReady, Wait: WaitUnknown, Held: true}},
		{"the last start failed", with(text, func(o *Offer) { o.LastEnd = Failed }), on, Admission{Refusal: RefusedNotReady, Wait: WaitFailed}},
		{"failed, and the goal changed since", with(text, func(o *Offer) { o.LastEnd, o.ChangedSinceLast = Failed, true }), on, Admission{Goal: "Add a page.", Readiness: ReadyPhrase, NeedsPerson: true}},
		{"unknown, and the goal changed since", with(text, func(o *Offer) { o.LastEnd, o.ChangedSinceLast = Unknown, true }), on, Admission{Goal: "Add a page.", Readiness: ReadyPhrase, NeedsPerson: true, EarlierUnknown: true}},
		{"the project has a standing stop", with(text, func(*Offer) {}), Settings{SourceOn: true, ProjectEnabled: true, ProjectStopped: true}, Admission{Refusal: RefusedStopped}},
		{"a standing stop is found before the day's count is", with(text, func(*Offer) {}), Settings{SourceOn: true, ProjectEnabled: true, ProjectStopped: true, ReviewsToday: ReviewsPerDay}, Admission{Refusal: RefusedStopped}},
		{"a paused inbox is found before a standing stop", with(text, func(*Offer) {}), Settings{SourceOn: true, ProjectEnabled: true, ProjectStopped: true, Paused: true}, Admission{Refusal: RefusedPaused}},
		{"already started", with(text, func(o *Offer) { o.LastEnd = Started }), on, Admission{Refusal: RefusedNotReady, Wait: WaitStarted}},
		{"confirmed with no outcome recorded", with(text, func(o *Offer) { o.LastEnd = Confirmed }), on, Admission{Refusal: RefusedNotReady, Wait: WaitUnfinished}},
	} {
		if got := Admit(c.o, c.s); got != c.want {
			if len(got.Goal) > 80 || len(c.want.Goal) > 80 {
				got.Goal, c.want.Goal = GoalDigest(got.Goal), GoalDigest(c.want.Goal)
			}
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestReviewsSince(t *testing.T) {
	h := time.Hour
	opened := []time.Time{noon.Add(-25 * h), noon.Add(-24 * h), noon.Add(-24*h + time.Second), noon.Add(-h), noon, noon.Add(h), noon.Add(1000 * h), {}}
	if got := ReviewsSince(opened, noon); got != 6 {
		t.Errorf("got %d, want 6: three in the last 24 hours, two stamped in the future and one with no time", got)
	}
	if got := ReviewsSince(nil, noon); got != 0 {
		t.Errorf("none: got %d", got)
	}
	if got := ReviewsSince([]time.Time{noon.Add(h)}, noon.Add(-48*h)); got != 1 {
		t.Errorf("a clock set back freed the day: got %d", got)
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
	events := []Event{ReviewOpened, ReviewChanged, Confirm, Decline, Expire, Voided, LaunchStarted, LaunchUnknown, LaunchFailed, FoundConfirmed}
	allowed := map[State]map[Event]State{
		Offered:   {ReviewOpened: Reviewing, Voided: Void},
		Reviewing: {Confirm: Confirmed, Decline: Declined, Expire: Expired, Voided: Void, ReviewChanged: Offered},
		Confirmed: {LaunchStarted: Started, LaunchUnknown: Unknown, LaunchFailed: Failed, FoundConfirmed: Unknown},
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
	for _, e := range []Event{ReviewOpened, ReviewChanged, Confirm, Decline, Expire, Voided, LaunchStarted, LaunchUnknown, LaunchFailed, FoundConfirmed} {
		if got, ok := Step(Unknown, e); ok {
			t.Errorf("an unknown outcome moved to %s on %s; it holds and is never retried", got, e)
		}
	}
}

func TestAConfirmedOfferWithNoOutcomeReadsAsUnknown(t *testing.T) {
	for _, c := range []struct{ saved, want State }{
		{Confirmed, Unknown},
		{Offered, Offered},
		{Reviewing, Reviewing},
		{Started, Started},
		{Unknown, Unknown},
		{Failed, Failed},
		{Declined, Declined},
		{Expired, Expired},
		{Void, Void},
	} {
		if got := OnLoad(c.saved); got != c.want {
			t.Errorf("%s read back as %s, want %s", c.saved, got, c.want)
		}
	}
	read := OnLoad(Confirmed)
	for _, e := range []Event{Confirm, LaunchStarted, LaunchUnknown, LaunchFailed, ReviewOpened, FoundConfirmed} {
		if got, ok := Step(read, e); ok {
			t.Errorf("after a lost outcome, %s moved the offer to %s; it must never launch again", e, got)
		}
	}
	if !HoldsForPerson(read) || !Closed(read) {
		t.Errorf("%s does not hold for a person", read)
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
		{Started, true, false, false},
		{Unknown, true, false, true},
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
	for r, want := range map[VoidReason]bool{VoidChanged: true, VoidRemoved: true, VoidSourceOff: true, VoidProjectOff: true, VoidProjectStopped: true, "": false, "expired": false} {
		if ValidVoidReason(r) != want {
			t.Errorf("%q: got %v", r, !want)
		}
	}
}

func TestDecideConfirm(t *testing.T) {
	good := func() Confirmation {
		return Confirmation{State: Reviewing, Surface: SurfaceTerminal, IDPresented: true, IDMatches: true, Now: noon, Opened: noon.Add(-time.Minute), Expires: noon.Add(time.Minute), SourceOn: true, ProjectEnabled: true, Standing: Stands, DigestMatches: true}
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
		{"a tap in Telegram waits for its rule", with(func(c *Confirmation) { c.Surface = SurfaceTelegram }), Verdict{Answer: AnswerSurfaceWaits}},
		{"a click in the menu is not allowed by the rules", with(func(c *Confirmation) { c.Surface = SurfaceMenu }), Verdict{Answer: AnswerSurface}},
		{"a notification is not allowed by the rules", with(func(c *Confirmation) { c.Surface = SurfaceNotification }), Verdict{Answer: AnswerSurface}},
		{"the ready phrase alone confirms nothing", with(func(c *Confirmation) { c.Surface = SurfaceReadyPhrase }), Verdict{Answer: AnswerSurface}},
		{"the ready phrase with the switch on still confirms nothing", with(func(c *Confirmation) { c.Surface, c.StartWithoutAsking = SurfaceReadyPhrase, true }), Verdict{Answer: AnswerSurface}},
		{"the switch on changes nothing for a terminal", with(func(c *Confirmation) { c.StartWithoutAsking = true }), Verdict{Answer: AnswerStart, Event: Confirm}},
		{"a goal that needs a person is never started by the ready phrase", with(func(c *Confirmation) { c.NeedsPerson, c.Surface, c.StartWithoutAsking = true, SurfaceReadyPhrase, true }), Verdict{Answer: AnswerNeedsPerson}},
		{"a goal that needs a person starts on a person's yes in a terminal", with(func(c *Confirmation) { c.NeedsPerson = true }), Verdict{Answer: AnswerStart, Event: Confirm}},
		{"a goal that needs a person starts on a person's yes in Studio with the switch on", with(func(c *Confirmation) { c.NeedsPerson, c.Surface, c.StartWithoutAsking = true, SurfaceStudio, true }), Verdict{Answer: AnswerStart, Event: Confirm}},
		{"an earlier unknown outcome the review did not show", with(func(c *Confirmation) { c.NeedsPerson, c.EarlierUnknown = true, true }), Verdict{Answer: AnswerUnknownUnshown}},
		{"an earlier unknown outcome the review showed", with(func(c *Confirmation) { c.NeedsPerson, c.EarlierUnknown, c.UnknownShown = true, true, true }), Verdict{Answer: AnswerStart, Event: Confirm}},
		{"a review that neither confirms nor expires while the clock is before its opening", with(func(c *Confirmation) { c.Now = c.Opened.Add(-time.Hour) }), Verdict{Answer: AnswerClock}},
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
		{"a failed start is never retried", with(func(c *Confirmation) { c.State = Failed }), Verdict{Answer: AnswerAlreadyClosed}},
		{"not yet under review", with(func(c *Confirmation) { c.State = Offered }), Verdict{Answer: AnswerAlreadyClosed}},
		{"at the expiry", with(func(c *Confirmation) { c.Expires = noon }), Verdict{Answer: AnswerExpired, Event: Expire}},
		{"after the expiry", with(func(c *Confirmation) { c.Expires = noon.Add(-30 * time.Second) }), Verdict{Answer: AnswerExpired, Event: Expire}},
		{"no expiry recorded", with(func(c *Confirmation) { c.Expires = time.Time{} }), Verdict{Answer: AnswerClock}},
		{"no opening time recorded", with(func(c *Confirmation) { c.Opened = time.Time{} }), Verdict{Answer: AnswerClock}},
		{"no time now", with(func(c *Confirmation) { c.Now = time.Time{} }), Verdict{Answer: AnswerClock}},
		{"the clock went back to before the review opened", with(func(c *Confirmation) { c.Now = noon.Add(-time.Hour) }), Verdict{Answer: AnswerClock}},
		{"the clock went back after the review should have expired", with(func(c *Confirmation) { c.Opened, c.Expires, c.Now = noon, noon.Add(time.Hour), noon.Add(-24*time.Hour) }), Verdict{Answer: AnswerClock}},
		{"an expiry before the opening", with(func(c *Confirmation) { c.Expires = noon.Add(-time.Hour) }), Verdict{Answer: AnswerClock}},
		{"paused", with(func(c *Confirmation) { c.Paused = true }), Verdict{Answer: AnswerPaused}},
		{"the source was turned off", with(func(c *Confirmation) { c.SourceOn = false }), Verdict{Answer: AnswerSourceOff, Event: Voided, Reason: VoidSourceOff}},
		{"the project is no longer enabled", with(func(c *Confirmation) { c.ProjectEnabled = false }), Verdict{Answer: AnswerProject, Event: Voided, Reason: VoidProjectOff}},
		{"the project has a standing stop", with(func(c *Confirmation) { c.ProjectStopped = true }), Verdict{Answer: AnswerProjectStopped, Event: Voided, Reason: VoidProjectStopped}},
		{"the goal changed", with(func(c *Confirmation) { c.Standing = StandsChanged }), Verdict{Answer: AnswerGoalChanged, Event: Voided, Reason: VoidChanged}},
		{"the goal is gone", with(func(c *Confirmation) { c.Standing = StandsRemoved }), Verdict{Answer: AnswerGoalRemoved, Event: Voided, Reason: VoidRemoved}},
		{"the goal could not be read", with(func(c *Confirmation) { c.Standing = StandsUnknown }), Verdict{Answer: AnswerGoalUnread}},
		{"the source gave no answer", with(func(c *Confirmation) { c.Standing = "" }), Verdict{Answer: AnswerGoalUnread}},
		{"the review would differ now", with(func(c *Confirmation) { c.DigestMatches = false }), Verdict{Answer: AnswerReviewChanged, Event: ReviewChanged}},
		{"an agent's session wins over everything", with(func(c *Confirmation) { c.FromAgentSession, c.Surface, c.Paused = true, SurfaceMenu, true }), Verdict{Answer: AnswerAgentSession}},
		{"a wrong id learns nothing about the review", with(func(c *Confirmation) { c.IDMatches, c.State, c.Paused = false, Void, true }), Verdict{Answer: AnswerNoSuchReview}},
		{"paused wins over a changed goal", with(func(c *Confirmation) { c.Paused, c.Standing = true, StandsChanged }), Verdict{Answer: AnswerPaused}},
		{"paused wins over a source turned off", with(func(c *Confirmation) { c.Paused, c.SourceOn = true, false }), Verdict{Answer: AnswerPaused}},
		{"paused leaves the review open", with(func(c *Confirmation) { c.Paused, c.ProjectStopped = true, true }), Verdict{Answer: AnswerPaused}},
		{"a standing stop wins over a changed goal", with(func(c *Confirmation) { c.ProjectStopped, c.Standing = true, StandsChanged }), Verdict{Answer: AnswerProjectStopped, Event: Voided, Reason: VoidProjectStopped}},
		{"expired wins over paused", with(func(c *Confirmation) { c.Paused, c.Expires = true, noon }), Verdict{Answer: AnswerExpired, Event: Expire}},
		{"a changed goal wins over a changed review", with(func(c *Confirmation) { c.Standing, c.DigestMatches = StandsChanged, false }), Verdict{Answer: AnswerGoalChanged, Event: Voided, Reason: VoidChanged}},
	} {
		for _, surface := range []Surface{SurfaceTerminal, SurfaceStudio} {
			in := c.in
			if in.Surface == SurfaceTerminal {
				in.Surface = surface
			} else if surface == SurfaceStudio {
				continue
			}
			got := DecideConfirm(in)
			if got != c.want {
				t.Errorf("%s (%s): got %+v, want %+v", c.name, in.Surface, got, c.want)
			}
			if got.Event != "" {
				next, ok := Step(in.State, got.Event)
				if !ok {
					t.Errorf("%s: event %s cannot be applied to %s", c.name, got.Event, in.State)
				}
				if got.Answer != AnswerStart && got.Answer != AnswerReviewChanged && !Closed(next) {
					t.Errorf("%s: a refusal left the review in %s, holding the one open slot", c.name, next)
				}
			}
			if (got.Event == Voided) != ValidVoidReason(got.Reason) {
				t.Errorf("%s: void reason %q with event %q", c.name, got.Reason, got.Event)
			}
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
		func(c *Confirmation) { c.Now = noon.Add(-time.Hour) },
		func(c *Confirmation) { c.Paused = true },
		func(c *Confirmation) { c.SourceOn = false },
		func(c *Confirmation) { c.ProjectEnabled = false },
		func(c *Confirmation) { c.ProjectStopped = true },
		func(c *Confirmation) { c.Standing = StandsUnknown },
		func(c *Confirmation) { c.DigestMatches = false },
	}
	for _, surface := range []Surface{SurfaceTerminal, SurfaceStudio} {
		for mask := 0; mask < 1<<len(flags); mask++ {
			c := Confirmation{State: Reviewing, Surface: surface, IDPresented: true, IDMatches: true, Now: noon, Opened: noon.Add(-time.Minute), Expires: noon.Add(time.Minute), SourceOn: true, ProjectEnabled: true, Standing: Stands, DigestMatches: true}
			for i, f := range flags {
				if mask&(1<<i) != 0 {
					f(&c)
				}
			}
			got := DecideConfirm(c)
			starts := mask&^(1<<2) == 0
			if (got.Answer == AnswerStart) != starts || (got.Event == Confirm) != starts {
				t.Fatalf("%s, mask %b: got %+v", surface, mask, got)
			}
		}
	}
}

func TestReviewExpired(t *testing.T) {
	opened := noon.Add(-time.Hour)
	for _, c := range []struct {
		name                 string
		s                    State
		now, opened, expires time.Time
		want                 bool
	}{
		{"before", Reviewing, noon, opened, noon.Add(time.Second), false},
		{"at", Reviewing, noon, opened, noon, true},
		{"after", Reviewing, noon.Add(time.Hour), opened, noon, true},
		{"not under review", Offered, noon.Add(time.Hour), opened, noon, false},
		{"already started", Started, noon.Add(time.Hour), opened, noon, false},
		{"no expiry", Reviewing, noon, opened, time.Time{}, false},
		{"no opening time", Reviewing, noon.Add(time.Hour), time.Time{}, noon, false},
		{"no time now", Reviewing, time.Time{}, opened, noon, false},
		{"the clock went back to before the opening", Reviewing, opened.Add(-time.Hour), opened, noon, false},
	} {
		if got := ReviewExpired(c.s, c.now, c.opened, c.expires); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestClean(t *testing.T) {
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
		{"a zero-width space, joiner and non-joiner", "a\u200bb\u200dc\u200cd", "abcd", 3},
		{"a byte-order mark", "\ufeffAdd.", "Add.", 1},
		{"a soft hyphen", "Add\u00ad.", "Add.", 1},
		{"a word joiner", "Add\u2060.", "Add.", 1},
		{"tag characters", "Add.\U000E0001\U000E0041\U000E007F", "Add.", 3},
		{"a line separator becomes a line end", "One.\u2028Two.", "One.\nTwo.", 0},
		{"a paragraph separator becomes a line end", "One.\u2029Two.", "One.\nTwo.", 0},
		{"a replacement character", "A\ufffdB", "AB", 1},
		{"variation selectors", "A\ufe00B\ufe0fC\U000E0100D\U000E01EFE", "ABCDE", 4},
		{"a combining grapheme joiner", "A\u034fB", "AB", 1},
		{"Hangul fillers", "A\u115fB\u1160C\u3164D\uffa0E", "ABCDE", 4},
		{"the characters beside the removed ranges stay", "\ufe10\ufe20\u1161\u3165\uffa1", "\ufe10\ufe20\u1161\u3165\uffa1", 0},
		{"a non-breaking space stays", "A\u00a0B", "A\u00a0B", 0},
		{"accents and other scripts stay", "Café 日本語", "Café 日本語", 0},
		{"markup stays as text", "<b>[link](https://example.com)</b>", "<b>[link](https://example.com)</b>", 0},
	} {
		got, removed := Clean(c.in)
		if got != c.want || removed != c.removed {
			t.Errorf("%s: got %q and %d, want %q and %d", c.name, got, removed, c.want, c.removed)
		}
		again, more := Clean(got)
		if again != got || more != 0 {
			t.Errorf("%s: cleaning twice changed the text", c.name)
		}
	}
}

func TestView(t *testing.T) {
	line := strings.Repeat("a", 99)
	twenty := strings.TrimSuffix(strings.Repeat(line+"\n", 20), "\n")
	twelve := strings.TrimSuffix(strings.Repeat(line+"\n", 12), "\n")
	for _, c := range []struct {
		name    string
		goal    string
		removed int
		want    GoalView
	}{
		{"short", "Add a page.\nAdd a test.", 0, GoalView{Whole: true, Shown: "Add a page.\nAdd a test.", ShownLines: 2, Lines: 2, Chars: 23}},
		{"trailing blank lines are not shown", "Add a page.\n\n\n", 0, GoalView{Whole: true, Shown: "Add a page.", ShownLines: 1, Lines: 1, Chars: 11}},
		{"leading blank lines are not shown or counted", "\n \n\nFirst.\nSecond.", 0, GoalView{Whole: true, Shown: "First.\nSecond.", ShownLines: 2, Lines: 2, Chars: 14}},
		{"leading blank lines do not use up the twelve", "\n\n\n\n" + twenty, 0, GoalView{Shown: twelve, ShownLines: 12, Lines: 20, Chars: 1999}},
		{"empty", "", 0, GoalView{Whole: true}},
		{"exactly 1,500 characters", strings.Repeat("b", 1500), 0, GoalView{Whole: true, Shown: strings.Repeat("b", 1500), ShownLines: 1, Lines: 1, Chars: 1500}},
		{"1,500 accented characters", strings.Repeat("é", 1500), 0, GoalView{Whole: true, Shown: strings.Repeat("é", 1500), ShownLines: 1, Lines: 1, Chars: 1500}},
		{"a first line of 1,501 characters is cut", strings.Repeat("b", 1501), 0, GoalView{Shown: strings.Repeat("b", 1500), ShownLines: 1, Lines: 1, Chars: 1501}},
		{"a first line of 1,501 accented characters is cut between characters", strings.Repeat("é", 1501), 0, GoalView{Shown: strings.Repeat("é", 1500), ShownLines: 1, Lines: 1, Chars: 1501}},
		{"twenty lines of 99", twenty, 0, GoalView{Shown: twelve, ShownLines: 12, Lines: 20, Chars: 1999}},
		{"a long second line is left out whole", "First.\n" + strings.Repeat("c", 1600), 0, GoalView{Shown: "First.", ShownLines: 1, Lines: 2, Chars: 1607}},
		{"control characters are counted", "Add\x1b a page.\x00", 0, GoalView{Whole: true, Shown: "Add a page.", ShownLines: 1, Lines: 1, Chars: 11, ControlRemoved: 2}},
		{"text not yet cleaned, with the count of that same text, is not counted twice", "Add\x1b a page.\x00", 2, GoalView{Whole: true, Shown: "Add a page.", ShownLines: 1, Lines: 1, Chars: 11, ControlRemoved: 2}},
		{"variation selectors and fillers are removed and counted", "Add\ufe0f a\u3164 page.", 0, GoalView{Whole: true, Shown: "Add a page.", ShownLines: 1, Lines: 1, Chars: 11, ControlRemoved: 2}},
		{"the count from admission is shown", "Add a page.", 3, GoalView{Whole: true, Shown: "Add a page.", ShownLines: 1, Lines: 1, Chars: 11, ControlRemoved: 3}},
		{"zero-width and tag characters are removed and counted", "A\u200bdd\U000E0041 a page.", 0, GoalView{Whole: true, Shown: "Add a page.", ShownLines: 1, Lines: 1, Chars: 11, ControlRemoved: 2}},
		{"a line separator is a line end", "One.\u2028Two.", 0, GoalView{Whole: true, Shown: "One.\nTwo.", ShownLines: 2, Lines: 2, Chars: 9}},
	} {
		if got := View(c.goal, c.removed); got != c.want {
			t.Errorf("%s: got whole %v, %d shown lines, %d lines, %d chars, %d removed, %d shown bytes; want whole %v, %d, %d, %d, %d, %d",
				c.name, got.Whole, got.ShownLines, got.Lines, got.Chars, got.ControlRemoved, len(got.Shown),
				c.want.Whole, c.want.ShownLines, c.want.Lines, c.want.Chars, c.want.ControlRemoved, len(c.want.Shown))
		}
	}
}

func TestWhatIsShownIsWhatIsSent(t *testing.T) {
	a := Admit(Offer{Goal: GoalKey{Source: "file", Identity: "plan.txt"}, Device: "example-mac", Project: "example-app",
		Content: []byte("\ufeffAdd\u200b a page.\u2028Add a test\U000E0041.\r\nbuild it\r\n"), Phrase: "build it"}, Settings{SourceOn: true, ProjectEnabled: true})
	if a.Refusal != Accepted || a.Goal != "Add a page.\nAdd a test." || a.Removed != 3 {
		t.Fatalf("got %+v", a)
	}
	v := View(a.Goal, a.Removed)
	if !v.Whole || v.Shown != a.Goal || v.ControlRemoved != 3 {
		t.Errorf("the review shows %q with %d removed; the goal sent is %q", v.Shown, v.ControlRemoved, a.Goal)
	}
	if again, more := Clean(a.Goal); again != a.Goal || more != 0 {
		t.Errorf("the goal sent still holds characters a review would remove")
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
		"source":          func(f *ReviewFacts) { f.Source = "notes" },
		"device":          func(f *ReviewFacts) { f.Device = "example-laptop" },
		"project":         func(f *ReviewFacts) { f.Project = "example-site" },
		"route":           func(f *ReviewFacts) { f.Route = "codex" },
		"preset":          func(f *ReviewFacts) { f.Preset = "local" },
		"limits":          func(f *ReviewFacts) { f.Limits = "41 sends" },
		"goal":            func(f *ReviewFacts) { f.Goal = "Add a page!" },
		"earlier unknown": func(f *ReviewFacts) { f.EarlierUnknown = true },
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

func TestAnEarlierUnknownOutcomeIsCarriedToTheReview(t *testing.T) {
	offer := Offer{Goal: GoalKey{Source: "file", Identity: "plan.txt"}, Device: "example-mac", Project: "example-app",
		Content: []byte("Add a page.\nbuild it\n"), Phrase: "build it", LastEnd: Unknown, ChangedSinceLast: true}
	a := Admit(offer, Settings{SourceOn: true, ProjectEnabled: true})
	if a.Refusal != Accepted || !a.NeedsPerson || !a.EarlierUnknown {
		t.Fatalf("got %+v", a)
	}
	offer.LastEnd = Failed
	if a := Admit(offer, Settings{SourceOn: true, ProjectEnabled: true}); a.Refusal != Accepted || !a.NeedsPerson || a.EarlierUnknown {
		t.Fatalf("after a failed start: %+v", a)
	}
	if !strings.Contains(EarlierUnknownNotice, "unknown outcome") || !strings.Contains(EarlierUnknownNotice, "may still be running") {
		t.Errorf("the notice: %q", EarlierUnknownNotice)
	}
}

func TestAStoppedProjectUsesNoReview(t *testing.T) {
	offer := Offer{Goal: GoalKey{Source: "file", Identity: "plan.txt"}, Device: "example-mac", Project: "example-app",
		Content: []byte("Add a page.\nbuild it\n"), Phrase: "build it"}
	for i := 0; i < ReviewsPerGoalWithPhrase+2; i++ {
		if a := Admit(offer, Settings{SourceOn: true, ProjectEnabled: true, ProjectStopped: true}); a.Refusal != RefusedStopped || a.Goal != "" || a.Readiness != "" {
			t.Fatalf("offer %d: %+v", i, a)
		}
	}
}
