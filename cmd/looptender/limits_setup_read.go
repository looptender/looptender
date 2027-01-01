package main

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/registry"
)

const (
	limitsModelsKeep = 10 * time.Minute
	limitsModelsTime = 10 * time.Second
	limitsModelsMost = 128
)

type limitsSetupDoc struct {
	SchemaVersion int                  `json:"schemaVersion"`
	ReadAt        time.Time            `json:"readAt"`
	Identifiers   bool                 `json:"identifiers"`
	Default       limitsSetupList      `json:"default"`
	Loops         []limitsSetupLoop    `json:"loops"`
	Accounts      []limitsSetupAccount `json:"accounts"`
}

type limitsSetupList struct {
	State string            `json:"state"`
	Can   bool              `json:"can"`
	Text  string            `json:"text,omitempty"`
	Steps []limitsShownStep `json:"steps"`
}

type limitsSetupLoop struct {
	Key        string            `json:"key"`
	Title      string            `json:"title"`
	StateText  string            `json:"stateText"`
	List       string            `json:"list"`
	Permission string            `json:"permission,omitempty"`
	Can        bool              `json:"can"`
	Text       string            `json:"text,omitempty"`
	Other      bool              `json:"other,omitempty"`
	GoBack     *limitsGoBackNow  `json:"goBack,omitempty"`
	Steps      []limitsShownStep `json:"steps"`
}

type limitsShownStep struct {
	limitsSetupStep
	ModelName    string `json:"modelName,omitempty"`
	ProviderName string `json:"providerName"`
	AccountLabel string `json:"accountLabel,omitempty"`
}

type limitsSetupAccount struct {
	Account      string               `json:"account,omitempty"`
	Label        string               `json:"label"`
	Provider     string               `json:"provider"`
	ProviderName string               `json:"providerName"`
	Models       []limitsOfferedModel `json:"models"`
}

type limitsOfferedModel struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Efforts []string `json:"efforts"`

	listed bool
}

type limitsModelLists struct {
	mu    sync.Mutex
	lists map[string]limitsModelList
}

type limitsModelList struct {
	models []limitsOfferedModel
	readAt time.Time
}

var (
	limitsBBModels    = panelProviderModels
	limitsCodexModels = func(ctx context.Context, cli string) ([]runner.CodexModel, error) {
		return runner.ReadCodexModels(ctx, cli, nil)
	}
)

func (l *limitsModelLists) read(ctx context.Context, provider string, used []string, lookPath func(string) (string, error), now time.Time) []limitsOfferedModel {
	l.mu.Lock()
	kept, ok := l.lists[provider]
	l.mu.Unlock()
	if !ok || now.Sub(kept.readAt) >= limitsModelsKeep {
		kept = limitsModelList{models: limitsListedModels(ctx, provider, lookPath), readAt: now}
		l.mu.Lock()
		if l.lists == nil {
			l.lists = map[string]limitsModelList{}
		}
		if len(kept.models) > 0 {
			l.lists[provider] = kept
		}
		l.mu.Unlock()
	}
	return limitsWithUsed(provider, kept.models, used)
}

func limitsListedModels(ctx context.Context, provider string, lookPath func(string) (string, error)) []limitsOfferedModel {
	ctx, cancel := context.WithTimeout(ctx, limitsModelsTime)
	defer cancel()
	out := []limitsOfferedModel{}
	add := func(model, name string, efforts []string) {
		if model == "" || len(model) > 128 || fallbackAddModelName("model", model) != nil || len(out) >= limitsModelsMost {
			return
		}
		m := limitsOfferedModel{ID: model, Name: firstNonEmptyText(limitsModelName(model), bbLabel(name, 100), model), Efforts: []string{}, listed: true}
		for _, level := range efforts {
			if routeEffortRefusal(provider, level) == nil {
				m.Efforts = append(m.Efforts, level)
			}
		}
		out = append(out, m)
	}
	if _, err := lookPath("bb"); err == nil {
		if models, err := limitsBBModels(ctx, provider); err == nil {
			for _, m := range models {
				add(m.Model, m.DisplayName, m.levels())
			}
		}
	}
	if len(out) > 0 {
		return out
	}
	if provider != "codex" {
		return out
	}
	if cli, err := lookPath("codex"); err == nil {
		if models, err := limitsCodexModels(ctx, cli); err == nil {
			for _, m := range models {
				add(m.Model, m.Name, m.Efforts)
			}
		}
	}
	return out
}

