package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/ask"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
)

const limitsAskChoices = 8

type limitsAsk struct {
	options func() limitsPlanOptions
	setup   func(limitsPlanOptions) *limitsSetup
	lists   *limitsModelLists
}

func newLimitsAsk(api *studioAPI, now func() time.Time) *limitsAsk {
	if now == nil {
		now = time.Now
	}
	return &limitsAsk{
		options: func() limitsPlanOptions {
			d := api.reader
			return limitsPlanOptions{directory: d.directory, accountsDir: d.accountsDir, routerDir: d.routerDir, now: now().UTC(), staleAfter: d.staleAfter}
		},
		setup: func(o limitsPlanOptions) *limitsSetup {
			return newLimitsSetup(o.directory, o.accountsDir, "", limitsSetupRequest{}, o.now)
		},
		lists: &limitsModelLists{},
	}
}

type limitsAskLoop struct {
	limitPlanLoop
	base   *limitsLoopChange
	can    bool
	ticked bool
}

type limitsAskModel struct {
	limitsOfferedModel
	provider string
}

type limitsAskTurn struct {
	setup  *limitsSetup
	form   ask.SetupForm
	loops  []*limitsAskLoop
	models []limitsAskModel
	steps  []limitsSetupStep
	notes  []string
	unsure []string

	change   *limitsSetupChange
	defaults *config.Routes
	inLists  []limitsAskModel
}

func (a *limitsAsk) plan(ctx context.Context, form ask.SetupForm) (ask.Setup, error) {
	out := ask.Setup{Pick: []ask.SetupPick{}, Steps: []ask.SetupShownStep{}, Default: form.Coordinators.Which == ask.SetupNew}
	o := a.options()
	plan, err := buildLimitsPlan(ctx, o)
	if err != nil {
		return out, err
	}
	t := &limitsAskTurn{setup: a.setup(o), form: form}
	entries, err := t.setup.entries()
	if err != nil {
		return out, err
	}
	bases := map[string]*limitsAskLoop{}
	for _, e := range entries {
		c, can := t.setup.base(e)
		bases[c.Key] = &limitsAskLoop{base: c, can: can}
	}
	for _, l := range plan.Loops {
		x := bases[l.Key]
		if x == nil {
			continue
		}
		x.limitPlanLoop = l
		t.loops = append(t.loops, x)
	}
	if form.Asks {
		return out, t.answers(plan)
	}
	if out.Question, err = t.choose(plan.NotShown.Loops); out.Question != nil || err != nil {
		return out, err
	}
	routes := t.setup.readDefault(&limitsSetupList{}, false)
	t.defaults = routes.Routes
	providers := []string{"claude-code", "codex"}
	lists := make([][]limitsOfferedModel, len(providers))
	var wait sync.WaitGroup
	for i, provider := range providers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			lists[i] = a.lists.read(ctx, provider, limitsUsedModels(entries, routes.Routes, provider), t.setup.lookPath, o.now)
		}()
	}
	wait.Wait()
	for i, provider := range providers {
		for _, m := range lists[i] {
			t.models = append(t.models, limitsAskModel{m, provider})
		}
	}
	t.listed(out.Default)
	if out.Question, err = t.resolve(); out.Question != nil || err != nil {
		return out, err
	}
	back := form.GoBack
	if out.Default {
		if back = ""; form.GoBack != "" {
			if len(t.steps) == 0 {
				return out, ask.SetupRefusal("Nothing was set up. Going back is set for each coordinator, not on the default list. Name the coordinators.")
			}
			t.note("Going back is set for each coordinator, not on the default list, so it is left out here.")
		}
	}
	onlyBack := len(t.steps) == 0 && back != ""
	t.setup.req = limitsSetupRequest{Default: true, Steps: t.steps, Change: t.change}
	if t.change != nil {
		t.setup.req.Steps = nil
	}
	if err := checkLimitsRequest(t.setup.req); err != nil && !onlyBack {
		return out, ask.SetupRefusal("Nothing was set up. " + err.Error())
	}
	t.missing()
	same, moves := false, false
	if out.Default {
		before, after, _ := t.applied(t.defaultSteps())
		same = limitsAskSameOrder(before, after)
		moves = !same
		if err := t.newDefault(entries); err != nil {
			return out, ask.SetupRefusal("Nothing was set up. " + err.Error())
		}
	}
	problem, possible := "", out.Default
	for _, x := range t.loops {
		pick := ask.SetupPick{Key: x.Key, Title: x.Title, Other: x.base.Other, Ticked: x.ticked, Can: x.can}
		before, after, err := t.lists(x)
		if onlyBack {
			after = before
		}
		turns := false
		if x.can && err == nil && back != "" {
			if onlyBack && len(before) == 0 {
				err = errors.New("It has no fallbacks, so it never moves. Set its steps first.")
			} else if err = x.base.planGoBack(back); err == nil {
				turns = x.base.setBack != ""
			}
		}
		switch {
		case !x.can:
			pick.Text = t.says(x, nil)
		case err != nil:
			pick.Text, pick.Can, pick.Ticked = err.Error(), false, false
			if x.ticked && problem == "" {
				problem = limitsShortTitle(x.Title) + ": " + err.Error()
			}
		default:
			pick.After = limitsAskList(after)
			pick.Text = t.says(x, after)
			if back != "" {
				pick.Text += " " + x.base.GoBack.Text
			}
			if limitsAskSameOrder(before, after) && !turns {
				pick.Text += " " + map[bool]string{false: limitsAskAlready, true: limitsAskAlreadyBack}[onlyBack]
				same = same || x.ticked
			} else {
				moves = moves || x.ticked
			}
			if gone := limitsAskGone(before, after); len(gone) > 0 {
				pick.Text += " This takes out " + limitsNamesLine(gone) + "."
			}
			if t.setup.needsPermission(x.base, after) {
				pick.Text += " A new step needs a permission here. Choose it in Studio's fallbacks editor."
			}
			possible = possible || x.ticked
		}
		out.Pick = append(out.Pick, pick)
	}
	if problem != "" && !possible {
		return out, ask.SetupRefusal("Nothing was set up. " + problem)
	}
	if same && !moves && problem == "" {
		text := map[bool]string{false: limitsAskAlready, true: limitsAskAlreadyBack}[onlyBack]
		for _, d := range t.form.Doubts {
			if d.About == ask.SetupAboutOp && d.Text != "" {
				text += " " + d.Text
			}
		}
		return out, ask.SetupRefusal(text)
	}
	if t.change != nil {
		out.ChangeText = t.changeText()
		if out.Change, err = json.Marshal(t.change); err != nil {
			return out, err
		}
		t.steps = nil
	}
	if out.GoBack = back; onlyBack {
		out.ChangeText = limitsAskBackSaid[back]
	} else if back != "" {
		t.note("%s", limitsAskBackSaid[back])
	}
	for _, s := range t.shownKinds(out.Default) {
		shown := ask.SetupShownStep{Provider: s.Provider, ProviderName: studioProviderName(s.Provider), Model: s.Model, ModelName: t.name(s), Effort: s.Effort, Kind: s.Kind}
		if s.Lanes != nil {
			shown.Lanes = ask.SetupShownLanes{Keep: s.Lanes.Keep, Model: s.Lanes.Model, Effort: s.Lanes.Effort}
		}
		shown.Lanes.Text = t.lanes(s)
		out.Steps = append(out.Steps, shown)
	}
	t.runsNow()
	t.guesses()
	out.Guessed = t.form.Guessed
	out.Note = strings.Join(slices.Concat(t.unsure, t.notes, form.Notes, form.Elsewhere()), " ")
	return out, nil
}

