package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

const (
	limitsMaxSteps = 16

	limitsChanged = "changed"
	limitsSame    = "same"
	limitsRefused = "refused"

	limitsPermissionEdit = "accept-edits"
	limitsPermissionAuto = "auto"
	limitsPermissionFull = "full"
)

type limitsSetupRequest struct {
	Loops   []string          `json:"loops"`
	Steps   []limitsSetupStep `json:"steps"`
	Default bool              `json:"default,omitempty"`
}

type limitsSetupStep struct {
	Account    string            `json:"account,omitempty"`
	Provider   string            `json:"provider"`
	Model      string            `json:"model"`
	Effort     string            `json:"effort,omitempty"`
	Kind       string            `json:"kind,omitempty"`
	Lanes      *limitsSetupLanes `json:"lanes,omitempty"`
	Permission string            `json:"permission,omitempty"`
	Off        bool              `json:"off,omitempty"`
}

type limitsSetupLanes struct {
	Keep       bool   `json:"keep,omitempty"`
	Model      string `json:"model,omitempty"`
	Effort     string `json:"effort,omitempty"`
	Permission string `json:"permission,omitempty"`
}

func (s limitsSetupStep) words() string {
	return limitsWords(studioProviderName(s.Provider), firstNonEmptyText(limitsModelName(s.Model), s.Model), s.Effort)
}

func checkLimitsRequest(r limitsSetupRequest) error {
	if len(r.Loops) == 0 && !r.Default {
		return errors.New("Choose at least one coordinator.")
	}
	if len(r.Loops) > studioRoutesMaxLoops {
		return fmt.Errorf("Choose at most %d coordinators at a time.", studioRoutesMaxLoops)
	}
	if len(r.Steps) == 0 {
		return errors.New("Add at least one step.")
	}
	if len(r.Steps) > limitsMaxSteps {
		return fmt.Errorf("A list can have at most %d steps.", limitsMaxSteps)
	}
	loops := map[string]bool{}
	for _, key := range r.Loops {
		if !panelKeyPattern.MatchString(key) || loops[key] {
			return errors.New("The same coordinator was named twice, or one of them is not known here.")
		}
		loops[key] = true
	}
	seen := map[string]int{}
	for i, s := range r.Steps {
		n := i + 1
		if s.Provider != "claude-code" && s.Provider != "codex" {
			return fmt.Errorf("Step %d: a step can run on Claude Code or Codex. Another tool's step is written in the coordinator's own file.", n)
		}
		if s.Model == "" || len(s.Model) > 128 || fallbackAddModelName("model", s.Model) != nil {
			return fmt.Errorf("Step %d needs a model name without spaces.", n)
		}
		if err := routeEffortRefusal(s.Provider, s.Effort); err != nil {
			return fmt.Errorf("Step %d: %w", n, err)
		}
		if !slices.Contains([]string{"", limitsKindSame, limitsKindNew, limitsKindHeadless}, s.Kind) {
			return fmt.Errorf("Step %d: how it carries on is not known.", n)
		}
		if !slices.Contains([]string{"", limitsPermissionEdit, limitsPermissionAuto, limitsPermissionFull}, s.Permission) {
			return fmt.Errorf("Step %d: the permission is not known.", n)
		}
		if l := s.Lanes; l != nil {
			if l.Keep && (l.Model != "" || l.Effort != "" || l.Permission != "") || l.Model == "" && l.Effort != "" || len(l.Model) > 128 || fallbackAddModelName("model", l.Model) != nil {
				return fmt.Errorf("Step %d: lanes either keep their own model or get a model, with an effort if you like.", n)
			}
			if err := routeEffortRefusal(s.Provider, l.Effort); err != nil {
				return fmt.Errorf("Step %d, lanes: %w", n, err)
			}
			if l.Permission != "" && config.PermissionRank(l.Permission) < 0 {
				return fmt.Errorf("Step %d, lanes: the permission is not known.", n)
			}
		}
		key := strings.Join([]string{s.Provider, strings.ToLower(s.Model), s.Account, s.Kind}, "\x00")
		if first := seen[key]; first > 0 {
			return fmt.Errorf("Step %d is the same model as step %d, so it could not help. Leave one of them out.", n, first)
		}
		seen[key] = n
	}
	return nil
}

type limitsAllow struct {
	Code  string `json:"code"`
	Title string `json:"title"`
	Text  string `json:"text"`
}

