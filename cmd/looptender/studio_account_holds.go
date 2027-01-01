package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
)

const (
	studioActionClearAccountHold  = "clear_account_hold"
	studioActionClearRestriction  = "clear_provider_restriction"
	studioActionNarrowRestriction = "narrow_provider_restriction"

	studioHoldPersonOnly = "Only a person's local Studio session can clear or narrow an account hold. Nothing was changed."
)

type studioAccountHold struct {
	Scope          string    `json:"scope"`
	Provider       string    `json:"provider"`
	ProviderName   string    `json:"providerName"`
	Account        string    `json:"account,omitempty"`
	AccountLabel   string    `json:"accountLabel,omitempty"`
	Since          time.Time `json:"since"`
	Signal         string    `json:"signal,omitempty"`
	SeveralRefused bool      `json:"severalRefused,omitempty"`
	SetBy          string    `json:"setBy,omitempty"`
	Loops          []string  `json:"loops"`
	Can            []string  `json:"can"`
	NarrowBlocked  string    `json:"narrowBlocked,omitempty"`
	id             string
	key            string
}

type studioAccountHoldReview struct {
	provider string
	account  string
	label    string
	key      string
}

func studioHoldAction(action string) bool {
	return action == studioActionClearAccountHold || action == studioActionClearRestriction || action == studioActionNarrowRestriction
}

func studioHoldRequestValid(req studioAccountActionRequest, prepare bool) bool {
	if req.Enabled != nil || len(req.IDs) > 0 || req.ReservePercent != nil || req.Label != "" {
		return false
	}
	wantAccount := prepare && req.Action != studioActionClearRestriction
	wantProvider := prepare && req.Action != studioActionClearAccountHold
	return (req.Account != "") == wantAccount && (req.Provider != "") == wantProvider &&
		(!wantAccount || studioAccountTokenPattern.MatchString(req.Account)) &&
		(!wantProvider || accounts.CanonicalProvider(req.Provider) == req.Provider)
}

func restrictionKey(r accounts.ProviderRestriction) string {
	raw, _ := json.Marshal(struct {
		R       accounts.ProviderRestriction
		Account string
		Several bool
	}{r, r.Account, r.Several})
	return string(raw)
}

func accountHoldKey(h accounts.AccountHold) string {
	raw, _ := json.Marshal(h)
	return string(raw)
}

func studioHoldSignal(d *evidence.Detail) string {
	return strings.TrimPrefix(strings.TrimPrefix(restrictionSignal(d), ", "), "code ")
}

func studioReadHolds(dir string, catalog *accounts.File, loops []dockLoop) (out []studioAccountHold, unread bool) {
	restrictions, rerr := accounts.LoadProviderRestrictions(dir)
	holds, herr := accounts.LoadAccountHolds(dir)
	name := func(h *studioAccountHold, id string) {
		if id == "" {
			return
		}
		sum := sha256.Sum256([]byte("account-hold\n" + id))
		h.id, h.Account, h.AccountLabel = id, hex.EncodeToString(sum[:16]), "an account no longer listed"
		if catalog == nil {
			return
		}
		if handle := catalog.Handle(id); handle != "" {
			h.Account = handle
		}
		if e := accounts.Find(catalog, id); e != nil {
			h.AccountLabel = e.Label
		}
	}
	waiting := func(held func(dockLoop) bool) []string {
		names := []string{}
		for _, l := range loops {
			if l.Archived == nil && !l.Inactive && held(l) {
				names = append(names, studioLoopName(l))
			}
		}
		sort.Strings(names)
		return names
	}
	if rerr == nil {
		for prov, r := range restrictions.Restrictions {
			h := studioAccountHold{Scope: "provider", Provider: prov, ProviderName: studioProviderName(prov), Since: r.RecordedAt.UTC(), SeveralRefused: r.Several,
				Signal: studioHoldSignal(r.Evidence), Can: []string{"clear"}, key: restrictionKey(r),
				Loops: waiting(func(l dockLoop) bool { return l.heldProvider == prov })}
			name(&h, r.Account)
			if herr == nil {
				if verdict := accounts.NarrowVerdictOf(r); verdict == decide.NarrowAllowed {
					h.Can = append(h.Can, "narrow")
				} else {
					why := narrowRefusals[verdict]
					h.NarrowBlocked = strings.ToUpper(why[:1]) + why[1:] + "."
				}
			}
			out = append(out, h)
		}
	}
	if herr == nil {
		for id, a := range holds.Holds {
			h := studioAccountHold{Scope: "account", Provider: a.Provider, ProviderName: studioProviderName(a.Provider), Since: a.RecordedAt.UTC(), SetBy: a.SetBy,
				Signal: studioHoldSignal(a.Evidence), Can: []string{"clear"}, key: accountHoldKey(a),
				Loops: waiting(func(l dockLoop) bool { return l.heldAccount == id })}
			name(&h, id)
			out = append(out, h)
		}
	}
	slices.SortFunc(out, func(a, b studioAccountHold) int {
		return cmp.Or(strings.Compare(b.Scope, a.Scope), strings.Compare(a.Provider, b.Provider), strings.Compare(a.id, b.id))
	})
	return out, rerr != nil || herr != nil
}

