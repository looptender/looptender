package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/goalinbox"
)

var goalOfferT0 = time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC)

const fictionalOfferedGoal = "Add a fictional-offered greeting page.\nIt greets the visitor by name.\nbuild it\n"

var goalOfferOn = goalOfferSettings{SourceOn: true, ProjectEnabled: true}

func goalOffersTestDir(t *testing.T) string {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(base, "goal-offers")
}

func goalOffersAt(t *testing.T, dir string, at time.Time) *goalOffersHold {
	t.Helper()
	h, err := acquireGoalOffers(dir, at)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Release)
	return h
}

func fictionalOffer(identity, text string) goalinbox.Offer {
	return goalinbox.Offer{Goal: goalinbox.GoalKey{Source: "file", Identity: identity}, Device: "example-device", Project: "example-project",
		Content: []byte(text), Phrase: goalinbox.DefaultPhrase}
}

func goalOffersFileText(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, goalOffersFile))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func fixedReviewDigest(goalOfferEntry) (string, error) { return "fictional-review-digest", nil }

var goalTerminalFacts = goalConfirmFacts{Surface: goalinbox.SurfaceTerminal, SourceOn: true, ProjectEnabled: true, Standing: goalinbox.Stands, ReviewDigest: "fictional-review-digest"}

func TestGoalOfferIsStoredOnceAndAChangedTextReplacesIt(t *testing.T) {
	dir := goalOffersTestDir(t)
	h := goalOffersAt(t, dir, goalOfferT0)
	e, a, err := h.offer(fictionalOffer("one.md", fictionalOfferedGoal), "fictional-reference", goalOfferOn)
	if err != nil || a.Refusal != goalinbox.Accepted || e.State != goalinbox.Offered || e.Readiness != goalinbox.ReadyPhrase {
		t.Fatalf("%+v %+v %v", e, a, err)
	}
	if strings.Contains(e.Goal, "build it") || !strings.HasPrefix(e.Goal, "Add a fictional-offered") || e.GoalDigest != goalinbox.GoalDigest(e.Goal) {
		t.Fatalf("stored goal: %q", e.Goal)
	}
	again, a, err := h.offer(fictionalOffer("one.md", fictionalOfferedGoal), "", goalOfferOn)
	if err != nil || a.Wait != goalinbox.WaitUnfinished || again.GoalDigest != e.GoalDigest || len(h.rec.Entries) != 1 {
		t.Fatalf("the same goal offered twice: %+v %+v %v", again, a, err)
	}
	changed, a, err := h.offer(fictionalOffer("one.md", "Add a fictional-second page.\nbuild it"), "", goalOfferOn)
	if err != nil || a.Refusal != goalinbox.Accepted || changed.State != goalinbox.Offered {
		t.Fatalf("%+v %+v %v", changed, a, err)
	}
	first := h.rec.Entries[0]
	if first.State != goalinbox.Void || first.VoidReason != goalinbox.VoidChanged || first.Goal != "" || first.Reference != "" || first.ClosedAt.IsZero() {
		t.Fatalf("the replaced offer: %+v", first)
	}
	if text := goalOffersFileText(t, dir); strings.Contains(text, "fictional-offered") || !strings.Contains(text, "fictional-second") {
		t.Fatalf("the file keeps a voided goal's text or lost the open one:\n%s", text)
	}
	info, err := os.Stat(filepath.Join(dir, goalOffersFile))
	if err != nil || info.Mode().Perm()&0o077 != 0 && filepath.Separator == '/' {
		t.Fatalf("the record is readable by others: %v %v", info.Mode(), err)
	}
}

