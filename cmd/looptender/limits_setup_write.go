package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/registry"
)

const (
	limitsSaved     = "saved"
	limitsUnchanged = "unchanged"
	limitsUnknown   = "unknown"
)

type limitsReview struct {
	setup    *limitsSetup
	loops    []*limitsLoopChange
	standard *routeChangeRequest
	defaults *limitsDefaultChange
	check    []string
	print    string
	sent     string
}

type limitsDefaultChange struct {
	Change    string   `json:"change"`
	Before    string   `json:"before"`
	After     string   `json:"after"`
	Text      string   `json:"text"`
	Changes   []string `json:"changes"`
	Followers []string `json:"followers"`

	Loops []*limitsLoopChange `json:"loops"`

	notes []string
	steps []limitsPlanned
}

type limitsPreview struct {
	Lead    string               `json:"lead,omitempty"`
	Steps   []limitsReviewStep   `json:"steps"`
	Notes   []string             `json:"notes"`
	Loops   []*limitsLoopChange  `json:"loops"`
	Allows  []limitsAllow        `json:"allows"`
	Default *limitsDefaultChange `json:"default,omitempty"`
	Can     bool                 `json:"can"`
}

type limitsReviewStep struct {
	Provider     string `json:"provider"`
	ProviderName string `json:"providerName"`
	ModelName    string `json:"modelName"`
	Effort       string `json:"effort,omitempty"`
	AccountLabel string `json:"accountLabel,omitempty"`
	Off          bool   `json:"off,omitempty"`
	Starts       string `json:"starts,omitempty"`
}

type limitsResult struct {
	Key     string `json:"key,omitempty"`
	Title   string `json:"title"`
	Outcome string `json:"outcome"`
	Text    string `json:"text"`
}

func newLimitsSetup(registryDir, accountsDir, caller string, req limitsSetupRequest, now time.Time) *limitsSetup {
	return &limitsSetup{registry: registryDir, caller: caller, lookPath: exec.LookPath, now: now, req: req, catalog: routeAccountCatalog(accountsDir), threadPermission: limitsReadPermission}
}

func (s *limitsSetup) entries() ([]registry.Entry, error) {
	dir, err := registryDirectory(s.registry)
	if err != nil {
		return nil, err
	}
	f, err := registry.Load(dir)
	return f.Entries, err
}

func (s *limitsSetup) review(source string) (*limitsReview, error) {
	if err := checkLimitsRequest(s.req); err != nil {
		return nil, err
	}
	entries, err := s.entries()
	if err != nil {
		return nil, errors.New("The list of coordinators cannot be read. Check it with looptender registry list, then try again.")
	}
	r := &limitsReview{setup: s}
	var chosen []registry.Entry
	for _, key := range s.req.Loops {
		at := slices.IndexFunc(entries, func(e registry.Entry) bool { return dockKey(e.ID) == key })
		if at < 0 {
			return nil, errors.New("One of the coordinators is no longer known here. Open the list again and choose from it.")
		}
		chosen = append(chosen, entries[at])
	}
	if s.req.Change != nil || slices.ContainsFunc(s.req.Steps, func(x limitsSetupStep) bool { return x.Permission == "" }) {
		var known []*limitsLoopChange
		for _, e := range entries {
			if cfg, ok := clientConfig(e); ok && cfg.Loop.Adapter == "bb" && (slices.Contains(chosen, e) || cfg.Loop.FollowsStandard()) {
				if c, _ := s.base(e); c.active.ID != "" {
					known = append(known, c)
				}
			}
		}
		s.readPermissions(known)
	}
	if !s.req.UseDefault && !s.req.onlyGoBack() && (s.req.Default || !s.agentAsks()) {
		change, routes, err := r.planDefault(entries, chosen, source)
		switch {
		case err != nil && s.req.Default:
			return nil, err
		case err != nil:
			change = &limitsDefaultChange{Change: limitsRefused, Text: err.Error(), Changes: []string{}, Followers: []string{}, Loops: []*limitsLoopChange{}}
		}
		r.defaults = change
		if s.req.Default && change.Change != limitsRefused {
			s.defaults = routes
		} else {
			r.standard = nil
		}
	}
	for _, entry := range chosen {
		r.loops = append(r.loops, s.loop(entry))
	}
	if kept := r.withoutOwnList(); len(kept) > 0 && r.standard != nil && r.defaults.Change == limitsChanged {
		r.defaults.Change, r.defaults.Text = limitsRefused, "It would not be saved, because "+limitsNamesLine(kept)+" would get these steps too and cannot get a list of its own now. Leave it out here if it should follow the default list."
		r.standard, s.defaults, r.loops = nil, nil, nil
		for _, entry := range chosen {
			r.loops = append(r.loops, s.loop(entry))
		}
	}
	r.checkShared(entries)
	r.print = r.followersPrint()
	return r, nil
}

