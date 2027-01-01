package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/state"
)

const (
	limitsMaxSteps = 16

	limitsChanged = "changed"
	limitsSame    = "same"
	limitsRefused = "refused"

	limitsNoList = "No fallbacks"

	limitsPermissionEdit = "accept-edits"
	limitsPermissionAuto = "auto"
	limitsPermissionFull = "full"
)

type limitsSetupRequest struct {
	Loops   []string           `json:"loops"`
	Steps   []limitsSetupStep  `json:"steps,omitempty"`
	Change  *limitsSetupChange `json:"change,omitempty"`
	Default bool               `json:"default,omitempty"`

	UseDefault bool `json:"useDefault,omitempty"`

	GoBack string `json:"goBack,omitempty"`
}

type limitsSetupStep struct {
	Account     string            `json:"account,omitempty"`
	Provider    string            `json:"provider"`
	Model       string            `json:"model"`
	Effort      string            `json:"effort,omitempty"`
	Kind        string            `json:"kind,omitempty"`
	NativeLanes string            `json:"nativeLanes,omitempty"`
	Lanes       *limitsSetupLanes `json:"lanes,omitempty"`
	Permission  string            `json:"permission,omitempty"`
	Network     *bool             `json:"network,omitempty"`
	Folders     string            `json:"folders,omitempty"`
	Off         bool              `json:"off,omitempty"`
	SwitchAt    *float64          `json:"switchAt,omitempty"`
}

type limitsSetupLanes struct {
	Keep   bool   `json:"keep,omitempty"`
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
}

func (s limitsSetupStep) words() string { return limitsShortWords(s.Provider, s.Model, s.Effort) }

func limitsShortWords(provider, model, effort string) string {
	name := limitsModelName(model)
	if provider == "claude-code" && name != "" {
		return limitsWords(name, effort)
	}
	return limitsWords(studioProviderName(provider), firstNonEmptyText(name, model, "a model that is not recorded"), effort)
}