func TestGoalOfferRefusalsAreRecordedWithoutText(t *testing.T) {
	dir := goalOffersTestDir(t)
	h := goalOffersAt(t, dir, goalOfferT0)
	for name, c := range map[string]struct {
		offer goalinbox.Offer
		set   goalOfferSettings
		want  goalinbox.Refusal
	}{
		"source off":          {fictionalOffer("a.md", fictionalOfferedGoal), goalOfferSettings{ProjectEnabled: true}, goalinbox.RefusedSourceOff},
		"paused":              {fictionalOffer("b.md", fictionalOfferedGoal), goalOfferSettings{SourceOn: true, ProjectEnabled: true, Paused: true}, goalinbox.RefusedPaused},
		"project not enabled": {fictionalOffer("c.md", fictionalOfferedGoal), goalOfferSettings{SourceOn: true}, goalinbox.RefusedProject},
		"project stopped":     {fictionalOffer("s.md", fictionalOfferedGoal), goalOfferSettings{SourceOn: true, ProjectEnabled: true, ProjectStopped: true}, goalinbox.RefusedStopped},
		"too large":           {fictionalOffer("d.md", strings.Repeat("fictional-offered ", 4000)), goalOfferOn, goalinbox.RefusedTooLarge},
		"only the phrase":     {fictionalOffer("e.md", "build it\n"), goalOfferOn, goalinbox.RefusedEmpty},
		"not ready yet":       {fictionalOffer("f.md", "Add a fictional-offered page."), goalOfferOn, goalinbox.RefusedNotReady},
	} {
		if _, a, err := h.offer(c.offer, "", c.set); err != nil || a.Refusal != c.want {
			t.Errorf("%s: %+v %v", name, a, err)
		}
	}
	if len(h.rec.Entries) != 0 || len(h.rec.Refused) != 7 {
		t.Fatalf("entries %d, refusals %d", len(h.rec.Entries), len(h.rec.Refused))
	}
	if strings.Contains(goalOffersFileText(t, dir), "fictional-offered") {
		t.Fatal("a refused goal's text was stored")
	}
	if _, _, err := h.offer(fictionalOffer("g.md", fictionalOfferedGoal), strings.Repeat("r", goalReferenceMax+1), goalOfferOn); !errors.Is(err, errGoalReference) {
		t.Fatalf("a long reference: %v", err)
	}
}

