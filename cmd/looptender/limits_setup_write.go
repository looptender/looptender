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
	"github.com/looptender/looptender/internal/lock"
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
}

type limitsDefaultChange struct {
	Change    string   `json:"change"`
	Text      string   `json:"text"`
	Followers []string `json:"followers"`

	Loops []*limitsLoopChange `json:"loops"`

	notes []string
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
		return nil, errors.New("The list of coordinators cannot be read.")
	}
	r := &limitsReview{setup: s}
	var chosen []registry.Entry
	for _, key := range s.req.Loops {
		at := slices.IndexFunc(entries, func(e registry.Entry) bool { return dockKey(e.ID) == key })
		if at < 0 {
			return nil, errors.New("One of the coordinators is no longer known here.")
		}
		chosen = append(chosen, entries[at])
	}
	if len(s.req.Steps) > 0 && slices.ContainsFunc(s.req.Steps, func(x limitsSetupStep) bool { return x.Permission == "" }) {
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
	if !s.req.UseDefault && (s.req.Default || !s.agentAsks()) {
		change, routes, err := r.planDefault(entries, chosen, source)
		switch {
		case err != nil && s.req.Default:
			return nil, err
		case err != nil:
			change = &limitsDefaultChange{Change: limitsRefused, Text: err.Error(), Followers: []string{}, Loops: []*limitsLoopChange{}}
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
	return r, nil
}

func (r *limitsReview) preview() limitsPreview {
	p := limitsPreview{Notes: []string{}, Steps: r.setup.reviewed(), Loops: []*limitsLoopChange{}, Allows: []limitsAllow{}, Default: r.defaults}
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
	noted := planned
	if len(noted) == 0 && r.standard != nil {
		for _, c := range r.defaults.Loops {
			if c.Change != limitsRefused {
				noted = append(noted, c)
			}
		}
	}
	p.Allows = limitsAllows(granted)
	shared := func(note string) bool {
		return !slices.ContainsFunc(noted, func(c *limitsLoopChange) bool { return !slices.Contains(c.notes, note) })
	}
	for i, c := range noted {
		if i == 0 {
			p.Lead = c.After
		} else if c.After != p.Lead {
			p.Lead = ""
		}
		text := slices.Clone(c.own)
		for _, note := range c.notes {
			switch {
			case !shared(note):
				text = append(text, note)
			case !slices.Contains(p.Notes, note):
				p.Notes = append(p.Notes, note)
			}
		}
		c.Text = strings.Join(text, " ")
	}
	if len(planned) == 0 && r.standard != nil {
		var words []string
		for _, step := range r.setup.req.Steps {
			words = append(words, step.words())
		}
		p.Lead = strings.Join(words, ", then ")
	}
	return p
}

func (s *limitsSetup) reviewed() []limitsReviewStep {
	var list limitsSetupList
	if s.req.UseDefault {
		s.readDefault(&list, false)
	}
	for _, step := range s.req.Steps {
		id := ""
		if account, err := s.account(step); err == nil && account != nil {
			id = account.ID
		}
		list.Steps = append(list.Steps, s.shown(step, id, false))
	}
	out := []limitsReviewStep{}
	for _, x := range list.Steps {
		out = append(out, limitsReviewStep{Provider: x.Provider, ProviderName: x.ProviderName, ModelName: firstNonEmptyText(x.ModelName, x.Model), Effort: x.Effort, AccountLabel: x.AccountLabel, Off: x.Off})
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
		name := limitsShortTitle(c.Title)
		if c.grants.fullStays && !slices.Contains(c.grants.more, limitsPermissionFull) {
			stays = append(stays, name)
		}
		for _, word := range c.grants.more {
			more[word] = append(more[word], name)
		}
	}
	if len(providers) > 0 {
		atMost := fmt.Sprintf("%d", most)
		if least != most {
			atMost = fmt.Sprintf("%d to %d", least, most)
		}
		out = append(out, limitsAllow{Code: "new_conversation", Title: "Starts new conversations on " + limitsNamesLine(providers) + ".", Text: "At most " + atMost + " per coordinator, an hour apart."})
	}
	const full = "any file, any command, without asking."
	if len(stays) > 0 {
		out = append(out, limitsAllow{Code: "full_permission", Title: "Full permission stays for " + limitsNamesLine(stays) + ":", Text: full})
	}
	if names := more[limitsPermissionFull]; len(names) > 0 {
		out = append(out, limitsAllow{Code: "full_permission", Title: "Full permission, more than now, for " + limitsNamesLine(names) + ":", Text: full})
	}
	if names := more[limitsPermissionAuto]; len(names) > 0 {
		out = append(out, limitsAllow{Code: "auto_permission", Title: "Auto permission, more than now, for " + limitsNamesLine(names) + ":", Text: "commands run without asking unless a safety check stops them."})
	}
	return out
}

func limitsShortTitle(title string) string { return strings.TrimSuffix(title, " · Coordinator") }

func (r *limitsReview) planDefault(entries, chosen []registry.Entry, source string) (*limitsDefaultChange, *config.Routes, error) {
	s := r.setup
	if s.agentAsks() {
		return nil, nil, errors.New("Only a person can change the default list.")
	}
	path, err := config.StandardRoutesPath()
	if err != nil {
		return nil, nil, errors.New("The default list cannot be used here.")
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
	out := &limitsDefaultChange{Change: limitsChanged, Followers: []string{}, Loops: []*limitsLoopChange{}}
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
	routes, steps, err := s.defaultRoutes(path, current, reached, out)
	if err != nil {
		return nil, nil, err
	}
	next := &config.Routes{Version: 1, Redundancy: current.Redundancy, Probe: current.Probe, Routes: routes, Profiles: current.Profiles}
	blocked := ""
	names := []string{}
	for _, c := range followers {
		out.Followers, out.Loops = append(out.Followers, c.Title), append(out.Loops, c)
		names = append(names, limitsShortTitle(c.Title))
		if c.Text != "" {
			continue
		}
		fb, _ := next.Resolve(c.cfg.Loop)
		if fb == nil {
			fb = &config.Fallbacks{}
		}
		c.After = limitsListLine(fb)
		if text := c.leavesOut(fb.Candidates); text != "" {
			c.refuse(text)
			blocked = firstNonEmptyText(blocked, limitsShortTitle(c.Title)+" follows this list. "+text)
			continue
		}
		c.Change = limitsChanged
		if limitsSameCandidates(fb.Candidates, c.candidates()) {
			c.Change = limitsSame
		}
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
			return nil, nil, errors.New("A coordinator on the default list allows only certain models, and a step is outside them.")
		}
		return nil, nil, errors.New("The default list cannot be changed here.")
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
		return nil, errors.New("The default list cannot be used here.")
	}
	routes, err := config.LoadRoutes(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("There is no default list yet.")
	}
	if err != nil {
		return nil, errors.New("The default list cannot be read. Check it with looptender routes check.")
	}
	l := c.cfg.Loop
	l.Fallbacks, l.Routes, l.RouteProfile = "", config.RoutesStandard, ""
	if !l.AllowsNewConversation() {
		l.RoutesAllow = []string{config.EnterNewConversation}
	}
	fb, _ := routes.Resolve(l)
	if fb == nil {
		return nil, errors.New("No step of the default list fits it, so it would have no fallbacks.")
	}
	return fb, nil
}

func (s *limitsSetup) defaultRoutes(path string, current *config.Routes, loops []*limitsLoopChange, change *limitsDefaultChange) ([]config.Route, map[string]int, error) {
	past, _, err := routeHistoryIDs(filepath.Dir(path))
	if err != nil {
		return nil, nil, errors.New("The default list's own history cannot be read, so it is not changed.")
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
	for i, step := range s.req.Steps {
		account, err := s.account(step)
		if err != nil {
			return nil, nil, fmt.Errorf("Step %d, %s: %w.", i+1, step.words(), err)
		}
		if l := step.Lanes; l != nil && l.Permission != "" {
			return nil, nil, fmt.Errorf("Step %d: the default list cannot hold a permission for lanes. Set it on each coordinator.", i+1)
		}
		kinds := []string{}
		for _, c := range loops {
			if kind, err := s.kind(c.cfg.Loop, step); err == nil && !slices.Contains(kinds, kind) {
				kinds = append(kinds, kind)
			}
		}
		if len(kinds) == 0 {
			kinds = []string{s.defaultKind(step)}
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
				return !used[old.ID] && old.Enter == rt.Enter && old.Provider == rt.Provider && strings.EqualFold(old.Model, rt.Model) && (account == nil || old.Account == rt.Account)
			})
			if at >= 0 {
				old := current.Routes[at]
				rt.ID, rt.Group, rt.Billing, rt.Probe, rt.SwitchAt = old.ID, old.Group, old.Billing, old.Probe, old.SwitchAt
				if account == nil {
					rt.Account, rt.AccountDir = old.Account, old.AccountDir
				}
			} else {
				base := fallbackAddSlug(firstNonEmptyText(limitsModelName(step.Model), step.Model) + "-" + map[string]string{limitsKindSame: "same", limitsKindNew: "new", limitsKindHeadless: "headless"}[kind])
				if rt.ID, err = s.freeRouteID(base, current, used, past); err != nil {
					return nil, nil, err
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
				if rt.PermissionMode, err = s.defaultPermission(i, step, loops, change); err != nil {
					return nil, nil, err
				}
			case limitsKindHeadless:
				adapter, _ := bbProbeKind(step.Provider)
				if slices.ContainsFunc(loops, func(c *limitsLoopChange) bool { return c.cfg.Loop.BB == nil && c.cfg.Loop.Adapter != adapter }) {
					change.notes = append(change.notes, fmt.Sprintf("Step %d: the default list cannot hold a permission for another program, so a headless coordinator needs a list of its own for it.", i+1))
				}
			}
			used[rt.ID], steps[rt.ID] = true, i
			out = append(out, rt)
		}
	}
	return out, steps, nil
}

func (s *limitsSetup) defaultPermission(i int, step limitsSetupStep, loops []*limitsLoopChange, change *limitsDefaultChange) (string, error) {
	if step.Permission != "" {
		return step.Permission, nil
	}
	word, name := "", ""
	for _, c := range loops {
		if kind, err := s.kind(c.cfg.Loop, step); err != nil || kind != limitsKindNew {
			continue
		}
		now := s.permissionNow(c)
		switch {
		case now == "":
			return "", fmt.Errorf("Step %d: the permission %s has now could not be read, so choose one for this step.", i+1, limitsShortTitle(c.Title))
		case word != "" && word != now:
			return "", fmt.Errorf("Step %d: %s and %s have different permissions now, and the default list holds one. Choose one for this step.", i+1, name, limitsShortTitle(c.Title))
		}
		word, name = now, limitsShortTitle(c.Title)
	}
	if word == "" {
		change.notes = append(change.notes, fmt.Sprintf("Step %d may only edit files, until you choose another permission for it.", i+1))
		return limitsPermissionEdit, nil
	}
	if config.PermissionRank(word) > 0 {
		change.notes = append(change.notes, fmt.Sprintf("Step %d: lanes on the default list may only edit files there.", i+1))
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
			return "", errors.New("The records of a coordinator on the default list cannot be read, so the list is not changed.")
		}
	}
	return "", errors.New("No free name is left for a step of the default list.")
}

func (s *limitsSetup) defaultKind(step limitsSetupStep) string {
	if step.Kind != "" {
		return step.Kind
	}
	if _, err := s.lookPath("bb"); err != nil {
		return limitsKindHeadless
	}
	if step.Provider == s.req.Steps[0].Provider {
		return limitsKindSame
	}
	return limitsKindNew
}

func (r *limitsReview) current(source string) bool {
	again, err := newLimitsSetupAgain(r.setup).review(source)
	if err != nil || len(again.loops) != len(r.loops) || r.standard == nil && r.setup.req.Default && again.defaults.Change != r.defaults.Change || (again.standard == nil) != (r.standard == nil) || r.standard != nil && again.standard.expect != r.standard.expect {
		return false
	}
	for i, c := range r.loops {
		if again.loops[i].Change != c.Change || again.loops[i].expect != c.expect {
			return false
		}
	}
	return true
}

func newLimitsSetupAgain(s *limitsSetup) *limitsSetup {
	next := *s
	next.defaults, next.permissions = nil, nil
	return &next
}

func (r *limitsReview) save(source string) ([]limitsResult, bool) {
	if !r.current(source) {
		return nil, false
	}
	out := []limitsResult{}
	if r.standard != nil {
		done, _ := panelRouteChange(*r.standard, true)
		switch done.Outcome {
		case "changed":
			out = append(out, limitsResult{Title: "Default list", Outcome: limitsSaved, Text: "Saved."})
		case "unchanged":
			out = append(out, limitsResult{Title: "Default list", Outcome: limitsUnchanged, Text: "It already had these steps."})
		default:
			out = append(out, limitsResult{Title: "Default list", Outcome: limitsRefused, Text: "It could not be saved, so nothing else was saved either. Review again."})
			for _, c := range r.loops {
				out = append(out, limitsResult{Key: c.Key, Title: c.Title, Outcome: limitsRefused, Text: "Not saved, because the default list could not be saved."})
			}
			return out, true
		}
	}
	for _, c := range r.loops {
		res := r.setup.save(c)
		res.Key, res.Title = c.Key, c.Title
		if res.Outcome == limitsSaved || res.Outcome == limitsUnchanged && c.Change == limitsSame {
			r.check = append(r.check, c.Key)
		}
		out = append(out, res)
	}
	return out, true
}

func (s *limitsSetup) save(c *limitsLoopChange) limitsResult {
	switch c.Change {
	case limitsRefused:
		return limitsResult{Outcome: limitsRefused, Text: c.Text}
	case limitsSame:
		return limitsResult{Outcome: limitsUnchanged, Text: "It already had these steps."}
	}
	refused := func(text string) limitsResult { return limitsResult{Outcome: limitsRefused, Text: text} }
	held, err := fallbackAddTickLock(c.cfg.Loop.StateDir)
	if errors.Is(err, lock.ErrHeld) {
		return refused("A check of it is running. Nothing was saved for it; try again in a moment.")
	}
	if err != nil {
		return refused("It could not be locked, so nothing was saved for it.")
	}
	defer held.Release()
	entries, err := s.entries()
	if err != nil || !slices.Contains(entries, c.entry) {
		return refused("Its registration changed since the review. Nothing was saved for it.")
	}
	if again := s.loop(c.entry); again.Change != c.Change || again.expect != c.expect {
		return refused("It changed since the review. Nothing was saved for it; review it again.")
	}
	if text, outcome := limitsWrite(c); outcome != limitsSaved {
		return limitsResult{Outcome: outcome, Text: text}
	}
	text := "Saved."
	for _, id := range c.removed {
		if clearFallbackLeftovers(c.cfg, id) != nil {
			text = "Saved, but old check results of a step that was taken out could not be cleared."
		}
	}
	if recordRouteChange(c.cfg.Loop.StateDir, "ladder", "", s.caller) != nil {
		text += " The change could not be added to its history."
	}
	return limitsResult{Outcome: limitsSaved, Text: text}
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
			return "Its steps were saved, but moving at a usage limit could not be turned on. Look at it before trying again.", limitsUnknown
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