type limitsLoopChange struct {
	Key    string `json:"key"`
	Title  string `json:"title"`
	Change string `json:"change"`
	Before string `json:"before"`
	After  string `json:"after"`
	Text   string `json:"text,omitempty"`

	entry      registry.Entry
	cfg        *config.Config
	allows     []limitsAllow
	notes      []string
	own        []string
	configYAML []byte
	listYAML   []byte
	listPath   string
	create     bool
	removed    []string
	expect     string
}

type limitsSetup struct {
	registry string
	caller   string
	lookPath func(string) (string, error)
	now      time.Time
	req      limitsSetupRequest
	catalog  *accounts.File
	defaults *config.Routes
}

func (s *limitsSetup) account(step limitsSetupStep) (*accounts.Entry, error) {
	if step.Account == "" {
		return nil, nil
	}
	if s.catalog != nil {
		for _, e := range s.catalog.Entries {
			if s.catalog.Handle(e.ID) != step.Account && e.ID != step.Account {
				continue
			}
			if e.Provider != step.Provider {
				return nil, fmt.Errorf("%s is not a %s account", setupLabel(e), studioProviderName(step.Provider))
			}
			if e.Billing != "" {
				return nil, fmt.Errorf("%s is paid by use, and such a step is added with looptender routes add", setupLabel(e))
			}
			return &e, nil
		}
	}
	return nil, errors.New("its account is not known on this device")
}

func (s *limitsSetup) refused(entry registry.Entry, text string) *limitsLoopChange {
	return &limitsLoopChange{Key: dockKey(entry.ID), Title: entry.Loop, Change: limitsRefused, Text: text, entry: entry}
}

func (s *limitsSetup) loop(entry registry.Entry) *limitsLoopChange {
	cfg, ok := clientConfig(entry)
	if !ok {
		return s.refused(entry, "Its configuration cannot be read.")
	}
	l := cfg.Loop
	c := s.refused(entry, "")
	c.cfg, c.Title = cfg, namingForConfig(cfg).DisplayName
	refuse := func(text string) *limitsLoopChange {
		c.Change, c.Text = limitsRefused, text
		return c
	}
	if config.ObservedOnly(l.Adapter) {
		return refuse(limitsWatchedText)
	}
	if l.Adapter != "bb" && l.Adapter != "claude" && l.Adapter != "codex" {
		return refuse(limitsPlaceOf(l.Agent).said + " gets its fallbacks from its own file for now, not from here.")
	}
	ctl, err := control.Load(l.StateDir)
	if err != nil {
		return refuse("Its control record cannot be read.")
	}
	if archived, _ := loopArchive(l.StateDir, ctl); archived != nil || ctl.SupersededBy != "" {
		return refuse("It is archived, or another coordinator carries on its work.")
	}
	if ownListAuthority(l.StateDir, s.caller) != nil {
		return refuse("It has no recorded owner, so only a person can change its fallbacks.")
	}
	if _, err := fallbackAddAllowed(cfg); err != nil {
		return refuse("It belongs to another device or conversation, or is being moved, so it cannot be changed here now.")
	}
	st, err := state.Load(l.StateDir)
	if err != nil {
		return refuse("Its saved state cannot be read, so what it runs now is unknown.")
	}
	c.Before = limitsListLine(cfg.FallbackSet)
	active := l.PrimaryCandidate()
	if st.Target() != state.Primary {
		found, ok := effectiveRoutes(cfg, st).Find(st.Target())
		if !ok {
			return refuse("What it runs now is not in its list. Move it back first.")
		}
		active = found
	}
	list, steps, err := s.candidates(c, active)
	if err != nil {
		return refuse(err.Error())
	}
	c.After = limitsListLine(&config.Fallbacks{Candidates: list})
	if active.ID != state.Primary && !slices.ContainsFunc(list, func(x config.Candidate) bool { return x.ID == active.ID && !x.Disabled }) {
		return refuse("It runs " + limitsAgentWords(active.Agent) + " now, which the new list leaves out. Keep that step, or move the coordinator first.")
	}
	if err := modelPolicyRefusal(l.ModelPolicy, policyNewlyOutside(l.ModelPolicy, cfg.FallbackSet, &config.Fallbacks{Candidates: list})); err != nil {
		return refuse("Its own rules allow only certain models, and a step is outside them.")
	}
	s.describe(c, active, list, steps, ctl)
	if err := s.files(c, list, st.Target()); err != nil {
		return refuse(err.Error())
	}
	return c
}