func TestOneGoalReviewIsOpenAndItsIDIsUsedOnce(t *testing.T) {
	dir := goalOffersTestDir(t)
	h := goalOffersAt(t, dir, goalOfferT0)
	for _, id := range []string{"one.md", "two.md"} {
		if _, a, err := h.offer(fictionalOffer(id, fictionalOfferedGoal), "", goalOfferOn); err != nil || a.Refusal != goalinbox.Accepted {
			t.Fatalf("%s: %+v %v", id, a, err)
		}
	}
	if _, opening, err := h.openReview(true, fixedReviewDigest); err != nil || opening != goalinbox.OpenPaused {
		t.Fatalf("a paused device opened a review: %s %v", opening, err)
	}
	e, opening, err := h.openReview(false, fixedReviewDigest)
	if err != nil || opening != goalinbox.OpenNow || e.Identity != "one.md" || e.State != goalinbox.Reviewing || !goalinbox.ValidID(e.ReviewID) || !e.ExpiresAt.Equal(goalOfferT0.Add(goalinbox.ReviewLifetime)) {
		t.Fatalf("%+v %s %v", e, opening, err)
	}
	same, opening, err := h.openReview(false, fixedReviewDigest)
	if err != nil || opening != goalinbox.OpenWaits || same.ReviewID != e.ReviewID || h.count(goalinbox.Reviewing) != 1 {
		t.Fatalf("a second review opened: %+v %s %v", same, opening, err)
	}
	for name, c := range map[string]struct {
		id     string
		change func(*goalConfirmFacts)
		want   goalinbox.Answer
	}{
		"no id":             {"", func(*goalConfirmFacts) {}, goalinbox.AnswerNoSuchReview},
		"another id":        {strings.Repeat("ab", goalinbox.IDBytes), func(*goalConfirmFacts) {}, goalinbox.AnswerNoSuchReview},
		"an agent session":  {e.ReviewID, func(f *goalConfirmFacts) { f.FromAgentSession = true }, goalinbox.AnswerAgentSession},
		"Telegram":          {e.ReviewID, func(f *goalConfirmFacts) { f.Surface = goalinbox.SurfaceTelegram }, goalinbox.AnswerSurfaceWaits},
		"the menu":          {e.ReviewID, func(f *goalConfirmFacts) { f.Surface = goalinbox.SurfaceMenu }, goalinbox.AnswerSurface},
		"paused":            {e.ReviewID, func(f *goalConfirmFacts) { f.Paused = true }, goalinbox.AnswerPaused},
		"the source unread": {e.ReviewID, func(f *goalConfirmFacts) { f.Standing = goalinbox.StandsUnknown }, goalinbox.AnswerGoalUnread},
	} {
		f := goalTerminalFacts
		c.change(&f)
		got, v, err := h.confirm(c.id, f)
		if err != nil || v.Answer != c.want || got.State == goalinbox.Confirmed || h.count(goalinbox.Reviewing) != 1 {
			t.Errorf("%s: %+v %+v %v", name, got, v, err)
		}
	}
	got, v, err := h.confirm(e.ReviewID, goalTerminalFacts)
	if err != nil || v.Answer != goalinbox.AnswerStart || got.State != goalinbox.Confirmed || got.Goal == "" {
		t.Fatalf("%+v %+v %v", got, v, err)
	}
	if _, opening, _ := h.openReview(false, fixedReviewDigest); opening != goalinbox.OpenWaits {
		t.Fatalf("a review opened while a start is under way: %s", opening)
	}
	done, err := h.step(e.ReviewID, goalinbox.LaunchStarted, "", "example-loop", "/fictional/state")
	if err != nil || done.State != goalinbox.Started || done.Goal != "" || done.Loop != "example-loop" || done.StateDir != "/fictional/state" {
		t.Fatalf("%+v %v", done, err)
	}
	if _, v, err := h.confirm(e.ReviewID, goalTerminalFacts); err != nil || v.Answer != goalinbox.AnswerAlreadyClosed {
		t.Fatalf("the id was used twice: %+v %v", v, err)
	}
	if strings.Contains(goalOffersFileText(t, dir), "It greets the visitor") != true {
		t.Fatal("the waiting second offer lost its text")
	}
	if _, a, err := h.offer(fictionalOffer("one.md", fictionalOfferedGoal), "", goalOfferOn); err != nil || a.Wait != goalinbox.WaitStarted {
		t.Fatalf("a started goal was offered again: %+v %v", a, err)
	}
	next, opening, err := h.openReview(false, fixedReviewDigest)
	if err != nil || opening != goalinbox.OpenNow || next.Identity != "two.md" || next.ReviewID == e.ReviewID {
		t.Fatalf("%+v %s %v", next, opening, err)
	}
	declined, err := h.step(next.ReviewID, goalinbox.Decline, "", "", "")
	if err != nil || declined.State != goalinbox.Declined || declined.Goal != "" {
		t.Fatalf("%+v %v", declined, err)
	}
	if strings.Contains(goalOffersFileText(t, dir), "fictional-offered") {
		t.Fatal("the file keeps the text of a started or declined goal")
	}
	if _, err := h.step(next.ReviewID, goalinbox.Confirm, "", "", ""); !errors.Is(err, errGoalOfferStep) {
		t.Fatalf("a confirmation without the decision: %v", err)
	}
}

func TestAGoalOfferConfirmedWithNoOutcomeIsUnknownAndNeverOfferedAgain(t *testing.T) {
	dir := goalOffersTestDir(t)
	h, err := acquireGoalOffers(dir, goalOfferT0)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.offer(fictionalOffer("one.md", fictionalOfferedGoal), "", goalOfferOn); err != nil {
		t.Fatal(err)
	}
	e, _, err := h.openReview(false, fixedReviewDigest)
	if err != nil {
		t.Fatal(err)
	}
	if _, v, err := h.confirm(e.ReviewID, goalTerminalFacts); err != nil || v.Answer != goalinbox.AnswerStart {
		t.Fatalf("%+v %v", v, err)
	}
	h.Release()
	h = goalOffersAt(t, dir, goalOfferT0.Add(time.Minute))
	got := h.rec.Entries[0]
	if got.State != goalinbox.Unknown || got.Goal != "" || got.GoalDigest == "" || !goalinbox.HoldsForPerson(got.State) {
		t.Fatalf("after a lost outcome: %+v", got)
	}
	if !strings.Contains(goalOffersFileText(t, dir), `"state": "unknown"`) {
		t.Fatal("the unknown outcome was not saved")
	}
	if _, a, err := h.offer(fictionalOffer("one.md", fictionalOfferedGoal), "", goalOfferOn); err != nil || a.Wait != goalinbox.WaitUnknown || !a.Held {
		t.Fatalf("offered again after an unknown outcome: %+v %v", a, err)
	}
	if _, err := h.step(e.ReviewID, goalinbox.LaunchStarted, "", "example-loop", ""); !errors.Is(err, errGoalOfferStep) {
		t.Fatalf("an unknown outcome was changed afterwards: %v", err)
	}
}

