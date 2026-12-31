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
	reach    []routeChangeLoop
	defaults limitsDefaultChange
	check    []string
}

type limitsDefaultChange struct {
	Change    string   `json:"change"`
	Text      string   `json:"text"`
	Followers []string `json:"followers"`
}

type limitsPreview struct {
	Lead    string               `json:"lead,omitempty"`
	Notes   []string             `json:"notes"`
	Loops   []*limitsLoopChange  `json:"loops"`
	Allows  []limitsAllow        `json:"allows"`
	Default *limitsDefaultChange `json:"default,omitempty"`
	Can     bool                 `json:"can"`
}

type limitsResult struct {
	Key     string `json:"key,omitempty"`
	Title   string `json:"title"`
	Outcome string `json:"outcome"`
	Text    string `json:"text"`
}

func newLimitsSetup(registryDir, accountsDir, caller string, req limitsSetupRequest, now time.Time) *limitsSetup {
	return &limitsSetup{registry: registryDir, caller: caller, lookPath: exec.LookPath, now: now, req: req, catalog: routeAccountCatalog(accountsDir)}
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
	if s.req.Default {
		if err := r.planDefault(entries, chosen, source); err != nil {
			return nil, err
		}
	}
	for _, entry := range chosen {
		r.loops = append(r.loops, s.loop(entry))
	}
	return r, nil
}