func (s *limitsSetup) kind(l config.Loop, step limitsSetupStep) (string, error) {
	if l.Adapter != "bb" {
		if step.Kind == limitsKindSame || step.Kind == limitsKindNew {
			return "", errors.New("it runs headless, so there is no conversation to carry on or start in BB")
		}
		return limitsKindHeadless, nil
	}
	if l.BB == nil || l.Provider == "" {
		return "", errors.New("which provider its conversation is on is not recorded")
	}
	switch {
	case step.Kind == limitsKindSame && step.Provider != l.Provider:
		return "", errors.New("a conversation keeps its provider, so this step needs a new conversation")
	case step.Kind != "":
		return step.Kind, nil
	case step.Provider == l.Provider:
		return limitsKindSame, nil
	}
	return limitsKindNew, nil
}

type limitsBuiltStep struct {
	step limitsSetupStep
	kind string
}

func (s *limitsSetup) candidates(c *limitsLoopChange, active config.Candidate) ([]config.Candidate, []limitsBuiltStep, error) {
	l := c.cfg.Loop
	var existing []config.Candidate
	if c.cfg.FallbackSet != nil {
		existing = slices.Clone(c.cfg.FallbackSet.Candidates)
	}
	if active.ID != state.Primary && !slices.ContainsFunc(existing, func(x config.Candidate) bool { return x.ID == active.ID }) {
		existing = append(existing, active)
	}
	ids, groups := map[string]bool{state.Primary: true}, map[string]bool{l.Group: true}
	for _, x := range existing {
		ids[x.ID], groups[x.Group] = true, true
	}
	used := map[string]bool{}
	list, steps := []config.Candidate{}, []limitsBuiltStep{}
	for i, step := range s.req.Steps {
		fail := func(err error) error { return fmt.Errorf("Step %d, %s: %w.", i+1, step.words(), err) }
		kind, err := s.kind(l, step)
		if err != nil {
			return nil, nil, fail(err)
		}
		account, err := s.account(step)
		if err != nil {
			return nil, nil, fail(err)
		}
		agent, err := s.agent(c.cfg, step, kind, account)
		if err != nil {
			return nil, nil, fail(err)
		}
		next := config.Candidate{Agent: agent}
		if at := slices.IndexFunc(existing, func(x config.Candidate) bool {
			return !used[x.ID] && limitsKind(x.Agent, l.Agent) == kind && x.Provider == step.Provider && strings.EqualFold(x.Model(), step.Model) && (account == nil || x.Account == account.ID)
		}); at >= 0 {
			next = limitsKeepStep(existing[at], agent, step, account != nil)
		} else {
			next.ID = limitsFreeID(c.cfg, ids, fallbackAddSlug(firstNonEmptyText(limitsModelName(step.Model), step.Model)))
			next.Group = limitsStepGroup(l, step, kind, account, groups)
			next.Probe.Kind, _ = bbProbeKind(step.Provider)
			ids[next.ID], groups[next.Group] = true, true
		}
		if kind == limitsKindHeadless && l.Adapter != next.Adapter && limitsHeadlessPermissionOf(next.Agent) == "" {
			return nil, nil, fmt.Errorf("Step %d runs headless %s, which does not take over the coordinator's permission. Choose one for it: edit files in the project, or full access.", i+1, studioProviderName(step.Provider))
		}
		next.Disabled = step.Off
		if r, ok := config.CheckAccountBilling(next.Agent); ok && r.Refused() {
			return nil, nil, fail(errors.New("its account's folder holds an API key, so it would be paid by use"))
		}
		used[next.ID] = true
		list, steps = append(list, next), append(steps, limitsBuiltStep{step: step, kind: kind})
	}
	limitsSwitchInPlace(l, list)
	return list, steps, nil
}

func limitsKeepStep(old config.Candidate, built config.Agent, step limitsSetupStep, accountGiven bool) config.Candidate {
	next := old
	switch {
	case old.BB != nil:
		bb := *old.BB
		bb.Reasoning, bb.ChildModel, bb.ChildReasoning = built.BB.Reasoning, built.BB.ChildModel, built.BB.ChildReasoning
		bb.ReplaceBlockedChildren = built.BB.ReplaceBlockedChildren
		if built.BB.ChildPermissionMode != "" {
			bb.ChildPermissionMode = built.BB.ChildPermissionMode
		}
		if step.Permission != "" {
			bb.PermissionMode = built.BB.PermissionMode
		}
		next.BB = &bb
	case old.Claude != nil:
		claude := *old.Claude
		claude.Effort = step.Effort
		if step.Permission != "" {
			claude.PermissionMode = built.Claude.PermissionMode
		}
		if accountGiven {
			claude.Env = built.Claude.Env
		}
		next.Claude = &claude
	case old.Codex != nil:
		codex := *old.Codex
		if step.Permission != "" {
			codex.Sandbox = built.Codex.Sandbox
		}
		if accountGiven {
			codex.Env = built.Codex.Env
		}
		next.Codex = &codex
		if step.Effort != next.Agent.Effort() || codex.RouteEffort != "" {
			next.Agent, _ = next.Agent.WithEffort(firstNonEmptyText(step.Effort, codex.RouteEffort))
		}
	}
	return next
}