func limitsWithUsed(provider string, listed []limitsOfferedModel, used []string) []limitsOfferedModel {
	out := slices.Clone(listed)
	more := slices.Clone(used)
	if len(listed) == 0 {
		more = append(more, studioAskModels[provider]...)
	}
	for _, model := range more {
		if model == "" || slices.ContainsFunc(out, func(m limitsOfferedModel) bool { return strings.EqualFold(m.ID, model) }) {
			continue
		}
		out = append(out, limitsOfferedModel{ID: model, Name: firstNonEmptyText(limitsModelName(model), model), Efforts: routeEffortsOffered(provider)})
	}
	return out
}

func limitsUsedModels(entries []registry.Entry, routes *config.Routes, provider string) []string {
	out := []string{}
	add := func(p, model string) {
		if studioCanonicalProvider(p) == provider && model != "" && !slices.Contains(out, model) {
			out = append(out, model)
		}
	}
	for _, e := range entries {
		cfg, ok := clientConfig(e)
		if !ok {
			continue
		}
		add(cfg.Loop.Provider, cfg.Loop.Agent.Model())
		if cfg.FallbackSet != nil {
			for _, x := range cfg.FallbackSet.Candidates {
				add(x.Provider, x.Model())
			}
		}
	}
	if routes != nil {
		for _, rt := range routes.Routes {
			add(rt.Provider, rt.Model)
		}
	}
	return out
}

func (c *panelChanges) serveLimitsSetupRead(w http.ResponseWriter, r *http.Request, session string) {
	if r.Method != http.MethodGet {
		http.NotFound(w, r)
		return
	}
	if !c.isPersonStudioSession(session) {
		http.Error(w, c.studioStrictPersonRefusal(session, "Only a person's local Studio session can change fallbacks or check them."), http.StatusForbidden)
		return
	}
	identifiers := r.URL.Query().Get("identifiers") == "1"
	accountsDir, routerDir, stale := usageWatchAccountsDir, "", defaultStaleAfter
	if c.reader != nil {
		accountsDir, routerDir, stale = c.reader.accountsDir, c.reader.routerDir, c.reader.staleAfter
	}
	s := newLimitsSetup(c.registry, accountsDir, c.caller, limitsSetupRequest{}, c.now().UTC())
	if c.lookPath != nil {
		s.lookPath = c.lookPath
	}
	out, err := s.read(r.Context(), limitsPlanOptions{directory: c.registry, accountsDir: accountsDir, routerDir: routerDir, now: s.now, staleAfter: stale}, identifiers, &c.limitModels)
	if err != nil {
		limitsError(w, http.StatusServiceUnavailable, "unavailable", "The fallbacks cannot be read now. Try again in a moment.")
		return
	}
	studioAskJSON(w, http.StatusOK, out)
}

