package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/goalfiles"
	"github.com/looptender/looptender/internal/goalinbox"
	"github.com/looptender/looptender/internal/goaltext"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	goalsReviewNotPerson    = "goals review stopped, nothing changed. Starting an agent's first session is a person's step, taken after reading a review. Run this command yourself in a terminal window, not from inside BB or from a session looptender supervises."
	goalsReviewNoTerminal   = "goals review stopped, nothing changed. You answer its review by typing yes after reading it, so it must run in a terminal window with nothing piped or typed in before the question."
	goalsReviewOutputHidden = "goals review stopped, nothing changed. Its review must appear on your screen before you answer, and this command's output is going to a file or another program. Run it again without > or |."
	goalsReviewTooLong      = "the first message would be longer than the 20,000 bytes a Sessionpipe route accepts in one message, and a goal is never shortened"
)

type goalSourceFacts struct {
	SourceOn       bool
	Paused         bool
	ProjectEnabled bool
	ProjectStopped bool
	Standing       goalinbox.Standing
	ProjectDir     string
	Label          string
}

type goalSourceWaiting interface {
	waits(e goalOfferEntry) string
}

func goalOfferWaits(e goalOfferEntry) string {
	if src, ok := goalSources[e.Source].(goalSourceWaiting); ok {
		return src.waits(e)
	}
	return ""
}

type goalSource interface {
	facts(e goalOfferEntry, now time.Time) goalSourceFacts
	ended(e goalOfferEntry)
}

var goalSources = map[string]goalSource{goalfiles.Source: goalFilesSource{}}

var goalsReviewNow = func() time.Time { return time.Now().UTC() }

func goalSourceFactsOf(e goalOfferEntry, now time.Time) goalSourceFacts {
	src, ok := goalSources[e.Source]
	if !ok {
		return goalSourceFacts{}
	}
	return src.facts(e, now)
}

func goalSourceEnded(e goalOfferEntry) {
	if src, ok := goalSources[e.Source]; ok {
		src.ended(e)
	}
}