func (t *limitsAskTurn) name(s limitsSetupStep) string {
	i := slices.IndexFunc(t.models, func(m limitsAskModel) bool { return m.provider == s.Provider && m.ID == s.Model })
	if i < 0 {
		return firstNonEmptyText(limitsModelName(s.Model), s.Model)
	}
	return t.models[i].Name
}

func (t *limitsAskTurn) choose(off []limitsNotRead) (*ask.SetupQuestion, error) {
	who := t.form.Coordinators
	switch who.Which {
	case ask.SetupActive, ask.SetupAll:
		for _, x := range t.loops {
			working := slices.Contains([]string{limitsStateWorking, limitsStateIdle, limitsStateLimit}, x.State)
			x.ticked = x.can && working && (who.Which == ask.SetupAll || !x.base.Other)
		}
	case ask.SetupNamed:
		for _, name := range who.Names {
			x, question, err := t.named(name, off)
			if question != nil || err != nil {
				return question, err
			}
			x.ticked = x.can
		}
	}
	excepted := []*limitsAskLoop{}
	for _, name := range who.Except {
		if limitsAskOff(name, off) != "" {
			continue
		}
		x, question, err := t.named(name, nil)
		if question != nil || err != nil {
			return question, err
		}
		x.ticked = false
		excepted = append(excepted, x)
	}
	if question, err := t.personsTicks(off); question != nil || err != nil {
		return question, err
	}
	typed := t.inWords()
	switch {
	case t.form.Unclear && len(typed) > 0:
		for _, x := range t.loops {
			x.ticked = x.can && slices.Contains(typed, x)
		}
		t.unsure = append(t.unsure, "You named "+limitsNamesLine(limitsAskTitles(typed))+", so nothing else is ticked.")
	case t.form.Unclear:
		t.unsure = append(t.unsure, "You did not say which coordinators, so the active ones are ticked.")
	case t.form.LeftOut:
		t.guess(ask.SetupAboutCoordinator)
		for _, x := range typed {
			x.ticked = false
		}
		if len(typed) == 0 {
			t.unsure = append(t.unsure, "I could not tell which coordinator to leave out, so check the ticks.")
		} else {
			t.unsure = append(t.unsure, "I took it that "+limitsNamesLine(limitsAskTitles(typed))+" is left out.")
		}
	case slices.Contains(t.form.Guessed, ask.SetupAboutCoordinator):
		t.unsure = append(t.unsure, "I was not sure which coordinators you meant, so check the ticks.")
	case !t.form.Leaves:
		t.namedApart(typed, excepted)
	}
	return nil, nil
}

func (t *limitsAskTurn) namedApart(typed, excepted []*limitsAskLoop) {
	apart := slices.DeleteFunc(slices.Clone(typed), func(x *limitsAskLoop) bool { return x.ticked || !x.can || slices.Contains(excepted, x) })
	if len(apart) > 0 {
		t.guess(ask.SetupAboutCoordinator)
		t.unsure = append(t.unsure, "You named "+limitsNamesLine(limitsAskTitles(apart))+", and this does not tick "+map[bool]string{true: "it", false: "them"}[len(apart) == 1]+", so check the ticks.")
		return
	}
	if t.form.Coordinators.Which == ask.SetupNamed || !t.form.NoGroup || len(typed) == 0 || len(excepted)+len(t.form.Untick)+len(t.form.Tick) > 0 {
		return
	}
	if slices.ContainsFunc(t.loops, func(x *limitsAskLoop) bool { return x.ticked && !slices.Contains(typed, x) }) {
		t.guess(ask.SetupAboutCoordinator)
		t.unsure = append(t.unsure, "You named "+limitsNamesLine(limitsAskTitles(typed))+", and others are ticked too, so check the ticks.")
	}
}

