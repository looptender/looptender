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
}

const (
	studioAddReasonFollowsStandard = "follows_standard"
	studioAddReasonConversation    = "conversation_loop"
	studioAddReasonTool            = "tool_unsupported"
	studioAddReasonUnreadable      = "configuration_unavailable"
)

func studioRouteAddAccounts(dir string) []studioRouteAddAccount {
	out := []studioRouteAddAccount{}
	if dir == "" {
		return out
	}
	f, err := accounts.Load(dir)
	if err != nil {
		return out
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
		enter := []string{config.EnterHeadless}
		switch e.Mode {
		case "externally_managed":
			enter = []string{config.EnterSameConversation, config.EnterNewConversation}
		case "inherited", "explicit_directory":
		default:
			continue
		}
		out = append(out, studioRouteAddAccount{
			Account:      handle,
			Label:        studioAccountLabel(e.Label, e.Provider),
			Provider:     e.Provider,
			ProviderName: studioProviderName(e.Provider),
			Selection:    e.Mode,
			Enter:        enter,
		})
	}
	return out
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
	return ""
}

func (c *panelChanges) prepareStudioRouteAdd(session string, req studioRouteActionRequest, now time.Time) (panelChangeReply, int) {
	fields := routeAddFields{Account: req.Account, Model: req.Model, Effort: req.Effort, Limit: req.Limit, Behavior: req.Behavior, NewConversation: req.NewConversation, At: req.At}
	review := &panelRouteReview{}
	var lines []string
	var title, previewKey string
	if req.Loop != "" {
		entry, ok := panelRouteEntry(c.registry, req.Loop)
		if !ok {
			return panelChangeReply{}, http.StatusNotFound
		}
		review.loopKey, review.entry = req.Loop, &entry
		if req.NewConversation {
			return studioRouteRefused(loopRouteAddRefusal), http.StatusOK
		}
		planned, p, ok := c.planLoopRouteAdd(fields, review, true)
		if !ok {
			return studioRouteRefused(loopRouteAddRefusal), http.StatusOK
		}
		out := panelLoopAddOut(p)
		lines = append(lines, "Order: "+strings.Join(out.Before, " → ")+" → "+strings.Join(out.After, " → ")+".")
		lines = append(lines, planned...)
		title, previewKey = "Add a route to "+entry.Loop+"?", req.Loop
	} else {
		base := routeChangeRequest{caller: c.caller, source: "studio", registry: c.registry, now: now}
		changeReq, account, planned, failure := c.standardRouteAdd(fields, base, true)
		if failure != "" {
			return studioRouteRefused(failure + " Nothing was changed."), http.StatusOK
		}
		out, _ := panelRouteChange(changeReq, false)
		if out.Outcome != "preview" {
			reason := "The route could not be prepared. Nothing was changed."
			if out.Refusal != nil && out.Refusal.Code != "" {
				reason = "The route was refused (" + out.Refusal.Code + "). Review the current list before trying again."
			}
			return studioRouteRefused(reason), http.StatusOK
		}
		changeReq.expect = out.Expect
		review.account = account
		review.requests = []routeChangeRequest{changeReq}
		lines = append(lines, "Order: "+studioOrderText(out.Before)+" → "+studioOrderText(out.After)+".")
		loops := 0
		for _, lp := range out.Loops {
			if !slices.Equal(lp.Before, lp.After) {
				loops++
			}
		}
		lines = append(lines, "Loops that follow the default order and gain this route at their next check: "+strconv.Itoa(loops)+".")
		lines = append(lines, planned...)
		lines = append(lines, out.Warnings...)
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
	text := make([]dockText, 0, len(lines)+1)
	for _, l := range lines {
		text = append(text, txt(l))
	}
	text = append(text, txt("Holds, budgets, ownership and conversation-creation limits stay in place. No model or probe is run, and nothing signs in."))
	return panelChangeReply{Preview: &panelPreview{
		Action:    "add",
		Key:       previewKey,
		Title:     title,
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

func studioOrderText(ids []string) string {
	if len(ids) == 0 {
		return "(empty)"
	}
	return strings.Join(ids, " → ")
}