func goalsCommand(e env, args []string) int {
	if len(args) == 0 {
		e.errf(goalsUsage)
		return exitUsage
	}
	switch args[0] {
	case "review":
	case "scan":
		if len(args) != 1 {
			e.errf(goalsUsage)
			return exitUsage
		}
		return goalsScan(e)
	case "folder":
		return goalsFolderCommand(e, args[1:], startGoalInput)
	default:
		e.errf(goalsUsage)
		return exitUsage
	}
	var o goalsReviewOptions
	fs := flag.NewFlagSet("goals review", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	fs.StringVar(&o.agent, "agent", "", "claude or codex (default: the one that is installed, or the first on your list)")
	fs.StringVar(&o.name, "name", "", "the new loop's name (default: made from the project and the goal)")
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fs.NArg() != 0 {
		e.errf("goals review: unexpected arguments")
		return exitUsage
	}
	return goalsReview(e, o, startGoalInput, exec.LookPath)
}

type goalsReviewOptions struct {
	agent, name string
}

var goalsReviewPreview = startGoalPreview

const goalsReviewUnseen = "Not shown: the first message would hold %d characters that draw nothing or control a terminal, or line ends a terminal shows differently, in the part looptender adds from this device's working agreement, shared rules, memory or away lines. A review cannot show that message as it would be sent, so none is opened. Nothing was written and nothing started; the goal still waits for a review.\n"

func goalVoidSentence(reason goalinbox.VoidReason) string {
	switch reason {
	case goalinbox.VoidChanged:
		return "the goal changed after it was offered"
	case goalinbox.VoidRemoved:
		return "the goal was removed after it was offered"
	case goalinbox.VoidSourceOff:
		return "the place the goal came from is turned off on this device"
	case goalinbox.VoidProjectOff:
		return "its project is not enabled for goals from that place"
	case goalinbox.VoidProjectStopped:
		return "its project has a standing stop"
	case goalVoidRecordChanged:
		return "its stored text no longer matches what was recorded when it was offered"
	}
	return "it no longer stands"
}

func goalAnswerSentence(a goalinbox.Answer) string {
	switch a {
	case goalinbox.AnswerAgentSession:
		return "the answer came from an agent's session"
	case goalinbox.AnswerNoSuchReview, goalinbox.AnswerAlreadyClosed:
		return "this review was already answered or replaced"
	case goalinbox.AnswerExpired:
		return "this review expired"
	case goalinbox.AnswerPaused:
		return "goals are paused on this device"
	case goalinbox.AnswerSourceOff:
		return goalVoidSentence(goalinbox.VoidSourceOff)
	case goalinbox.AnswerProject:
		return goalVoidSentence(goalinbox.VoidProjectOff)
	case goalinbox.AnswerProjectStopped:
		return goalVoidSentence(goalinbox.VoidProjectStopped)
	case goalinbox.AnswerGoalChanged:
		return goalVoidSentence(goalinbox.VoidChanged)
	case goalinbox.AnswerGoalRemoved:
		return goalVoidSentence(goalinbox.VoidRemoved)
	case goalinbox.AnswerGoalUnread:
		return "the goal could not be read again to see whether it changed"
	case goalinbox.AnswerReviewChanged:
		return "what the review showed is no longer what would start"
	case goalinbox.AnswerClock:
		return "this computer's clock is earlier than when the review opened"
	case goalinbox.AnswerUnknownUnshown:
		return "the review did not show that an earlier start may still be running"
	}
	return "this way of confirming is not allowed"
}

func goalsReviewLoopName(project string, e goalOfferEntry) string {
	name := initCorrectedName(filepath.Base(project) + "-goal-" + e.GoalDigest[:6])
	if !initNameValid(name) {
		return "goal-" + e.GoalDigest[:6]
	}
	return name
}

type goalsReviewRun struct {
	e        env
	dir      string
	entry    goalOfferEntry
	facts    goalSourceFacts
	reviewID string
	hold     *goalOffersHold
	answered bool
}

func (r *goalsReviewRun) with(do func(h *goalOffersHold) error) error {
	h, err := acquireGoalOffers(r.dir, goalsReviewNow())
	if err != nil {
		return err
	}
	defer h.Release()
	return do(h)
}

func (r *goalsReviewRun) next() (bool, error) {
	found := false
	err := r.with(func(h *goalOffersHold) error {
		for i := range h.rec.Entries {
			left := h.rec.Entries[i]
			if left.State != goalinbox.Reviewing {
				continue
			}
			if _, err := h.step(left.ReviewID, goalinbox.ReviewChanged, "", "", ""); err != nil {
				return err
			}
			fmt.Fprintln(r.e.stdout, "An earlier review was left open. It is closed, and the goal is shown again below.")
		}
		for {
			var e *goalOfferEntry
			for i := range h.rec.Entries {
				if h.rec.Entries[i].State == goalinbox.Offered && goalOfferWaits(h.rec.Entries[i]) == "" {
					e = &h.rec.Entries[i]
					break
				}
			}
			if e == nil {
				return nil
			}
			f := goalSourceFactsOf(*e, h.now)
			reason := goalinbox.VoidReason("")
			switch {
			case !f.SourceOn:
				reason = goalinbox.VoidSourceOff
			case !f.ProjectEnabled:
				reason = goalinbox.VoidProjectOff
			case f.ProjectStopped:
				reason = goalinbox.VoidProjectStopped
			case f.Standing == goalinbox.StandsChanged:
				reason = goalinbox.VoidChanged
			case f.Standing == goalinbox.StandsRemoved:
				reason = goalinbox.VoidRemoved
			}
			if reason != "" {
				gone, err := h.void(e.key(), reason)
				if err != nil {
					return err
				}
				goalSourceEnded(gone)
				fmt.Fprintf(r.e.stdout, "A waiting goal is not shown: %s.\n", goalVoidSentence(reason))
				continue
			}
			if f.Paused {
				fmt.Fprintln(r.e.stdout, "Goals are paused on this device, so no review is shown. Nothing changed.")
				return nil
			}
			if f.Standing != goalinbox.Stands {
				fmt.Fprintln(r.e.stdout, "The waiting goal could not be read again to see whether it changed, so no review is shown. Nothing changed.")
				return nil
			}
			if goalinbox.DecideOpen(1, h.count(goalinbox.Reviewing, goalinbox.Confirmed), h.reviewsToday(), false) == goalinbox.OpenDayCap {
				fmt.Fprintf(r.e.stdout, "This device has shown %d goal reviews in the last 24 hours, which is the most it shows. Nothing changed.\n", goalinbox.ReviewsPerDay)
				return nil
			}
			r.entry, r.facts, found = *e, f, true
			return nil
		}
	})
	return found, err
}

func (r *goalsReviewRun) open(digest string) error {
	return r.with(func(h *goalOffersHold) error {
		opened, opening, err := h.openReview(false, func(goalOfferEntry) (string, error) { return digest, nil })
		if err != nil {
			return err
		}
		if opening != goalinbox.OpenNow || opened.key() != r.entry.key() || opened.GoalDigest != r.entry.GoalDigest {
			return errors.New("the waiting goals changed while this review was being prepared; run the command again")
		}
		r.entry, r.reviewID = opened, opened.ReviewID
		return nil
	})
}

func (r *goalsReviewRun) leave(event goalinbox.Event) {
	if r.reviewID == "" || r.answered {
		return
	}
	r.answered = true
	_ = r.with(func(h *goalOffersHold) error {
		gone, err := h.step(r.reviewID, event, "", "", "")
		if err == nil && goalinbox.Closed(gone.State) {
			goalSourceEnded(gone)
		}
		return err
	})
}

func (r *goalsReviewRun) confirm(digest string) error {
	h, err := acquireGoalOffers(r.dir, goalsReviewNow())
	if err != nil {
		return err
	}
	f := goalSourceFactsOf(r.entry, h.now)
	got, v, err := h.confirm(r.reviewID, goalConfirmFacts{Surface: goalinbox.SurfaceTerminal, FromAgentSession: !startFirstSessionByPerson(), Paused: f.Paused,
		SourceOn: f.SourceOn, ProjectEnabled: f.ProjectEnabled, ProjectStopped: f.ProjectStopped, Standing: f.Standing, ReviewDigest: digest, UnknownShown: r.entry.EarlierUnknown})
	if err != nil || v.Answer != goalinbox.AnswerStart {
		h.Release()
		if err != nil {
			return err
		}
		r.answered = v.Event != ""
		if goalinbox.Closed(got.State) {
			goalSourceEnded(got)
		}
		fmt.Fprintf(r.e.stdout, "Not started: %s. Nothing was written and nothing started.\n", goalAnswerSentence(v.Answer))
		return errInitReviewDeclined
	}
	r.entry, r.hold, r.answered = got, h, true
	return nil
}

func (r *goalsReviewRun) finish(event goalinbox.Event, loop, stateDir string) {
	if r.hold == nil {
		return
	}
	gone, err := r.hold.step(r.reviewID, event, "", loop, stateDir)
	r.hold.Release()
	r.hold = nil
	if err != nil {
		r.e.errf("goals review: the record of offered goals could not be updated (%v). It will read this goal's outcome as unknown and not offer it again", err)
		return
	}
	goalSourceEnded(gone)
}

func printGoalsReview(w io.Writer, r startGoalReview, entry goalOfferEntry, f goalSourceFacts, view goalinbox.GoalView) {
	fmt.Fprintf(w, "\nReview: start loop %s from an offered goal\n\n", r.name)
	if entry.EarlierUnknown {
		fmt.Fprintf(w, "READ THIS FIRST\n  %s\n\n", goalinbox.EarlierUnknownNotice)
	}
	fmt.Fprintln(w, "PERMISSIONS THE AGENT GETS (read this first; one yes below grants all of it)")
	if len(r.permissions) == 0 {
		fmt.Fprintln(w, "  None added. The agent keeps its own settings, so it may be unable to change files or to mark the goal complete.")
	}
	for _, line := range r.permissions {
		fmt.Fprintln(w, line)
	}
	fmt.Fprintln(w, "  Folders the agent may write, where its settings allow writing:")
	folders := newServiceFolders()
	folders.addRoute(r.cfg.Loop.Agent)
	for _, folder := range folders.folders {
		fmt.Fprintf(w, "    %s (%s)\n", folder.path, folder.role)
	}
	for _, n := range r.notices {
		fmt.Fprintf(w, "  Note: %s\n", n)
	}
	from := entry.Source
	if f.Label != "" {
		from += ", " + f.Label
	}
	fmt.Fprintf(w, "Goal\n  From: %s, on %s\n", from, entry.Device)
	message := strings.TrimRight(r.message, "\n")
	fixed, ends := strings.CutSuffix(message, entry.Goal)
	fixed, _ = goalinbox.Clean(fixed)
	if !ends {
		message, _ = goalinbox.Clean(message)
	}
	if view.Whole || !ends {
		fmt.Fprintf(w, "  %d lines, %d characters. It is shown whole in the first message below.\n", view.Lines, view.Chars)
	} else {
		fmt.Fprintf(w, "  %d lines, %d characters. Its first %d lines are shown at the end of the first message below. Type goal to read all of it before you answer.\n", view.Lines, view.Chars, view.ShownLines)
	}
	if view.ControlRemoved > 0 {
		fmt.Fprintf(w, "  %d characters that draw nothing were removed from it.\n", view.ControlRemoved)
	}
	fmt.Fprintln(w, "  The agent gets exactly this text, as plain text. It is kept with the loop, so a later change where it was written does not reach the agent.")
	fmt.Fprintf(w, "Project\n  %s\n", r.project)
	fmt.Fprintf(w, "Route\n  %s\n", startGoalRoute(r.cfg))
	for _, line := range savedRouteLines(r.cfg.Loop.Agent) {
		fmt.Fprintf(w, "  %s\n", line)
	}
	switch {
	case !ends:
		fmt.Fprintf(w, "First message, exactly as the agent receives it\n----- first message -----\n%s\n----- end -----\n", message)
	case view.Whole:
		fmt.Fprintf(w, "First message, exactly as the agent receives it; the goal is its last part\n----- first message -----\n%s%s\n----- end -----\n", fixed, view.Shown)
	default:
		fmt.Fprintf(w, "First message, as the agent receives it, with the first %d of the goal's %d lines; the goal is its last part\n----- first message -----\n%s%s\n----- end of the part shown; %d more lines of the goal follow -----\n",
			view.ShownLines, view.Lines, fixed, view.Shown, view.Lines-view.ShownLines)
	}
	fmt.Fprintf(w, "  %s No character that draws nothing or controls a terminal is in the part looptender adds; a message that holds one is not shown or sent.\n", r.messageNote)
	fmt.Fprintf(w, "Limits\n  %s\n", startGoalLimits(r.cfg))
	fmt.Fprintln(w, "Supervisor\n  Runs in the background after this command ends. It does not restart after this computer restarts.")
	fmt.Fprintf(w, "This review\n  Expires in %d minutes. At most %d goal reviews are shown on this device in 24 hours.\n\n", int(goalinbox.ReviewLifetime/time.Minute), goalinbox.ReviewsPerDay)
}

func (r *goalsReviewRun) ask(p initPrompter, review startGoalReview, view goalinbox.GoalView) error {
	printGoalsReview(r.e.stdout, review, r.entry, r.facts, view)
	whole := view.Whole || !strings.HasSuffix(strings.TrimRight(review.message, "\n"), r.entry.Goal)
	question := "Type yes to start the agent"
	if !whole {
		question += ", or goal to read the whole goal"
	}
	question += ". Anything else declines this goal: "
	for {
		if !p.flush() || !p.canSeeTypedAhead() {
			r.leave(goalinbox.ReviewChanged)
			return errors.New("this terminal cannot throw away what was typed before the question, so the review cannot be answered safely here")
		}
		if err := r.e.ctx.Err(); err != nil {
			r.leave(goalinbox.ReviewChanged)
			return err
		}
		fmt.Fprint(r.e.stdout, question)
		line, err := readInitLine(r.e.ctx, p.r)
		if err != nil && line == "" {
			r.leave(goalinbox.ReviewChanged)
			fmt.Fprintln(r.e.stdout, "\nNo answer was read. Nothing was written and nothing started; the goal still waits for a review.")
			return errInitReviewDeclined
		}
		switch answer := strings.TrimSpace(line); {
		case answer == "yes":
			return nil
		case answer == "goal" && !whole:
			fmt.Fprintf(r.e.stdout, "\n----- goal -----\n%s\n----- end -----\n\n", r.entry.Goal)
		default:
			r.leave(goalinbox.Decline)
			fmt.Fprintln(r.e.stdout, "Declined: the answer was not yes. Nothing was written and nothing started, and this goal is not shown again unless it changes.")
			return errInitReviewDeclined
		}
	}
}

func goalsReview(e env, o goalsReviewOptions, input io.Reader, lookPath func(string) (string, error)) int {
	if !startFirstSessionByPerson() {
		e.errf("%s", goalsReviewNotPerson)
		return exitFailed
	}
	if !startGoalOutputIsTerminal(e.stdout) {
		e.errf("%s", goalsReviewOutputHidden)
		return exitFailed
	}
	p, ok := startGoalPrompter(e, input)
	if !ok {
		e.errf("%s", goalsReviewNoTerminal)
		return exitFailed
	}
	dir, err := goalOffersDir()
	if err != nil {
		e.errf("goals review: the folder for looptender's own files cannot be found: %v. Nothing changed", err)
		return exitFailed
	}
	r := &goalsReviewRun{e: e, dir: dir}
	found, err := r.next()
	if err != nil {
		e.errf("goals review: %v. Nothing changed", err)
		return exitFailed
	}
	hidden := map[string]int{}
	_ = r.with(func(h *goalOffersHold) error {
		for _, entry := range h.rec.Entries {
			if why := goalOfferWaits(entry); entry.State == goalinbox.Offered && why != "" {
				hidden[why]++
			}
		}
		return nil
	})
	for why, n := range hidden {
		fmt.Fprintf(e.stdout, "Offered and not shown here, %d: %s.\n", n, why)
	}
	if !found {
		fmt.Fprintln(e.stdout, "No goal is waiting for a review.")
		return exitOK
	}
	if why := terminalCoordinatorLaunchRefusal(); why != "" {
		e.errf("goals review: %s. Nothing changed, and the goal still waits for a review", why)
		return exitFailed
	}
	project := r.facts.ProjectDir
	name := o.name
	if name == "" {
		name = goalsReviewLoopName(project, r.entry)
	} else if err := initNameProblem(name); err != nil {
		e.errf("goals review: --name: %v. Nothing changed", err)
		return exitUsage
	}
	loopDir, err := userdir.Config("loops", name)
	if err != nil {
		e.errf("goals review: the folder for looptender's own files cannot be found: %v. Nothing changed", err)
		return exitFailed
	}
	if _, err := os.Lstat(loopDir); err == nil {
		e.errf("goals review: a loop named %s is already set up. Add --name with a name of your own. Nothing changed, and the goal still waits for a review", name)
		return exitFailed
	}
	agent, err := startGoalAgent(e, o.agent, p, lookPath)
	if err != nil {
		e.errf("goals review: %v. Nothing changed", strings.ReplaceAll(err.Error(), "start --goal", "goals review"))
		return exitUsage
	}
	goal := r.entry.Goal
	cfgPath := filepath.Join(loopDir, config.FileName)
	args := []string{"--non-interactive", "--json", "--name", name, "--project", project, "--agent", agent, "--agent-permissions", initPermissionsEdit}
	shown, digest := "", ""
	var slot *coordinatorLaunchSlot
	review := func(plan initOptions, cfg *config.Config, files map[string][]byte) error {
		spec := setupGoalSpec(plan)
		if spec == nil {
			return errors.New("setup planned no goal record")
		}
		preview, err := goalsReviewPreview(e, plan, cfg, string(files["prompt.md"]), *spec, goal)
		if err != nil {
			return err
		}
		if cfg.Loop.Agent.Adapter == config.SessionpipeAdapter && len(preview) > sessionpipe.MaxPromptBytes {
			return errors.New(goalsReviewTooLong)
		}
		if clean, unseen := goalinbox.Clean(preview); clean != preview {
			fmt.Fprintf(e.stdout, goalsReviewUnseen, unseen)
			return errInitReviewDeclined
		}
		shown = preview
		sr := startGoalReview{name: name, project: plan.project, cfg: cfg, notices: initHeadlessNotices(plan, cfg.Loop.Agent), message: preview,
			messageNote: "Where it says \"" + startGoalIDPlaceholder + "\", the goal record's id goes; that id is made when you answer yes. Nothing else differs."}
		if plan.permissions != nil {
			var b bytes.Buffer
			plan.permissions.list(&b)
			sr.permissions = strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
		}
		digest = goalinbox.ReviewDigest(goalinbox.ReviewFacts{Source: r.entry.Source, Device: r.entry.Device, Project: plan.project, Route: startGoalRoute(cfg),
			Preset: strings.Join(sr.permissions, "\n"), Limits: startGoalLimits(cfg) + "\n" + goalinbox.GoalDigest(preview), Goal: goal, EarlierUnknown: r.entry.EarlierUnknown})
		if err := r.open(digest); err != nil {
			return err
		}
		if err := r.ask(p, sr, goalinbox.View(goal, r.entry.Removed)); err != nil {
			return err
		}
		taken, why := terminalCoordinatorLaunch()
		if why != "" {
			r.leave(goalinbox.ReviewChanged)
			fmt.Fprintf(e.stdout, "Not started: %s. Nothing was written and nothing started; the goal still waits for a review.\n", why)
			return errInitReviewDeclined
		}
		if err := r.confirm(digest); err != nil {
			taken.Release()
			return err
		}
		slot = taken
		return slot.begin(terminalCoordinatorLaunchEntry(name, plan.project, state.Primary, cfg.Loop.Agent.Account, digest))
	}
	var out bytes.Buffer
	code := setupLoopPreset(env{e.ctx, &out, &startGoalErrors{e.stderr, cfgPath}}, args, strings.NewReader(""), lookPath, nil, review, func(plan *initOptions) { plan.goalText = goal })
	if r.hold == nil {
		r.leave(goalinbox.ReviewChanged)
		if code == exitOK {
			return exitFailed
		}
		return code
	}
	if code != exitOK {
		_ = slot.end(coordinatorLaunchFailed, "the loop was not set up")
		r.finish(goalinbox.LaunchFailed, "", "")
		e.errf("goals review: the loop was not set up, so nothing was started. This goal is not offered again unless it changes")
		return code
	}
	fail := func(format string, a ...any) int {
		_ = slot.end(coordinatorLaunchFailed, "the loop was set up but not started")
		r.finish(goalinbox.LaunchFailed, "", "")
		e.errf("goals review: "+format+" The agent was not started, and this goal is not offered again unless it changes", a...)
		return exitFailed
	}
	var created initReport
	if json.Unmarshal(out.Bytes(), &created) != nil || created.ConfigPath == "" {
		return fail("setup did not report the loop it wrote.")
	}
	cfg, err := config.Load(created.ConfigPath)
	if err != nil {
		return fail("loop %s is set up, but its saved settings cannot be read.", name)
	}
	if _, err := goaltext.Capture(cfg.Loop.StateDir, goal, 1, goalsReviewNow()); err != nil {
		return fail("loop %s is set up, but the goal's text could not be stored with it (%v).", name, err)
	}
	saved, err := prompt.ComposeWakeWith(cfg.Loop, prompt.WakeFacts{NoChildren: true})
	if err != nil || saved.Text != startGoalWithID(shown, saved.GoalID) {
		return fail("loop %s is set up, but the first message it saved is not word for word the one the review showed.", name)
	}
	fmt.Fprintf(e.stdout, "Loop %s is set up. Starting it.\n", name)
	plain := e
	plain.stderr = &startGoalErrors{e.stderr, cfg.Path()}
	if code := startResolved(plain, cfg.Path(), true, false, nil); code != exitOK {
		holdErr := holdUnclearTerminalStart(slot, cfg.Loop.StateDir)
		r.finish(goalinbox.LaunchUnknown, name, cfg.Loop.StateDir)
		e.errf("goals review: %s", unclearTerminalStartText(name, cfg.Path(), holdErr))
		return code
	}
	_ = slot.end(coordinatorLaunchDone, "")
	r.finish(goalinbox.LaunchStarted, name, cfg.Loop.StateDir)
	fmt.Fprintf(e.stdout, "To see how it is doing, run:\n  looptender status -c %s\n", shellQuote(cfg.Path()))
	fmt.Fprintln(e.stdout, "You can close this terminal. The supervisor does not restart after this computer restarts: run looptender start -c with the path above then.")
	return exitOK
}
