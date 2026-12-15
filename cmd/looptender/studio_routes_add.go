package main

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
)

type studioRouteAddAccount struct {
	Account      string   `json:"account"`
	Label        string   `json:"label"`
	Provider     string   `json:"provider"`
	ProviderName string   `json:"providerName"`
	Selection    string   `json:"selection"`
	Enter        []string `json:"enter"`
	Limit        string   `json:"limit,omitempty"`
}

const (
	studioAddReasonFollowsStandard = "follows_standard"
	studioAddReasonConversation    = "conversation_loop"
	studioAddReasonTool            = "tool_unsupported"
	studioAddReasonUnreadable      = "configuration_unavailable"
	studioAddReasonOwnership       = "ownership_or_transfer"
)

const (
	studioAddRefusalLoopEffort      = "A loop's own list takes a headless route that uses the CLI's default effort. Leave effort empty. Nothing was changed."
	studioAddRefusalLoopHeadless    = "A loop's own list takes only a headless route here. Nothing was changed."
	studioAddRefusalUnreadable      = "This loop's configuration cannot be read. Nothing was changed."
	studioAddRefusalFollows         = "This loop follows the default route order. Pin its own list first, or add the route to the default order. Nothing was changed."
	studioAddRefusalOwner           = "This loop has no recorded owner, so only a person can change its own list. Nothing was changed."
	studioAddRefusalOwnership       = "This loop is owned by another device or is being transferred, so its own list cannot change here now. Nothing was changed."
	studioAddRefusalHeadlessAccount = "Choose a Claude Code or Codex account selected by an existing directory or the inherited login. Nothing was changed."
	studioAddRefusalBilling         = "This account is recorded as metered or local. Metered and local routes are added with `looptender routes add --billing` for now. Nothing was changed."
	studioAddRefusalAccountChanged  = "The selected account changed or its context cannot be checked. Review again; nothing was changed."
	studioAddRefusalContext         = "The selected account's program or project folder is not this loop's. Choose an account set up for this loop's project. Nothing was changed."
	studioAddRefusalBillingMismatch = "The account's folder holds an API key, so this would not be a subscription route. Metered routes are added with `looptender routes add --billing` for now. Nothing was changed."
	studioAddRefusalConversation    = "Studio adds headless routes for a catalog account. A route that continues or starts a BB conversation is added with `looptender routes add` for now. Nothing was changed."
	studioAddRefusalAgent           = "Only a person can add a route from Studio. Nothing was changed."
	studioAddBillingLine            = "Billing: saved as subscription, as the account catalog records this account."
)

func routeAddEffortText(effort string) string {
	if effort == "" {
		return "the provider's default"
	}
	return effort
}

func studioRouteAddAccounts(dir string, identifiers bool) ([]studioRouteAddAccount, int) {
	out := []studioRouteAddAccount{}
	omitted := 0
	if dir == "" {
		return out, 0
	}
	f, err := accounts.Load(dir)
	if err != nil {
		return out, 0
	}
	limits := map[string]string{}
	if std, err := studioWorkLoadStandardRoutes(dir); identifiers && err == nil && std != nil {
		for _, rt := range std.Routes {
			if rt.Account != "" && limits[rt.Account] == "" {
				limits[rt.Account] = rt.Group
			}
		}
	}
	saved, _ := accounts.LoadOrder(dir)
	byID := map[string]accounts.Entry{}
	for _, e := range f.Entries {
		byID[e.ID] = e
	}
	for _, id := range accounts.Ordered(f, saved) {
		e, ok := byID[id]
		if !ok || (e.Provider != "claude-code" && e.Provider != "codex") {
			continue
		}
		handle := f.Handle(e.ID)
		if handle == "" {
			continue
		}
		if e.Billing != "" {
			omitted++
			continue
		}
		if e.Mode != "inherited" && e.Mode != "explicit_directory" {
			continue
		}
		enter := []string{config.EnterHeadless}
		out = append(out, studioRouteAddAccount{
			Account:      handle,
			Label:        studioAccountLabel(e.Label, e.Provider),
			Provider:     e.Provider,
			ProviderName: studioProviderName(e.Provider),
			Selection:    e.Mode,
			Enter:        enter,
			Limit:        limits[e.ID],
		})
	}
	return out, omitted
}

func studioLoopAddReason(cfg *config.Config) string {
	if cfg.Loop.FollowsStandard() {
		return studioAddReasonFollowsStandard
	}
	switch cfg.Loop.Adapter {
	case "claude", "codex":
	case "bb":
		return studioAddReasonConversation
	default:
		return studioAddReasonTool
	}
	if _, err := fallbackAddAllowed(cfg); err != nil {
		return studioAddReasonOwnership
	}
	return ""
}

