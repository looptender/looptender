package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/goalinbox"
	"github.com/looptender/looptender/internal/goaltext"
	"github.com/looptender/looptender/internal/prompt"
)

type fictionalGoalSource struct {
	f    goalSourceFacts
	told []goalinbox.State
}

func (s *fictionalGoalSource) facts(goalOfferEntry, time.Time) goalSourceFacts { return s.f }
func (s *fictionalGoalSource) ended(e goalOfferEntry)                          { s.told = append(s.told, e.State) }

type goalsReviewFixture struct {
	goalFixture
	src    *fictionalGoalSource
	offers string
}

const fictionalCleanGoal = "Add a fictional-offered greeting page.\nIt greets the visitor by name."

func newGoalsReviewFixture(t *testing.T, text string) goalsReviewFixture {
	t.Helper()
	f := goalsReviewFixture{goalFixture: newGoalFixture(t, "example-offered")}
	f.src = &fictionalGoalSource{f: goalSourceFacts{SourceOn: true, ProjectEnabled: true, Standing: goalinbox.Stands, ProjectDir: f.project, Label: "plan.txt, saved 3 hours ago"}}
	goalSources["file"] = f.src
	oldNow := goalsReviewNow
	goalsReviewNow = func() time.Time { return goalOfferT0.Add(time.Minute) }
	t.Cleanup(func() { delete(goalSources, "file"); goalsReviewNow = oldNow })
	dir, err := goalOffersDir()
	if err != nil {
		t.Fatal(err)
	}
	f.offers = dir
	if text != "" {
		f.offer(t, text, goalOfferT0)
	}
	return f
}

func (f goalsReviewFixture) offer(t *testing.T, text string, at time.Time) {
	t.Helper()
	h, err := acquireGoalOffers(f.offers, at)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()
	if _, a, err := h.offer(fictionalOffer("plan.txt", text), "fictional-reference", goalOfferOn); err != nil || a.Refusal != goalinbox.Accepted {
		t.Fatalf("%+v %v", a, err)
	}
}

func (f goalsReviewFixture) entries(t *testing.T) []goalOfferEntry {
	t.Helper()
	h, err := acquireGoalOffers(f.offers, goalsReviewNow())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()
	return h.rec.Entries
}

func (f goalsReviewFixture) review(typed ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := goalsReview(env{context.Background(), &out, &errOut}, goalsReviewOptions{agent: "claude", name: f.name}, &typedLines{typed}, f.lookPath)
	return code, out.String(), errOut.String()
}

func (f goalsReviewFixture) nothingWritten(t *testing.T) {
	t.Helper()
	if _, err := os.Lstat(f.dir); !os.IsNotExist(err) {
		t.Fatalf("setup folder exists: %v", err)
	}
	if *f.starts != 0 {
		t.Fatalf("a supervisor was started %d time(s)", *f.starts)
	}
}