func (t *limitsAskTurn) answers(plan limitsPlan) error {
	const nothing = "Nothing was set up. To set fallbacks, this works: “active coordinators: Opus medium, then Codex medium”."
	about := t.inWords()
	if len(about) == 0 {
		for _, x := range t.loops {
			if !x.base.Other {
				about = append(about, x)
			}
		}
	}
	if len(about) == 0 {
		return ask.SetupRefusal("No coordinator is on here, so nothing would move at a limit. " + nothing)
	}
	said := []string{}
	for _, x := range about[:min(len(about), limitsAskChoices)] {
		said = append(said, limitsShortTitle(x.Title)+": "+x.Summary)
	}
	if more := len(about) - limitsAskChoices; more > 0 {
		said = append(said, fmt.Sprintf("%d more are in Studio's fallbacks view.", more))
	}
	return ask.SetupRefusal(strings.Join(append(said, plan.Basis, nothing), " "))
}

func (t *limitsAskTurn) personsTicks(off []limitsNotRead) (*ask.SetupQuestion, error) {
	if t.form.Ticked == nil {
		return nil, nil
	}
	for _, x := range t.loops {
		x.ticked = x.can && slices.Contains(t.form.Ticked, x.Key)
	}
	for i, names := range [][]string{t.form.Untick, t.form.Tick} {
		for _, name := range names {
			if limitsAskOff(name, off) != "" {
				continue
			}
			x, question, err := t.named(name, nil)
			if question != nil || err != nil {
				return question, err
			}
			x.ticked = x.can && i == 1
		}
	}
	return nil, nil
}

func (t *limitsAskTurn) guess(about string) {
	if !slices.Contains(t.form.Guessed, about) {
		t.form.Guessed = append(t.form.Guessed, about)
	}
}

func limitsAskTitles(loops []*limitsAskLoop) []string {
	out := []string{}
	for _, x := range loops {
		out = append(out, limitsShortTitle(x.Title))
	}
	return out
}

func (t *limitsAskTurn) inWords() []*limitsAskLoop {
	found, longest := []*limitsAskLoop{}, [][]string{}
	for _, x := range t.loops {
		best := []string{}
		for _, name := range [][]string{limitsAskNameWords(x.Title), limitsAskNameWords(x.Name)} {
			if len(name) > len(best) && ask.SetupHasWords(t.form.Words, name) {
				best = name
			}
		}
		if len(best) > 0 {
			found, longest = append(found, x), append(longest, best)
		}
	}
	out := []*limitsAskLoop{}
	for i, x := range found {
		if !slices.ContainsFunc(longest, func(o []string) bool { return len(o) > len(longest[i]) && ask.SetupHasWords(o, longest[i]) }) {
			out = append(out, x)
		}
	}
	return out
}

func (t *limitsAskTurn) guesses() {
	said := map[string]string{
		ask.SetupReplace: "You said “add”, and this is the whole new list. To keep the other steps, say “add it as the last step”.",
		ask.SetupRemove:  "I took this as taking a step out, not as a new list.", ask.SetupAddBefore: "I took this as putting one step before another, not as a new list.",
		ask.SetupAddFirst: "I took this as adding to the list, not as a new list.", ask.SetupAddLast: "I took this as adding to the list, not as a new list.",
	}
	for _, d := range t.form.Doubts {
		if d.Text != "" {
			t.unsure = append(t.unsure, d.Text)
			continue
		}
		switch d.About {
		case ask.SetupAboutOp:
			t.unsure = append(t.unsure, said[t.form.Op])
		case ask.SetupAboutEffort:
			t.unsure = append(t.unsure, "I was not sure which steps the effort is for, so check it.")
		case ask.SetupAboutLanes:
			t.unsure = append(t.unsure, "I was not sure about lanes, so check what happens to them.")
		}
	}
}

func limitsAskNameWords(text string) []string {
	return slices.DeleteFunc(ask.SetupWords(text), func(w string) bool {
		return slices.Contains([]string{"the", "coordinator", "coordinators", "loop", "loops"}, w)
	})
}

func limitsAskOff(name string, off []limitsNotRead) string {
	words := limitsAskNameWords(name)
	for _, l := range off {
		if len(words) > 0 && (slices.Equal(limitsAskNameWords(l.Title), words) || slices.Equal(limitsAskNameWords(l.Name), words)) {
			return limitsShortTitle(l.Title) + " is " + l.State + ", so its fallbacks cannot be set. Name another one, or turn it on first."
		}
	}
	return ""
}

func (t *limitsAskTurn) named(name string, off []limitsNotRead) (*limitsAskLoop, *ask.SetupQuestion, error) {
	words := limitsAskNameWords(name)
	whole, part := []*limitsAskLoop{}, []*limitsAskLoop{}
	for _, x := range t.loops {
		title, short := limitsAskNameWords(x.Title), limitsAskNameWords(x.Name)
		if len(words) > 0 && (slices.Equal(title, words) || slices.Equal(short, words)) {
			whole = append(whole, x)
		}
		if len(words) > 0 && limitsAskHasAll(slices.Concat(title, short, limitsAskNameWords(x.Project)), words) {
			part = append(part, x)
		}
	}
	found := whole
	if len(found) == 0 {
		if text := limitsAskOff(name, off); text != "" {
			return nil, nil, ask.SetupRefusal("Nothing was set up. " + text)
		}
		found = part
	}
	if len(found) == 1 {
		return found[0], nil, nil
	}
	q := &ask.SetupQuestion{About: ask.SetupAboutCoordinator, Lead: fmt.Sprintf("%d coordinators fit “%s”.", len(found), bbLabel(name, 60)), Text: "Which coordinator?"}
	if len(found) == 0 {
		found = t.loops
		q.Lead = fmt.Sprintf("No coordinator here is called “%s”.", bbLabel(name, 60))
	}
	if len(found) == 0 {
		return nil, nil, ask.SetupRefusal("Nothing was set up, because no coordinator is on here. Turn one on first.")
	}
	for _, x := range found[:min(len(found), limitsAskChoices)] {
		say := x.Title
		if slices.ContainsFunc(t.loops, func(y *limitsAskLoop) bool { return y != x && y.Title == x.Title }) {
			say = x.Name
		}
		q.Choices = append(q.Choices, ask.SetupChoice{Label: x.Title, Note: x.StateText, Say: say})
	}
	return nil, q, nil
}