func limitsFreeID(cfg *config.Config, taken map[string]bool, base string) string {
	if base == "" {
		base = "step"
	}
	if len(base) > 60 {
		base = strings.Trim(base[:60], "-")
	}
	id := base
	for n := 2; ; n++ {
		left, err := findFallbackLeftovers(cfg, id)
		if !taken[id] && (err != nil || !left.any()) {
			return id
		}
		id = fmt.Sprintf("%s-%d", base, n)
	}
}

func limitsStepGroup(l config.Loop, step limitsSetupStep, kind string, account *accounts.Entry, taken map[string]bool) string {
	if limitsRunsStep(l.Agent, step, kind, account, l.Agent) {
		return l.Group
	}
	base := fallbackAddSlug(step.Model)
	if account != nil {
		base = fallbackAddSlug(account.Label + "-" + step.Model)
	}
	if base == "" {
		base = step.Provider
	}
	group := base
	for n := 2; taken[group]; n++ {
		group = fmt.Sprintf("%s-%d", base, n)
	}
	return group
}

func limitsRunsStep(runs config.Agent, step limitsSetupStep, kind string, account *accounts.Entry, own config.Agent) bool {
	if studioCanonicalProvider(runs.Provider) != studioCanonicalProvider(step.Provider) || !strings.EqualFold(runs.Model(), step.Model) || account != nil && runs.Account != account.ID {
		return false
	}
	return kind == limitsKindHeadless && runs.BB == nil || kind != limitsKindHeadless && runs.BB != nil
}

func limitsSwitchInPlace(l config.Loop, list []config.Candidate) {
	if l.BB == nil {
		return
	}
	same := func(c config.Candidate) bool { return c.BB != nil && !c.BB.NewThread && c.BB.Thread == l.BB.Thread }
	effort := slices.ContainsFunc(list, func(c config.Candidate) bool { return same(c) && c.BB.Reasoning != "" })
	can := l.BB.Model != "" && (!effort || l.BB.Reasoning != "")
	for _, c := range list {
		can = can && (!same(c) || c.BB.Model != "" && (!effort || c.BB.Reasoning != ""))
	}
	for i, c := range list {
		if same(c) && c.BB.SwitchInPlace != can {
			bb := *c.BB
			bb.SwitchInPlace = can
			list[i].BB = &bb
		}
	}
}

func (s *limitsSetup) agent(cfg *config.Config, step limitsSetupStep, kind string, account *accounts.Entry) (config.Agent, error) {
	if kind == limitsKindHeadless {
		return s.headlessAgent(cfg, step, account)
	}
	if step.Effort != "" && bbReasoningLevel(step.Effort) != nil {
		return config.Agent{}, fmt.Errorf("BB does not know the effort %s", step.Effort)
	}
	l := cfg.Loop
	cli, err := bbCLI(cfg, s.lookPath)
	if err != nil {
		return config.Agent{}, errors.New("BB's own command was not found on this device")
	}
	a := config.Agent{Adapter: "bb", Provider: step.Provider, BB: &config.BB{CLI: cli, Model: step.Model, Reasoning: step.Effort}}
	if kind == limitsKindSame {
		a.BB.Thread = l.BB.Thread
		if step.Permission != "" {
			return config.Agent{}, errors.New("the same conversation keeps its permission, so leave the permission out")
		}
	} else {
		a.BB.NewThread, a.BB.PermissionMode = true, step.Permission
	}
	switch lanes := step.Lanes; {
	case lanes != nil && lanes.Keep:
		if kind == limitsKindNew {
			replace := false
			a.BB.ReplaceBlockedChildren = &replace
		}
	case lanes != nil && lanes.Model != "":
		a.BB.ChildModel, a.BB.ChildReasoning, a.BB.ChildPermissionMode = lanes.Model, lanes.Effort, lanes.Permission
	case kind == limitsKindSame:
		a.BB.ChildModel, a.BB.ChildReasoning = step.Model, step.Effort
	}
	if lanes := step.Lanes; lanes != nil && lanes.Permission != "" {
		a.BB.ChildPermissionMode = lanes.Permission
	}
	if err := setupCheckAccount(&a, account); err != nil {
		return config.Agent{}, errors.New("that account does not fit it")
	}
	return a, nil
}