func TestAGoalReviewExpiresAndItsTextIsRemoved(t *testing.T) {
	dir := goalOffersTestDir(t)
	h, err := acquireGoalOffers(dir, goalOfferT0)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.offer(fictionalOffer("one.md", fictionalOfferedGoal), "", goalOfferOn); err != nil {
		t.Fatal(err)
	}
	e, _, err := h.openReview(false, fixedReviewDigest)
	if err != nil {
		t.Fatal(err)
	}
	h.Release()
	h, err = acquireGoalOffers(dir, goalOfferT0.Add(goalinbox.ReviewLifetime-time.Second))
	if err != nil || h.rec.Entries[0].State != goalinbox.Reviewing {
		t.Fatalf("expired early: %v", err)
	}
	h.Release()
	h = goalOffersAt(t, dir, goalOfferT0.Add(goalinbox.ReviewLifetime))
	if got := h.rec.Entries[0]; got.State != goalinbox.Expired || got.Goal != "" {
		t.Fatalf("%+v", got)
	}
	if _, v, err := h.confirm(e.ReviewID, goalTerminalFacts); err != nil || v.Answer != goalinbox.AnswerAlreadyClosed {
		t.Fatalf("an expired review was confirmed: %+v %v", v, err)
	}
	if strings.Contains(goalOffersFileText(t, dir), "fictional-offered") {
		t.Fatal("the file keeps an expired goal's text")
	}
}