func studioMarkHeld(a *studioAccounts) {
	for i := range a.Items {
		for _, h := range a.Holds {
			if h.Scope == "provider" && studioCanonicalProvider(a.Items[i].Provider) == h.Provider || h.Scope == "account" && a.Items[i].ID != "" && a.Items[i].ID == h.Account {
				a.Items[i].held = true
			}
		}
	}
}

func (h studioAccountHold) shown() string { return shownAccount(h.Account, h.AccountLabel) }

func studioHoldAgain(text string) panelChangeReply {
	return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: text, Retry: true}}
}

func (c *panelChanges) prepareStudioHold(session string, req studioAccountActionRequest) panelChangeReply {
	report := c.reader.read(c.readerContext(), false)
	if report.accountHoldsUnread {
		return studioAccountRefused("A hold record could not be read, so every loop holds. Fix it from a terminal. Nothing was changed.")
	}
	scope := "provider"
	if req.Action == studioActionClearAccountHold {
		scope = "account"
	}
	i := slices.IndexFunc(report.accountHolds, func(h studioAccountHold) bool {
		return h.Scope == scope && (req.Provider == "" || h.Provider == req.Provider) && (req.Account == "" || req.Account == h.Account)
	})
	if i < 0 {
		return studioHoldAgain("That hold is no longer recorded, or another account was refused. Read Accounts again. Nothing was changed.")
	}
	h := report.accountHolds[i]
	name, title, confirm, summary := h.shown(), "", "Clear hold", ""
	var lines []dockText
	waiting := "No active loop is waiting on it."
	if len(h.Loops) > 0 {
		waiting = fmt.Sprintf("Waiting now (%d): %s. Each needs a resume.", len(h.Loops), strings.Join(h.Loops, ", "))
	}
	if req.Action == studioActionNarrowRestriction {
		if !slices.Contains(h.Can, "narrow") {
			return studioAccountRefused(h.NarrowBlocked + " Nothing was changed.")
		}
		title, confirm = "Hold only "+name+"?", "Hold only this account"
		summary = fmt.Sprintf("Hold %s instead of every %s account.", name, h.ProviderName)
		lines = []dockText{
			txt(fmt.Sprintf("Loops on other %s accounts can carry on after a resume. Loops on %s stay held and do not move by themselves.", h.ProviderName, name)),
			txt(waiting),
			caveat("Read the provider's message in the refused session first. Do this only when it is about this account's plan or billing, not about you."),
		}
	} else {
		if scope == "provider" {
			name = h.ProviderName
		}
		title, summary = "Clear the hold on "+name+"?", fmt.Sprintf("Let loops use %s again after a resume.", name)
		lines = []dockText{txt(waiting), caveat("Fix the cause with the provider first. A new refusal holds it again.")}
	}
	value, err := panelRandom(32)
	if err != nil {
		return studioAccountRefused("A review could not be created. Nothing was changed.")
	}
	key := h.Account
	if key == "" {
		key = h.Provider
	}
	expires := c.now().Add(panelHoldFormTTL)
	c.keep(value, panelForm{session: session, key: "studio-accounts", action: req.Action, expires: expires, studioAccounts: &panelStudioAccountReview{
		action: req.Action, who: c.studioAccountWho(session), hold: &studioAccountHoldReview{provider: h.Provider, account: h.id, label: name, key: h.key}}})
	return panelChangeReply{Preview: &panelPreview{Action: req.Action, Key: key, Title: title, Summary: summary, Lines: lines, Confirm: confirm, Form: value, ExpiresAt: expires}}
}

func (c *panelChanges) confirmStudioHold(dir, action string, review *studioAccountHoldReview) panelChangeReply {
	if review == nil {
		return studioHoldAgain("This review expired or was already used. Review again; nothing was changed.")
	}
	defer c.reader.forget()
	same := func(r accounts.ProviderRestriction) bool { return restrictionKey(r) == review.key }
	var done bool
	var err error
	text := "Cleared the hold on " + review.label + ". Resume the waiting loops."
	switch action {
	case studioActionClearAccountHold:
		if !config.ValidAccountID(review.account) {
			return studioHoldAgain("This review is not valid. Review again; nothing was changed.")
		}
		_, done, err = accounts.ClearReviewedHold(dir, review.account, func(h accounts.AccountHold) bool { return accountHoldKey(h) == review.key })
	case studioActionClearRestriction:
		_, done, err = accounts.ClearReviewedRestriction(dir, review.provider, same)
	case studioActionNarrowRestriction:
		var n accounts.Narrowing
		n, err = accounts.NarrowReviewedRestriction(dir, review.provider, review.account, same)
		done = n.Narrowed
		text = "Only " + review.label + " is held now. Resume the waiting loops on other accounts."
	}
	switch {
	case err == nil && done:
		return panelChangeReply{Result: &panelResult{Outcome: "done", Text: text}}
	case err == nil || errors.Is(err, accounts.ErrHoldChanged):
		return studioHoldAgain("The hold changed since this review. Review again; nothing was changed.")
	}
	return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "The hold record is busy, or could not be read or saved. Read Accounts again to see what is held.", Retry: true}}
}