func limitsAskHasAll(all, some []string) bool {
	return !slices.ContainsFunc(some, func(w string) bool { return !slices.Contains(all, w) })
}

func (t *limitsAskTurn) resolve() (*ask.SetupQuestion, error) {
	efforts := make([]string, len(t.form.Steps))
	found := make([]limitsAskModel, len(t.form.Steps))
	op := t.form.Op
	where := map[string]int{ask.SetupRemove: limitsAskOnlyLists, ask.SetupAddBefore: limitsAskListsFirst}[op]
	if (op == ask.SetupAddFirst || op == ask.SetupAddLast) && !t.form.Added {
		where = limitsAskListsFirst
	}
	for i, step := range t.form.Steps {
		which := fmt.Sprintf("Which model for step %d?", i+1)
		if op != "" && op != ask.SetupReplace {
			which = "Which model?"
		}
		m, question, err := t.model(step.Model, step.Provider, which, step.Beside, where, step.Unsaid)
		if question != nil || err != nil {
			return question, err
		}
		found[i] = m
	}
	for i, step := range t.form.Steps {
		if step.Negated {
			return t.negated(found, i), nil
		}
	}
	own := limitsAskModel{}
	lanes := t.form.Lanes
	if lanes != nil && lanes.Model != "" {
		m, question, err := t.model(lanes.Model, "", "Which model for lanes?", lanes.Beside, 0, lanes.Unsaid)
		if question != nil || err != nil {
			return question, err
		}
		own = m
		if lanes.Negated {
			return &ask.SetupQuestion{About: ask.SetupAboutModel, Lead: "You said “not” before " + m.Name + ", and I read it as the model for lanes.", Text: "What should lanes run on?", Choices: []ask.SetupChoice{
				{Label: m.Name, Say: "Use " + m.Name + " for lanes"},
				{Label: "The same as the step", Say: "Lanes go along on the step's own model"},
				{Label: "Lanes stay", Say: "Leave the lanes alone"},
			}}, nil
		}
	}
	for i, step := range t.form.Steps {
		level, question := t.effort(found[i], step.Effort, "")
		if question != nil {
			return question, nil
		}
		efforts[i] = level
	}
	for i, m := range found {
		s := limitsSetupStep{Provider: m.provider, Model: m.ID, Effort: efforts[i]}
		if !m.listed && op != ask.SetupRemove {
			t.note("%s is not in a list %s gives out here. Check now will tell whether it works.", m.Name, studioProviderName(m.provider))
		}
		switch {
		case lanes == nil || lanes.Which == ask.SetupLanesSame:
		case lanes.Which == ask.SetupLanesKeep:
			s.Lanes = &limitsSetupLanes{Keep: true}
		case own.ID != "" && own.provider != m.provider:
			t.note("Step %d is on %s, which cannot run %s, so its lanes get the step's own model.", i+1, studioProviderName(m.provider), own.Name)
		default:
			runs := own
			if runs.ID == "" {
				runs = m
			}
			level, question := t.effort(runs, lanes.Effort, " for lanes")
			if question != nil {
				return question, nil
			}
			s.Lanes = &limitsSetupLanes{Model: runs.ID, Effort: level}
		}
		t.steps = append(t.steps, s)
	}
	if op == "" || op == ask.SetupReplace {
		return nil, nil
	}
	t.change = &limitsSetupChange{Op: op, Steps: t.steps}
	if t.form.AskOp {
		return t.whichChange(), nil
	}
	b := t.form.Before
	if b == nil && op == ask.SetupAddBefore {
		b = &ask.SetupStep{}
	}
	if b != nil {
		place := limitsSetupPlace{Provider: ask.SetupProvider(firstNonEmptyText(b.Model, b.Provider))}
		if place.Provider == "" {
			m, question, err := t.model(b.Model, b.Provider, "Before which step?", b.Beside, limitsAskOnlyLists, b.Unsaid || b.Model+b.Provider == "")
			if question != nil || err != nil {
				return question, err
			}
			place = limitsSetupPlace{Provider: m.provider, Model: m.ID}
		}
		t.change.Before = &place
	}
	return nil, nil
}

const (
	limitsAskListsFirst = 1
	limitsAskOnlyLists  = 2
)

func (t *limitsAskTurn) listed(asDefault bool) {
	steps := []limitsHave{}
	if asDefault {
		steps = t.defaultSteps()
	}
	for _, x := range t.loops {
		if x.ticked {
			steps = append(steps, t.setup.have(x.base)...)
		}
	}
	for _, h := range steps {
		at := slices.IndexFunc(t.models, func(m limitsAskModel) bool {
			return m.provider == h.step.Provider && strings.EqualFold(m.ID, h.step.Model)
		})
		m := limitsAskModel{limitsOfferedModel{ID: h.step.Model, Name: firstNonEmptyText(limitsModelName(h.step.Model), h.step.Model)}, h.step.Provider}
		if at >= 0 {
			m = t.models[at]
		}
		if !slices.ContainsFunc(t.inLists, func(o limitsAskModel) bool { return o.provider == m.provider && o.ID == m.ID }) {
			t.inLists = append(t.inLists, m)
		}
	}
}