func TestGoalReviewOfAnOfferedGoalStartsALoopThatCarriesItsText(t *testing.T) {
	f := newGoalsReviewFixture(t, fictionalOfferedGoal)
	code, out, errOut := f.review("yes")
	if code != exitOK || *f.starts != 1 {
		t.Fatalf("%d, %d starts\n%s\n%s", code, *f.starts, errOut, out)
	}
	for _, want := range []string{"Review: start loop " + f.name + " from an offered goal", "PERMISSIONS THE AGENT GETS", "From: file, plan.txt, saved 3 hours ago, on example-device",
		"2 lines, ", "It is shown whole at the end of the first message below", "First message, exactly as the agent receives it; the goal is its last part", fictionalCleanGoal + "\n----- end -----", "Project\n  " + f.project, "----- first message -----", "Expires in 60 minutes", "Loop " + f.name + " is set up. Starting it."} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q\n%s", want, out)
		}
	}
	if strings.Contains(out, "build it") || strings.Contains(out, "READ THIS FIRST") {
		t.Errorf("the review shows the ready phrase or a notice that does not apply\n%s", out)
	}
	if strings.Index(out, "PERMISSIONS THE AGENT GETS") > strings.Index(out, "Goal\n") {
		t.Errorf("the permissions are not first in the review\n%s", out)
	}
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Loop.GoalTextFile != goaltext.Path(cfg.Loop.StateDir) || !cfg.Loop.PromptGoal {
		t.Fatalf("configuration: %q", cfg.Loop.GoalTextFile)
	}
	text, rec, err := goaltext.Load(cfg.Loop.StateDir, cfg.Loop.GoalTextFile)
	if err != nil || text != fictionalCleanGoal || rec.SHA256 != goalinbox.GoalDigest(fictionalCleanGoal) || rec.GoalRevision != 1 {
		t.Fatalf("stored goal text: %q %+v %v", text, rec, err)
	}
	if got := loopGoalFile(cfg.Loop.StateDir, cfg.Loop.Name); got != cfg.Loop.GoalTextFile {
		t.Errorf("the goal record refers to %q", got)
	}
	if _, err := os.Lstat(filepath.Join(f.dir, "task.md")); !os.IsNotExist(err) {
		t.Errorf("a second copy of the goal was written: %v", err)
	}
	if strings.Contains(strings.Join(cfg.Loop.Claude.ExtraArgs, " "), "Read(") {
		t.Errorf("a read rule was written: %v", cfg.Loop.Claude.ExtraArgs)
	}
	saved, err := cfg.Loop.PromptText()
	if err != nil || !strings.Contains(saved, initGoalTextTask) || strings.Contains(saved, "fictional-offered") {
		t.Errorf("prompt: %v\n%s", err, saved)
	}
	m, err := prompt.ComposeWakeWith(cfg.Loop, prompt.WakeFacts{NoChildren: true})
	if err != nil || !strings.HasSuffix(m.Text, "\n"+goaltext.Heading(rec)+"\n"+fictionalCleanGoal+"\n") {
		t.Errorf("the first message does not end with the goal: %v\n%s", err, m.Text)
	}
	shown := out[strings.Index(out, "----- first message -----\n")+len("----- first message -----\n"):]
	shown = shown[:strings.Index(shown, "\n----- end -----")]
	if strings.TrimRight(m.Text, "\n") != startGoalWithID(shown, m.GoalID) {
		t.Errorf("the message shown is not the message saved")
	}
	if entries, _ := os.ReadDir(f.project); len(entries) != 2 {
		t.Errorf("the project gained files: %v", entries)
	}
	got := f.entries(t)
	if len(got) != 1 || got[0].State != goalinbox.Started || got[0].Goal != "" || got[0].Loop != f.name || got[0].StateDir != cfg.Loop.StateDir {
		t.Fatalf("the offer: %+v", got)
	}
	if strings.Contains(goalOffersFileText(t, f.offers), "fictional-offered") {
		t.Error("the record of offers keeps the text of a started goal")
	}
	if len(f.src.told) != 1 || f.src.told[0] != goalinbox.Started {
		t.Errorf("the source was told: %v", f.src.told)
	}
	if code, out, _ := f.review("yes"); code != exitOK || !strings.Contains(out, "No goal is waiting for a review.") || *f.starts != 1 {
		t.Errorf("a second run: %d %s", code, out)
	}
}

func TestGoalReviewAnswersThatStartNothing(t *testing.T) {
	for name, c := range map[string]struct {
		typed []string
		state goalinbox.State
		says  string
	}{
		"no":                 {[]string{"no"}, goalinbox.Declined, "Declined"},
		"an empty line":      {[]string{""}, goalinbox.Declined, "Declined"},
		"Yes with a capital": {[]string{"Yes"}, goalinbox.Declined, "Declined"},
		"no answer":          {nil, goalinbox.Offered, "the goal still waits for a review"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newGoalsReviewFixture(t, fictionalOfferedGoal)
			code, out, errOut := f.review(c.typed...)
			if code == exitOK || !strings.Contains(out, c.says) {
				t.Fatalf("%d\n%s\n%s", code, out, errOut)
			}
			f.nothingWritten(t)
			got := f.entries(t)
			if len(got) != 1 || got[0].State != c.state || (c.state == goalinbox.Declined) != (got[0].Goal == "") || got[0].ReviewID != "" && c.state == goalinbox.Offered {
				t.Fatalf("the offer: %+v", got)
			}
		})
	}
}