func TestGoalReviewCapsPerGoalAndPerDay(t *testing.T) {
	dir := goalOffersTestDir(t)
	h := goalOffersAt(t, dir, goalOfferT0)
	for i := 0; i < goalinbox.ReviewsPerGoalWithPhrase; i++ {
		if _, a, err := h.offer(fictionalOffer("one.md", fictionalOfferedGoal), "", goalOfferOn); err != nil || a.Refusal != goalinbox.Accepted {
			t.Fatalf("offer %d: %+v %v", i, a, err)
		}
		e, opening, err := h.openReview(false, fixedReviewDigest)
		if err != nil || opening != goalinbox.OpenNow {
			t.Fatalf("review %d: %s %v", i, opening, err)
		}
		if _, err := h.step(e.ReviewID, goalinbox.Decline, "", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, a, err := h.offer(fictionalOffer("one.md", fictionalOfferedGoal), "", goalOfferOn); err != nil || a.Wait != goalinbox.WaitGoalCap {
		t.Fatalf("a fourth review of one goal: %+v %v", a, err)
	}
	for i := goalinbox.ReviewsPerGoalWithPhrase; i < goalinbox.ReviewsPerDay; i++ {
		name := "other-" + string(rune('a'+i)) + ".md"
		if _, a, err := h.offer(fictionalOffer(name, fictionalOfferedGoal), "", goalOfferOn); err != nil || a.Refusal != goalinbox.Accepted {
			t.Fatalf("offer %d: %+v %v", i, a, err)
		}
		e, opening, err := h.openReview(false, fixedReviewDigest)
		if err != nil || opening != goalinbox.OpenNow {
			t.Fatalf("review %d: %s %v", i, opening, err)
		}
		if _, err := h.step(e.ReviewID, goalinbox.Decline, "", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, a, err := h.offer(fictionalOffer("last.md", fictionalOfferedGoal), "", goalOfferOn); err != nil || a.Refusal != goalinbox.RefusedDayCap {
		t.Fatalf("a thirteenth review in a day: %+v %v", a, err)
	}
	h.now = goalOfferT0.Add(goalinbox.ReviewDay)
	if _, a, err := h.offer(fictionalOffer("last.md", fictionalOfferedGoal), "", goalOfferOn); err != nil || a.Refusal != goalinbox.Accepted {
		t.Fatalf("a day later: %+v %v", a, err)
	}
}

func TestGoalOffersRecordOfAnotherVersionIsRefused(t *testing.T) {
	dir := goalOffersTestDir(t)
	if h, err := acquireGoalOffers(dir, goalOfferT0); err != nil {
		t.Fatal(err)
	} else {
		h.Release()
	}
	for name, body := range map[string]string{
		"a newer version":         `{"version": 2, "entries": []}`,
		"not JSON":                `{`,
		"an unknown state":        `{"version": 1, "entries": [{"source": "file", "identity": "one.md", "state": "later", "goalDigest": "d", "offeredAt": "2027-01-02T09:00:00Z"}]}`,
		"bytes after the record":  `{"version": 1, "entries": []} {"version": 1, "entries": []}`,
		"text after the record":   `{"version": 1, "entries": []} later`,
		"a name that is too long": `{"version": 1, "entries": [{"source": "file", "identity": "` + strings.Repeat("a", goalOfferNameMax+1) + `", "state": "declined", "goalDigest": "d", "offeredAt": "2027-01-02T09:00:00Z"}]}`,
		"a bad review id":         `{"version": 1, "entries": [{"source": "file", "identity": "one.md", "state": "reviewing", "reviewId": "short", "goalDigest": "d", "offeredAt": "2027-01-02T09:00:00Z"}]}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, goalOffersFile), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if h, err := acquireGoalOffers(dir, goalOfferT0); err == nil {
			h.Release()
			t.Errorf("%s was read", name)
		}
		if got := goalOffersFileText(t, dir); got != body {
			t.Errorf("%s was rewritten", name)
		}
	}
}

func TestAGoalOfferAfterAnUnknownOutcomeMustShowThatBeforeTheYes(t *testing.T) {
	dir := goalOffersTestDir(t)
	h, err := acquireGoalOffers(dir, goalOfferT0)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.offer(fictionalOffer("one.md", fictionalOfferedGoal), "", goalOfferOn); err != nil {
		t.Fatal(err)
	}
	first, _, err := h.openReview(false, fixedReviewDigest)
	if err != nil {
		t.Fatal(err)
	}
	if _, v, err := h.confirm(first.ReviewID, goalTerminalFacts); err != nil || v.Answer != goalinbox.AnswerStart {
		t.Fatalf("%+v %v", v, err)
	}
	h.Release()
	h = goalOffersAt(t, dir, goalOfferT0.Add(time.Minute))
	e, a, err := h.offer(fictionalOffer("one.md", "Add a fictional-changed page.\nbuild it"), "", goalOfferOn)
	if err != nil || a.Refusal != goalinbox.Accepted || !e.NeedsPerson || !e.EarlierUnknown {
		t.Fatalf("a changed goal after an unknown outcome: %+v %+v %v", e, a, err)
	}
	review, _, err := h.openReview(false, fixedReviewDigest)
	if err != nil || !review.EarlierUnknown {
		t.Fatalf("%+v %v", review, err)
	}
	if _, v, err := h.confirm(review.ReviewID, goalTerminalFacts); err != nil || v.Answer != goalinbox.AnswerUnknownUnshown || h.count(goalinbox.Reviewing) != 1 {
		t.Fatalf("confirmed without showing the earlier outcome: %+v %v", v, err)
	}
	shown := goalTerminalFacts
	shown.UnknownShown = true
	if got, v, err := h.confirm(review.ReviewID, shown); err != nil || v.Answer != goalinbox.AnswerStart || got.State != goalinbox.Confirmed {
		t.Fatalf("%+v %+v %v", got, v, err)
	}
}

func TestGoalOffersRecordFormat(t *testing.T) {
	dir := goalOffersTestDir(t)
	h, err := acquireGoalOffers(dir, goalOfferT0)
	if err != nil {
		t.Fatal(err)
	}
	e, _, err := h.offer(fictionalOffer("one.md", fictionalOfferedGoal), "fictional-reference", goalOfferOn)
	if err != nil {
		t.Fatal(err)
	}
	h.rec.ReviewCounts = []goalReviewCount{{Source: "file", Identity: "earlier.md", WithPhrase: 2, WithoutPhrase: 1}}
	if err := h.save(false); err != nil {
		t.Fatal(err)
	}
	h.Release()
	goal, err := json.Marshal(e.Goal)
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"version\": 1,\n  \"entries\": [\n    {\n      \"source\": \"file\",\n      \"identity\": \"one.md\",\n      \"device\": \"example-device\",\n      \"project\": \"example-project\",\n" +
		"      \"reference\": \"fictional-reference\",\n      \"state\": \"offered\",\n      \"readiness\": \"phrase\",\n      \"goal\": " + string(goal) + ",\n      \"goalDigest\": \"" + goalinbox.GoalDigest(e.Goal) + "\",\n" +
		"      \"goalBytes\": " + strconv.Itoa(len(e.Goal)) + ",\n      \"offeredAt\": \"2027-01-02T09:00:00Z\"\n    }\n  ],\n" +
		"  \"reviewCounts\": [\n    {\n      \"source\": \"file\",\n      \"identity\": \"earlier.md\",\n      \"withPhrase\": 2,\n      \"withoutPhrase\": 1\n    }\n  ]\n}\n"
	if got := goalOffersFileText(t, dir); got != want {
		t.Fatalf("the saved record changed shape; a change needs a new version\n got %s\nwant %s", got, want)
	}
	if goalOffersVersion != 1 || goalOffersFile != "goal-offers.json" {
		t.Fatalf("name or version changed: %d %s", goalOffersVersion, goalOffersFile)
	}
	later := strings.Replace(want, "\"version\": 1,", "\"version\": 1,\n  \"later\": true,", 1)
	if err := os.WriteFile(filepath.Join(dir, goalOffersFile), []byte(later), 0o600); err != nil {
		t.Fatal(err)
	}
	if h, err := acquireGoalOffers(dir, goalOfferT0); err == nil {
		h.Release()
		t.Fatal("a record with a field this build does not know was read")
	}
	if got := goalOffersFileText(t, dir); got != later {
		t.Fatal("a record with a field this build does not know was rewritten")
	}
}

func TestAGoalOfferThatEndedUnknownOutlivesPruningAndCountsSurviveIt(t *testing.T) {
	dir := goalOffersTestDir(t)
	h := goalOffersAt(t, dir, goalOfferT0)
	closed := func(identity string, state goalinbox.State, reviews int) goalOfferEntry {
		return goalOfferEntry{Source: "file", Identity: identity, Device: "example-device", Project: "example-project", State: state, Readiness: goalinbox.ReadyPhrase,
			GoalDigest: goalinbox.GoalDigest(identity), GoalBytes: len(identity), OfferedAt: goalOfferT0, ClosedAt: goalOfferT0, Reviews: reviews}
	}
	h.rec.Entries = append(h.rec.Entries, closed("unknown.md", goalinbox.Unknown, 1), closed("often.md", goalinbox.Declined, goalinbox.ReviewsPerGoalWithPhrase))
	for i := range goalOffersKeepClosed + 4 {
		h.rec.Entries = append(h.rec.Entries, closed("old-"+strconv.Itoa(i)+".md", goalinbox.Declined, 0))
	}
	if err := h.save(false); err != nil {
		t.Fatal(err)
	}
	if n := h.count(goalinbox.Declined); n != goalOffersKeepClosed {
		t.Fatalf("%d declined offers are kept", n)
	}
	if last := h.latest(goalinbox.GoalKey{Source: "file", Identity: "unknown.md"}); last == nil || last.State != goalinbox.Unknown {
		t.Fatalf("the offer that ended unknown was pruned: %+v", last)
	}
	if h.latest(goalinbox.GoalKey{Source: "file", Identity: "often.md"}) != nil {
		t.Fatal("the oldest closed offer was not pruned")
	}
	if len(h.rec.ReviewCounts) != 1 || h.rec.ReviewCounts[0] != (goalReviewCount{Source: "file", Identity: "often.md", WithPhrase: goalinbox.ReviewsPerGoalWithPhrase}) {
		t.Fatalf("review counts: %+v", h.rec.ReviewCounts)
	}
	if _, a, err := h.offer(fictionalOffer("often.md", fictionalOfferedGoal), "", goalOfferOn); err != nil || a.Wait != goalinbox.WaitGoalCap {
		t.Fatalf("a pruned goal's reviews were forgotten: %+v %v", a, err)
	}
	if _, a, err := h.offer(fictionalOffer("unknown.md", fictionalOfferedGoal), "", goalOfferOn); err != nil || !a.EarlierUnknown {
		t.Fatalf("the earlier unknown outcome was forgotten: %+v %v", a, err)
	}
}

func TestAGoalOfferWhoseStoredTextNoLongerMatchesIsVoid(t *testing.T) {
	for name, change := range map[string]func(string) string{
		"other text":   func(s string) string { return strings.Replace(s, "greeting page", "payments page", 1) },
		"other length": func(s string) string { return strings.Replace(s, "\"goalBytes\": ", "\"goalBytes\": 1", 1) },
	} {
		t.Run(name, func(t *testing.T) {
			dir := goalOffersTestDir(t)
			h, err := acquireGoalOffers(dir, goalOfferT0)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := h.offer(fictionalOffer("one.md", fictionalOfferedGoal), "", goalOfferOn); err != nil {
				t.Fatal(err)
			}
			h.Release()
			before := goalOffersFileText(t, dir)
			after := change(before)
			if after == before {
				t.Fatal("the fixture did not change the record")
			}
			if err := os.WriteFile(filepath.Join(dir, goalOffersFile), []byte(after), 0o600); err != nil {
				t.Fatal(err)
			}
			h = goalOffersAt(t, dir, goalOfferT0.Add(time.Minute))
			got := h.latest(goalinbox.GoalKey{Source: "file", Identity: "one.md"})
			if got == nil || got.State != goalinbox.Void || got.VoidReason != goalVoidRecordChanged || got.Goal != "" {
				t.Fatalf("%+v", got)
			}
			if _, opening, err := h.openReview(false, fixedReviewDigest); err != nil || opening == goalinbox.OpenNow {
				t.Fatalf("a review was opened for it: %s %v", opening, err)
			}
			if strings.Contains(goalOffersFileText(t, dir), "payments page") {
				t.Fatal("the changed text is still in the record")
			}
		})
	}
}

func TestAGoalOfferThatEndsUnknownDropsItsTextAndAClosingSaveIsNeverRefusedForSize(t *testing.T) {
	dir := goalOffersTestDir(t)
	h := goalOffersAt(t, dir, goalOfferT0)
	if _, _, err := h.offer(fictionalOffer("one.md", fictionalOfferedGoal), "", goalOfferOn); err != nil {
		t.Fatal(err)
	}
	e, _, err := h.openReview(false, fixedReviewDigest)
	if err != nil {
		t.Fatal(err)
	}
	if _, v, err := h.confirm(e.ReviewID, goalTerminalFacts); err != nil || v.Answer != goalinbox.AnswerStart {
		t.Fatalf("%+v %v", v, err)
	}
	long := strings.Repeat("A fictional line of a long goal.\n", goalOffersMax/32/60)
	for i := range 64 {
		h.rec.Entries = append(h.rec.Entries, goalOfferEntry{Source: "file", Identity: "long-" + strconv.Itoa(i) + ".md", Device: "example-device", Project: "example-project",
			State: goalinbox.Reviewing, Readiness: goalinbox.ReadyPhrase, Goal: long, GoalDigest: goalinbox.GoalDigest(long), GoalBytes: len(long), OfferedAt: goalOfferT0})
	}
	gone, err := h.step(e.ReviewID, goalinbox.LaunchUnknown, "", "example-loop", "/fictional/state")
	if err != nil {
		t.Fatalf("a save that closes an offer was refused: %v", err)
	}
	if gone.State != goalinbox.Unknown || gone.Goal != "" || gone.GoalDigest == "" || gone.Reviews != 1 {
		t.Fatalf("%+v", gone)
	}
	if len(goalOffersFileText(t, dir)) <= goalOffersMax {
		t.Fatal("the fixture's record is not over the size for new offers")
	}
	if _, _, err := h.offer(fictionalOffer("two.md", fictionalOfferedGoal), "", goalOfferOn); !errors.Is(err, errGoalOffersFull) {
		t.Fatalf("a new offer was added to a record over its size: %v", err)
	}
}

func TestAChangedGoalIsNotVoidedWhenItsNewOfferHasNoRoom(t *testing.T) {
	dir := goalOffersTestDir(t)
	h := goalOffersAt(t, dir, goalOfferT0)
	if _, _, err := h.offer(fictionalOffer("one.md", fictionalOfferedGoal), "", goalOfferOn); err != nil {
		t.Fatal(err)
	}
	if _, opening, err := h.openReview(false, fixedReviewDigest); err != nil || opening != goalinbox.OpenNow {
		t.Fatalf("%s %v", opening, err)
	}
	for i := range goalOffersWaitingMax {
		if _, a, err := h.offer(fictionalOffer("other-"+strconv.Itoa(i)+".md", fictionalOfferedGoal), "", goalOfferOn); err != nil || a.Refusal != goalinbox.Accepted {
			t.Fatalf("offer %d: %+v %v", i, a, err)
		}
	}
	changed := strings.Replace(fictionalOfferedGoal, "greeting", "farewell", 1)
	if _, _, err := h.offer(fictionalOffer("one.md", changed), "", goalOfferOn); !errors.Is(err, errGoalOffersFull) {
		t.Fatalf("%v", err)
	}
	if got := h.latest(goalinbox.GoalKey{Source: "file", Identity: "one.md"}); got.State != goalinbox.Reviewing || got.VoidReason != "" || got.Goal == "" {
		t.Fatalf("the earlier offer was voided in memory: %+v", got)
	}
	if _, a, err := h.offer(fictionalOffer("other-0.md", changed), "", goalOfferOn); err != nil || a.Refusal != goalinbox.Accepted {
		t.Fatalf("a changed waiting goal could not replace its own offer at the limit: %+v %v", a, err)
	}
}

func TestAGoalOfferWithANameThatIsTooLongIsRefused(t *testing.T) {
	dir := goalOffersTestDir(t)
	h := goalOffersAt(t, dir, goalOfferT0)
	long := strings.Repeat("a", goalOfferNameMax+1)
	for name, change := range map[string]func(*goalinbox.Offer){
		"source":   func(o *goalinbox.Offer) { o.Goal.Source = long },
		"identity": func(o *goalinbox.Offer) { o.Goal.Identity = long },
		"device":   func(o *goalinbox.Offer) { o.Device = long },
		"project":  func(o *goalinbox.Offer) { o.Project = long },
	} {
		o := fictionalOffer("one.md", fictionalOfferedGoal)
		change(&o)
		if _, _, err := h.offer(o, "", goalOfferOn); !errors.Is(err, errGoalOfferNames) {
			t.Errorf("a %s that is too long: %v", name, err)
		}
	}
	if _, _, err := h.offer(fictionalOffer("one.md", fictionalOfferedGoal), strings.Repeat("a", goalReferenceMax+1), goalOfferOn); !errors.Is(err, errGoalReference) {
		t.Errorf("a reference that is too long: %v", err)
	}
	if len(h.rec.Entries) != 0 || len(h.rec.Refused) != 0 {
		t.Fatalf("something was recorded: %+v", h.rec)
	}
	o := fictionalOffer(strings.Repeat("a", goalOfferNameMax), fictionalOfferedGoal)
	if _, a, err := h.offer(o, "", goalOfferOn); err != nil || a.Refusal != goalinbox.Accepted {
		t.Fatalf("a name at the limit: %+v %v", a, err)
	}
}

func TestAChangedGoalRefusedByAdmissionStillVoidsItsEarlierOffer(t *testing.T) {
	dir := goalOffersTestDir(t)
	h := goalOffersAt(t, dir, goalOfferT0)
	if _, _, err := h.offer(fictionalOffer("one.md", fictionalOfferedGoal), "", goalOfferOn); err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(fictionalOfferedGoal, "greeting", "farewell", 1)
	if _, a, err := h.offer(fictionalOffer("one.md", changed), "", goalOfferSettings{SourceOn: true, ProjectEnabled: true, Paused: true}); err != nil || a.Refusal != goalinbox.RefusedPaused {
		t.Fatalf("%+v %v", a, err)
	}
	if got := h.rec.Entries; len(got) != 1 || got[0].State != goalinbox.Void || got[0].VoidReason != goalinbox.VoidChanged || got[0].Goal != "" {
		t.Fatalf("%+v", got)
	}
}
