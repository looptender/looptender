package main

import (
	"context"
	"os"
	"slices"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

const (
	studioCoordinatorAccountProvider = "claude-code"
	studioCoordinatorDefaultEffort   = "medium"
	studioCoordinatorModelsTime      = 3 * time.Second
)

var studioCoordinatorEfforts = []string{"low", "medium", "high"}

var studioCoordinatorListModels = func(ctx context.Context) ([]bbModel, error) {
	ctx, cancel := context.WithTimeout(ctx, studioCoordinatorModelsTime)
	defer cancel()
	return panelProviderModels(ctx, studioCoordinatorAccountProvider)
}

type studioCoordinatorModel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type studioCoordinatorAccount struct {
	ID            string                   `json:"id"`
	Name          string                   `json:"name"`
	Provider      string                   `json:"provider"`
	Models        []studioCoordinatorModel `json:"models"`
	DefaultModel  string                   `json:"defaultModel"`
	Efforts       []string                 `json:"efforts"`
	DefaultEffort string                   `json:"defaultEffort"`
}

type studioCoordinatorUnavailableAccount struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

type studioCoordinatorAccountChoice struct {
	ID       string
	Name     string
	Revision string
	Context  string
}

func (c *panelChanges) studioCoordinatorCatalog() (accounts.File, error) {
	dir, err := c.routeAccountDirectory()
	if err != nil {
		return accounts.File{}, err
	}
	return accounts.Load(dir)
}

func (c *panelChanges) studioCoordinatorAccountLabel(id string) string {
	if id == "" {
		return ""
	}
	f, err := c.studioCoordinatorCatalog()
	if err != nil {
		return ""
	}
	if e := accounts.Find(&f, id); e != nil {
		return e.Label
	}
	return ""
}

func studioCoordinatorAccountProblem(f accounts.File, e accounts.Entry, auth string) string {
	if e.Provider != studioCoordinatorAccountProvider || (e.Mode != "inherited" && e.Mode != "explicit_directory") {
		return "Coordinators start on headless Claude Code accounts only."
	}
	if e.Billing != "" {
		return "Not a subscription account; coordinators start on a subscription only."
	}
	if e.Mode == "explicit_directory" {
		if _, err := existingDirectory(e.Directory); err != nil {
			return "Its account folder cannot be found."
		}
	}
	if _, bound := accounts.Bound(f, e, os.Environ()); !bound {
		return "Needs a review on Accounts."
	}
	switch auth {
	case "reported_present":
		return ""
	case "reported_absent":
		return "Not signed in; sign in, then check it on Accounts."
	}
	return "Check its sign-in on Accounts first."
}

func studioCoordinatorSignIns(f accounts.File, now time.Time) map[string]string {
	out := map[string]string{}
	for _, card := range accounts.Project(f, now).Cards {
		out[card.ID] = card.Auth.State
	}
	return out
}

func studioCoordinatorModels(ctx context.Context) ([]studioCoordinatorModel, string) {
	out, first := []studioCoordinatorModel{}, ""
	if listed, err := studioCoordinatorListModels(ctx); err == nil {
		for _, m := range listed {
			levels := m.levels()
			if len(levels) > 0 && slices.ContainsFunc(studioCoordinatorEfforts, func(e string) bool { return !slices.Contains(levels, e) }) {
				continue
			}
			name := m.DisplayName
			if name == "" {
				name = m.Model
			}
			out = append(out, studioCoordinatorModel{ID: m.Model, Name: name})
			if m.Default && first == "" {
				first = m.Model
			}
		}
	}
	if len(out) > 0 {
		if first == "" {
			first = out[0].ID
		}
		return out, first
	}
	for _, id := range studioAskModels[studioCoordinatorAccountProvider] {
		out, first = append(out, studioCoordinatorModel{ID: id, Name: id}), id
	}
	return out, first
}

func (c *panelChanges) studioCoordinatorAccounts(ctx context.Context) ([]studioCoordinatorAccount, []studioCoordinatorUnavailableAccount) {
	out, unavailable := []studioCoordinatorAccount{}, []studioCoordinatorUnavailableAccount{}
	f, err := c.studioCoordinatorCatalog()
	if err != nil {
		return out, unavailable
	}
	signIns := studioCoordinatorSignIns(f, c.now())
	for _, e := range f.Entries {
		if e.Provider != studioCoordinatorAccountProvider {
			continue
		}
		if why := studioCoordinatorAccountProblem(f, e, signIns[e.ID]); why != "" {
			unavailable = append(unavailable, studioCoordinatorUnavailableAccount{ID: e.ID, Name: e.Label, Reason: why})
			continue
		}
		out = append(out, studioCoordinatorAccount{ID: e.ID, Name: e.Label, Provider: e.Provider, Efforts: slices.Clone(studioCoordinatorEfforts), DefaultEffort: studioCoordinatorDefaultEffort})
	}
	if len(out) == 0 {
		return out, unavailable
	}
	models, first := studioCoordinatorModels(ctx)
	for i := range out {
		out[i].Models, out[i].DefaultModel = models, first
	}
	return out, unavailable
}

func (c *panelChanges) studioCoordinatorAccountNamed(ctx context.Context, id, model, effort string) (studioCoordinatorAccountChoice, studioCoordinatorRoute, string, error) {
	fail := func(field, format string, args ...any) (studioCoordinatorAccountChoice, studioCoordinatorRoute, string, error) {
		return studioCoordinatorAccountChoice{}, studioCoordinatorRoute{}, "", coordinatorProblem(field, format, args...)
	}
	f, err := c.studioCoordinatorCatalog()
	if err != nil {
		return fail("account", "The accounts list cannot be read; check Accounts.")
	}
	e := accounts.Find(&f, id)
	if e == nil {
		return fail("account", "That account is not in the accounts list; read the choices again.")
	}
	if why := studioCoordinatorAccountProblem(f, *e, studioCoordinatorSignIns(f, c.now())[e.ID]); why != "" {
		return fail("account", "%s: %s", e.Label, why)
	}
	models, _ := studioCoordinatorModels(ctx)
	if !slices.ContainsFunc(models, func(m studioCoordinatorModel) bool { return m.ID == model }) {
		return fail("model", "Choose one of the models offered for %s.", e.Label)
	}
	if !slices.Contains(studioCoordinatorEfforts, effort) {
		return fail("effort", "Choose low, medium or high effort.")
	}
	choice := studioCoordinatorAccountChoice{ID: e.ID, Name: e.Label, Revision: e.Revision, Context: e.Context}
	return choice, studioCoordinatorRoute{Model: model, Effort: effort, Account: e.ID}, e.Directory, nil
}

func (c *panelChanges) studioCoordinatorFirstRoute(ctx context.Context, req studioCoordinatorPrepareRequest, p *studioCoordinatorPlan) error {
	var err error
	field, missing := "route", "The route's account folder cannot be found."
	switch {
	case req.Account != "" && req.Route != "":
		return coordinatorProblem("account", "Choose a standard route or an account, not both.")
	case req.Account != "":
		field, missing = "account", "The account's folder cannot be found."
		p.Account, p.Route, p.AccountDir, err = c.studioCoordinatorAccountNamed(ctx, req.Account, req.Model, req.Effort)
	case req.Model != "":
		return coordinatorProblem("model", "Choose an account for this model; a standard route has its own.")
	case req.Effort != "":
		return coordinatorProblem("effort", "Choose an account for this effort; a standard route has its own.")
	default:
		p.Route, p.AccountDir, err = studioCoordinatorRouteNamed(req.Route)
		p.RouteAccount = c.studioCoordinatorAccountLabel(p.Route.Account)
	}
	if err != nil || p.AccountDir == "" {
		return err
	}
	if p.AccountDir, err = existingDirectory(p.AccountDir); err != nil {
		return coordinatorProblem(field, "%s", missing)
	}
	return nil
}
