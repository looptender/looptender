package main

import (
	"errors"
	"os"
	"path/filepath"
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
	if got.State != goalinbox.Unknown || got.Goal == "" || !goalinbox.HoldsForPerson(got.State) {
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
		"a newer version":  `{"version": 2, "entries": []}`,
		"not JSON":         `{`,
		"an unknown state": `{"version": 1, "entries": [{"source": "file", "identity": "one.md", "state": "later", "goalDigest": "d", "offeredAt": "2027-01-02T09:00:00Z"}]}`,
		"a bad review id":  `{"version": 1, "entries": [{"source": "file", "identity": "one.md", "state": "reviewing", "reviewId": "short", "goalDigest": "d", "offeredAt": "2027-01-02T09:00:00Z"}]}`,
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