func checkLimitsRequest(r limitsSetupRequest) error {
	if len(r.Loops) == 0 && !r.Default {
		return errors.New("Choose at least one coordinator.")
	}
	if len(r.Loops) > studioRoutesMaxLoops {
		return fmt.Errorf("Choose at most %d coordinators at a time.", studioRoutesMaxLoops)
	}
	if err := checkLimitsGoBack(r); err != nil {
		return err
	}
	steps := r.asked()
	if r.Change != nil {
		if len(r.Steps) > 0 || r.UseDefault {
			return errors.New("Send a whole list or one change to it, not both.")
		}
		if err := checkLimitsChange(r.Change); err != nil {
			return err
		}
	}
	if r.UseDefault && (r.Default || len(steps) > 0) {
		return errors.New("A coordinator either uses the default list or gets steps, not both.")
	}
	if len(steps) == 0 && !r.UseDefault && (!r.onlyGoBack() || r.Default) {
		return errors.New("Add at least one step.")
	}
	if len(steps) > limitsMaxSteps {
		return fmt.Errorf("A list can have at most %d steps. Take some out.", limitsMaxSteps)
	}
	loops := map[string]bool{}
	for _, key := range r.Loops {
		if !panelKeyPattern.MatchString(key) || loops[key] {
			return errors.New("The same coordinator was named twice, or one of them is not known here. Open the list again and choose each one once.")
		}
		loops[key] = true
	}
	seen := map[string]int{}
	for i, s := range steps {
		n := i + 1
		if s.Provider != "claude-code" && s.Provider != "codex" {
			return fmt.Errorf("Step %d: a step can run on Claude Code or Codex. Choose one of these; another tool's step is written in the coordinator's own file.", n)
		}
		if s.Model == "" || len(s.Model) > 128 || fallbackAddModelName("model", s.Model) != nil {
			return fmt.Errorf("Step %d needs a model name without spaces.", n)
		}
		if err := routeEffortRefusal(s.Provider, s.Effort); err != nil {
			return fmt.Errorf("Step %d: %w", n, err)
		}
		if !slices.Contains([]string{"", limitsKindSame, limitsKindNew, limitsKindHeadless}, s.Kind) {
			return fmt.Errorf("Step %d: how it carries on is not known. Leave it out, or choose the same conversation, a new one or a session of its own.", n)
		}
		if !slices.Contains([]string{"", limitsPermissionEdit, limitsPermissionAuto, limitsPermissionFull}, s.Permission) {
			return fmt.Errorf("Step %d: the permission is not known. Choose editing files only, auto or full.", n)
		}
		if !slices.Contains([]string{"", limitsFoldersCoordinator, limitsFoldersNone}, s.Folders) {
			return fmt.Errorf("Step %d: extra folders are either the coordinator's or none.", n)
		}
		if at := s.SwitchAt; at != nil && !(*at >= 0 && *at <= 1) {
			return fmt.Errorf("Step %d: switching early takes a share between 0 and 1.", n)
		}
		if s.NativeLanes != "" && (r.Default || s.Lanes != nil || s.NativeLanes != config.LanesNewProvider && s.NativeLanes != config.LanesStay) {
			return fmt.Errorf("Step %d: choose new-provider or stay on a headless step in a coordinator's own list.", n)
		}
		if l := s.Lanes; l != nil {
			if l.Keep && (l.Model != "" || l.Effort != "") || l.Model == "" && l.Effort != "" || len(l.Model) > 128 || fallbackAddModelName("model", l.Model) != nil {
				return fmt.Errorf("Step %d: lanes either keep their own model or get a model, with an effort if you like.", n)
			}
			if err := routeEffortRefusal(s.Provider, l.Effort); err != nil {
				return fmt.Errorf("Step %d, lanes: %w", n, err)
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
	Other  bool   `json:"other,omitempty"`

	Changes []string `json:"changes"`

	GoBack *limitsGoBack `json:"goBack,omitempty"`

	setBack    string
	raw        []byte
	steps      []limitsPlanned
	moved      map[string]string
	numbers    []int
	left       []config.Candidate
	forced     []string
	onDefault  bool
	listed     int
	raises     bool
	entry      registry.Entry
	cfg        *config.Config
	st         state.File
	ctl        control.File
	active     config.Candidate
	grants     limitsGrants
	notes      []string
	own        []string
	configYAML []byte
	listYAML   []byte
	listPath   string
	create     bool
	removed    []string
	expect     string
	says       string
	follows    bool
}

type limitsGrants struct {
	conversations []string
	mostThreads   int
	mostLanes     int
	fullStays     bool
	more          []string
}

type limitsSetup struct {
	registry string
	caller   string
	within   string
	lookPath func(string) (string, error)
	now      time.Time
	req      limitsSetupRequest
	catalog  *accounts.File
	defaults *config.Routes
	newFiles map[string]string

	threadPermission func(cli, thread string) string
	permissions      map[string]string
}

func (s *limitsSetup) account(step limitsSetupStep) (*accounts.Entry, error) {
	if step.Account == "" || step.Account == limitsUsualAccount {
		return nil, nil
	}
	if s.catalog != nil {
		for _, e := range s.catalog.Entries {
			if s.catalog.Handle(e.ID) != step.Account && e.ID != step.Account {
				continue
			}
			if e.Provider != step.Provider {
				return nil, fmt.Errorf("%s is not a %s account. Choose an account of that provider", setupLabel(e), studioProviderName(step.Provider))
			}
			if e.Billing != "" {
				return nil, fmt.Errorf("%s is paid by use, and such a step is added with looptender routes add", setupLabel(e))
			}
			return &e, nil
		}
	}
	return nil, errors.New("its account is not known on this device. Choose one from the accounts list, or leave the account out")
}

func (s *limitsSetup) agentAsks() bool { return s.caller != "" || s.within != "" }

func (s *limitsSetup) refused(entry registry.Entry, text string) *limitsLoopChange {
	return &limitsLoopChange{Key: dockKey(entry.ID), Title: entry.Loop, Change: limitsRefused, Text: text, Changes: []string{}, entry: entry}
}

func (s *limitsSetup) base(entry registry.Entry) (*limitsLoopChange, bool) {
	cfg, ok := clientConfig(entry)
	if !ok {
		return s.refused(entry, "Its configuration cannot be read. Check it with looptender doctor, then try again."), false
	}
	l := cfg.Loop
	c := s.refused(entry, "")
	c.cfg, c.Title, c.Other = cfg, namingForConfig(cfg).DisplayName, limitsRole(entry.StateDir) == "other"
	refuse := func(text string) (*limitsLoopChange, bool) { return c.refuse(text), false }
	raw, err := fallbackAddReadFile(cfg.Path())
	if err != nil {
		return refuse("Its configuration cannot be read. Check it with looptender doctor, then try again.")
	}
	c.raw = raw
	if s.within != "" && session.CleanPath(s.within) != session.CleanPath(l.StateDir) {
		return refuse("An agent can change only its own fallbacks. A person changes these, in Studio or a terminal.")
	}
	if config.ObservedOnly(l.Adapter) {
		return refuse(limitsWatchedText + " Change its model in the tool it runs in.")
	}
	if l.Adapter != "bb" && l.Adapter != "claude" && l.Adapter != "codex" {
		return refuse(limitsPlaceOf(l.Agent).said + " gets its fallbacks from its own file for now, not from here. Change them in that file.")
	}
	ctl, err := control.Load(l.StateDir)
	if err != nil {
		return refuse("Its control record cannot be read. Check it with looptender doctor, then try again.")
	}
	if archived, _ := loopArchive(l.StateDir, ctl); archived != nil || ctl.SupersededBy != "" {
		return refuse("It is archived, or another coordinator carries on its work. Choose the one that works now.")
	}
	if ownListAuthority(l.StateDir, s.caller) != nil {
		return refuse("It has no recorded owner, so only a person can change its fallbacks. A person does that in Studio or a terminal.")
	}
	if _, err := fallbackAddAllowed(cfg); err != nil {
		return refuse("It belongs to another device or conversation, or is being moved, so it cannot be changed here now. Change it where it belongs, or wait until the move is done.")
	}
	st, err := state.Load(l.StateDir)
	if err != nil {
		return refuse("Its saved state cannot be read, so what it runs now is unknown. Check it with looptender doctor, then try again.")
	}
	c.st, c.ctl, c.active = st, ctl, l.PrimaryCandidate()
	c.Before, _ = s.lines(c.views(c.candidates(), nil), nil)
	if st.Target() != state.Primary {
		found, ok := effectiveRoutes(cfg, st).Find(st.Target())
		if !ok {
			return refuse("What it runs now is not in its list. Move it back first.")
		}
		c.active = found
	}
	if cfg.FallbackSet != nil && !s.req.onlyGoBack() {
		for _, x := range cfg.FallbackSet.Candidates {
			if x.Provider != "claude-code" && x.Provider != "codex" || x.BB == nil && x.Claude == nil && x.Codex == nil {
				return refuse("Its list has a step on " + limitsPlaceOf(x.Agent).said + ", which can only be changed in its own file.")
			}
			if limitsKind(x.Agent, l.Agent) == limitsKindOther {
				return refuse("Its list has a step in another conversation that already exists, which can only be changed in its own file.")
			}
			if x.BillingBasis() == billing.Metered {
				return refuse("Its list has a step that is paid by use, which can only be changed with looptender routes.")
			}
		}
	}
	return c, true
}

func (c *limitsLoopChange) refuse(text string) *limitsLoopChange {
	c.Change, c.Text, c.Changes, c.GoBack = limitsRefused, text, []string{}, nil
	return c
}

func (s *limitsSetup) loop(entry registry.Entry) *limitsLoopChange {
	c, ok := s.base(entry)
	if !ok {
		return c
	}
	if err := c.planGoBack(s.req.GoBack); err != nil {
		return c.refuse(err.Error())
	}
	if s.req.onlyGoBack() {
		if err := s.goBackOnly(c); err != nil {
			return c.refuse(err.Error())
		}
		return c
	}
	var list []config.Candidate
	if s.req.UseDefault {
		fb, err := s.defaultFor(c)
		if err != nil {
			return c.refuse(err.Error())
		}
		list = fb.Candidates
		if text := s.defaultAllowsMore(c, list); text != "" {
			return c.refuse(text)
		}
	} else {
		built, err := s.candidates(c)
		if err != nil {
			return c.refuse(err.Error())
		}
		list = built
	}
	if s.agentAsks() && (hasProviderRule(list) || hasProviderRule(c.candidates())) {
		return c.refuse("Only a person in Studio or a terminal can change a list that lets lanes move to another provider.")
	}
	c.Before, c.After = s.lines(c.views(c.candidates(), nil), c.views(list, nil))
	if text := c.leavesOut(list); text != "" {
		return c.refuse(text)
	}
	policy := c.cfg.Loop.ModelPolicy
	if err := modelPolicyRefusal(policy, policyNewlyOutside(policy, c.cfg.FallbackSet, &config.Fallbacks{Candidates: list})); err != nil {
		return c.refuse("Its own rules allow only certain models, and a step is outside them. Choose a model they allow, or change those rules in its configuration first.")
	}
	s.describe(c, list, c.number)
	if s.agentAsks() && (c.raises || len(c.grants.more) > 0) {
		return c.refuse("A step would get more permission, network access or folders than it or the coordinator has now, which only a person can allow. Leave that choice out, or ask a person to make it in Studio or a terminal.")
	}
	save := s.files
	if s.req.UseDefault {
		save = s.followFiles
	}
	if err := save(c, list); err != nil {
		return c.refuse(err.Error())
	}
	return c
}

func (c *limitsLoopChange) number(i int) int {
	if i >= 0 && i < len(c.numbers) {
		return c.numbers[i]
	}
	return i
}

func (c *limitsLoopChange) leavesOut(list []config.Candidate) string {
	if c.active.ID == state.Primary || slices.ContainsFunc(list, func(x config.Candidate) bool { return x.ID == c.active.ID && !x.Disabled }) {
		return ""
	}
	return "It runs " + limitsAgentWords(c.active.Agent) + " now, which the new list leaves out. Keep that step, or move the coordinator first."
}

func (s *limitsSetup) kind(l config.Loop, step limitsSetupStep) (string, error) {
	if l.Adapter != "bb" {
		if step.Kind == limitsKindSame || step.Kind == limitsKindNew {
			return "", errors.New("it runs headless, so there is no conversation to carry on or start in BB. Leave out how this step starts")
		}
		return limitsKindHeadless, nil
	}
	if l.BB == nil || l.Provider == "" {
		return "", errors.New("which provider its conversation is on is not recorded. Add its provider to its configuration first")
	}
	switch {
	case step.Kind == limitsKindSame && step.Provider != l.Provider:
		return "", errors.New("a conversation keeps its provider, so this step needs a new conversation. Leave out how it starts, or choose a new conversation")
	case step.Kind != "":
		return step.Kind, nil
	case step.Provider == l.Provider:
		return limitsKindSame, nil
	}
	return limitsKindNew, nil
}

func (s *limitsSetup) candidates(c *limitsLoopChange) ([]config.Candidate, error) {
	l, active := c.cfg.Loop, c.active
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
	planned, err := s.planned(func() []limitsHave { return s.have(c) })
	for i := range planned {
		planned[i].at = i
	}
	c.steps, c.moved = planned, map[string]string{}
	if err == nil && s.req.Default && s.req.Change == nil {
		planned, err = limitsUsableSteps(l, planned)
	}
	if err != nil {
		return nil, err
	}
	for _, p := range c.steps {
		if slices.ContainsFunc(planned, func(o limitsPlanned) bool { return o.at == p.at }) {
			c.numbers = append(c.numbers, p.at)
			continue
		}
		c.own = append(c.own, limitsNotUsedSaid(p.at, p.step, limitsSkippedWhy(l, p.step.Provider, p.step.Kind, "")))
	}
	c.left = c.leaving(planned, func(step limitsSetupStep) (string, error) { return s.kind(l, step) })
	used := map[string]bool{}
	for _, p := range planned {
		used[p.from] = p.from != ""
	}
	list, added := []config.Candidate{}, map[string]bool{}
	for i, p := range planned {
		step, n := p.step, p.at+1
		if at := slices.IndexFunc(existing, func(x config.Candidate) bool { return p.same && x.ID == p.from }); at >= 0 {
			list = append(list, existing[at])
			continue
		}
		fail := func(err error) error { return fmt.Errorf("Step %d, %s: %w.", n, step.words(), err) }
		kind, err := s.kind(l, step)
		if err != nil {
			return nil, fail(err)
		}
		account, err := s.account(step)
		if err != nil {
			return nil, fail(err)
		}
		at := slices.IndexFunc(existing, func(x config.Candidate) bool {
			if p.from != "" {
				return x.ID == p.from
			}
			return !used[x.ID] && limitsKind(x.Agent, l.Agent) == kind && x.Provider == step.Provider && strings.EqualFold(x.Model(), step.Model) && limitsOnAccount(x.Account, step, account, l.Account)
		})
		moved := false
		if at < 0 && step.Account != "" {
			if at, err = s.stepOnAnotherAccount(l, planned, i, kind, existing, used); err != nil {
				return nil, fail(err)
			}
			moved = at >= 0
		}
		mode, lanes := "", ""
		var old *config.Candidate
		if at >= 0 {
			old = &existing[at]
		}
		if at >= 0 && kind == limitsKindHeadless && step.Permission == "" && limitsPermissionWord(existing[at].Agent) == "" {
			c.own = append(c.own, fmt.Sprintf("Step %d keeps its own permission settings. Choose a permission to change them.", n))
		} else if mode, lanes, err = s.stepPermission(c, n, step, kind, old, moved); err != nil {
			return nil, fail(err)
		}
		if old == nil && step.Permission != "" && kind != limitsKindSame && s.agentAsks() && s.picksMore(c, step, kind) {
			c.raises = true
		}
		if had := limitsHad(l, c.candidates()); old == nil && kind == limitsKindSame && (had.unread || had.step != "" && config.PermissionRank(had.step) < config.PermissionRank(s.permissionNow(c))) {
			c.own = append(c.own, strings.TrimSuffix(fmt.Sprintf("Step %d runs with the coordinator's own permission, %s", n, limitsPermissionSaid[s.permissionNow(c)]), ", ")+".")
		}
		cfg := c.cfg
		if old == nil && kind == limitsKindHeadless {
			cfg = c.withoutUnlistedArgs(n, step.Provider)
		}
		agent, err := s.agent(cfg, step, kind, account, mode, lanes)
		if err != nil {
			return nil, fail(err)
		}
		next := config.Candidate{Agent: agent}
		switch replaces := agent.BB != nil && kind == limitsKindNew && agent.BB.ReplacesChildren(); {
		case replaces && lanes != mode:
			c.own = append(c.own, fmt.Sprintf("Step %d gives lanes at most %s, as in the list it had.", n, limitsPermissionSaid[lanes]))
		case replaces && step.Permission != "" && !(old != nil && old.BB != nil && old.BB.NewThreadPermission() == mode && old.BB.ReplacesChildren() && old.BB.SuccessorPermission() == lanes):
			c.own = append(c.own, fmt.Sprintf("The permission chosen for step %d also covers its lanes: at most %s.", n, limitsPermissionSaid[lanes]))
		}
		if at >= 0 {
			next = limitsKeepStep(existing[at], agent, step, step.Account != "", mode)
			used[next.ID] = true
		} else {
			next.Probe.Kind, _ = bbProbeKind(step.Provider)
			if config.PermissionRank(mode) >= 0 && config.PermissionRank(mode) < 2 && !slices.ContainsFunc(c.own, func(text string) bool { return strings.HasPrefix(text, fmt.Sprintf("Step %d gets ", n)) }) {
				c.notes = append(c.notes, limitsNewPermission(n, mode))
			}
			if open := limitsOpenArgs(next.Agent); len(open) > 0 && mode != limitsPermissionFull {
				c.own = append(c.own, fmt.Sprintf("Step %d also gets %s from the coordinator's extra_args, which may allow more.", n, limitsArgsSaid(open)))
			}
		}
		if at < 0 || moved {
			next.ID = limitsFreeID(c.cfg, ids, fallbackAddSlug(firstNonEmptyText(limitsModelName(step.Model), step.Model)))
			if at < 0 || next.Group == l.Group || s.madeLabel(next.Group, step) {
				next.Group = limitsStepGroup(l, step, kind, account, groups)
			}
			added[next.ID] = at < 0
			ids[next.ID], groups[next.Group] = true, true
		}
		if moved {
			c.moved[next.ID] = existing[at].ID
			if was := existing[at].Group; next.Group != was && !s.madeLabel(was, step) {
				c.own = append(c.own, fmt.Sprintf("Step %d gets a usage-limit label of its own, because %s is the one the coordinator runs on.", n, was))
			}
			adapter, _ := bbProbeKind(step.Provider)
			next.Probe.Env = limitsEnvOnAccount(next.Probe.Env, nil, fallbackAddAccountKey(adapter))
		}
		if step.SwitchAt != nil {
			next.SwitchAt = *step.SwitchAt
		}
		if step.NativeLanes != "" {
			if kind != limitsKindHeadless {
				return nil, fail(errors.New("a provider change for Looptender lanes needs a headless step"))
			}
			next.Lanes = step.NativeLanes
		} else if next.Lanes == config.LanesNewProvider && moved {
			next.Lanes = ""
		}
		next.Disabled = step.Off
		if kind == limitsKindHeadless && mode != "" && limitsPermissionWord(next.Agent) != mode {
			return nil, fail(errors.New(limitsFixedPermission(next.Agent)))
		}
		if kind == limitsKindHeadless {
			if next.Agent, err = s.stepReach(c, n, step, old, next.Agent); err != nil {
				return nil, fail(err)
			}
		} else if step.picksReach() {
			return nil, fail(errors.New("a conversation in BB has no setting for the network or extra folders. Leave them out for this step"))
		}
		if next.Lanes == config.LanesNewProvider && (next.Agent.Effort() == "" || !next.Agent.EffortReadable() || limitsPermissionWord(next.Agent) == "") {
			return nil, fail(errors.New("choose an effort and a permission that can be compared for a lane on another provider"))
		}
		if next.BillingBasis() == billing.Metered {
			return nil, fail(errors.New("it would be paid by use, like the coordinator itself, and such a step is added with looptender routes add"))
		}
		if r, ok := config.CheckAccountBilling(next.Agent); ok && r.Refused() {
			return nil, fail(errors.New("its account's folder holds an API key, so it would be paid by use. Choose another account, or take the key out of that folder"))
		}
		used[next.ID] = true
		list = append(list, next)
	}
	c.switchInPlace(list, added)
	return list, nil
}

func (s *limitsSetup) defaultAllowsMore(c *limitsLoopChange, list []config.Candidate) string {
	l := c.cfg.Loop
	if l.FollowsStandard() {
		return ""
	}
	for i, x := range list {
		if limitsKind(x.Agent, l.Agent) == limitsKindSame {
			continue
		}
		if word, now := limitsPermissionWord(x.Agent), s.permissionNow(c); word != "" && now == "" && config.PermissionRank(word) > 0 {
			return fmt.Sprintf("Step %d of the default list has a permission, %s, that cannot be compared with what the coordinator has now. Give it these steps as a list of its own, and choose the permission there.", c.number(i)+1, limitsPermissionText(x.Agent))
		} else if now != "" && config.PermissionRank(word) > config.PermissionRank(now) {
			return fmt.Sprintf("Step %d of the default list has more permission than the coordinator has now: %s. Give it these steps as a list of its own, and choose the permission there.", c.number(i)+1, limitsPermissionText(x.Agent))
		}
		old := slices.DeleteFunc(slices.Clone(c.candidates()), func(o config.Candidate) bool {
			return limitsKind(o.Agent, l.Agent) != limitsKind(x.Agent, l.Agent) || o.Provider != x.Provider || !strings.EqualFold(o.Model(), x.Model())
		})
		if len(old) == 0 {
			old = c.candidates()
		}
		had := limitsHad(l, old)
		if len(old) == 0 {
			continue
		}
		if slices.ContainsFunc(old, func(o config.Candidate) bool { return !limitsKeepsToolLimits(o.Agent, x.Agent) }) {
			return fmt.Sprintf("Step %d of the default list may use tools that its own list did not allow. Give it these steps as a list of its own, and choose the permission there.", c.number(i)+1)
		}
		word := limitsPermissionWord(x.Agent)
		if had.unread || word == "" && had.step != "" {
			return fmt.Sprintf("Step %d of the default list has a permission that cannot be compared with its own list. Give it these steps as a list of its own, and choose the permission there.", c.number(i)+1)
		}
		if had.step != "" && config.PermissionRank(word) > config.PermissionRank(had.step) {
			return fmt.Sprintf("Step %d of the default list has more permission than its own list allowed: %s. Give it these steps as a list of its own, and choose the permission there.", c.number(i)+1, limitsPermissionText(x.Agent))
		}
		if more := limitsDefaultReaches(x, old); more != "" {
			return fmt.Sprintf("Step %d of the default list would get %s, which its own list did not allow. Give it these steps as a list of its own, and choose that there.", c.number(i)+1, more)
		}
	}
	return ""
}

func (s *limitsSetup) stepOnAnotherAccount(l config.Loop, planned []limitsPlanned, i int, kind string, existing []config.Candidate, used map[string]bool) (int, error) {
	step, free := planned[i].step, []int{}
	for at, x := range existing {
		if used[x.ID] || limitsKind(x.Agent, l.Agent) != kind || x.Provider != step.Provider || !strings.EqualFold(x.Model(), step.Model) || s.stepClaimed(planned, i, x.Account, l.Account, func(o limitsSetupStep) bool {
			other, err := s.kind(l, o)
			return err == nil && other == kind
		}) {
			continue
		}
		free = append(free, at)
	}
	if len(free) == 1 {
		return free[0], nil
	}
	if slices.ContainsFunc(free, func(at int) bool { return limitsHasOwnSettings(existing[at].Agent) }) {
		return -1, errors.New("its list has this model on more than one account, with a spending limit, arguments or variables of its own. Change it in the list itself")
	}
	return -1, nil
}

func (s *limitsSetup) stepClaimed(planned []limitsPlanned, i int, have, own string, sameKind func(limitsSetupStep) bool) bool {
	for j, p := range planned {
		if j == i || p.from != "" || p.step.Provider != planned[i].step.Provider || !strings.EqualFold(p.step.Model, planned[i].step.Model) || !sameKind(p.step) {
			continue
		}
		if account, err := s.account(p.step); err == nil && limitsOnAccount(have, p.step, account, own) {
			return true
		}
	}
	return false
}

func (s *limitsSetup) madeLabel(label string, step limitsSetupStep) bool {
	made := func(base string) bool {
		rest, ok := strings.CutPrefix(label, base)
		if n, err := strconv.Atoi(strings.TrimPrefix(rest, "-")); ok && rest != "" {
			return err == nil && n > 1 && strings.HasPrefix(rest, "-")
		}
		return ok
	}
	bases := []string{fallbackAddSlug(step.Model)}
	if s.catalog != nil {
		for _, e := range s.catalog.Entries {
			bases = append(bases, fallbackAddSlug(e.Label+"-"+step.Model))
		}
	}
	return slices.ContainsFunc(bases, func(base string) bool { return base != "" && made(base) })
}

func limitsHasOwnSettings(a config.Agent) bool {
	others := func(env map[string]string, key string) bool {
		_, folder := env[key]
		return len(env) > 1 || len(env) == 1 && !folder
	}
	switch {
	case a.Claude != nil:
		return a.Claude.MaxBudgetUSD > 0 || len(a.Claude.ExtraArgs) > 0 || others(a.Claude.Env, fallbackAddAccountKey("claude"))
	case a.Codex != nil:
		return len(a.Codex.ExtraArgs) > 0 || len(a.Codex.WritableRoots) > 0 || a.Codex.NetworkAccess || others(a.Codex.Env, fallbackAddAccountKey("codex"))
	}
	return false
}

func limitsEnvOnAccount(old, built map[string]string, key string) map[string]string {
	next := maps.Clone(old)
	delete(next, key)
	if dir, ok := built[key]; ok {
		if next == nil {
			next = map[string]string{}
		}
		next[key] = dir
	}
	return next
}

func limitsNewPermission(n int, word string) string {
	if word == limitsPermissionEdit {
		return fmt.Sprintf("Step %d may only edit files.", n)
	}
	return fmt.Sprintf("Step %d gets %s permission.", n, limitsPermissionSaid[word])
}

func limitsOnAccount(have string, step limitsSetupStep, account *accounts.Entry, own string) bool {
	switch {
	case account != nil:
		return have == account.ID
	case step.Account == limitsUsualAccount:
		return have == "" || have == own
	}
	return true
}

func limitsFixedPermission(a config.Agent) string {
	args := []string{}
	if a.Claude != nil {
		args = a.Claude.ExtraArgs
	} else if a.Codex != nil {
		args = a.Codex.ExtraArgs
	}
	if a.Codex != nil {
		for _, arg := range limitsReadArgs(args, false) {
			if key, _ := arg.setting(); key == "sandbox_mode" || arg.name == "-s" {
				return "its extra_args have " + firstNonEmptyText(key, "--sandbox") + ", which decides the permission whatever is chosen here. Take it out of the configuration first"
			}
		}
	}
	for _, arg := range args {
		name, _, _ := strings.Cut(arg, "=")
		if slices.Contains([]string{"--dangerously-skip-permissions", "--permission-mode", "--dangerously-bypass-approvals-and-sandbox", "--yolo", "--full-auto"}, name) {
			return "its extra_args have " + name + ", which decides the permission whatever is chosen here. Take it out of the configuration first"
		}
	}
	return "its permission could not be set. Change it in the list itself"
}

func limitsKeepStep(old config.Candidate, built config.Agent, step limitsSetupStep, accountGiven bool, mode string) config.Candidate {
	next := old
	if accountGiven && next.Account != built.Account {
		next.Account = built.Account
		if built.Billing != "" {
			next.Billing = built.Billing
		}
	}
	switch {
	case old.BB != nil:
		bb := *old.BB
		bb.Reasoning, bb.ChildModel, bb.ChildReasoning = built.BB.Reasoning, built.BB.ChildModel, built.BB.ChildReasoning
		bb.PermissionMode, bb.ChildPermissionMode, bb.ReplaceBlockedChildren = built.BB.PermissionMode, built.BB.ChildPermissionMode, built.BB.ReplaceBlockedChildren
		if old.BB.NewThread && old.BB.NewThreadPermission() == mode && old.BB.SuccessorPermission() == built.BB.SuccessorPermission() {
			bb.PermissionMode, bb.ChildPermissionMode = old.BB.PermissionMode, old.BB.ChildPermissionMode
		}
		next.BB = &bb
	case old.Claude != nil:
		claude := *old.Claude
		claude.Effort = step.Effort
		if mode != "" && mode != limitsPermissionWord(old.Agent) {
			claude.PermissionMode = built.Claude.PermissionMode
		}
		if accountGiven {
			claude.Env = limitsEnvOnAccount(old.Claude.Env, built.Claude.Env, fallbackAddAccountKey("claude"))
		}
		next.Claude = &claude
	case old.Codex != nil:
		codex := *old.Codex
		if mode != "" && mode != limitsPermissionWord(old.Agent) {
			codex.Sandbox = built.Codex.Sandbox
		}
		if accountGiven {
			codex.Env = limitsEnvOnAccount(old.Codex.Env, built.Codex.Env, fallbackAddAccountKey("codex"))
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
	return limitsFreeGroup(step, account, taken)
}

func limitsFreeGroup(step limitsSetupStep, account *accounts.Entry, taken map[string]bool) string {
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

func (c *limitsLoopChange) switchInPlace(list []config.Candidate, added map[string]bool) {
	l := c.cfg.Loop
	if l.BB == nil {
		return
	}
	same := func(x config.Candidate) bool {
		return x.BB != nil && !x.BB.NewThread && x.BB.Thread == l.BB.Thread
	}
	hinders := func(x config.Candidate) string {
		for i, o := range append([]config.Candidate{l.PrimaryCandidate()}, list...) {
			if o.ID == x.ID || !same(o) {
				continue
			}
			name := fmt.Sprintf("step %d", c.number(i-1)+1)
			if i == 0 {
				name = "its first model"
			}
			switch {
			case x.BB.Model != "" && o.BB.Model == "":
				return name + " names no model"
			case x.BB.Reasoning != "" && o.BB.Reasoning == "":
				return name + " has no effort"
			}
		}
		return ""
	}
	for i, x := range list {
		if !same(x) || !added[x.ID] && !x.BB.SwitchInPlace {
			continue
		}
		why := hinders(x)
		bb := *x.BB
		bb.SwitchInPlace = why == ""
		if !bb.SwitchInPlace {
			bb.Lanes, bb.LanesReturn = "", ""
		}
		if why != "" && !added[x.ID] {
			c.forced = append(c.forced, fmt.Sprintf("Step %d no longer waits for the turn to end to change the model, because %s.", c.number(i)+1, why))
		}
		list[i].BB = &bb
	}
}

func (s *limitsSetup) agent(cfg *config.Config, step limitsSetupStep, kind string, account *accounts.Entry, mode, laneMode string) (config.Agent, error) {
	if kind == limitsKindHeadless {
		return s.headlessAgent(cfg, step, account, mode)
	}
	if step.Effort != "" && bbReasoningLevel(step.Effort) != nil {
		return config.Agent{}, fmt.Errorf("BB does not know the effort %s. Choose another one, or leave it out", step.Effort)
	}
	l := cfg.Loop
	cli, err := bbCLI(cfg, s.lookPath)
	if err != nil {
		return config.Agent{}, errors.New("BB's own command was not found on this device. Check that bb runs in a terminal here")
	}
	a := config.Agent{Adapter: "bb", Provider: step.Provider, BB: &config.BB{CLI: cli, Model: step.Model, Reasoning: step.Effort}}
	if kind == limitsKindSame {
		a.BB.Thread = l.BB.Thread
	} else {
		a.BB.NewThread, a.BB.PermissionMode, a.BB.ChildPermissionMode = true, mode, laneMode
		switch lanes := step.Lanes; {
		case lanes != nil && lanes.Keep:
			replace := false
			a.BB.ReplaceBlockedChildren, a.BB.ChildPermissionMode = &replace, ""
		case lanes != nil:
			a.BB.ChildModel, a.BB.ChildReasoning = lanes.Model, lanes.Effort
		}
	}
	if err := setupCheckAccount(&a, account); err != nil {
		return config.Agent{}, errors.New("that account does not fit it. Choose another account, or leave it out")
	}
	return a, nil
}

func (s *limitsSetup) headlessAgent(cfg *config.Config, step limitsSetupStep, account *accounts.Entry, word string) (config.Agent, error) {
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
			return a, errors.New("the coordinator has a spending limit for each turn, which headless Codex cannot keep. Choose a Claude Code model, or take that limit out of its configuration first")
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
			return a, errors.New("the coordinator names no project folder for it to work in. Add one to its configuration first")
		}
		if a, err = initAgent(adapter, "", "", step.Model, workdir, s.lookPath); err != nil {
			return a, fmt.Errorf("the %s command was not found on this device. Install it here, or choose another provider", studioProviderName(step.Provider))
		}
		if a.Claude != nil {
			a.Claude.Effort = step.Effort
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
			return a, errors.New("that account does not fit it. Choose another account, or leave it out")
		}
	}
	if word != "" && word != limitsPermissionWord(a) {
		mode, ok := limitsHeadlessPermission(adapter, word)
		if !ok {
			return a, fmt.Errorf("headless %s has no such permission. Choose editing files only or full", studioProviderName(step.Provider))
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
			return a, errors.New("its effort could not be written. Leave the effort out")
		}
	}
	return a, nil
}

func limitsHeadlessPermission(adapter, word string) (string, bool) {
	return config.HeadlessPermissionMode(adapter, word)
}

func limitsHeadlessPermissionOf(a config.Agent) string {
	switch {
	case a.Claude != nil:
		return a.Claude.PermissionMode
	case a.Codex != nil:
		return a.Codex.Sandbox
	case a.Antigravity != nil:
		return a.Antigravity.Mode
	}
	return ""
}

func limitsAgentWords(a config.Agent) string {
	return limitsShortWords(a.Provider, a.Model(), a.Effort())
}

func limitsModelWords(a config.Agent) string {
	return firstNonEmptyText(limitsModelName(a.Model()), a.Model(), "a model that is not recorded")
}

func (c *limitsLoopChange) views(list []config.Candidate, step func(int) int) []limitsView {
	out := []limitsView{}
	for i, x := range list {
		at := i
		if step != nil {
			at = step(i)
		}
		v := limitsViewOf(c.cfg.Loop, x, at)
		v.kept = at < len(c.steps) && c.steps[at].same
		out = append(out, v)
	}
	return out
}

func (c *limitsLoopChange) wants(at int) limitsSetupStep {
	if at < len(c.steps) {
		return c.steps[at].step
	}
	return limitsSetupStep{}
}

func (s *limitsSetup) describe(c *limitsLoopChange, list []config.Candidate, step func(int) int) {
	l, active := c.cfg.Loop, c.active
	before, after := c.views(c.candidates(), nil), c.views(list, step)
	c.Changes = append(s.differences(before, after, c.wants), c.forced...)
	for i, x := range list {
		if x.Lanes == config.LanesNewProvider {
			lines := providerLaneReview(l, x, providerLaneAccount(x, s.accountSaid(x.Account))).lines()
			lines[0] = fmt.Sprintf("Step %d. %s", step(i)+1, lines[0])
			c.Changes = append(c.Changes, lines...)
		}
	}
	own := func(format string, a ...any) { c.own = append(c.own, fmt.Sprintf(format, a...)) }
	note := func(format string, a ...any) { c.notes = append(c.notes, fmt.Sprintf(format, a...)) }
	had := "Had " + c.Before + "."
	if c.Before == limitsNoList {
		had = "Had no fallbacks."
	}
	already, next, last := false, "", -1
	for i, x := range list {
		if x.Disabled {
			continue
		}
		last = i
		if x.ID == active.ID || limitsSameRun(x.Agent, active.Agent) {
			already = true
		} else if next == "" && x.Group != active.Group {
			next = limitsAgentWords(x.Agent)
			if x.Provider != active.Provider {
				next = studioProviderName(x.Provider)
			}
		}
	}
	first := []string{had}
	switch {
	case next == "":
		first = append(first, fmt.Sprintf("Nothing in this list can take over from %s, which it runs now.", limitsModelWords(active.Agent)))
	case already:
		first = append(first, fmt.Sprintf("Already on %s, so next is %s.", limitsModelWords(active.Agent), next))
	}
	c.own = append(first, c.own...)
	switch {
	case c.ctl.Stop:
		own("It is stopped, so it will not move until someone resumes it.")
	case c.ctl.AwaitingUser:
		own("It is on hold, so it will not move until someone resumes it.")
	case c.ctl.Paused:
		own("It is paused, so it will not move until someone resumes it.")
	}
	switch moves := slices.Contains(l.Errors.FailoverOn, string(decide.ErrRateLimit)); {
	case moves:
	case c.follows:
		own("Moving at a usage limit is off for it, so it will not move.")
	default:
		own("This also turns on moving at a usage limit, which is off for it now.")
	}
	if l.BB != nil && l.BB.Model == "" && slices.ContainsFunc(list, func(x config.Candidate) bool { return limitsKind(x.Agent, l.Agent) == limitsKindSame }) {
		own("Which model it runs first is not recorded, so going back will not change the model by itself.")
	}
	saved := l
	if !c.follows {
		saved.Errors.FailoverOn = append(slices.Clone(l.Errors.FailoverOn), string(decide.ErrRateLimit))
	}
	runs := ""
	for i, x := range list {
		if limitsKind(x.Agent, l.Agent) == limitsKindHeadless {
			c.saysReach(step(i)+1, x.Agent)
		}
		if x.Disabled {
			continue
		}
		at, kind := step(i), limitsKind(x.Agent, l.Agent)
		n := at + 1
		if !limitsSameRun(x.Agent, active.Agent) && x.Provider == active.Provider && x.Account == active.Account && !limitsOtherFolder(x.Agent, active.Agent) {
			then := "the next step takes over"
			if i == last {
				then = "nothing takes over"
			}
			note("Step %d stays on the same account. Whether %s has a usage limit of its own is not known; if it is stopped too, %s.", n, limitsModelWords(x.Agent), then)
		}
		wants := c.wants(at)
		if kind == limitsKindHeadless {
			note("Step %d works in a session of its own, starting from a brief.", n)
		}
		lanes := limitsStepLanes(saved, x, kind, active.Provider, l.Limits.MaxChildSuccessors, c.st.ChildSuccessorsCreated)
		if x.Lanes != config.LanesNewProvider {
			note("Step %d: %s", n, limitsLowerFirst(lanes.Text))
		}
		if kind != limitsKindNew && wants.Lanes != nil && wants.Lanes.Model != "" {
			why := "they stay on their own model there"
			if x.BB.MovesLanes() && lanesMoveOff(saved, x) == "" || kind == limitsKindHeadless && x.Lanes == config.LanesSame && slices.Contains(saved.Errors.FailoverOn, "rate_limit") {
				why = "no new lane starts there; a lane that is moved takes the step's own model"
			}
			note("Step %d: %s is not saved for lanes, because %s.", n, limitsShortWords(x.Provider, wants.Lanes.Model, wants.Lanes.Effort), why)
		}
		if kind == limitsKindSame {
			continue
		}
		if kind == limitsKindNew {
			if name := studioProviderName(x.Provider); !slices.Contains(c.grants.conversations, name) {
				c.grants.conversations = append(c.grants.conversations, name)
			}
			c.grants.mostThreads = l.Limits.MaxNewThreads
			if x.BB.ReplacesChildren() && (x.Provider != active.Provider || x.Provider != l.Provider) {
				c.grants.mostLanes = l.Limits.MaxChildSuccessors
			}
		}
		word := limitsPermissionWord(x.Agent)
		if runs == "" {
			runs = firstNonEmptyText(s.permissionNow(c), "unknown")
		}
		old := limitsPair(before, after, i)
		known := old != nil && old.permission != ""
		raised := config.PermissionRank(word) > config.PermissionRank(runs)
		if known {
			raised = old.permission != after[i].permission && config.PermissionRank(word) > limitsSaidRank(old.permission)
		}
		c.raises = c.raises || raised
		if config.PermissionRank(word) < 1 {
			continue
		}
		switch {
		case !raised:
			c.grants.fullStays = c.grants.fullStays || word == limitsPermissionFull
		case !slices.Contains(c.grants.more, word):
			c.grants.more = append(c.grants.more, word)
		}
	}
	c.Text = strings.Join(c.own, " ")
}

func limitsSaidRank(said string) int {
	for word, text := range limitsPermissionSaid {
		if text == said {
			return config.PermissionRank(word)
		}
	}
	return -1
}

func limitsSameRun(a, b config.Agent) bool {
	return studioCanonicalProvider(a.Provider) == studioCanonicalProvider(b.Provider) && strings.EqualFold(a.Model(), b.Model()) && a.Account == b.Account && !limitsOtherFolder(a, b)
}

func limitsOtherFolder(a, b config.Agent) bool {
	folder := func(x config.Agent) (string, bool) {
		switch {
		case x.Claude != nil:
			return x.Claude.Env[fallbackAddAccountKey("claude")], true
		case x.Codex != nil:
			return x.Codex.Env[fallbackAddAccountKey("codex")], true
		}
		return "", false
	}
	one, ok := folder(a)
	two, both := folder(b)
	return ok && both && one != two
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

func (s *limitsSetup) files(c *limitsLoopChange, list []config.Candidate) error {
	cfg, l := c.cfg, c.cfg.Loop
	raw := c.raw
	var err error
	byHand := errors.New("Its configuration file is written in a way that cannot be changed here. Change it by hand.")
	moves := slices.Contains(l.Errors.FailoverOn, string(decide.ErrRateLimit))
	c.Change, c.listed = limitsChanged, len(list)
	next, file := raw, ""
	var listRaw []byte
	switch {
	case l.Fallbacks != "":
		if listRaw, err = fallbackAddReadFile(l.Fallbacks); err != nil {
			return errors.New("Its list cannot be read. Check the file, then try again.")
		}
		c.listPath = l.Fallbacks
		if limitsSameCandidates(list, cfg.FallbackSet.Candidates) {
			if moves {
				c.Change = limitsSame
			}
		} else if c.listYAML, err = limitsReplaceList(listRaw, "candidates", list, cfg.FallbackSet.Candidates, func(x config.Candidate) string { return firstNonEmptyText(c.moved[x.ID], x.ID) }); err != nil {
			return byHand
		}
		for _, x := range cfg.FallbackSet.Candidates {
			if !slices.ContainsFunc(list, func(y config.Candidate) bool { return y.ID == x.ID }) {
				c.removed = append(c.removed, x.ID)
			}
		}
	case l.FollowsStandard() && s.defaults != nil && s.follows(cfg, list):
		c.onDefault = true
		if moves && limitsSameSteps(limitsOtherThanFirst(l, list), c.candidates()) {
			c.Change = limitsSame
		}
		if !l.AllowsNewConversation() && slices.ContainsFunc(list, func(x config.Candidate) bool { return x.BB != nil && x.BB.NewThread }) {
			if next, err = limitsAllowNewConversation(raw); err != nil {
				return byHand
			}
			c.Change = limitsChanged
		}
	default:
		if file, err = s.freeFile(filepath.Dir(cfg.Path()), c.Key); err != nil {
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
	return s.seal(c, raw, listRaw, next)
}

func (s *limitsSetup) followFiles(c *limitsLoopChange, list []config.Candidate) error {
	cfg, l := c.cfg, c.cfg.Loop
	raw := c.raw
	var err error
	byHand := errors.New("Its configuration file is written in a way that cannot be changed here. Change it by hand.")
	next := raw
	c.Change, c.onDefault = limitsSame, true
	if l.RouteProfile != "" {
		return errors.New("It uses a saved order of the default list. Change that order on the Routes page.")
	}
	if !l.FollowsStandard() {
		if c.active.ID != state.Primary {
			return errors.New("It is not on its first model now. Move it back first, then give it the default list.")
		}
		edited, ok := setLoopRoutes(raw, true, "")
		if !ok {
			return byHand
		}
		next, c.Change = edited, limitsChanged
		c.own = append(c.own, "It uses the default list from now on, and changes with it.")
		if l.Fallbacks != "" {
			c.own = append(c.own, "Its own list stays on this device, unused.")
		}
		if cfg.FallbackSet != nil {
			for _, x := range cfg.FallbackSet.Candidates {
				if !slices.ContainsFunc(list, func(y config.Candidate) bool { return y.ID == x.ID }) {
					c.removed = append(c.removed, x.ID)
				}
			}
		}
		for _, x := range list {
			if left, err := findFallbackLeftovers(cfg, x.ID); err != nil {
				return errors.New("Its saved checks cannot be read. Check it with looptender doctor, then try again.")
			} else if left.any() && !slices.Contains(c.removed, x.ID) {
				c.removed = append(c.removed, x.ID)
			}
		}
	}
	if !l.AllowsNewConversation() && slices.ContainsFunc(list, func(x config.Candidate) bool { return x.BB != nil && x.BB.NewThread }) {
		if next, err = limitsAllowNewConversation(next); err != nil {
			return byHand
		}
		c.Change = limitsChanged
	}
	if !slices.Contains(l.Errors.FailoverOn, string(decide.ErrRateLimit)) {
		c.Change = limitsChanged
	}
	return s.seal(c, raw, nil, next)
}

func (s *limitsSetup) seal(c *limitsLoopChange, raw, listRaw, next []byte) error {
	classes := c.cfg.Loop.Errors.FailoverOn
	if !slices.Contains(classes, string(decide.ErrRateLimit)) && !s.req.onlyGoBack() {
		classes = append(slices.Clone(classes), string(decide.ErrRateLimit))
		if edited, ok := setInlineFailoverOn(next, classes); ok {
			next = edited
		} else if edited, err := editLoopYAML(next, false, &classes); err == nil {
			next = edited
		} else {
			return errors.New("Its configuration file is written in a way that cannot be changed here. Change it by hand.")
		}
	}
	if c.setBack != "" {
		edited, err := limitsSetGoBack(next, c.setBack)
		if err != nil {
			return errors.New("Its configuration file is written in a way that cannot be changed here. Change it by hand.")
		}
		next, c.Change = edited, limitsChanged
		c.Changes = append(c.Changes, c.GoBack.Text)
	}
	if string(next) != string(raw) {
		c.configYAML = next
	}
	c.Text = strings.Join(c.own, " ")
	if err := limitsWouldLoad(c.cfg, next, c.listYAML, c.listed); err != nil {
		return err
	}
	material, _ := json.Marshal([]any{"limits_setup/2", c.entry, c.st.Target(), raw, listRaw, c.listYAML, c.configYAML, c.listPath, c.create, c.removed})
	c.expect = fmt.Sprintf("%x", sha256.Sum256(material))
	c.says = fmt.Sprintf("%q %q %q %+v %+v", c.Before, c.After, c.Changes, c.grants, *c.GoBack)
	return nil
}

func (s *limitsSetup) follows(cfg *config.Config, list []config.Candidate) bool {
	routes, l := s.defaults, cfg.Loop
	if l.RouteProfile != "" {
		return false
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
		if x.Lanes != y.Lanes || x.Adapter != y.Adapter || x.Provider != y.Provider || !strings.EqualFold(x.Model(), y.Model()) || x.Agent.Effort() != y.Agent.Effort() || x.Account != y.Account || x.SwitchAt != y.SwitchAt || limitsHeadlessPermissionOf(x.Agent) != limitsHeadlessPermissionOf(y.Agent) || !limitsSameReach(x.Agent, y.Agent) {
			return false
		}
		if x.BB == nil {
			return true
		}
		m1, e1 := x.BB.SuccessorModel()
		m2, e2 := y.BB.SuccessorModel()
		return x.BB.NewThread == y.BB.NewThread && x.BB.NewThreadPermission() == y.BB.NewThreadPermission() && x.BB.ReplacesChildren() == y.BB.ReplacesChildren() && m1 == m2 && e1 == e2
	})
}

func (s *limitsSetup) freeFile(dir, key string) (string, error) {
	for n := 1; n < 100; n++ {
		name := "fallbacks.yaml"
		if n > 1 {
			name = fmt.Sprintf("fallbacks-%d.yaml", n)
		}
		path := filepath.Join(limitsRealPath(dir), name)
		if user := s.newFiles[path]; user != "" && user != key {
			continue
		}
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			if s.newFiles == nil {
				s.newFiles = map[string]string{}
			}
			s.newFiles[path] = key
			return name, nil
		}
	}
	return "", errors.New("Too many old lists lie beside its configuration file. Move the old fallbacks files away, then try again.")
}

func limitsReplaceList[T any](raw []byte, key string, list, before []T, id func(T) string) ([]byte, error) {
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
		at := slices.IndexFunc(before, func(old T) bool { return id(old) == id(item) })
		if at >= 0 && reflect.DeepEqual(before[at], item) {
			content = append(content, node.Content[at])
			continue
		}
		var n yaml.Node
		if err := n.Encode(item); err != nil {
			return nil, err
		}
		if at >= 0 {
			limitsKeepComments(node.Content[at], &n)
		}
		content = append(content, &n)
	}
	node.Style, node.Content = 0, content
	return limitsWriteYAML(&doc, raw)
}

func limitsKeepComments(old, next *yaml.Node) {
	next.HeadComment, next.LineComment, next.FootComment = old.HeadComment, old.LineComment, old.FootComment
	if old.Kind != yaml.MappingNode || next.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(next.Content); i += 2 {
		for j := 0; j+1 < len(old.Content); j += 2 {
			if old.Content[j].Value == next.Content[i].Value {
				limitsKeepComments(old.Content[j], next.Content[i])
				limitsKeepComments(old.Content[j+1], next.Content[i+1])
			}
		}
	}
}

func limitsWriteYAML(doc *yaml.Node, raw []byte) ([]byte, error) {
	indent := 4
	for _, line := range strings.Split(string(raw), "\n") {
		text := strings.TrimLeft(line, " ")
		if n := len(line) - len(text); n > 0 && text != "" && text[0] != '#' {
			indent = max(2, n)
			break
		}
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(indent)
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	return out.Bytes(), enc.Close()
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
	return limitsWriteYAML(&doc, raw)
}

func limitsAllowNewConversation(raw []byte) ([]byte, error) {
	return limitsSetLoopKey(raw, "routes_allow", &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle, Content: []*yaml.Node{{Kind: yaml.ScalarNode, Tag: "!!str", Value: config.EnterNewConversation}}})
}

func limitsWouldLoad(cfg *config.Config, configYAML, listYAML []byte, steps int) error {
	const file = "fallbacks-check.yaml"
	if listYAML == nil {
		if _, err := config.Parse(configYAML); err != nil {
			return errors.New("Its configuration would not be valid with this change. Check it with looptender validate, then try again.")
		}
		return nil
	}
	checked, err := limitsSetLoopKey(configYAML, "fallbacks", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: file})
	if err != nil {
		return errors.New("Its configuration cannot be changed here. Change its file by hand.")
	}
	switch loaded, problem, ran := loadWritten(cfg.Path(), checked, file, listYAML); {
	case !ran:
		return errors.New("The change could not be tried out beside its configuration file, so nothing would be saved. Check that this folder can be written, then try again.")
	case problem != "":
		return errors.New("Its configuration would not be valid with this list: " + clip(strings.ReplaceAll(problem, "\n", "; "), 300) + ". Choose other steps, or change its file by hand.")
	case loaded.FallbackSet == nil || len(loaded.FallbackSet.Candidates) != steps:
		return errors.New("One of these steps would be left out when its configuration is read, so nothing would be saved. Choose other steps, or change its file by hand.")
	}
	return nil
}