func (r *limitsReview) withoutOwnList() []string {
	names := []string{}
	for _, c := range r.loops {
		if c.Change == limitsRefused && c.cfg != nil && c.cfg.Loop.FollowsStandard() {
			names = append(names, limitsShortTitle(c.Title))
		}
	}
	return names
}

func (r *limitsReview) preview() limitsPreview {
	p := limitsPreview{Notes: []string{}, Steps: []limitsReviewStep{}, Loops: []*limitsLoopChange{}, Allows: []limitsAllow{}, Default: r.defaults}
	for _, other := range []bool{false, true} {
		for _, c := range r.loops {
			if c.Other == other {
				p.Loops = append(p.Loops, c)
			}
		}
	}
	var planned, granted []*limitsLoopChange
	for _, c := range r.loops {
		if c.Change != limitsRefused {
			planned = append(planned, c)
		}
		if c.Change == limitsChanged {
			p.Can = true
			granted = append(granted, c)
		}
	}
	if r.standard != nil {
		p.Notes = append(p.Notes, r.defaults.notes...)
		p.Can = p.Can || r.defaults.Change == limitsChanged
		for _, c := range r.defaults.Loops {
			if c.Change == limitsChanged {
				granted = append(granted, c)
			}
		}
	}
	var followers []*limitsLoopChange
	if r.defaults != nil {
		for _, c := range r.defaults.Loops {
			if c.Change != limitsRefused {
				followers = append(followers, c)
			}
		}
	}
	leads, noted := planned, planned
	if r.standard != nil && len(planned) == 0 {
		leads = followers
	}
	if r.standard != nil && (r.setup.req.Default || len(planned) == 0) {
		noted = slices.Concat(planned, followers)
	}
	p.Allows = limitsAllows(granted)
	for i, c := range leads {
		if i == 0 {
			p.Lead = c.After
		} else if c.After != p.Lead {
			p.Lead = ""
		}
	}
	for _, c := range noted {
		for _, note := range c.notes {
			holds := !slices.ContainsFunc(noted, func(o *limitsLoopChange) bool { return !slices.Contains(o.notes, note) })
			if holds && !slices.Contains(p.Notes, note) {
				p.Notes = append(p.Notes, note)
			}
		}
	}
	for _, c := range slices.Concat(planned, followers) {
		text := slices.Clone(c.own)
		for _, note := range c.notes {
			if !slices.Contains(p.Notes, note) {
				text = append(text, note)
			}
		}
		c.Text = strings.Join(text, " ")
	}
	s := r.setup
	switch {
	case len(planned) == 0 && r.defaults != nil && r.defaults.Change != limitsRefused && s.req.Default:
		p.Lead = r.defaults.After
		p.Steps = s.reviewed(r.defaults.steps)
	case s.req.Change == nil:
		steps, _ := s.planned(nil)
		p.Steps = s.reviewed(steps)
	case p.Lead != "" && len(planned) > 0:
		p.Steps = s.reviewed(planned[0].steps)
	}
	return p
}