func (r *limitsReview) preview() limitsPreview {
	p := limitsPreview{Notes: []string{}, Loops: r.loops, Allows: []limitsAllow{}}
	if p.Loops == nil {
		p.Loops = []*limitsLoopChange{}
	}
	var planned []*limitsLoopChange
	for _, c := range r.loops {
		if c.Change != limitsRefused {
			planned = append(planned, c)
		}
		if c.Change == limitsChanged {
			p.Can = true
			p.Allows = append(p.Allows, c.allows...)
		}
	}
	shared := func(note string) bool {
		return !slices.ContainsFunc(planned, func(c *limitsLoopChange) bool { return !slices.Contains(c.notes, note) })
	}
	for i, c := range planned {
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
	if r.standard != nil || r.defaults.Change != "" {
		p.Default = &r.defaults
		p.Can = p.Can || r.defaults.Change == limitsChanged
		if p.Lead == "" && len(planned) == 0 {
			var words []string
			for _, step := range r.setup.req.Steps {
				words = append(words, step.words())
			}
			p.Lead = strings.Join(words, ", then ")
		}
	}
	return p
}

func (r *limitsReview) planDefault(entries, chosen []registry.Entry, source string) error {
	s := r.setup
	if s.caller != "" {
		return errors.New("Only a person can change the default list.")
	}
	path, err := config.StandardRoutesPath()
	if err != nil {
		return errors.New("The default list cannot be used here.")
	}
	current, err := config.LoadRoutes(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("The default list cannot be read. Check it with looptender routes check.")
	}
	if current == nil {
		current = &config.Routes{Version: 1}
	}
	var loops []config.Loop
	for _, e := range entries {
		cfg, ok := clientConfig(e)
		if ok && (cfg.Loop.FollowsStandard() || slices.Contains(chosen, e)) && slices.Contains([]string{"bb", "claude", "codex"}, cfg.Loop.Adapter) {
			loops = append(loops, cfg.Loop)
		}
	}
	routes, err := s.defaultRoutes(path, current, loops)
	if err != nil {
		return err
	}
	req := routeChangeRequest{op: "steps", routes: routes, source: source, registry: s.registry, now: s.now}
	out, _ := panelRouteChange(req, false)
	r.defaults = limitsDefaultChange{Change: limitsChanged, Followers: []string{}}
	for _, l := range out.Loops {
		if l.Problem == "" {
			r.defaults.Followers = append(r.defaults.Followers, limitsTitle(l.entry))
		}
	}
	switch {
	case out.Outcome == "unchanged":
		r.defaults.Change, r.defaults.Text = limitsSame, "The default list already has these steps."
	case out.Outcome != "preview":
		text := "The default list cannot be changed here."
		if out.Refusal != nil && out.Refusal.Code == "in_profile" {
			text = out.Refusal.Text
		}
		return errors.New(text)
	default:
		req.expect = out.Expect
		r.standard, r.reach = &req, out.Loops
		r.defaults.Text = "New coordinators that use the default list get these steps."
		if n := len(r.defaults.Followers); n > 0 {
			r.defaults.Text += fmt.Sprintf(" %s on the default list now, and changes too.", dockPlural(n, "coordinator is", "coordinators are"))
		}
		if slices.ContainsFunc(routes, func(rt config.Route) bool { return rt.Enter == config.EnterHeadless }) {
			r.defaults.Text += " The default list cannot hold a permission for a headless step, so a coordinator that moves to another program there needs a list of its own."
		}
	}
	s.defaults = &config.Routes{Version: 1, Redundancy: current.Redundancy, Probe: current.Probe, Routes: routes, Profiles: current.Profiles}
	return nil
}

func limitsTitle(entry registry.Entry) string {
	if cfg, ok := clientConfig(entry); ok {
		return namingForConfig(cfg).DisplayName
	}
	return entry.Loop
}

func (s *limitsSetup) defaultRoutes(path string, current *config.Routes, loops []config.Loop) ([]config.Route, error) {
	past, _, err := routeHistoryIDs(filepath.Dir(path))
	if err != nil {
		return nil, errors.New("The default list's own history cannot be read, so it is not changed.")
	}
	var out []config.Route
	used := map[string]bool{}
	for i, step := range s.req.Steps {
		account, err := s.account(step)
		if err != nil {
			return nil, fmt.Errorf("Step %d, %s: %w.", i+1, step.words(), err)
		}
		if l := step.Lanes; l != nil && l.Permission != "" {
			return nil, fmt.Errorf("Step %d: the default list cannot hold a permission for lanes. Set it on each coordinator.", i+1)
		}
		kinds := []string{}
		for _, l := range loops {
			if kind, err := s.kind(l, step); err == nil && !slices.Contains(kinds, kind) {
				kinds = append(kinds, kind)
			}
		}
		if len(kinds) == 0 {
			kinds = []string{s.defaultKind(step)}
		}
		if slices.Contains(kinds, limitsKindSame) && slices.Contains(kinds, limitsKindNew) {
			return nil, fmt.Errorf("Step %d would carry on the same conversation for some coordinators and start a new one for others, which one default list cannot say. Set these steps on each coordinator.", i+1)
		}
		slices.Sort(kinds)
		for _, kind := range kinds {
			rt := config.Route{Provider: step.Provider, Model: step.Model, Effort: step.Effort, Group: fallbackAddSlug(step.Model), Enter: kind, Disabled: step.Off}
			if account != nil {
				rt.Account, rt.Group = account.ID, fallbackAddSlug(account.Label+"-"+step.Model)
				if kind == limitsKindHeadless {
					rt.AccountDir = setupAccountDir(account, "")
				}
			}
			if kind == limitsKindNew {
				rt.PermissionMode = step.Permission
			}
			if kind != limitsKindHeadless {
				lanes := step.Lanes
				switch {
				case lanes != nil && lanes.Keep && kind == limitsKindNew:
					return nil, fmt.Errorf("Step %d: the default list cannot say that lanes keep their own model there. Set it on each coordinator.", i+1)
				case lanes != nil && lanes.Model != "":
					rt.ChildModel, rt.ChildReasoning = lanes.Model, lanes.Effort
				case lanes == nil && kind == limitsKindSame:
					rt.ChildModel, rt.ChildReasoning = step.Model, step.Effort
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
				if step.Permission == "" {
					rt.PermissionMode = old.PermissionMode
				}
			} else {
				base := fallbackAddSlug(firstNonEmptyText(limitsModelName(step.Model), step.Model) + "-" + map[string]string{limitsKindSame: "same", limitsKindNew: "new", limitsKindHeadless: "headless"}[kind])
				if rt.ID, err = s.freeRouteID(base, current, used, past); err != nil {
					return nil, err
				}
			}
			used[rt.ID] = true
			out = append(out, rt)
		}
	}
	return out, nil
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
	if err != nil || len(again.loops) != len(r.loops) || (again.standard == nil) != (r.standard == nil) || r.standard != nil && again.standard.expect != r.standard.expect {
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
	next.defaults = nil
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