func (t *limitsAskTurn) defaultSteps() []limitsHave {
	out := []limitsHave{}
	if t.defaults != nil {
		for _, step := range t.setup.shownRoutes(t.defaults, true) {
			out = append(out, limitsHave{step: step.limitsSetupStep})
		}
	}
	return out
}

func (t *limitsAskTurn) lists(x *limitsAskLoop) (before, after []limitsSetupStep, err error) {
	if !x.can {
		return nil, nil, nil
	}
	return t.applied(t.setup.have(x.base))
}

func (t *limitsAskTurn) applied(have []limitsHave) (before, after []limitsSetupStep, err error) {
	for _, h := range have {
		before = append(before, h.step)
	}
	planned, err := t.setup.planned(func() []limitsHave { return have })
	for _, p := range planned {
		after = append(after, p.step)
	}
	return before, after, err
}

const (
	limitsAskAlready     = "This is already the order."
	limitsAskAlreadyBack = "It is already set like this."
)

var limitsAskBackSaid = map[string]string{
	ask.SetupBackAutomatic: "After the reset, each one goes back to what it ran first by itself.",
	ask.SetupBackPerson:    "After the reset, each one stays where it moved until a person moves it back.",
}

func limitsAskSameOrder(before, after []limitsSetupStep) bool {
	return len(before) > 0 && slices.EqualFunc(before, after, func(a, b limitsSetupStep) bool {
		return a.Provider == b.Provider && strings.EqualFold(a.Model, b.Model) && a.Effort == b.Effort && a.Off == b.Off && (b.Lanes == nil || reflect.DeepEqual(a.Lanes, b.Lanes))
	})
}

func (t *limitsAskTurn) newDefault(entries []registry.Entry) error {
	before, after, err := t.applied(t.defaultSteps())
	if err != nil {
		return err
	}
	t.note("This is the default list, which coordinators you start later get.")
	if len(before) > 0 {
		t.note("The default list is %s now. It becomes %s.", limitsAskList(before), limitsAskList(after))
	}
	names := []string{}
	for _, e := range entries {
		if cfg, ok := clientConfig(e); ok && cfg.Loop.FollowsStandard() {
			if ctl, err := control.Load(e.StateDir); err == nil {
				if archived, _ := loopArchive(e.StateDir, ctl); archived != nil || ctl.SupersededBy != "" {
					continue
				}
			}
			names = append(names, limitsShortTitle(namingForConfig(cfg).DisplayName))
		}
	}
	if len(names) > 0 {
		t.note("%s already on the default list, so this changes %s too.", limitsNamesLine(names)+map[bool]string{true: " is", false: " are"}[len(names) == 1], map[bool]string{true: "it", false: "them"}[len(names) == 1])
	}
	return nil
}

func limitsAskWords(s limitsSetupStep) string {
	words := s.words()
	if s.Off {
		words += " (off)"
	}
	return words
}

func limitsAskList(steps []limitsSetupStep) string {
	words := []string{}
	for _, s := range steps {
		if w := limitsAskWords(s); !slices.Contains(words, w) {
			words = append(words, w)
		}
	}
	return strings.Join(words, ", then ")
}

func limitsAskGone(before, after []limitsSetupStep) []string {
	out := []string{}
	for _, b := range before {
		if words := limitsAskWords(b); !slices.Contains(out, words) && !slices.ContainsFunc(after, func(a limitsSetupStep) bool { return a.Provider == b.Provider && strings.EqualFold(a.Model, b.Model) }) {
			out = append(out, words)
		}
	}
	return out
}

func (t *limitsAskTurn) changeText() string {
	names := []string{}
	for _, s := range t.change.Steps {
		names = append(names, s.words())
	}
	what := limitsNamesLine(names)
	step := map[bool]string{true: "step", false: "steps"}[len(names) == 1]
	switch t.change.Op {
	case limitsRemove:
		return "Takes out " + what + "."
	case limitsAddFirst:
		return "Puts " + what + " first."
	case limitsAddBefore:
		return "Puts " + what + " before " + t.change.Before.words() + "."
	}
	return "Adds " + what + " as the last " + step + "."
}

func (t *limitsAskTurn) shownKinds(asDefault bool) []limitsSetupStep {
	if !asDefault {
		return t.steps
	}
	out := []limitsSetupStep{}
	for _, s := range t.steps {
		kinds := limitsSavedKinds(t.defaultSteps(), s)
		if len(kinds) < 2 {
			out = append(out, s)
			continue
		}
		for _, kind := range kinds {
			s.Kind = kind
			out = append(out, s)
		}
	}
	return out
}

func (t *limitsAskTurn) note(format string, a ...any) {
	if text := fmt.Sprintf(format, a...); !slices.Contains(t.notes, text) {
		t.notes = append(t.notes, text)
	}
}

var limitsAskProviderWords = []string{"claude", "code", "anthropic", "codex", "openai", "chatgpt", "gpt"}

func limitsAskCore(words []string) []string {
	return slices.DeleteFunc(slices.Clone(words), func(w string) bool { return slices.Contains(limitsAskProviderWords, w) })
}

func (m limitsAskModel) words() []string {
	return append(ask.SetupWords(m.Name), map[string][]string{"claude-code": {"claude", "code", "anthropic"}, "codex": {"codex", "openai", "chatgpt", "gpt"}}[m.provider]...)
}