func (s *limitsSetup) reviewed(steps []limitsPlanned) []limitsReviewStep {
	var list limitsSetupList
	if s.req.UseDefault {
		s.readDefault(&list, false)
	}
	for _, p := range steps {
		id := ""
		if account, err := s.account(p.step); err == nil && account != nil {
			id = account.ID
		}
		list.Steps = append(list.Steps, s.shown(p.step, id, false))
	}
	out := []limitsReviewStep{}
	for _, x := range list.Steps {
		row := limitsReviewStep{Provider: x.Provider, ProviderName: x.ProviderName, ModelName: firstNonEmptyText(x.ModelName, x.Model), Effort: x.Effort, AccountLabel: x.AccountLabel, Off: x.Off}
		if slices.ContainsFunc(list.Steps, func(o limitsShownStep) bool {
			return o.Kind != x.Kind && o.Provider == x.Provider && strings.EqualFold(o.Model, x.Model) && o.AccountLabel == x.AccountLabel
		}) {
			row.Starts = limitsKindStarts[x.Kind]
		}
		if !slices.Contains(out, row) {
			out = append(out, row)
		}
	}
	return out
}

func limitsNamesLine(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func limitsAllows(changes []*limitsLoopChange) []limitsAllow {
	out := []limitsAllow{}
	var providers, stays []string
	more := map[string][]string{}
	least, most := 0, 0
	leastLanes, mostLanes := 0, 0
	for _, c := range changes {
		for _, name := range c.grants.conversations {
			if !slices.Contains(providers, name) {
				providers = append(providers, name)
			}
		}
		if n := c.grants.mostThreads; len(c.grants.conversations) > 0 {
			if least == 0 || n < least {
				least = n
			}
			most = max(most, n)
		}
		if n := c.grants.mostLanes; n > 0 {
			if leastLanes == 0 || n < leastLanes {
				leastLanes = n
			}
			mostLanes = max(mostLanes, n)
		}
		name := limitsShortTitle(c.Title)
		if c.grants.fullStays && !slices.Contains(c.grants.more, limitsPermissionFull) {
			stays = append(stays, name)
		}
		for _, word := range c.grants.more {
			more[word] = append(more[word], name)
		}
	}
	if len(providers) > 0 {
		text := "At most " + limitsBetween(least, most) + " per coordinator, an hour apart."
		if mostLanes > 0 {
			text += fmt.Sprintf(" New lanes come on top: at most %d for each move and %s per coordinator in all, not spaced.", config.ChildSuccessorsPerRun, limitsBetween(leastLanes, mostLanes))
		}
		out = append(out, limitsAllow{Code: "new_conversation", Title: "Starts new conversations on " + limitsNamesLine(providers) + ".", Text: text})
	}
	const full = "any file, any command, without asking."
	if len(stays) > 0 {
		out = append(out, limitsAllow{Code: "full_permission", Title: "Full permission for " + limitsNamesLine(stays) + ":", Text: full})
	}
	if names := more[limitsPermissionFull]; len(names) > 0 {
		out = append(out, limitsAllow{Code: "full_permission", Title: "Full permission, more than now, for " + limitsNamesLine(names) + ":", Text: full})
	}
	if names := more[limitsPermissionAuto]; len(names) > 0 {
		out = append(out, limitsAllow{Code: "auto_permission", Title: "Auto permission, more than now, for " + limitsNamesLine(names) + ":", Text: "commands run without asking unless a safety check stops them."})
	}
	return out
}

func limitsBetween(least, most int) string {
	if least == most {
		return fmt.Sprintf("%d", most)
	}
	return fmt.Sprintf("%d to %d", least, most)
}

func limitsShortTitle(title string) string { return strings.TrimSuffix(title, " · Coordinator") }

func (r *limitsReview) planDefault(entries, chosen []registry.Entry, source string) (*limitsDefaultChange, *config.Routes, error) {
	s := r.setup
	if slices.ContainsFunc(s.req.asked(), func(x limitsSetupStep) bool { return x.NativeLanes != "" }) {
		return nil, nil, errors.New("Choose each coordinator separately for a lane provider rule.")
	}
	if s.agentAsks() {
		return nil, nil, errors.New("Only a person can change the default list, in Studio or a terminal.")
	}
	if at := slices.IndexFunc(s.req.asked(), limitsSetupStep.picksReach); at >= 0 {
		return nil, nil, errors.New(limitsDefaultNoReach(at + 1))
	}
	path, err := config.StandardRoutesPath()
	if err != nil {
		return nil, nil, errors.New("The default list cannot be used here. Check it with looptender routes check.")
	}
	current, err := config.LoadRoutes(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, nil, errors.New("The default list cannot be read. Check it with looptender routes check.")
	}
	if current == nil {
		current = &config.Routes{Version: 1}
	}
	if text := limitsDefaultFixed(current); text != "" {
		return nil, nil, errors.New(text)
	}
	planned, err := s.defaultPlanned(current)
	if err != nil {
		return nil, nil, err
	}
	out := &limitsDefaultChange{Change: limitsChanged, Changes: []string{}, Followers: []string{}, Loops: []*limitsLoopChange{}, steps: planned}
	var reached, followers []*limitsLoopChange
	for _, e := range entries {
		c, ok := s.base(e)
		picked := slices.Contains(chosen, e)
		if c.cfg == nil || !c.cfg.Loop.FollowsStandard() && !picked || !slices.Contains([]string{"bb", "claude", "codex"}, c.cfg.Loop.Adapter) {
			continue
		}
		if archived, _ := loopArchive(c.cfg.Loop.StateDir, c.ctl); !ok && (archived != nil || c.ctl.SupersededBy != "") {
			continue
		}
		if ok {
			reached = append(reached, c)
		}
		if !picked {
			c.follows = true
			followers = append(followers, c)
		}
	}
	if unread := limitsUnread(entries); len(unread) > 0 {
		out.notes = append(out.notes, limitsNamesLine(unread)+" could not be read and may follow the default list, so this may change it too.")
	}
	routes, steps, err := s.defaultRoutes(path, current, reached, out)
	if err != nil {
		return nil, nil, err
	}
	var before, after []limitsView
	for i, rt := range current.Routes {
		before = append(before, limitsRouteView(rt, i))
	}
	for _, rt := range routes {
		view := limitsRouteView(rt, steps[rt.ID])
		view.kept = planned[steps[rt.ID]].same
		after = append(after, view)
	}
	out.Before, out.After = s.lines(before, after)
	out.Changes = s.differences(before, after, func(i int) limitsSetupStep { return planned[i].step })
	next := &config.Routes{Version: 1, Redundancy: current.Redundancy, Probe: current.Probe, Routes: routes, Profiles: current.Profiles}
	blocked := ""
	names := []string{}
	for _, c := range followers {
		out.Followers, out.Loops = append(out.Followers, c.Title), append(out.Loops, c)
		names = append(names, limitsShortTitle(c.Title))
		if c.Text != "" {
			continue
		}
		fb, skipped := next.Resolve(c.cfg.Loop)
		if fb == nil {
			fb = &config.Fallbacks{}
		}
		c.steps = planned
		if err := c.planGoBack(""); err != nil {
			return nil, nil, err
		}
		c.Before, c.After = s.lines(c.views(c.candidates(), nil), c.views(fb.Candidates, func(i int) int { return steps[fb.Candidates[i].ID] }))
		if text := c.leavesOut(fb.Candidates); text != "" {
			c.refuse(text)
			blocked = firstNonEmptyText(blocked, limitsShortTitle(c.Title)+" follows this list. "+text)
			continue
		}
		c.Change = limitsChanged
		if limitsSameCandidates(fb.Candidates, c.candidates()) {
			c.Change = limitsSame
		}
		c.own = append(c.own, limitsNotUsed(c.cfg.Loop, planned, routes, fb.Candidates, skipped, steps)...)
		s.describe(c, fb.Candidates, func(i int) int { return steps[fb.Candidates[i].ID] })
	}
	if blocked != "" {
		out.Change, out.Text = limitsRefused, blocked
		return out, nil, nil
	}
	req := routeChangeRequest{op: "steps", routes: routes, source: source, registry: s.registry, now: s.now}
	done, _ := panelRouteChange(req, false)
	verb := map[bool]string{true: "follows", false: "follow"}[len(names) == 1]
	switch {
	case done.Outcome == "unchanged":
		out.Change, out.Text = limitsSame, "The default list already has these steps."
	case done.Outcome != "preview":
		if done.Refusal != nil && done.Refusal.Code == "in_profile" {
			return nil, nil, errors.New(done.Refusal.Text)
		}
		if done.Refusal != nil && done.Refusal.Code == "model_policy" {
			return nil, nil, errors.New("A coordinator on the default list allows only certain models, and a step is outside them. Choose a model it allows, or give it a list of its own first.")
		}
		return nil, nil, errors.New("The default list cannot be changed here. Check it with looptender routes check.")
	case len(names) == 0 && len(chosen) == 0:
		out.Text = "New coordinators that use the default list get these steps."
	case len(chosen) == 0:
		out.Text = limitsNamesLine(names) + " " + verb + " this list."
	case len(names) == 0:
		out.Text = "Changes the default list."
	default:
		out.Text = "Changes the default list, which " + limitsNamesLine(names) + " also " + verb + "."
	}
	if done.Outcome == "preview" {
		req.expect = done.Expect
		r.standard = &req
	}
	return out, next, nil
}

func (c *limitsLoopChange) candidates() []config.Candidate {
	if c.cfg.FallbackSet == nil {
		return nil
	}
	return c.cfg.FallbackSet.Candidates
}

func limitsDefaultFixed(routes *config.Routes) string {
	for _, rt := range routes.Routes {
		if billing.Of(rt.Billing) == billing.Metered {
			return "The default list has a step that is paid by use, which can only be changed with looptender routes."
		}
	}
	return ""
}

func (s *limitsSetup) defaultFor(c *limitsLoopChange) (*config.Fallbacks, error) {
	path, err := config.StandardRoutesPath()
	if err != nil {
		return nil, errors.New("The default list cannot be used here. Check it with looptender routes check.")
	}
	routes, err := config.LoadRoutes(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("There is no default list yet. Save one first.")
	}
	if err != nil {
		return nil, errors.New("The default list cannot be read. Check it with looptender routes check.")
	}
	l := c.cfg.Loop
	l.Fallbacks, l.Routes, l.RouteProfile = "", config.RoutesStandard, ""
	if !l.AllowsNewConversation() {
		l.RoutesAllow = []string{config.EnterNewConversation}
	}
	fb, skipped := routes.Resolve(l)
	if fb == nil {
		return nil, errors.New("No step of the default list fits it, so it would have no fallbacks. Give it a list of its own.")
	}
	planned, steps := []limitsPlanned{}, map[string]int{}
	for i, step := range s.shownRoutes(routes, false) {
		account := routes.Routes[i].Account
		at := slices.IndexFunc(planned, func(p limitsPlanned) bool {
			return p.step.Provider == step.Provider && strings.EqualFold(p.step.Model, step.Model) && p.from == account
		})
		if at < 0 {
			at = len(planned)
			planned = append(planned, limitsPlanned{step: step.limitsSetupStep, from: account})
		}
		steps[routes.Routes[i].ID] = at
	}
	for _, x := range fb.Candidates {
		c.numbers = append(c.numbers, steps[x.ID])
	}
	c.own = append(c.own, limitsNotUsed(l, planned, routes.Routes, fb.Candidates, skipped, steps)...)
	return fb, nil
}

func (s *limitsSetup) defaultRoutes(path string, current *config.Routes, loops []*limitsLoopChange, change *limitsDefaultChange) ([]config.Route, map[string]int, error) {
	past, _, err := routeHistoryIDs(filepath.Dir(path))
	if err != nil {
		return nil, nil, errors.New("The default list's own history cannot be read, so it is not changed. Check it with looptender routes check.")
	}
	groups := map[string]bool{}
	for _, rt := range current.Routes {
		groups[rt.Group] = true
	}
	for _, c := range loops {
		groups[c.cfg.Loop.Group] = true
	}
	var out []config.Route
	used, steps, shared := map[string]bool{}, map[string]int{}, map[string]string{}
	for _, p := range change.steps {
		used[p.from] = p.from != ""
	}
	for i, p := range change.steps {
		step := p.step
		if at := slices.IndexFunc(current.Routes, func(old config.Route) bool { return p.same && old.ID == p.from }); at >= 0 {
			used[p.from], steps[p.from] = true, i
			out = append(out, current.Routes[at])
			continue
		}
		account, err := s.account(step)
		if err != nil {
			return nil, nil, fmt.Errorf("Step %d, %s: %w.", i+1, step.words(), err)
		}
		kinds := []string{}
		for _, c := range loops {
			if kind, err := s.kind(c.cfg.Loop, step); err == nil && !slices.Contains(kinds, kind) {
				kinds = append(kinds, kind)
			}
		}
		if step.Kind != "" {
			kinds = []string{step.Kind}
		}
		if len(kinds) == 0 {
			kinds = []string{s.defaultKind(step, change.steps[0].step.Provider)}
		}
		if slices.Contains(kinds, limitsKindSame) && slices.Contains(kinds, limitsKindNew) {
			return nil, nil, fmt.Errorf("Step %d would carry on the same conversation for some coordinators and start a new one for others, which one default list cannot say. Set these steps on each coordinator.", i+1)
		}
		slices.Sort(kinds)
		model := strings.ToLower(step.Provider + "\x00" + step.Model + "\x00" + step.Account)
		for _, kind := range kinds {
			rt := config.Route{Provider: step.Provider, Model: step.Model, Effort: step.Effort, Enter: kind, Disabled: step.Off}
			if account != nil {
				rt.Account = account.ID
				if kind == limitsKindHeadless {
					rt.AccountDir = setupAccountDir(account, "")
				}
			}
			at := slices.IndexFunc(current.Routes, func(old config.Route) bool {
				if p.from != "" {
					return old.ID == p.from
				}
				return !used[old.ID] && old.Enter == rt.Enter && old.Provider == rt.Provider && strings.EqualFold(old.Model, rt.Model) && limitsOnAccount(old.Account, step, account, "")
			})
			moved := -1
			if at < 0 && step.Account != "" {
				moved = s.routeOnAnotherAccount(current, change.steps, i, kind, used)
			}
			if moved >= 0 {
				rt.Probe, rt.SwitchAt = config.RouteProbe{Model: current.Routes[moved].Probe.Model}, current.Routes[moved].SwitchAt
				rt.Lanes, rt.LanesReturn = current.Routes[moved].Lanes, current.Routes[moved].LanesReturn
			}
			if at >= 0 {
				old := current.Routes[at]
				rt.ID, rt.Group, rt.Billing, rt.Probe, rt.SwitchAt, rt.Lanes, rt.LanesReturn = old.ID, old.Group, old.Billing, old.Probe, old.SwitchAt, old.Lanes, old.LanesReturn
				if step.Account == "" {
					rt.Account, rt.AccountDir = old.Account, old.AccountDir
				}
			} else {
				base := fallbackAddSlug(firstNonEmptyText(limitsModelName(step.Model), step.Model) + "-" + map[string]string{limitsKindSame: "same", limitsKindNew: "new", limitsKindHeadless: "headless"}[kind])
				if rt.ID, err = s.freeRouteID(base, current, used, past); err != nil {
					return nil, nil, err
				}
				if moved >= 0 && !s.madeLabel(current.Routes[moved].Group, step) {
					shared[model] = current.Routes[moved].Group
				}
				if rt.Group = shared[model]; rt.Group == "" {
					rt.Group = limitsFreeGroup(step, account, groups)
				}
			}
			groups[rt.Group], shared[model] = true, rt.Group
			if step.SwitchAt != nil {
				rt.SwitchAt = *step.SwitchAt
			}
			switch lanes := step.Lanes; {
			case kind != limitsKindNew || lanes == nil:
			case lanes.Keep:
				return nil, nil, fmt.Errorf("Step %d: the default list cannot say that lanes keep their own model there. Set it on each coordinator.", i+1)
			default:
				rt.ChildModel, rt.ChildReasoning = lanes.Model, lanes.Effort
			}
			switch kind {
			case limitsKindNew:
				had := max(at, moved)
				if at >= 0 && step.Permission == "" {
					rt.PermissionMode = s.defaultKeeps(i, step, loops, change, current.Routes[at])
				} else if rt.PermissionMode, err = s.defaultPermission(i, step, loops, change, limitsRoutesHad(current, had), had >= 0); err != nil {
					return nil, nil, err
				}
			case limitsKindHeadless:
				adapter, _ := bbProbeKind(step.Provider)
				if slices.ContainsFunc(loops, func(c *limitsLoopChange) bool { return c.cfg.Loop.BB == nil && c.cfg.Loop.Adapter != adapter }) {
					change.notes = append(change.notes, fmt.Sprintf("Step %d: the default list cannot hold a permission for another program, so a headless coordinator needs a list of its own for it.", i+1))
				}
			}
			if moved >= 0 {
				used[current.Routes[moved].ID] = true
			}
			used[rt.ID], steps[rt.ID] = true, i
			out = append(out, rt)
		}
	}
	return out, steps, nil
}

func (s *limitsSetup) routeOnAnotherAccount(current *config.Routes, planned []limitsPlanned, i int, kind string, used map[string]bool) int {
	step, free := planned[i].step, []int{}
	for at, old := range current.Routes {
		if used[old.ID] || old.Enter != kind || old.Provider != step.Provider || !strings.EqualFold(old.Model, step.Model) || s.stepClaimed(planned, i, old.Account, "", func(o limitsSetupStep) bool { return o.Kind == "" || o.Kind == kind }) {
			continue
		}
		free = append(free, at)
	}
	if len(free) == 1 {
		return free[0]
	}
	return -1
}

func limitsRoutesHad(current *config.Routes, at int) string {
	had := ""
	for i, rt := range current.Routes {
		if rt.Enter == config.EnterNewConversation && (at < 0 || i == at) {
			word := firstNonEmptyText(rt.PermissionMode, config.DefaultNewThreadPermission)
			had = limitsLower(firstNonEmptyText(had, word), word)
		}
	}
	return had
}

func (s *limitsSetup) defaultKeeps(i int, step limitsSetupStep, loops []*limitsLoopChange, change *limitsDefaultChange, old config.Route) string {
	word, less := firstNonEmptyText(old.PermissionMode, config.DefaultNewThreadPermission), []*limitsLoopChange{}
	for _, c := range loops {
		if kind, err := s.kind(c.cfg.Loop, step); err != nil || kind != limitsKindNew {
			continue
		}
		if now := s.permissionNow(c); config.PermissionRank(now) > config.PermissionRank(word) {
			less = append(less, c)
		}
	}
	s.saysDefaultLess(i+1, word, less, change)
	return old.PermissionMode
}

func (s *limitsSetup) saysDefaultLess(n int, word string, less []*limitsLoopChange, change *limitsDefaultChange) {
	said := false
	for _, c := range less {
		if c.follows {
			said = true
			c.own = append(c.own, fmt.Sprintf("Step %d gets %s, as the default list had. The coordinator has %s now.", n, limitsPermissionSaid[word], limitsPermissionSaid[s.permissionNow(c)]))
		}
	}
	if len(less) > 0 && !said {
		change.notes = append(change.notes, fmt.Sprintf("On the default list, step %d gets %s, as it had.", n, limitsPermissionSaid[word]))
	}
}

func (s *limitsSetup) defaultPermission(i int, step limitsSetupStep, loops []*limitsLoopChange, change *limitsDefaultChange, had string, saved bool) (string, error) {
	onlyFiles := fmt.Sprintf("Step %d: lanes on the default list may only edit files there.", i+1)
	if step.Permission != "" {
		if config.PermissionRank(step.Permission) > 0 {
			change.notes = append(change.notes, onlyFiles)
		}
		return step.Permission, nil
	}
	word, name, less := "", "", []*limitsLoopChange{}
	for _, c := range loops {
		if kind, err := s.kind(c.cfg.Loop, step); err != nil || kind != limitsKindNew {
			continue
		}
		now := s.permissionNow(c)
		switch {
		case now == "":
			return "", fmt.Errorf("Step %d: the permission %s has now could not be read, so choose one for this step.", i+1, limitsShortTitle(c.Title))
		case word != "" && word != limitsLower(now, had):
			return "", fmt.Errorf("Step %d: %s and %s have different permissions now, and the default list holds one. Choose one for this step.", i+1, name, limitsShortTitle(c.Title))
		}
		word, name = limitsLower(now, had), limitsShortTitle(c.Title)
		if word != now {
			less = append(less, c)
		}
	}
	s.saysDefaultLess(i+1, word, less, change)
	if word == "" && saved && config.PermissionRank(had) > 0 {
		word = had
	}
	if word == "" {
		change.notes = append(change.notes, fmt.Sprintf("On the default list, step %d may only edit files, until you choose another permission for it.", i+1))
		return limitsPermissionEdit, nil
	}
	if config.PermissionRank(word) > 0 {
		change.notes = append(change.notes, onlyFiles)
	}
	return word, nil
}

func (s *limitsSetup) freeRouteID(base string, current *config.Routes, used, past map[string]bool) (string, error) {
	for n := 1; n < 100; n++ {
		id := base
		if n > 1 {
			id = fmt.Sprintf("%s-%d", base, n)
		}
		if _, taken := current.Find(id); taken || used[id] || past[id] {
			continue
		}
		ref := idInLoopRecords(routeChangeRequest{id: id, registry: s.registry}, &routeChangeOut{})
		switch {
		case ref == nil:
			return id, nil
		case ref.Code != "id_in_loop_records":
			return "", errors.New("The records of a coordinator on the default list cannot be read, so the list is not changed. Check them with looptender doctor, then try again.")
		}
	}
	return "", errors.New("No free name is left for a step of the default list. Add this step with looptender routes add, which takes a name.")
}

func (s *limitsSetup) defaultKind(step limitsSetupStep, first string) string {
	if step.Kind != "" {
		return step.Kind
	}
	if _, err := s.lookPath("bb"); err != nil {
		return limitsKindHeadless
	}
	if step.Provider == first {
		return limitsKindSame
	}
	return limitsKindNew
}

func (r *limitsReview) current(source string) bool {
	again, err := newLimitsSetupAgain(r.setup).review(source)
	if err != nil || len(again.loops) != len(r.loops) || r.standard == nil && r.setup.req.Default && again.defaults.Change != r.defaults.Change || (again.standard == nil) != (r.standard == nil) || again.print != r.print || r.standard != nil && again.standard.expect != r.standard.expect {
		return false
	}
	for i, c := range r.loops {
		if !c.stillReviewed(again.loops[i], false) {
			return false
		}
	}
	return true
}

func newLimitsSetupAgain(s *limitsSetup) *limitsSetup {
	next := *s
	next.defaults, next.permissions, next.newFiles = nil, nil, nil
	return &next
}

func limitsWrite(c *limitsLoopChange) (string, string) {
	if c.create {
		f, err := os.OpenFile(c.listPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return "Its new list could not be created. Nothing was saved for it.", limitsRefused
		}
		_, err = f.Write(c.listYAML)
		if err == nil {
			err = f.Sync()
		}
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err == nil {
			err = fallbackAddReplace(c.cfg.Path(), c.configYAML)
		}
		if err == nil {
			return "", limitsSaved
		}
		if os.Remove(c.listPath) != nil {
			return "It could not be saved, and an unused list was left beside its configuration file.", limitsUnknown
		}
		return "It could not be written. Nothing was saved for it.", limitsRefused
	}
	if c.listYAML != nil {
		if err := fallbackAddReplace(c.listPath, c.listYAML); err != nil {
			return "It could not be written. Nothing was saved for it.", limitsRefused
		}
	}
	if c.configYAML != nil {
		if err := fallbackAddReplace(c.cfg.Path(), c.configYAML); err != nil {
			if c.listYAML == nil {
				return "It could not be written. Nothing was saved for it.", limitsRefused
			}
			return "Its steps were saved, but its other settings, such as moving at a usage limit or going back, could not be. Look at it before trying again.", limitsUnknown
		}
	}
	return "", limitsSaved
}

func limitsResultSummary(results []limitsResult) string {
	count := map[string]int{}
	for _, r := range results {
		count[r.Outcome]++
	}
	parts := []string{}
	for _, x := range []struct{ outcome, word string }{{limitsSaved, "saved"}, {limitsUnchanged, "already like this"}, {limitsRefused, "not saved"}, {limitsUnknown, "to look at"}} {
		if count[x.outcome] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", count[x.outcome], x.word))
		}
	}
	return strings.Join(parts, ", ") + "."
}