func TestGoalReviewShowsNothingWhenNoGoalStands(t *testing.T) {
	for name, c := range map[string]struct {
		change func(f *goalsReviewFixture)
		says   string
		state  goalinbox.State
	}{
		"no offer":            {func(f *goalsReviewFixture) {}, "No goal is waiting for a review.", ""},
		"the source is off":   {func(f *goalsReviewFixture) { f.src.f.SourceOn = false }, "turned off on this device", goalinbox.Void},
		"an unknown source":   {func(f *goalsReviewFixture) { delete(goalSources, "file") }, "turned off on this device", goalinbox.Void},
		"project not enabled": {func(f *goalsReviewFixture) { f.src.f.ProjectEnabled = false }, "not enabled", goalinbox.Void},
		"a standing stop":     {func(f *goalsReviewFixture) { f.src.f.ProjectStopped = true }, "standing stop", goalinbox.Void},
		"the goal changed":    {func(f *goalsReviewFixture) { f.src.f.Standing = goalinbox.StandsChanged }, "changed after it was offered", goalinbox.Void},
		"the goal is gone":    {func(f *goalsReviewFixture) { f.src.f.Standing = goalinbox.StandsRemoved }, "removed after it was offered", goalinbox.Void},
		"the goal is unread":  {func(f *goalsReviewFixture) { f.src.f.Standing = goalinbox.StandsUnknown }, "could not be read again", goalinbox.Offered},
		"paused":              {func(f *goalsReviewFixture) { f.src.f.Paused = true }, "Goals are paused", goalinbox.Offered},
	} {
		t.Run(name, func(t *testing.T) {
			text := fictionalOfferedGoal
			if c.state == "" {
				text = ""
			}
			f := newGoalsReviewFixture(t, text)
			c.change(&f)
			code, out, errOut := f.review("yes")
			if code != exitOK || !strings.Contains(out, c.says) || strings.Contains(out, "Review: start loop") {
				t.Fatalf("%d\n%s\n%s", code, out, errOut)
			}
			f.nothingWritten(t)
			got := f.entries(t)
			if c.state == "" && len(got) != 0 || c.state != "" && (len(got) != 1 || got[0].State != c.state || got[0].Reviews != 0) {
				t.Fatalf("the offer: %+v", got)
			}
		})
	}
}

func TestGoalReviewIsRefusedWhereNoPersonAnswers(t *testing.T) {
	for name, change := range map[string]func(){
		"an agent's session": func() { startFirstSessionByPerson = func() bool { return false } },
		"output to a file": func() {
			startGoalOutputIsTerminal = func(io.Writer) bool { return false }
		},
		"input not a terminal": func() { initInputIsTerminal = func(io.Reader) bool { return false } },
	} {
		t.Run(name, func(t *testing.T) {
			f := newGoalsReviewFixture(t, fictionalOfferedGoal)
			change()
			code, out, errOut := f.review("yes")
			if code == exitOK || !strings.Contains(errOut, "goals review stopped, nothing changed") || strings.Contains(out, "Review:") {
				t.Fatalf("%d\n%s\n%s", code, out, errOut)
			}
			f.nothingWritten(t)
			if got := f.entries(t); len(got) != 1 || got[0].State != goalinbox.Offered || got[0].Reviews != 0 {
				t.Fatalf("the offer: %+v", got)
			}
		})
	}
}