func limitsAskMatch(models []limitsAskModel, words []string) []limitsAskModel {
	core := limitsAskCore(words)
	for _, fits := range []func(limitsAskModel) bool{
		func(m limitsAskModel) bool {
			return slices.Equal(ask.SetupWords(m.Name), words) || slices.Equal(ask.SetupWords(m.ID), words)
		},
		func(m limitsAskModel) bool {
			return len(core) > 0 && slices.Equal(limitsAskCore(ask.SetupWords(m.Name)), core) && limitsAskHasAll(m.words(), words)
		},
		func(m limitsAskModel) bool { return limitsAskHasAll(m.words(), words) },
	} {
		found := []limitsAskModel{}
		for _, m := range models {
			if fits(m) {
				found = append(found, m)
			}
		}
		if len(found) > 0 {
			return found
		}
	}
	return nil
}

func (t *limitsAskTurn) model(text, provider, which string, beside []string, where int, unsaid bool) (limitsAskModel, *ask.SetupQuestion, error) {
	models := t.models
	if where == limitsAskOnlyLists {
		models = t.inLists
	}
	if provider != "" {
		id := ask.SetupProvider(provider)
		if id == "" {
			return limitsAskModel{}, nil, ask.SetupRefusal("Nothing was set up. A step can run on Claude Code or Codex. Another tool's step is written in the coordinator's own file.")
		}
		models = slices.DeleteFunc(slices.Clone(models), func(m limitsAskModel) bool { return m.provider != id })
	}
	words := ask.SetupWords(text)
	found := limitsAskMatch(models, words)
	if len(words) == 0 {
		found = models
	}
	if where == limitsAskListsFirst && len(found) > 1 {
		held := slices.DeleteFunc(slices.Clone(found), func(m limitsAskModel) bool {
			return !slices.ContainsFunc(t.inLists, func(o limitsAskModel) bool { return o.provider == m.provider && o.ID == m.ID })
		})
		if len(held) == 1 {
			found = held
		}
	}
	if len(found) == 1 && !unsaid {
		more := slices.DeleteFunc(slices.Clone(beside), func(w string) bool { return !limitsAskNames(t.models, found[0], w) })
		if len(more) == 0 {
			return found[0], nil, nil
		}
		text, words, found = text+" "+strings.Join(more, " "), append(words, more...), nil
	}
	if len(found) == 0 && where == limitsAskOnlyLists {
		return limitsAskModel{}, nil, ask.SetupRefusal(fmt.Sprintf("Nothing was set up, because no list here has “%s”. Name a step that one of them has.", bbLabel(text, 60)))
	}
	q := &ask.SetupQuestion{About: ask.SetupAboutModel, Lead: fmt.Sprintf("%d models fit “%s”.", len(found), bbLabel(text, 60)), Text: which}
	if len(found) == 0 {
		q.Lead = fmt.Sprintf("No model here is called “%s”.", bbLabel(text, 60))
	}
	switch {
	case len(words) == 0:
		q.Lead = "I could not read which step it goes before."
	case unsaid:
		q.Lead = fmt.Sprintf("“%s” is not in your words as it is written.", bbLabel(text, 60))
	}
	if len(found) == 0 {
		core := limitsAskCore(words)
		for _, m := range models {
			if slices.ContainsFunc(core, func(w string) bool { return w[0] > '9' && slices.Contains(m.words(), w) }) {
				found = append(found, m)
			}
		}
		if len(found) == 0 {
			found = models
		}
	}
	if len(found) == 0 {
		return limitsAskModel{}, nil, ask.SetupRefusal("Nothing was set up, because which models this device can use is not known. Set the steps in Studio's fallbacks editor.")
	}
	defer func() {
		if t.form.Op == ask.SetupRemove && where == limitsAskOnlyLists && !unsaid && len(found) > 1 && len(found) < limitsAskChoices {
			says := []string{}
			for _, c := range q.Choices {
				says = append(says, c.Say)
			}
			q.Choices = append(q.Choices, ask.SetupChoice{Label: map[bool]string{true: "Both", false: "All of these"}[len(found) == 2], Say: "Take out " + limitsNamesLine(says)})
		}
	}()
	for _, m := range found[:min(len(found), limitsAskChoices)] {
		say := m.Name
		if slices.ContainsFunc(t.models, func(o limitsAskModel) bool {
			return o.ID != m.ID && slices.Equal(ask.SetupWords(o.Name), ask.SetupWords(m.Name))
		}) {
			say = m.ID
		}
		q.Choices = append(q.Choices, ask.SetupChoice{Label: m.Name, Note: m.ID, Say: say})
	}
	return limitsAskModel{}, q, nil
}

func limitsAskNames(models []limitsAskModel, m limitsAskModel, word string) bool {
	if slices.Contains(m.words(), word) || slices.Contains(limitsAskProviderWords, word) {
		return false
	}
	return slices.ContainsFunc(models, func(o limitsAskModel) bool { return slices.Contains(ask.SetupWords(o.Name), word) })
}

func (t *limitsAskTurn) negated(found []limitsAskModel, at int) *ask.SetupQuestion {
	m, others := found[at], []string{}
	for i, o := range found {
		if i != at && !t.form.Steps[i].Negated {
			others = append(others, strings.TrimSpace(o.Name+" "+t.form.Steps[i].Effort))
		}
	}
	q := &ask.SetupQuestion{About: ask.SetupAboutOp, Lead: "You said “not” before " + m.Name + ", and I read it as a step.", Text: "What should happen with it?", Choices: []ask.SetupChoice{{Label: "Use it", Say: "Use " + m.Name}}}
	if len(others) > 0 {
		q.Choices = append(q.Choices, ask.SetupChoice{Label: "Only the others", Say: "Use " + strings.Join(others, ", then ")})
	}
	if slices.ContainsFunc(t.inLists, func(o limitsAskModel) bool { return o.provider == m.provider && o.ID == m.ID }) {
		q.Choices = append(q.Choices, ask.SetupChoice{Label: "Take it out", Say: "Take " + m.Name + " out"})
	}
	if len(q.Choices) == 1 {
		q.Choices = append(q.Choices, ask.SetupChoice{Label: "Change nothing", Say: "Leave the fallbacks as they are"})
	}
	return q
}

