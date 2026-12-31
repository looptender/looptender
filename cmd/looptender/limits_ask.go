package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/ask"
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
	if out.Question, err = t.choose(plan.NotShown.Loops); out.Question != nil || err != nil {
		return out, err
	}
	routes := t.setup.readDefault(&limitsSetupList{}, false)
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
	if out.Question, err = t.resolve(); out.Question != nil || err != nil {
		return out, err
	}
	if err := checkLimitsRequest(limitsSetupRequest{Default: true, Steps: t.steps}); err != nil {
		return out, ask.SetupRefusal("Nothing was set up. " + err.Error())
	}
	for _, x := range t.loops {
		out.Pick = append(out.Pick, ask.SetupPick{Key: x.Key, Title: x.Title, Text: t.says(x), Ticked: x.ticked, Can: x.can})
	}
	for _, s := range t.steps {
		shown := ask.SetupShownStep{Provider: s.Provider, ProviderName: studioProviderName(s.Provider), Model: s.Model, ModelName: t.name(s), Effort: s.Effort}
		if s.Lanes != nil {
			shown.Lanes = ask.SetupShownLanes{Keep: s.Lanes.Keep, Model: s.Lanes.Model, Effort: s.Lanes.Effort}
		}
		shown.Lanes.Text = t.lanes(s)
		out.Steps = append(out.Steps, shown)
	}
	t.runsNow()
	out.Note = strings.Join(append(t.notes, form.Elsewhere()...), " ")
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
			x.ticked = x.can && working && (who.Which == ask.SetupAll || x.Role != "other")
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
	for _, name := range who.Except {
		if limitsAskOff(name, off) != "" {
			continue
		}
		x, question, err := t.named(name, nil)
		if question != nil || err != nil {
			return question, err
		}
		x.ticked = false
	}
	return nil, nil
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
			return limitsShortTitle(l.Title) + " is " + l.State + ", so its fallbacks cannot be set."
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
		return nil, nil, ask.SetupRefusal("Nothing was set up, because no coordinator is on here.")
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
	for i, step := range t.form.Steps {
		m, question, err := t.model(step.Model, step.Provider, fmt.Sprintf("Which model for step %d?", i+1))
		if question != nil || err != nil {
			return question, err
		}
		found[i] = m
	}
	own := limitsAskModel{}
	lanes := t.form.Lanes
	if lanes != nil && lanes.Model != "" {
		m, question, err := t.model(lanes.Model, "", "Which model for lanes?")
		if question != nil || err != nil {
			return question, err
		}
		own = m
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
		if !m.listed {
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
	return nil, nil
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

func (t *limitsAskTurn) model(text, provider, which string) (limitsAskModel, *ask.SetupQuestion, error) {
	models := t.models
	if provider != "" {
		id := ask.SetupProvider(provider)
		if id == "" {
			return limitsAskModel{}, nil, ask.SetupRefusal("Nothing was set up. A step can run on Claude Code or Codex. Another tool's step is written in the coordinator's own file.")
		}
		models = slices.DeleteFunc(slices.Clone(models), func(m limitsAskModel) bool { return m.provider != id })
	}
	words := ask.SetupWords(text)
	found := limitsAskMatch(models, words)
	if len(found) == 1 {
		return found[0], nil, nil
	}
	q := &ask.SetupQuestion{About: ask.SetupAboutModel, Lead: fmt.Sprintf("%d models fit “%s”.", len(found), bbLabel(text, 60)), Text: which}
	if len(found) == 0 {
		q.Lead = fmt.Sprintf("No model here is called “%s”.", bbLabel(text, 60))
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

func (t *limitsAskTurn) says(x *limitsAskLoop) string {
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
	if x.Role == "other" {
		out = append(out, "Not a coordinator.")
	}
	if !slices.ContainsFunc(t.steps, func(s limitsSetupStep) bool { return t.runs(x, s) }) {
		return strings.Join(out, " ")
	}
	name := firstNonEmptyText(x.Now.ModelName, x.Now.Model)
	next := slices.IndexFunc(t.steps, func(s limitsSetupStep) bool { return !t.runs(x, s) })
	if next < 0 {
		return strings.Join(append(out, fmt.Sprintf("Already on %s, so nothing in this list can take over from it.", name)), " ")
	}
	to := t.steps[next].words()
	if t.steps[next].Provider != studioCanonicalProvider(x.Now.Provider) {
		to = studioProviderName(t.steps[next].Provider)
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
	const stay = "Lanes stay on their own model at this step for now."
	goes := "Lanes go to it too."
	switch {
	case s.Lanes != nil && s.Lanes.Keep:
		return "Lanes keep their own model."
	case s.Lanes != nil:
		goes = "Lanes go to " + limitsShortWords(s.Provider, s.Lanes.Model, s.Lanes.Effort) + "."
	}
	with, without := 0, 0
	count := func(kind string) {
		if kind == limitsKindNew {
			with++
		} else {
			without++
		}
	}
	for _, x := range t.loops {
		if x.ticked {
			if kind, err := t.setup.kind(x.base.cfg.Loop, s); err == nil {
				count(kind)
			}
		}
	}
	if with+without == 0 {
		return "Lanes go along only where a new conversation starts."
	}
	switch {
	case without == 0:
		return goes
	case with == 0:
		return stay
	}
	return goes + " Where no new conversation starts, they stay on their own model for now."
}