func TestGoalReviewShowsAnEarlierUnknownOutcomeFirst(t *testing.T) {
	f := newGoalsReviewFixture(t, fictionalOfferedGoal)
	h, err := acquireGoalOffers(f.offers, goalOfferT0)
	if err != nil {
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
	f.offer(t, "Add a fictional-changed page.\nbuild it", goalOfferT0.Add(time.Second))
	code, out, errOut := f.review("yes")
	if code != exitOK || *f.starts != 1 {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	notice, permissions := strings.Index(out, "READ THIS FIRST\n  "+goalinbox.EarlierUnknownNotice), strings.Index(out, "PERMISSIONS THE AGENT GETS")
	if notice < 0 || notice > permissions || notice > strings.Index(out, "Type yes") {
		t.Fatalf("the notice is not shown before the question\n%s", out)
	}
	got := f.entries(t)
	if len(got) != 2 || got[0].State != goalinbox.Unknown || got[1].State != goalinbox.Started {
		t.Fatalf("the offers: %+v", got)
	}
}

func TestGoalReviewHoldsTheLoopWhenTheStartHasNoClearResult(t *testing.T) {
	f := newGoalsReviewFixture(t, fictionalOfferedGoal)
	startDetached = func(env, string, string, bool) int { *f.starts++; return exitFailed }
	code, out, errOut := f.review("yes")
	if code == exitOK || *f.starts != 1 || !strings.Contains(errOut, "never retried") {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if ctl, err := control.Load(cfg.Loop.StateDir); err != nil || !ctl.AwaitingUser {
		t.Fatalf("the loop is not held: %+v %v", ctl, err)
	}
	got := f.entries(t)
	if len(got) != 1 || got[0].State != goalinbox.Unknown || got[0].Goal != "" || got[0].Loop != f.name {
		t.Fatalf("the offer: %+v", got)
	}
	if code, out, _ := f.review("yes"); code != exitOK || !strings.Contains(out, "No goal is waiting") || *f.starts != 1 {
		t.Fatalf("a second run started again: %d %s", code, out)
	}
	f.offer2(t, fictionalOfferedGoal)
}

func (f goalsReviewFixture) offer2(t *testing.T, text string) {
	t.Helper()
	h, err := acquireGoalOffers(f.offers, goalsReviewNow())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()
	if _, a, err := h.offer(fictionalOffer("plan.txt", text), "", goalOfferOn); err != nil || a.Wait != goalinbox.WaitUnknown || !a.Held {
		t.Fatalf("the same goal was offered again after an unknown outcome: %+v %v", a, err)
	}
}

func TestGoalReviewShowsALongGoalInFullOnRequest(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 40; i++ {
		b.WriteString("Step of the fictional-offered plan, written out at some length so the goal is long.\n")
	}
	b.WriteString("The fictional-last line.\nbuild it\n")
	f := newGoalsReviewFixture(t, b.String())
	code, out, errOut := f.review("goal", "yes")
	if code != exitOK || *f.starts != 1 {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	first := out[:strings.Index(out, "Type yes")]
	if !strings.Contains(first, "Its first 12 lines are shown") || !strings.Contains(first, "41 lines, ") || !strings.Contains(first, "----- first message -----") ||
		!strings.Contains(first, "----- end of the part shown; 29 more lines of the goal follow -----") || strings.Count(first, "Step of the fictional-offered plan") != 12 || strings.Contains(first, "fictional-last") || !strings.Contains(first, "Type goal to read all of it") || !strings.Contains(out, "or goal to read the whole goal") {
		t.Fatalf("the review of a long goal\n%s", first)
	}
	if !strings.Contains(out[len(first):], "The fictional-last line.\n----- end -----") {
		t.Fatalf("the whole goal was not shown on request\n%s", out[len(first):])
	}
}

func TestGoalReviewTakesOverAReviewLeftOpen(t *testing.T) {
	f := newGoalsReviewFixture(t, fictionalOfferedGoal)
	h, err := acquireGoalOffers(f.offers, goalOfferT0)
	if err != nil {
		t.Fatal(err)
	}
	left, _, err := h.openReview(false, fixedReviewDigest)
	h.Release()
	if err != nil {
		t.Fatal(err)
	}
	code, out, errOut := f.review("yes")
	if code != exitOK || *f.starts != 1 || !strings.Contains(out, "An earlier review was left open") {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	got := f.entries(t)
	if len(got) != 1 || got[0].State != goalinbox.Started || got[0].ReviewID == left.ReviewID || got[0].Reviews != 2 {
		t.Fatalf("the offer: %+v", got)
	}
}

func changedGoalsReviewPreview(t *testing.T, change func(string) string) {
	t.Helper()
	old := goalsReviewPreview
	t.Cleanup(func() { goalsReviewPreview = old })
	goalsReviewPreview = func(e env, plan initOptions, cfg *config.Config, rawPrompt string, spec control.GoalSpec, goalText string) (string, error) {
		m, err := old(e, plan, cfg, rawPrompt, spec, goalText)
		return change(m), err
	}
}

func TestGoalReviewRefusesAFirstMessageItCannotShowAsSent(t *testing.T) {
	for name, c := range map[string]struct {
		added string
		count string
	}{
		"a terminal control sequence":    {"\x1b[2Jfictional memory line\n", "hold 1 characters"},
		"a character that draws nothing": {"fictional\u200bmemory line\n", "hold 1 characters"},
		"a line end of another kind":     {"fictional memory line\r\n", "hold 0 characters"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newGoalsReviewFixture(t, fictionalOfferedGoal)
			changedGoalsReviewPreview(t, func(m string) string { return c.added + m })
			code, out, errOut := f.review("yes")
			if code == exitOK || !strings.Contains(out, "Not shown: the first message would "+c.count) || strings.Contains(out, "Review: start loop") || strings.Contains(out, "\x1b") {
				t.Fatalf("%d\n%q\n%s", code, out, errOut)
			}
			f.nothingWritten(t)
			if got := f.entries(t); len(got) != 1 || got[0].State != goalinbox.Offered || got[0].Reviews != 0 {
				t.Fatalf("the goal does not simply wait: %+v", got)
			}
		})
	}
}

func TestGoalReviewSaysFirstLinesOnlyWhenThatIsWhatItPrints(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 40; i++ {
		b.WriteString("Step of the fictional-offered plan, written out at some length so the goal is long.\n")
	}
	b.WriteString("The fictional-last line.\nbuild it\n")
	f := newGoalsReviewFixture(t, b.String())
	changedGoalsReviewPreview(t, func(m string) string { return m + "A fictional closing line.\n" })
	_, out, _ := f.review("no")
	if !strings.Contains(out, "It is shown whole in the first message below") || strings.Contains(out, "first 12 lines") || strings.Contains(out, "more lines of the goal follow") ||
		!strings.Contains(out, "First message, exactly as the agent receives it\n") || !strings.Contains(out, "The fictional-last line.\nA fictional closing line.\n----- end -----") || strings.Contains(out, "or goal to read") {
		t.Fatalf("%s", out)
	}
}