func (s *limitsSetup) headlessAgent(cfg *config.Config, step limitsSetupStep, account *accounts.Entry) (config.Agent, error) {
	l := cfg.Loop
	adapter, _ := bbProbeKind(step.Provider)
	var a config.Agent
	switch {
	case l.Adapter == adapter && l.Claude != nil:
		claude := *l.Claude
		claude.Model, claude.Effort, claude.Env = step.Model, step.Effort, maps.Clone(claude.Env)
		a = config.Agent{Adapter: adapter, Provider: step.Provider, Account: l.Account, Billing: l.Billing, Claude: &claude}
	case l.Adapter == adapter && l.Codex != nil:
		codex := *l.Codex
		codex.Model, codex.Env = step.Model, maps.Clone(codex.Env)
		a = config.Agent{Adapter: adapter, Provider: step.Provider, Account: l.Account, Billing: l.Billing, Codex: &codex}
	default:
		if l.Claude != nil && l.Claude.MaxBudgetUSD > 0 {
			return a, errors.New("the coordinator has a spending limit for each turn, which headless Codex cannot keep")
		}
		workdir := ""
		switch {
		case l.Claude != nil:
			workdir = l.Claude.Workdir
		case l.Codex != nil:
			workdir = l.Codex.Workdir
		case len(l.Progress.Repositories) > 0:
			workdir = l.Progress.Repositories[0]
		}
		workdir, err := existingDirectory(workdir)
		if err != nil {
			return a, errors.New("the coordinator names no project folder for it to work in")
		}
		if a, err = initAgent(adapter, "", "", step.Model, workdir, s.lookPath); err != nil {
			return a, fmt.Errorf("the %s command was not found on this device", studioProviderName(step.Provider))
		}
		a.Group = ""
	}
	if account != nil {
		env := map[string]string{}
		if a.Claude != nil {
			maps.Copy(env, a.Claude.Env)
		} else {
			maps.Copy(env, a.Codex.Env)
		}
		delete(env, fallbackAddAccountKey(adapter))
		if dir := setupAccountDir(account, ""); dir != "" {
			env[fallbackAddAccountKey(adapter)] = dir
		}
		if a.Claude != nil {
			a.Claude.Env = env
		} else {
			a.Codex.Env = env
		}
		a.Billing = account.Billing
		if err := setupCheckAccount(&a, account); err != nil {
			return a, errors.New("that account does not fit it")
		}
	}
	if step.Permission != "" {
		mode, ok := limitsHeadlessPermission(adapter, step.Permission)
		if !ok {
			return a, fmt.Errorf("headless %s has no such permission", studioProviderName(step.Provider))
		}
		if a.Claude != nil {
			a.Claude.PermissionMode = mode
		} else {
			a.Codex.Sandbox = mode
		}
	}
	if a.Codex != nil && step.Effort != "" {
		var ok bool
		if a, ok = a.WithEffort(step.Effort); !ok {
			return a, errors.New("its effort could not be written")
		}
	}
	return a, nil
}

func limitsHeadlessPermission(adapter, word string) (string, bool) {
	mode := map[string]string{
		"claude/" + limitsPermissionEdit: "acceptEdits", "claude/" + limitsPermissionAuto: "auto", "claude/" + limitsPermissionFull: "bypassPermissions",
		"codex/" + limitsPermissionEdit: config.CodexWorkspaceWrite, "codex/" + limitsPermissionFull: "danger-full-access",
	}[adapter+"/"+word]
	return mode, mode != ""
}

func limitsHeadlessPermissionOf(a config.Agent) string {
	switch {
	case a.Claude != nil:
		return a.Claude.PermissionMode
	case a.Codex != nil:
		return a.Codex.Sandbox
	}
	return ""
}

func limitsAgentWords(a config.Agent) string {
	return limitsWords(studioProviderName(a.Provider), limitsModelWords(a), a.Effort())
}

func limitsModelWords(a config.Agent) string {
	return firstNonEmptyText(limitsModelName(a.Model()), a.Model(), "a model that is not recorded")
}