func studioRouteLabel(row standardRouteRow) string {
	model := row.Model
	if model == "" {
		model = "the CLI's default model"
	}
	label := studioProviderName(row.Provider) + " · " + model
	if row.Effort != "" {
		label += " (" + row.Effort + ")"
	}
	return label
}

func (c *panelChanges) studioRouteAccountLabels(routeAccount map[string]string) map[string]string {
	out := map[string]string{}
	dir, err := c.routeAccountDirectory()
	if err != nil {
		return out
	}
	catalog, err := accounts.Load(dir)
	if err != nil {
		return out
	}
	for route, id := range routeAccount {
		for _, e := range catalog.Entries {
			if e.ID == id && id != "" {
				out[route] = e.Label
			}
		}
	}
	return out
}

func studioOrderLines(before, after []string, rows []standardRouteRow, added string, routeAccount, labels map[string]string, limit string) ([]string, string) {
	byID := map[string]standardRouteRow{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	name := func(id string) string {
		r, ok := byID[id]
		if !ok {
			return "a route not in the new list"
		}
		if label := labels[id]; label != "" && label != studioProviderName(r.Provider) {
			return studioRouteLabel(r) + " on " + label
		}
		return studioRouteLabel(r)
	}
	order := func(ids []string) string {
		if len(ids) == 0 {
			return "no routes"
		}
		parts := make([]string, len(ids))
		for i, id := range ids {
			parts[i] = strconv.Itoa(i+1) + ". " + name(id)
		}
		return strings.Join(parts, ", ")
	}
	lines := []string{"Order before: " + order(before) + ".", "Order after: " + order(after) + "."}
	for i, id := range after {
		if id == added {
			lines = append([]string{"Adds " + name(id) + " at #" + strconv.Itoa(i+1) + " of " + strconv.Itoa(len(after)) + "."}, lines...)
		}
	}
	var used []string
	if account := routeAccount[added]; account != "" {
		for _, id := range after {
			r := byID[id]
			if id != added && routeAccount[id] == account && r.Group != "" && r.Group != limit && !slices.Contains(used, r.Group) {
				used = append(used, r.Group)
			}
		}
	}
	warning := ""
	if len(used) > 0 {
		warning = "Warning: routes already on " + labels[added] + " use the limit label " + strings.Join(used, ", ") + ", not " + limit + ". Different labels record separate limits; use the same label if these routes share one."
	}
	return lines, warning
}

func (c *panelChanges) prepareStudioRouteAdd(session string, req studioRouteActionRequest, now time.Time) (panelChangeReply, int) {
	fields := routeAddFields{Account: req.Account, Model: req.Model, Effort: req.Effort, Limit: req.Limit, Behavior: req.Behavior, NewConversation: req.NewConversation, At: req.At}
	review := &panelRouteReview{}
	var lines, warnings []string
	var title, previewKey, warning string
	if req.Loop != "" {
		entry, ok := panelRouteEntry(c.registry, req.Loop)
		if !ok {
			return panelChangeReply{}, http.StatusNotFound
		}
		review.loopKey, review.entry = req.Loop, &entry
		if c.caller != "" {
			return studioRouteRefused(studioAddRefusalAgent), http.StatusOK
		}
		planned, p, failure := c.planLoopRouteAdd(fields, review, true)
		if failure != "" {
			return studioRouteRefused(failure), http.StatusOK
		}
		out := panelLoopAddOut(p)
		routeAccount := map[string]string{}
		for _, candidate := range p.order {
			routeAccount[candidate.ID] = candidate.Agent.Account
		}
		routeAccount[out.Route] = review.account.ID
		order, warn := studioOrderLines(out.Before, out.After, out.Routes, out.Route, routeAccount, c.studioRouteAccountLabels(routeAccount), fields.Limit)
		lines, warning = append(lines, order...), warn
		lines = append(lines, planned...)
		title, previewKey = "Add a route to "+entry.Loop+"?", req.Loop
	} else {
		base := routeChangeRequest{caller: c.caller, source: "studio", registry: c.registry, now: now}
		changeReq, account, planned, failure := c.standardRouteAdd(fields, base, true)
		if failure != "" {
			if !strings.HasSuffix(failure, "Nothing was changed.") {
				failure += " Nothing was changed."
			}
			return studioRouteRefused(failure), http.StatusOK
		}
		out, _ := panelRouteChange(changeReq, false)
		if out.Outcome != "preview" {
			reason := "The route could not be prepared. Nothing was changed."
			if out.Refusal != nil && out.Refusal.Code == config.BillingMismatch {
				reason = studioAddRefusalBillingMismatch
			} else if out.Refusal != nil && out.Refusal.Code != "" {
				reason = "The route was refused (" + out.Refusal.Code + "). Review the current list before trying again."
			}
			return studioRouteRefused(reason), http.StatusOK
		}
		changeReq.expect = out.Expect
		review.account = account
		review.requests = []routeChangeRequest{changeReq}
		routeAccount := map[string]string{}
		if dir, err := c.routeAccountDirectory(); err == nil {
			if std, err := studioWorkLoadStandardRoutes(dir); err == nil && std != nil {
				for _, rt := range std.Routes {
					routeAccount[rt.ID] = rt.Account
				}
			}
		}
		routeAccount[changeReq.id] = account.ID
		order, warn := studioOrderLines(out.Before, out.After, out.Routes, changeReq.id, routeAccount, c.studioRouteAccountLabels(routeAccount), fields.Limit)
		lines, warning = append(lines, order...), warn
		loops := 0
		for _, lp := range out.Loops {
			if !slices.Equal(lp.Before, lp.After) {
				loops++
			}
		}
		lines = append(lines, "Loops that follow the default order and gain this route at their next check: "+strconv.Itoa(loops)+".")
		lines = append(lines, planned...)
		warnings = out.Warnings
		title, previewKey = "Add a route to the default route order?", "standard"
	}
	value, err := panelRandom(32)
	if err != nil {
		return studioRouteRefused("A review could not be created. Nothing was changed."), http.StatusOK
	}
	expires := now.Add(panelHoldFormTTL)
	c.keep(value, panelForm{
		session: session,
		key:     "studio-routes",
		action:  "add",
		loop:    req.Loop,
		expires: expires,
		studioRoutes: &panelStudioRouteReview{
			action:  "add",
			loopKey: req.Loop,
			route:   review,
		},
	})
	text := make([]dockText, 0, len(lines)+len(warnings)+1)
	for _, l := range lines {
		text = append(text, txt(l))
	}
	for _, w := range warnings {
		text = append(text, caveat(w))
	}
	text = append(text, txt("Holds, budgets, ownership and conversation-creation limits stay in place. No model or probe is run, and nothing signs in."))
	return panelChangeReply{Preview: &panelPreview{
		Action:    "add",
		Key:       previewKey,
		Title:     title,
		Summary:   warning,
		Confirm:   "Add route",
		Form:      value,
		ExpiresAt: expires,
		Lines:     text,
	}}, http.StatusOK
}

func (c *panelChanges) confirmStudioRouteAdd(review *panelStudioRouteReview, now time.Time) (panelChangeReply, int) {
	rr := review.route
	if rr == nil || rr.account == nil {
		return studioRouteReviewAgain("This review is incomplete. Review again; nothing was changed."), http.StatusOK
	}
	if rr.add == nil {
		if rr.entry != nil || len(rr.requests) != 1 {
			return studioRouteReviewAgain("This review is incomplete. Review again; nothing was changed."), http.StatusOK
		}
		ok, release, failure := c.routeAccountReviewed(rr.account)
		if failure != "" {
			return studioRouteRefused(failure), http.StatusOK
		}
		if !ok {
			return studioRouteReviewAgain("The selected account changed since this review. Nothing was changed; review again."), http.StatusOK
		}
		defer release()
		return c.confirmStudioRouteEdit(review, now)
	}
	if rr.entry == nil {
		return studioRouteReviewAgain("This review is incomplete. Review again; nothing was changed."), http.StatusOK
	}
	dir, err := registryDirectory(c.registry)
	if err != nil {
		return studioRouteRefused("The registry is unavailable; nothing was changed."), http.StatusOK
	}
	held, err := lock.AcquireNamed(dir, registry.LockName)
	if err != nil {
		return studioRouteRefused("The registry is changing; nothing was changed. Review again."), http.StatusOK
	}
	defer held.Release()
	current, exists := panelRouteEntry(c.registry, rr.loopKey)
	if !exists || current != *rr.entry {
		return studioRouteReviewAgain("The selected registration changed. Nothing was changed. Review again."), http.StatusOK
	}
	ok, release, failure := c.routeAccountReviewed(rr.account)
	if failure != "" {
		return studioRouteRefused(failure), http.StatusOK
	}
	if !ok {
		return studioRouteReviewAgain("The selected account changed since this review. Nothing was changed; review again."), http.StatusOK
	}
	defer release()
	reply := c.applyLoopRouteAdd(rr)
	switch reply.Outcome {
	case "changed":
		return panelChangeReply{Result: &panelResult{Outcome: "done", Text: reply.Text}}, http.StatusOK
	case "review_again":
		return studioRouteReviewAgain(reply.Text), http.StatusOK
	case "partial":
		return panelChangeReply{Result: &panelResult{Outcome: "partial", Text: reply.Text}}, http.StatusOK
	default:
		return studioRouteRefused(reply.Text), http.StatusOK
	}
}