var (
	limitsAskJoins   = []string{"then", "and", "to", "or", "also", "with", "for"}
	limitsAskNotGoal = []string{"not", "dont", "don", "never", "without", "instead", "replace", "replacing", "remove", "removing", "drop", "dropping", "delete", "stop", "using", "when", "if", "once", "until", "from", "except", "leave", "keep", "swap", "change", "after", "behind", "before", "over", "above", "than", "of", "now", "currently"}
	limitsAskAtLimit = []string{"run", "runs", "hit", "hits", "stops", "is", "are", "reaches", "reach", "usage", "limit", "limits", "has", "had", "maxes", "ends"}
	limitsAskMoves   = []string{"go", "goes", "going", "should", "move", "moves", "switch"}
)

func (t *limitsAskTurn) missing() {
	words := slices.Clone(t.form.Words)
	for i := 1; i < len(words); i++ {
		if words[i] == "to" && (words[i-1] == "back" || strings.HasPrefix(words[i-1], "return")) {
			for j := i + 1; j < min(len(words), i+5) && !slices.Contains(limitsAskJoins, words[j]) && !slices.Contains([]string{"when", "once", "if", "after"}, words[j]); j++ {
				words[j] = ""
			}
		}
	}
	for _, x := range t.inWords() {
		for _, name := range [][]string{limitsAskNameWords(x.Title), limitsAskNameWords(x.Name)} {
			for i := 0; len(name) > 0 && i+len(name) <= len(words); i++ {
				if slices.Equal(words[i:i+len(name)], name) {
					for j := range name {
						words[i+j] = ""
					}
				}
			}
		}
	}
	covered, names := ask.SetupWords(t.form.Now), []string{}
	for _, m := range t.models {
		names = append(names, limitsAskCore(ask.SetupWords(m.Name))...)
	}
	steps := slices.Clone(t.steps)
	if t.change != nil {
		steps = slices.Clone(t.change.Steps)
		if b := t.change.Before; b != nil {
			steps = append(steps, limitsSetupStep{Provider: b.Provider, Model: b.Model})
		}
	}
	for _, s := range steps {
		covered = append(covered, limitsAskModel{limitsOfferedModel{Name: t.name(s) + " " + s.Model}, s.Provider}.words()...)
		if s.Lanes != nil {
			covered = append(covered, ask.SetupWords(t.name(limitsSetupStep{Provider: s.Provider, Model: s.Lanes.Model}))...)
		}
	}
	if t.form.Lanes != nil {
		covered = append(covered, ask.SetupWords(t.form.Lanes.Model)...)
	}
	said, last := []string{}, -2
	for i, w := range words {
		number := strings.Contains(w, ".")
		provider := ask.SetupProvider(w) != ""
		if w == "" || slices.Contains(covered, w) || !provider && (!slices.Contains(names, w) || !number && len(w) < 4) {
			continue
		}
		before := i - 1
		if number && before >= 0 && !slices.Contains(limitsAskJoins, words[before]) {
			before--
		}
		if provider && (i == 0 || !slices.Contains([]string{"then", "and", "to", "or", "also"}, words[i-1])) || t.apart(words, before, i) {
			continue
		}
		if last == i-1 {
			said[len(said)-1] += " " + w
		} else {
			said = append(said, w)
		}
		last = i
	}
	for i, name := range said {
		said[i] = "“" + name + "”"
	}
	if len(said) > 0 {
		t.guess(ask.SetupAboutOp)
		t.form.Doubts = append(t.form.Doubts, ask.SetupDoubt{About: ask.SetupAboutOp, Text: "You also said " + limitsNamesLine(said) + ". No step here has that, so check the steps."})
	}
}

func (t *limitsAskTurn) apart(words []string, before, at int) bool {
	moves := false
	for i := at + 1; i < min(len(words), at+4) && !slices.Contains(limitsAskJoins, words[i]); i++ {
		if slices.Contains(limitsAskAtLimit, words[i]) {
			return true
		}
		moves = moves || slices.Contains(limitsAskMoves, words[i])
	}
	for i := before; i >= max(0, before-2) && !slices.Contains(limitsAskJoins, words[i]); i-- {
		if slices.Contains(limitsAskNotGoal, words[i]) || words[i] == "on" && moves {
			return true
		}
	}
	return false
}

func (t *limitsAskTurn) whichChange() *ask.SetupQuestion {
	names := []string{}
	for _, s := range t.steps {
		names = append(names, t.name(s))
	}
	what := limitsNamesLine(names)
	return &ask.SetupQuestion{About: ask.SetupAboutOp, Lead: "I could not tell what to do with " + what + ".", Text: "Which one?", Choices: []ask.SetupChoice{
		{Label: "Take out", Say: "Take " + what + " out"},
		{Label: "Add as the last step", Say: "Add " + what + " as the last step"},
		{Label: "Make it the whole list", Say: "Make " + what + " the whole list"},
	}}
}

func (t *limitsAskTurn) effort(m limitsAskModel, text, lanes string) (string, *ask.SetupQuestion) {
	if text == "" {
		return "", nil
	}
	level := ask.SetupEffort(text)
	if level != "" && slices.Contains(m.Efforts, level) {
		return level, nil
	}
	if len(m.Efforts) == 0 {
		t.note("%s has no effort level to set, so %s is left out.", m.Name, bbLabel(text, 20))
		return "", nil
	}
	q := &ask.SetupQuestion{About: ask.SetupAboutEffort, Lead: fmt.Sprintf("%s cannot be set to “%s” here.", m.Name, bbLabel(text, 20)), Text: "Which effort" + lanes + "?"}
	for _, level := range m.Efforts[:min(len(m.Efforts), limitsAskChoices)] {
		q.Choices = append(q.Choices, ask.SetupChoice{Label: dockCapital(level), Say: m.Name + " " + level + lanes})
	}
	return "", q
}