func limitsListLine(fb *config.Fallbacks) string {
	if fb == nil || len(fb.Candidates) == 0 {
		return "No fallbacks"
	}
	parts := []string{}
	for _, c := range fb.Candidates {
		words := limitsAgentWords(c.Agent)
		if c.Disabled {
			words += " (off)"
		}
		parts = append(parts, words)
	}
	return strings.Join(parts, ", then ")
}

func (s *limitsSetup) describe(c *limitsLoopChange, active config.Candidate, list []config.Candidate, steps []limitsBuiltStep, ctl control.File) {
	l := c.cfg.Loop
	own := func(format string, a ...any) { c.own = append(c.own, fmt.Sprintf(format, a...)) }
	note := func(format string, a ...any) { c.notes = append(c.notes, fmt.Sprintf(format, a...)) }
	already, next := false, ""
	for i, x := range list {
		if x.Disabled {
			continue
		}
		if x.ID == active.ID || limitsRunsStep(active.Agent, steps[i].step, steps[i].kind, nil, l.Agent) {
			already = true
		} else if next == "" && x.Group != active.Group {
			next = limitsAgentWords(x.Agent)
		}
	}
	switch {
	case next == "":
		own("Nothing in this list can take over from %s, which it runs now.", limitsModelWords(active.Agent))
	case already:
		own("Already on %s, so next is %s.", limitsModelWords(active.Agent), next)
	}
	switch {
	case ctl.Stop:
		own("It is stopped, so it will not move until someone resumes it.")
	case ctl.AwaitingUser:
		own("It is on hold, so it will not move until someone resumes it.")
	case ctl.Paused:
		own("It is paused, so it will not move until someone resumes it.")
	}
	if !slices.Contains(l.Errors.FailoverOn, string(decide.ErrRateLimit)) {
		own("This also turns on moving at a usage limit, which is off for it now.")
	}
	if l.BB != nil && l.BB.Model == "" && slices.ContainsFunc(steps, func(b limitsBuiltStep) bool { return b.kind == limitsKindSame }) {
		own("Which model it runs first is not recorded, so going back will not change the model by itself.")
	}
	for i, x := range list {
		n, b := i+1, steps[i]
		lanesWanted := b.step.Lanes == nil || !b.step.Lanes.Keep
		switch b.kind {
		case limitsKindSame:
			if lanesWanted {
				note("Step %d: lanes stay on their own model at this step for now. Your choice for them is saved, and starts to work when Looptender can move them.", n)
			}
			if limitsRunsStep(l.Agent, b.step, b.kind, nil, l.Agent) {
				break
			}
			note("Step %d stays on the same account. It is not known whether %s has a usage limit of its own; if it is stopped too, the next step takes over.", n, limitsModelWords(x.Agent))
		case limitsKindNew:
			c.allows = append(c.allows, limitsAllow{Code: "new_conversation", Title: c.Title, Text: fmt.Sprintf("May start a new conversation on %s when a limit hits: at most %d, and one an hour.", limitsAgentWords(x.Agent), l.Limits.MaxNewThreads)})
			if x.BB.NewThreadPermission() == limitsPermissionFull {
				c.allows = append(c.allows, limitsAllow{Code: "full_permission", Title: c.Title, Text: fmt.Sprintf("Step %d gets full permission.", n)})
			}
			if model, effort := x.BB.SuccessorModel(); x.BB.ReplacesChildren() {
				note("Step %d: lanes stopped by the limit carry on in new lanes on %s, with at most %s permission.", n, limitsWords(firstNonEmptyText(limitsModelName(model), model), effort), x.BB.SuccessorPermission())
			} else {
				note("Step %d: lanes keep their own model.", n)
			}
		case limitsKindHeadless:
			note("Step %d works in a session of its own, starting from a brief, with permission %s.", n, firstNonEmptyText(limitsHeadlessPermissionOf(x.Agent), "left to the program"))
			if lanesWanted {
				note("Step %d: lanes stay on their own model at this step for now, and one that reaches a limit waits for a person.", n)
			}
			if mode := limitsHeadlessPermissionOf(x.Agent); mode == "bypassPermissions" || mode == "danger-full-access" {
				c.allows = append(c.allows, limitsAllow{Code: "full_permission", Title: c.Title, Text: fmt.Sprintf("Step %d gets full permission.", n)})
			}
		}
	}
	c.Text = strings.Join(c.own, " ")
}