func (s *limitsSetup) read(ctx context.Context, o limitsPlanOptions, identifiers bool, lists *limitsModelLists) (limitsSetupDoc, error) {
	out := limitsSetupDoc{SchemaVersion: 1, ReadAt: s.now, Identifiers: identifiers, Loops: []limitsSetupLoop{}, Accounts: []limitsSetupAccount{}}
	plan, err := buildLimitsPlan(ctx, o)
	if err != nil {
		return out, err
	}
	entries, err := s.entries()
	if err != nil {
		return out, err
	}
	routes := s.readDefault(&out.Default, identifiers)
	states := map[string]string{}
	order := map[string]int{}
	for i, l := range plan.Loops {
		states[l.Key], order[l.Key] = l.StateText, i
	}
	for i, l := range plan.NotShown.Loops {
		states[l.Key], order[l.Key] = dockCapital(l.State), len(plan.Loops)+i
	}
	bases := make([]*limitsLoopChange, 0, len(entries))
	can := map[string]bool{}
	for _, e := range entries {
		c, ok := s.base(e)
		can[c.Key] = ok
		bases = append(bases, c)
	}
	if identifiers {
		s.readPermissions(bases)
	}
	for _, c := range bases {
		row := limitsSetupLoop{Key: c.Key, Title: c.Title, StateText: states[c.Key], List: "none", Can: can[c.Key], Text: c.Text, Other: c.Other, Steps: []limitsShownStep{}}
		if identifiers && c.active.ID != "" {
			row.Permission = s.permissionNow(c)
		}
		if can[c.Key] {
			row.GoBack = limitsBackNow(c.cfg.Loop, c.raw)
		}
		if c.cfg != nil {
			switch {
			case c.cfg.Loop.FollowsStandard():
				row.List = "default"
				if picked, ok := routes.forLoop(c.cfg.Loop); ok {
					row.Steps = s.shownRoutes(limitsRoutesFor(c.cfg.Loop, picked), identifiers)
				}
			case c.cfg.Loop.Fallbacks != "":
				row.List = "own"
				for _, x := range c.candidates() {
					row.Steps = append(row.Steps, s.shownCandidate(c, x, row.Permission, identifiers))
				}
			}
		}
		out.Loops = append(out.Loops, row)
	}
	slices.SortStableFunc(out.Loops, func(a, b limitsSetupLoop) int { return cmp.Compare(order[a.Key], order[b.Key]) })
	out.Accounts = s.offered(ctx, entries, routes.Routes, identifiers, lists)
	return out, nil
}

type limitsReadRoutes struct{ *config.Routes }

func (r limitsReadRoutes) forLoop(l config.Loop) (*config.Routes, bool) {
	if r.Routes == nil {
		return nil, false
	}
	return r.Routes.ForProfile(l.RouteProfile)
}

func (s *limitsSetup) readDefault(out *limitsSetupList, identifiers bool) limitsReadRoutes {
	*out = limitsSetupList{State: "unreadable", Text: "The default list cannot be read. Check it with looptender routes check.", Steps: []limitsShownStep{}}
	path, err := config.StandardRoutesPath()
	if err != nil {
		return limitsReadRoutes{}
	}
	routes, err := config.LoadRoutes(path)
	if errors.Is(err, os.ErrNotExist) {
		out.State, out.Text, out.Can = "missing", "", true
		return limitsReadRoutes{}
	}
	if err != nil {
		return limitsReadRoutes{}
	}
	out.State, out.Text = "ok", limitsDefaultFixed(routes)
	out.Can, out.Steps = out.Text == "", s.shownRoutes(routes, identifiers)
	return limitsReadRoutes{routes}
}

func (s *limitsSetup) shown(step limitsSetupStep, account string, identifiers bool) limitsShownStep {
	out := limitsShownStep{limitsSetupStep: step, ModelName: limitsModelName(step.Model), ProviderName: studioProviderName(step.Provider)}
	if account != "" && s.catalog != nil {
		if at := slices.IndexFunc(s.catalog.Entries, func(e accounts.Entry) bool { return e.ID == account }); at >= 0 {
			out.AccountLabel = setupLabel(s.catalog.Entries[at])
			if identifiers {
				out.Account = s.catalog.Handle(account)
			}
		}
	}
	return out
}

func limitsShare(v float64) *float64 {
	if v <= 0 {
		return nil
	}
	return &v
}