func (t *limitsAskTurn) runs(x *limitsAskLoop, s limitsSetupStep) bool {
	return x.Now != nil && studioCanonicalProvider(x.Now.Provider) == s.Provider && strings.EqualFold(x.Now.Model, s.Model)
}

func (t *limitsAskTurn) says(x *limitsAskLoop, steps []limitsSetupStep) string {
	if !x.can {
		return firstNonEmptyText(x.base.Text, x.StateText)
	}
	out := []string{x.StateText}
	if x.Now == nil {
		return out[0]
	}
	on := limitsShortWords(studioCanonicalProvider(x.Now.Provider), x.Now.Model, x.Now.Effort)
	switch x.State {
	case limitsStateWorking:
		out[0] = "Working on " + on + "."
	case limitsStateIdle:
		out[0] = "Idle, on " + on + "."
	case limitsStateLimit:
		out = append(out, "It is on "+on+".")
	}
	if !slices.ContainsFunc(steps, func(s limitsSetupStep) bool { return t.runs(x, s) }) {
		return strings.Join(out, " ")
	}
	name := firstNonEmptyText(x.Now.ModelName, x.Now.Model)
	next := slices.IndexFunc(steps, func(s limitsSetupStep) bool { return !t.runs(x, s) })
	if next < 0 {
		return strings.Join(append(out, fmt.Sprintf("Already on %s, so nothing in this list can take over from it.", name)), " ")
	}
	to := steps[next].words()
	if steps[next].Provider != studioCanonicalProvider(x.Now.Provider) {
		to = studioProviderName(steps[next].Provider)
	}
	return strings.Join(append(out, fmt.Sprintf("Already on %s, so next is %s.", name, to)), " ")
}

func (t *limitsAskTurn) runsNow() {
	words := ask.SetupWords(t.form.Now)
	if len(words) == 0 {
		return
	}
	other := []string{}
	for _, x := range t.loops {
		if !x.ticked || x.Now == nil {
			continue
		}
		name := firstNonEmptyText(x.Now.ModelName, x.Now.Model)
		m := limitsAskModel{limitsOfferedModel{ID: x.Now.Model, Name: name}, studioCanonicalProvider(x.Now.Provider)}
		if len(limitsAskMatch([]limitsAskModel{m}, words)) == 0 {
			other = append(other, limitsShortTitle(x.Title)+" ("+name+")")
		}
	}
	if len(other) > 0 {
		t.notes = append([]string{fmt.Sprintf("Not on “%s” now: %s.", bbLabel(t.form.Now, 60), limitsNamesLine(other))}, t.notes...)
	}
}

func (t *limitsAskTurn) lanes(s limitsSetupStep) string {
	bb := config.BB{NewThread: true, Model: s.Model, Reasoning: s.Effort}
	if s.Lanes != nil {
		bb.ChildModel, bb.ChildReasoning = s.Lanes.Model, s.Lanes.Effort
		if s.Lanes.Keep {
			replace := false
			bb.ReplaceBlockedChildren = &replace
		}
	}
	said := [][2]string{}
	for _, x := range t.loops {
		if !x.ticked {
			continue
		}
		kind, err := t.setup.kind(x.base.cfg.Loop, s)
		if err != nil {
			continue
		}
		lanes := limitsStepLanes(x.base.cfg.Loop, config.Candidate{Agent: config.Agent{Provider: s.Provider, BB: &bb}}, kind, x.base.active.Provider, 0, 0)
		text := lanes.Text
		if lanes.What == "replaced" {
			text = "Lanes stopped by the limit continue in new lanes on " + limitsShortWords(s.Provider, lanes.Model, lanes.Effort) + "."
		}
		if at := [2]string{map[string]string{limitsKindSame: "In the same conversation", limitsKindNew: "In a new conversation", limitsKindHeadless: "In a headless session"}[kind], text}; !slices.Contains(said, at) {
			said = append(said, at)
		}
	}
	switch len(said) {
	case 0:
		return "Lanes go along only where a new conversation starts."
	case 1:
		return said[0][1]
	}
	slices.SortFunc(said, func(a, b [2]string) int { return strings.Compare(b[0]+b[1], a[0]+a[1]) })
	parts := []string{}
	for _, at := range said {
		parts = append(parts, at[0]+", "+limitsLowerFirst(at[1]))
	}
	return strings.Join(parts, " ")
}

func (s *limitsSetup) needsPermission(c *limitsLoopChange, steps []limitsSetupStep) bool {
	l := c.cfg.Loop
	kind := func(step limitsSetupStep) (string, error) { return s.kind(l, step) }
	planned := []limitsPlanned{}
	for _, step := range steps {
		planned = append(planned, limitsPlanned{step: step})
	}
	leaving := c.leaving(planned, kind)
	unread := limitsHad(l, c.candidates()).unread || limitsLeavesNarrower(leaving, l.Agent) != ""
	return slices.ContainsFunc(steps, func(step limitsSetupStep) bool {
		as, err := kind(step)
		if err != nil || as == limitsKindSame || step.Permission != "" {
			return false
		}
		if slices.ContainsFunc(c.candidates(), func(x config.Candidate) bool {
			return limitsKind(x.Agent, l.Agent) == as && x.Provider == step.Provider && strings.EqualFold(x.Model(), step.Model)
		}) {
			return false
		}
		adapter, _ := bbProbeKind(step.Provider)
		return unread || c.active.BB == nil && limitsPermissionWord(c.active.Agent) == "" && l.Adapter != adapter
	})
}