func limitsSameCandidates(a, b []config.Candidate) bool {
	plain := func(list []config.Candidate) []config.Candidate {
		out := slices.Clone(list)
		for i := range out {
			if out[i].Codex != nil && out[i].Codex.RouteEffort != "" {
				out[i].Agent, _ = out[i].Agent.WithEffort(out[i].Codex.RouteEffort)
			}
		}
		return out
	}
	return reflect.DeepEqual(plain(a), plain(b))
}

func (s *limitsSetup) files(c *limitsLoopChange, list []config.Candidate, target string) error {
	cfg, l := c.cfg, c.cfg.Loop
	raw, err := fallbackAddReadFile(cfg.Path())
	if err != nil {
		return errors.New("Its configuration cannot be read.")
	}
	byHand := errors.New("Its configuration file is written in a way that cannot be changed here. Change it by hand.")
	moves := slices.Contains(l.Errors.FailoverOn, string(decide.ErrRateLimit))
	classes := append(slices.Clone(l.Errors.FailoverOn), string(decide.ErrRateLimit))
	c.Change = limitsChanged
	next, file := raw, ""
	var listRaw []byte
	switch {
	case l.Fallbacks != "":
		if listRaw, err = fallbackAddReadFile(l.Fallbacks); err != nil {
			return errors.New("Its list cannot be read.")
		}
		c.listPath = l.Fallbacks
		if limitsSameCandidates(list, cfg.FallbackSet.Candidates) {
			if moves {
				c.Change = limitsSame
			}
		} else if c.listYAML, err = limitsReplaceList(listRaw, "candidates", list, cfg.FallbackSet.Candidates); err != nil {
			return byHand
		}
		for _, x := range cfg.FallbackSet.Candidates {
			if !slices.ContainsFunc(list, func(y config.Candidate) bool { return y.ID == x.ID }) {
				c.removed = append(c.removed, x.ID)
			}
		}
	case l.FollowsStandard() && s.follows(cfg, list):
		if moves {
			c.Change = limitsSame
		}
		if !l.AllowsNewConversation() && slices.ContainsFunc(list, func(x config.Candidate) bool { return x.BB != nil && x.BB.NewThread }) {
			if next, err = limitsAllowNewConversation(raw); err != nil {
				return byHand
			}
			c.Change = limitsChanged
		}
	default:
		if file, err = limitsFreeFile(filepath.Dir(cfg.Path())); err != nil {
			return err
		}
		c.create, c.listPath = true, filepath.Join(filepath.Dir(cfg.Path()), file)
		rules := config.Fallbacks{Version: 1, Redundancy: config.Redundancy{MinHealthy: 1, Span: "group"}, Probe: config.ProbePolicy{Every: config.Duration{Duration: 12 * time.Hour}, TTL: config.Duration{Duration: 24 * time.Hour}}, Candidates: list}
		if cfg.FallbackSet != nil {
			rules.Redundancy, rules.Probe = cfg.FallbackSet.Redundancy, cfg.FallbackSet.Probe
		}
		copied, err := rules.OwnCopy()
		if err != nil {
			return byHand
		}
		if c.listYAML, err = yaml.Marshal(config.Fallbacks{Version: 1, Redundancy: copied.Redundancy, Probe: copied.Probe, Candidates: copied.Candidates}); err != nil {
			return byHand
		}
		if l.FollowsStandard() {
			var ok bool
			if next, ok = setLoopRoutes(raw, false, file); !ok {
				return byHand
			}
			c.own = append(c.own, "It gets a list of its own, so changes to the default list no longer reach it.")
		} else if next, err = limitsSetLoopKey(raw, "fallbacks", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: file}); err != nil {
			return byHand
		}
	}
	if !moves {
		if edited, ok := setInlineFailoverOn(next, classes); ok {
			next = edited
		} else if next, err = editLoopYAML(next, false, &classes); err != nil {
			return byHand
		}
	}
	if string(next) != string(raw) {
		c.configYAML = next
	}
	c.Text = strings.Join(c.own, " ")
	if err := limitsWouldLoad(cfg, next, c.listYAML); err != nil {
		return err
	}
	h := sha256.New()
	material, _ := json.Marshal([]any{"limits_setup/1", c.entry, target, raw, listRaw, c.listYAML, c.configYAML, c.listPath, c.create, c.removed, c.Change})
	h.Write(material)
	c.expect = fmt.Sprintf("%x", h.Sum(nil))
	return nil
}