func (s *limitsSetup) shownRoutes(routes *config.Routes, identifiers bool) []limitsShownStep {
	out := []limitsShownStep{}
	for _, rt := range routes.Routes {
		step := limitsSetupStep{Provider: rt.Provider, Model: rt.Model, Effort: rt.Effort, Kind: rt.Enter, Off: rt.Disabled, SwitchAt: limitsShare(rt.SwitchAt)}
		if rt.Enter == config.EnterNewConversation {
			step.Permission = firstNonEmptyText(rt.PermissionMode, config.DefaultNewThreadPermission)
			if rt.ChildModel != "" {
				step.Lanes = &limitsSetupLanes{Model: rt.ChildModel, Effort: rt.ChildReasoning}
			}
		}
		out = append(out, s.shown(step, rt.Account, identifiers))
	}
	return out
}

func limitsRoutesFor(l config.Loop, routes *config.Routes) *config.Routes {
	out := *routes
	out.Routes = slices.DeleteFunc(slices.Clone(routes.Routes), func(rt config.Route) bool {
		if l.BB == nil {
			return rt.Enter != config.EnterHeadless
		}
		return rt.Enter == config.EnterHeadless || rt.Enter == config.EnterSameConversation && rt.Provider != l.Provider
	})
	return &out
}

func (s *limitsSetup) shownCandidate(c *limitsLoopChange, x config.Candidate, now string, identifiers bool) limitsShownStep {
	step := limitsSetupStep{Provider: x.Provider, Model: x.Model(), Effort: x.Agent.Effort(), Off: x.Disabled, SwitchAt: limitsShare(x.SwitchAt)}
	if x.Lanes == config.LanesNewProvider {
		step.NativeLanes = x.Lanes
	}
	kind := limitsKind(x.Agent, c.cfg.Loop.Agent)
	if usual, err := s.kind(c.cfg.Loop, step); err == nil && usual != kind && kind != limitsKindOther && kind != limitsKindCommand {
		step.Kind = kind
	}
	if word := limitsPermissionWord(x.Agent); kind != limitsKindSame && word != now {
		step.Permission = word
	}
	if x.BB != nil && x.BB.NewThread {
		switch {
		case !x.BB.ReplacesChildren():
			step.Lanes = &limitsSetupLanes{Keep: true}
		case x.BB.ChildModel != "":
			step.Lanes = &limitsSetupLanes{Model: x.BB.ChildModel, Effort: x.BB.ChildReasoning}
		}
	}
	return s.shown(step, x.Account, identifiers)
}

func (s *limitsSetup) offered(ctx context.Context, entries []registry.Entry, routes *config.Routes, identifiers bool, lists *limitsModelLists) []limitsSetupAccount {
	providers := []string{"claude-code", "codex"}
	models := make([][]limitsOfferedModel, len(providers))
	var wait sync.WaitGroup
	for i, provider := range providers {
		used := limitsUsedModels(entries, routes, provider)
		if !identifiers {
			models[i] = []limitsOfferedModel{}
			continue
		}
		wait.Add(1)
		go func() {
			defer wait.Done()
			models[i] = lists.read(ctx, provider, used, s.lookPath, s.now)
		}()
	}
	wait.Wait()
	out := []limitsSetupAccount{}
	for i, provider := range providers {
		row := limitsSetupAccount{Label: "Its usual account", Provider: provider, ProviderName: studioProviderName(provider), Models: models[i]}
		if row.Models == nil {
			row.Models = []limitsOfferedModel{}
		}
		known := false
		if s.catalog != nil {
			for _, e := range s.catalog.Entries {
				if e.Provider != provider || e.Billing != "" {
					continue
				}
				known = true
				one := row
				one.Label = setupLabel(e)
				if identifiers {
					one.Account = s.catalog.Handle(e.ID)
				}
				out = append(out, one)
			}
		}
		if !known {
			out = append(out, row)
		}
	}
	return out
}