func (s *limitsSetup) follows(cfg *config.Config, list []config.Candidate) bool {
	routes, l := s.defaults, cfg.Loop
	if l.RouteProfile != "" {
		return false
	}
	if routes == nil {
		if cfg.FallbackSet == nil {
			return false
		}
		return limitsSameSteps(limitsOtherThanFirst(l, list), cfg.FallbackSet.Candidates)
	}
	if !l.AllowsNewConversation() {
		l.RoutesAllow = []string{config.EnterNewConversation}
	}
	fb, _ := routes.Resolve(l)
	return fb != nil && limitsSameSteps(limitsOtherThanFirst(l, list), fb.Candidates)
}

func limitsOtherThanFirst(l config.Loop, list []config.Candidate) []config.Candidate {
	return slices.DeleteFunc(slices.Clone(list), func(c config.Candidate) bool { return c.Disabled || c.Group == l.Group })
}

func limitsSameSteps(a, b []config.Candidate) bool {
	return slices.EqualFunc(a, b, func(x, y config.Candidate) bool {
		if x.Adapter != y.Adapter || x.Provider != y.Provider || !strings.EqualFold(x.Model(), y.Model()) || x.Agent.Effort() != y.Agent.Effort() || x.Account != y.Account || limitsHeadlessPermissionOf(x.Agent) != limitsHeadlessPermissionOf(y.Agent) {
			return false
		}
		if x.BB == nil {
			return true
		}
		m1, e1 := x.BB.SuccessorModel()
		m2, e2 := y.BB.SuccessorModel()
		return x.BB.NewThread == y.BB.NewThread && x.BB.NewThreadPermission() == y.BB.NewThreadPermission() && x.BB.ReplacesChildren() == y.BB.ReplacesChildren() && m1 == m2 && e1 == e2 && x.BB.SuccessorPermission() == y.BB.SuccessorPermission()
	})
}

func limitsFreeFile(dir string) (string, error) {
	for n := 1; n < 100; n++ {
		name := "fallbacks.yaml"
		if n > 1 {
			name = fmt.Sprintf("fallbacks-%d.yaml", n)
		}
		if _, err := os.Lstat(filepath.Join(dir, name)); errors.Is(err, os.ErrNotExist) {
			return name, nil
		}
	}
	return "", errors.New("Too many old lists lie beside its configuration file.")
}

func limitsReplaceList[T any](raw []byte, key string, list, before []T) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	node := yamlMapValue(yamlRoot(&doc), key)
	if node == nil || node.Kind != yaml.SequenceNode || len(node.Content) != len(before) {
		return nil, errors.New("not editable")
	}
	content := make([]*yaml.Node, 0, len(list))
	for _, item := range list {
		if at := slices.IndexFunc(before, func(old T) bool { return reflect.DeepEqual(old, item) }); at >= 0 {
			content = append(content, node.Content[at])
			continue
		}
		var n yaml.Node
		if err := n.Encode(item); err != nil {
			return nil, err
		}
		content = append(content, &n)
	}
	node.Style, node.Content = 0, content
	return yaml.Marshal(&doc)
}

func limitsSetLoopKey(raw []byte, key string, value *yaml.Node) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	loop := yamlMapValue(yamlRoot(&doc), "loop")
	if loop == nil || loop.Kind != yaml.MappingNode {
		return nil, errors.New("not editable")
	}
	yamlMapSet(loop, key, value)
	return yaml.Marshal(&doc)
}

func limitsAllowNewConversation(raw []byte) ([]byte, error) {
	return limitsSetLoopKey(raw, "routes_allow", &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle, Content: []*yaml.Node{{Kind: yaml.ScalarNode, Tag: "!!str", Value: config.EnterNewConversation}}})
}

func limitsWouldLoad(cfg *config.Config, configYAML, listYAML []byte) error {
	const file = "fallbacks-check.yaml"
	if listYAML == nil {
		if _, err := config.Parse(configYAML); err != nil {
			return errors.New("Its configuration would not be valid with this change.")
		}
		return nil
	}
	checked, err := limitsSetLoopKey(configYAML, "fallbacks", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: file})
	if err != nil {
		return errors.New("Its configuration cannot be changed here.")
	}
	switch problem, ran := loadsAsWritten(cfg.Path(), checked, file, listYAML); {
	case !ran:
		return errors.New("The change could not be tried out beside its configuration file, so nothing would be saved.")
	case problem != "":
		return errors.New("Its configuration would not be valid with this list: " + clip(strings.ReplaceAll(problem, "\n", "; "), 300))
	}
	return nil
}
