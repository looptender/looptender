package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
)

const routerPlanTermsLine = "Using several subscriptions through one router, and moving one conversation between them, may be governed by your plan's terms. Check them for each subscription you add. A provider may treat requests whose login changes mid-conversation as unusual and restrict an account."

const (
	studioActionDefaultRouteOrder   = "set_default_route_order"
	studioActionAccountOrder        = "set_account_order"
	studioActionAccountReserve      = "set_account_reserve"
	studioActionAccountRefreshQuota = "refresh_quota"
	studioActionAccountReauth       = "reauth"
	studioActionAccountConnect      = panelAccountConnectAnotherAction
	studioActionAccountReview       = panelAccountSelectionAction
	studioActionAccountPauseUpdates = "pause_usage_updates"
	studioActionAccountRemove       = "remove"
	studioActionSwitching           = "set_subscription_switching"
	studioActionAddDefaultLogin     = "add_default_login"
	studioActionAddToRouterSet      = "add_to_router_set"
	studioActionSetDefaultLogin     = "set_default_login"
	studioActionClearDefaultLogin   = "clear_default_login"
)

const (
	routerNeedDefaultLogin = "default_login"
	routerNeedRouterSet    = "router_set"
)

var studioAccountTokenPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

type studioAccountActionRequest struct {
	Action         string   `json:"action"`
	Enabled        *bool    `json:"enabled,omitempty"`
	IDs            []string `json:"ids,omitempty"`
	Account        string   `json:"account,omitempty"`
	Provider       string   `json:"provider,omitempty"`
	ReservePercent *int     `json:"reservePercent,omitempty"`
	Label          string   `json:"label,omitempty"`
}

type panelStudioAccountReview struct {
	action            string
	who               accounts.ReserveChanger
	beforeDefault     bool
	afterDefault      bool
	resolvedIDs       []string
	accountID         string
	accountLabel      string
	beforeReserve     int
	afterReserve      int
	routeReq          *routeChangeRequest
	routeLoopAffected int
	switchingOn       bool
	switchingKey      string
	addLabel          string
	addAccount        string
	addKey            string
	markAccount       string
	markKey           string
	launcher          *studioLauncherReview
	hold              *studioAccountHoldReview
}

type panelStudioLoopRouteReview struct {
	entry registry.Entry
	req   routeChangeRequest
	file  string
}

func (c *panelChanges) studioAccountWho(session string) accounts.ReserveChanger {
	w := c.timingWho(session)
	return accounts.ReserveChanger{By: w.By, Caller: w.Caller, Via: w.Via}
}

func decodeStudioAccountRequest(body io.Reader, prepare bool) (studioAccountActionRequest, bool) {
	raw, err := io.ReadAll(body)
	if err != nil || !strictJSONObjectKeys(raw, []string{"action", "enabled", "ids", "account", "provider", "reservePercent", "label"}, nil) {
		return studioAccountActionRequest{}, false
	}
	var req studioAccountActionRequest
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF {
		return studioAccountActionRequest{}, false
	}
	if req.Label != "" && !(prepare && (req.Action == studioActionAddDefaultLogin || req.Action == studioActionAccountConnect)) {
		return studioAccountActionRequest{}, false
	}
	if studioHoldAction(req.Action) {
		return req, studioHoldRequestValid(req, prepare)
	}
	if req.Provider != "" && !(prepare && req.Action == studioActionAccountConnect) {
		return studioAccountActionRequest{}, false
	}
	switch req.Action {
	case studioActionAddDefaultLogin, studioActionAddToRouterSet:
		if req.Enabled != nil || len(req.IDs) > 0 || req.ReservePercent != nil {
			return studioAccountActionRequest{}, false
		}
		if req.Account != "" && !(prepare && req.Action == studioActionAddDefaultLogin && req.Label == "" && studioAccountTokenPattern.MatchString(req.Account)) {
			return studioAccountActionRequest{}, false
		}
		if prepare && req.Action == studioActionAddDefaultLogin && req.Account == "" && (len(req.Label) > 480 || req.Label == "") {
			return studioAccountActionRequest{}, false
		}
		return req, true
	case studioActionSetDefaultLogin, studioActionClearDefaultLogin:
		if req.Enabled != nil || len(req.IDs) > 0 || req.ReservePercent != nil {
			return studioAccountActionRequest{}, false
		}
		if !prepare && req.Account != "" {
			return studioAccountActionRequest{}, false
		}
		if prepare && req.Account != "" && !studioAccountTokenPattern.MatchString(req.Account) {
			return studioAccountActionRequest{}, false
		}
		if prepare && req.Action == studioActionClearDefaultLogin && req.Account == "" {
			return studioAccountActionRequest{}, false
		}
		return req, true
	case studioActionDefaultRouteOrder, studioActionSwitching:
		if prepare {
			if req.Enabled == nil || len(req.IDs) > 0 || req.Account != "" || req.ReservePercent != nil {
				return studioAccountActionRequest{}, false
			}
		} else {
			if req.Enabled != nil || len(req.IDs) > 0 || req.Account != "" || req.ReservePercent != nil {
				return studioAccountActionRequest{}, false
			}
		}
		return req, true
	case studioActionAccountOrder:
		if prepare {
			if len(req.IDs) == 0 || len(req.IDs) > accounts.MaxEntries || req.Enabled != nil || req.Account != "" || req.ReservePercent != nil {
				return studioAccountActionRequest{}, false
			}
			for _, id := range req.IDs {
				if !studioAccountTokenPattern.MatchString(id) {
					return studioAccountActionRequest{}, false
				}
			}
		} else {
			if req.Enabled != nil || len(req.IDs) > 0 || req.Account != "" || req.ReservePercent != nil {
				return studioAccountActionRequest{}, false
			}
		}
		return req, true
	case studioActionAccountReserve:
		if prepare {
			if !studioAccountTokenPattern.MatchString(req.Account) || req.ReservePercent == nil || !accounts.ValidReservePercent(*req.ReservePercent) || req.Enabled != nil || len(req.IDs) > 0 {
				return studioAccountActionRequest{}, false
			}
		} else {
			if req.Enabled != nil || len(req.IDs) > 0 || req.Account != "" || req.ReservePercent != nil {
				return studioAccountActionRequest{}, false
			}
		}
		return req, true
	case studioActionAccountConnect:
		if prepare {
			if !studioAccountTokenPattern.MatchString(req.Provider) || req.Label == "" || len(req.Label) > 480 || req.Enabled != nil || len(req.IDs) > 0 || req.Account != "" || req.ReservePercent != nil {
				return studioAccountActionRequest{}, false
			}
		} else {
			if req.Enabled != nil || len(req.IDs) > 0 || req.Account != "" || req.ReservePercent != nil {
				return studioAccountActionRequest{}, false
			}
		}
		return req, true
	case studioActionAccountRefreshQuota, studioActionAccountReauth, studioActionAccountReview, studioActionAccountUseLauncher, studioActionAccountKeepUpdated, studioActionAccountPauseUpdates, studioActionAccountCheck, studioActionAccountRemove:
		if prepare {
			if !studioAccountTokenPattern.MatchString(req.Account) || req.Enabled != nil || len(req.IDs) > 0 || req.ReservePercent != nil {
				return studioAccountActionRequest{}, false
			}
		} else {
			if req.Enabled != nil || len(req.IDs) > 0 || req.Account != "" || req.ReservePercent != nil {
				return studioAccountActionRequest{}, false
			}
		}
		return req, true
	default:
		return studioAccountActionRequest{}, false
	}
}

func decodeStudioAccountRefresh(body io.Reader) (string, bool) {
	raw, err := io.ReadAll(body)
	if err != nil || !strictJSONObjectKeys(raw, []string{"account"}, nil) {
		return "", false
	}
	var req struct {
		Account string `json:"account"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF {
		return "", false
	}
	if !studioAccountTokenPattern.MatchString(req.Account) {
		return "", false
	}
	return req.Account, true
}

func decodeStudioAccountReauthAttempt(body io.Reader) (account, attemptID string, ok bool) {
	raw, err := io.ReadAll(body)
	if err != nil || !strictJSONObjectKeys(raw, []string{"account", "attemptId"}, nil) {
		return "", "", false
	}
	var req struct {
		Account   string `json:"account"`
		AttemptID string `json:"attemptId"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF {
		return "", "", false
	}
	if !studioAccountTokenPattern.MatchString(req.Account) || !panelAccountID.MatchString(req.AttemptID) {
		return "", "", false
	}
	return req.Account, req.AttemptID, true
}

func decodeStudioAccountConnectAttempt(body io.Reader) (provider, attemptID string, ok bool) {
	raw, err := io.ReadAll(body)
	if err != nil || !strictJSONObjectKeys(raw, []string{"provider", "attemptId"}, nil) {
		return "", "", false
	}
	var req struct {
		Provider  string `json:"provider"`
		AttemptID string `json:"attemptId"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF {
		return "", "", false
	}
	if !studioAccountTokenPattern.MatchString(req.Provider) || !panelAccountID.MatchString(req.AttemptID) {
		return "", "", false
	}
	return req.Provider, req.AttemptID, true
}

func (c *panelChanges) studioStrictPersonRefusal(session, detail string) string {
	reason := c.nonPersonSessionReason(session)
	if reason == "" {
		reason = "this Studio session was opened from a supervised or BB thread environment, not a person's terminal; open Studio from a plain terminal or relaunch LooptenderMenu from Finder"
	}
	return "refused: " + reason + ". " + detail
}

func (c *panelChanges) resolveStudioAccount(raw string) (string, string, accounts.Entry, int, string) {
	dir, err := accountsDirectory(c.reader.accountsDir)
	if err != nil {
		return "", "", accounts.Entry{}, http.StatusOK, "The accounts catalog could not be opened. Nothing was changed."
	}
	f, err := accounts.Load(dir)
	if err != nil {
		return "", "", accounts.Entry{}, http.StatusOK, "The accounts catalog could not be read. Nothing was changed."
	}
	accountID := accountOrderResolve(f, raw)
	entry := accounts.Find(&f, accountID)
	if entry == nil {
		return "", "", accounts.Entry{}, http.StatusNotFound, "No such account."
	}
	handle := f.Handle(accountID)
	if handle == "" {
		handle = accountID
	}
	return accountID, handle, *entry, 0, ""
}

func studioAccountCLICommand(action string, entry accounts.Entry) (string, string) {
	cli := filepath.Base(entry.CLI)
	if cli == "" || cli == "." || cli == string(filepath.Separator) {
		cli = entry.Provider
	}
	cmd := cli
	switch action {
	case studioActionAccountRefreshQuota:
		switch entry.Provider {
		case "codex":
			cmd = cli + " app-server (account/rateLimits/read)"
		case "claude-code":
			cmd = cli + " usage exchange (read-only, no model request)"
		case "antigravity":
			cmd = cli + " /usage (read-only plan mode)"
		case "cursor":
			cmd = "grok usage --json"
		}
	case studioActionAccountReauth, studioActionAccountConnect:
		switch entry.Provider {
		case "codex":
			cmd = cli + " login"
		case "claude-code":
			cmd = cli + " auth login"
		}
	case studioActionAccountReview:
		cmd = "none; the provider is not queried"
	case studioActionAccountCheck:
		switch entry.Provider {
		case "codex":
			cmd = cli + " login status"
		case "claude-code":
			cmd = cli + " auth status"
		}
	}
	return cli, cmd
}

func studioAccountCLIContextLine(action string, entry accounts.Entry) dockText {
	cli, cmd := studioAccountCLICommand(action, entry)
	provider := studioProviderName(entry.Provider)
	return txt(fmt.Sprintf("Reviewed CLI context: %s · %s (%s, %s) — command: %s.", provider, entry.Label, cli, entry.Mode, cmd))
}

func studioAccountCLISummary(action string, entry accounts.Entry) string {
	_, cmd := studioAccountCLICommand(action, entry)
	provider := studioProviderName(entry.Provider)
	if action == studioActionAccountReauth {
		return fmt.Sprintf("Start isolated sign-in for %s (%s · %s, %s).", entry.Label, provider, cmd, entry.Mode)
	}
	if action == studioActionAccountReview {
		return fmt.Sprintf("Review the selection for %s (%s, %s) in this Studio's environment.", entry.Label, provider, entry.Mode)
	}
	return fmt.Sprintf("Refresh read-only quota for %s (%s · %s, %s).", entry.Label, provider, cmd, entry.Mode)
}

func studioAccountReviewDetails(entry accounts.Entry) []dockText {
	cli, _ := studioAccountCLICommand(studioActionAccountReview, entry)
	lines := []dockText{
		txt("Rebinds this unchanged selection to this Studio's startup environment."),
		txt("Provider and label stay: " + studioProviderName(entry.Provider) + " · " + entry.Label + " (" + entry.Mode + ")."),
	}
	if entry.Mode != "externally_managed" {
		lines = append(lines, txt("Program, working directory and account directory stay as selected: "+cli+"."))
	}
	return append(lines, txt("Creates a new selection revision and clears previous login and plan observations. No provider is queried and quota is not refreshed; review that read separately afterward."))
}

func (c *panelChanges) prepareStudioAccountCLI(session, action, accountID, handle string, entry accounts.Entry) panelChangeReply {
	who := c.studioAccountWho(session)
	var inner panelChangeReply
	switch action {
	case studioActionAccountRefreshQuota:
		inner = c.prepareAccountQuota(session, accountID)
	case studioActionAccountReview:
		inner = c.prepareAccountSelection(session, accountID)
	default:
		inner = c.prepareAccountConnect(session, accountID)
	}
	if inner.Preview == nil {
		return inner
	}
	f, ok := c.take(inner.Preview.Form)
	if !ok {
		return studioAccountRefused("A review could not be created. Nothing was changed.")
	}
	f.key = "studio-accounts"
	f.action = action
	f.studioAccounts = &panelStudioAccountReview{action: action, who: who, accountID: accountID, accountLabel: entry.Label}
	c.keep(inner.Preview.Form, f)
	contextLine := studioAccountCLIContextLine(action, entry)
	inner.Preview.Action = action
	inner.Preview.Key = handle
	inner.Preview.Summary = studioAccountCLISummary(action, entry)
	inner.Preview.Details = inner.Preview.Lines
	if action == studioActionAccountReview {
		inner.Preview.Details = studioAccountReviewDetails(entry)
	}
	inner.Preview.Lines = []dockText{contextLine}
	if action == studioActionAccountReview {
		inner.Preview.Lines = append(inner.Preview.Lines, caveat("Account identity is not verified: this Studio's environment may sign in differently from another terminal."))
	}
	return inner
}

func (c *panelChanges) prepareStudioAccountConnect(session, provider, label string) panelChangeReply {
	if provider == "antigravity" {
		return connectRefused(accountConnectAntigravity)
	}
	if !panelConnectSupported(provider) {
		return connectRefused("Isolated sign-in is not supported for this provider on this system. No sign-in was started.")
	}
	if !accountConnectEnvironmentAllowed(c.quotaEnv) {
		return connectRefused("This selection, executable, or authentication environment cannot be isolated. No sign-in was started.")
	}
	dir, err := accountsDirectory(c.reader.accountsDir)
	if err != nil {
		return connectRefused("The accounts catalog could not be opened. No sign-in was started.")
	}
	catalog, err := accounts.Load(dir)
	if err != nil {
		return connectRefused("The accounts catalog could not be read. No sign-in was started.")
	}
	if !accounts.Text(label, 120) || strings.TrimSpace(label) != label {
		return connectRefused("Choose a label of plain text up to 120 UTF-8 bytes, with no space at either end. No sign-in was started.")
	}
	if len(catalog.Entries) >= accounts.MaxEntries {
		return connectRefused("The accounts catalog is full. No sign-in was started.")
	}
	if !accountConnectLabelAvailable(catalog, label) {
		return connectRefused(fmt.Sprintf("Another account is already labelled %q. Choose another label. No sign-in was started.", label))
	}
	ctx, cancel := context.WithTimeout(c.ctx, 5*time.Second)
	defer cancel()
	admit := c.connectAdmit
	if admit == nil {
		admit = accountConnectDigest
	}
	var (
		s               accountQuotaSelection
		digest          string
		found           bool
		hasSameProvider bool
	)
	for _, e := range catalog.Entries {
		if e.Provider != provider {
			continue
		}
		hasSameProvider = true
		if found || e.CLI == "" || e.Workdir == "" {
			continue
		}
		cand, err := accountSelectionForReview(dir, e.ID, c.quotaEnv)
		if err != nil {
			continue
		}
		d, err := admit(ctx, cand.Entry)
		if err != nil {
			continue
		}
		s, digest, found = cand, d, true
	}
	if !found {
		cand, err := accountConnectDiscoverStandalone(dir, provider, c.quotaEnv)
		if err == nil {
			if d, err := admit(ctx, cand.Entry); err == nil {
				s, digest, found = cand, d, true
			}
		}
	}
	if !found {
		return connectRefused("This selection, executable, or authentication environment cannot be isolated. No sign-in was started.")
	}
	token, err := panelRandom(32)
	if err != nil {
		return connectRefused("A review could not be created. No sign-in was started.")
	}
	attemptID, err := panelRandom(16)
	if err != nil {
		return connectRefused("A review could not be created. No sign-in was started.")
	}
	expires := c.now().UTC().Add(panelHoldFormTTL)
	c.keep(token, panelForm{
		session: session,
		key:     "studio-accounts",
		action:  studioActionAccountConnect,
		expires: expires,
		connect: &panelAccountConnectReview{selection: s, caller: c.caller, digest: digest, label: label, attemptID: attemptID},
		studioAccounts: &panelStudioAccountReview{
			action:       studioActionAccountConnect,
			who:          c.studioAccountWho(session),
			accountID:    s.Entry.ID,
			accountLabel: label,
		},
	})
	cli, cmd := studioAccountCLICommand(studioActionAccountConnect, s.Entry)
	providerName := studioProviderName(provider)
	title := "Connect " + providerName + " account: " + label + "?"
	if hasSameProvider {
		title = "Connect another account: " + label + "?"
	}
	publication := "Only after verified sign-in will a new row named " + label + " be added. Existing credentials, other accounts, routes and defaults are retained. This does not connect a BB provider account."
	if s.Entry.ID != "" {
		publication = "Only after verified sign-in will a new row named " + label + " be added. The template row " + s.Entry.Label + " and its selected context remain unchanged. Existing credentials, routes and defaults are retained. This does not connect a BB provider account."
	}
	lines := []dockText{
		txt(fmt.Sprintf("Reviewed CLI context: %s · %s (%s, explicit_directory) — command: %s.", providerName, label, cli, cmd)),
	}
	if hasSameProvider {
		lines = append(lines, caveat(accountConnectIdentityNote+" Check your provider's plan terms for each subscription you connect."))
	}
	details := []dockText{
		txt("Starts the provider's own sign-in in a new private account context and shows its sign-in address here: open it, or copy it into the browser profile you sign in with. Complete sign-in personally. After sign-in, the account's sign-in is checked and its usage read once; no model request is made."),
		txt(accountConnectChoices),
		txt(publication),
		txt(accountConnectUsageNote),
		txt("A lost reply never restarts sign-in. Cancel stops this owned attempt; provider-written credentials may remain in its private context. Manual-code or organization-required terminal flows may need a terminal."),
	}
	return panelChangeReply{Preview: &panelPreview{
		AttemptID: attemptID,
		Action:    studioActionAccountConnect,
		Key:       provider,
		Title:     title,
		Summary:   fmt.Sprintf("Start isolated sign-in to add %s (%s · %s, explicit_directory).", label, providerName, cmd),
		Lines:     lines,
		Details:   details,
		Confirm:   "Start provider sign-in",
		Form:      token,
		ExpiresAt: expires,
		Lost:      "The sign-in start reply was lost. Do not start again automatically; inspect Accounts before a new review.",
		Refused:   "Sign-in was not started.",
	}}
}

func (c *panelChanges) prepareStudioAccountPauseUpdates(session, accountID, handle string, entry accounts.Entry) panelChangeReply {
	inner := c.prepareAccountUsageUpdates(session, accountID, panelAccountUsageDisable)
	if inner.Preview == nil {
		return inner
	}
	f, ok := c.take(inner.Preview.Form)
	if !ok {
		return studioAccountRefused("A review could not be created. Usage update settings were not changed.")
	}
	f.key = "studio-accounts"
	f.action = studioActionAccountPauseUpdates
	f.studioAccounts = &panelStudioAccountReview{action: studioActionAccountPauseUpdates, who: c.studioAccountWho(session), accountID: accountID, accountLabel: entry.Label}
	c.keep(inner.Preview.Form, f)
	inner.Preview.Action = studioActionAccountPauseUpdates
	inner.Preview.Key = handle
	inner.Preview.Summary = fmt.Sprintf("Pause automatic usage updates for %s (%s).", entry.Label, studioProviderName(entry.Provider))
	return inner
}

func (c *panelChanges) prepareStudioAccountRemove(session, accountID, handle string, entry accounts.Entry) panelChangeReply {
	inner := c.prepareAccountRemove(session, accountID)
	if inner.Preview == nil {
		return inner
	}
	f, ok := c.take(inner.Preview.Form)
	if !ok {
		return studioAccountRefused("A removal review could not be prepared. Nothing was removed.")
	}
	f.key = "studio-accounts"
	f.action = studioActionAccountRemove
	f.studioAccounts = &panelStudioAccountReview{action: studioActionAccountRemove, who: c.studioAccountWho(session), accountID: accountID, accountLabel: entry.Label}
	c.keep(inner.Preview.Form, f)
	inner.Preview.Action = studioActionAccountRemove
	inner.Preview.Key = handle
	inner.Preview.Summary = fmt.Sprintf("Remove %s (%s) from the account catalog.", entry.Label, studioProviderName(entry.Provider))
	return inner
}

func (c *panelChanges) serveStudioAccounts(w http.ResponseWriter, r *http.Request, rest, session string) {
	step := strings.TrimPrefix(rest, studioAccountsPrefix)
	if r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	if step == "refresh" || step == "check" {
		account, ok := decodeStudioAccountRefresh(http.MaxBytesReader(w, r.Body, panelMaxBody))
		if !ok {
			http.Error(w, "refused", http.StatusBadRequest)
			return
		}
		value, want := r.Header.Get(panelFormHeader), c.prepareValue(session)
		if len(value) != len(want) || subtle.ConstantTimeCompare([]byte(value), []byte(want)) != 1 {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		if c.studioAccountWho(session).Caller != "person" {
			refusal := "Only a person's local Studio session can refresh account quota."
			if step == "check" {
				refusal = "Only a person's local Studio session can check an account's sign-in. Nothing was run."
			}
			http.Error(w, c.studioStrictPersonRefusal(session, refusal), http.StatusForbidden)
			return
		}
		accountID, _, _, status, msg := c.resolveStudioAccount(account)
		if status == http.StatusNotFound {
			http.Error(w, msg, http.StatusNotFound)
			return
		}
		var reply panelChangeReply
		switch {
		case msg != "":
			reply = studioAccountRefused(msg)
		case step == "check":
			reply = c.studioAccountCheck(accountID)
		default:
			reply = c.refreshAccountQuotaDirect(accountID)
		}
		reply.SchemaVersion = 1
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(reply)
		return
	}
	if step == "reauth/status" || step == "reauth/cancel" {
		account, attemptID, ok := decodeStudioAccountReauthAttempt(http.MaxBytesReader(w, r.Body, panelMaxBody))
		if !ok {
			http.Error(w, "refused", http.StatusBadRequest)
			return
		}
		value, want := r.Header.Get(panelFormHeader), c.prepareValue(session)
		if len(value) != len(want) || subtle.ConstantTimeCompare([]byte(value), []byte(want)) != 1 {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		if c.studioAccountWho(session).Caller != "person" {
			http.Error(w, c.studioStrictPersonRefusal(session, "Only a person's local Studio session can inspect or cancel account sign-in."), http.StatusForbidden)
			return
		}
		accountID, _, _, status, msg := c.resolveStudioAccount(account)
		if status == http.StatusNotFound {
			http.Error(w, msg, http.StatusNotFound)
			return
		}
		var reply panelChangeReply
		if msg != "" {
			reply = studioAccountRefused(msg)
		} else {
			reply = c.readAccountConnect(session, accountID, attemptID, step == "reauth/cancel")
		}
		reply.SchemaVersion = 1
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(reply)
		return
	}
	if step == "connect/status" || step == "connect/cancel" {
		provider, attemptID, ok := decodeStudioAccountConnectAttempt(http.MaxBytesReader(w, r.Body, panelMaxBody))
		if !ok {
			http.Error(w, "refused", http.StatusBadRequest)
			return
		}
		value, want := r.Header.Get(panelFormHeader), c.prepareValue(session)
		if len(value) != len(want) || subtle.ConstantTimeCompare([]byte(value), []byte(want)) != 1 {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		if c.studioAccountWho(session).Caller != "person" {
			http.Error(w, c.studioStrictPersonRefusal(session, "Only a person's local Studio session can inspect or cancel account sign-in."), http.StatusForbidden)
			return
		}
		reply := c.readAccountConnectProvider(session, provider, attemptID, step == "connect/cancel")
		reply.SchemaVersion = 1
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(reply)
		return
	}
	if step != "prepare" && step != "confirm" {
		http.NotFound(w, r)
		return
	}
	req, ok := decodeStudioAccountRequest(http.MaxBytesReader(w, r.Body, panelMaxBody), step == "prepare")
	if !ok {
		http.Error(w, "refused", http.StatusBadRequest)
		return
	}
	strictPersonAction := req.Action == studioActionAccountRefreshQuota || req.Action == studioActionAccountReauth || req.Action == studioActionAccountConnect || req.Action == studioActionAccountReview ||
		req.Action == studioActionAccountUseLauncher || req.Action == studioActionAccountKeepUpdated || req.Action == studioActionAccountPauseUpdates || req.Action == studioActionAccountCheck || req.Action == studioActionAccountRemove || studioHoldAction(req.Action)
	strictPersonDetail := "Only a person's local Studio session can refresh account quota, review a selection or re-authenticate an account."
	if req.Action == studioActionAccountPauseUpdates {
		strictPersonDetail = "Only a person's local Studio session can pause automatic usage updates. Usage update settings were not changed."
	}
	if req.Action == studioActionAccountRemove {
		strictPersonDetail = "Only a person's local Studio session can remove an account from the catalog. Nothing was removed."
	}
	if studioHoldAction(req.Action) {
		strictPersonDetail = studioHoldPersonOnly
	}
	if req.Action == studioActionAccountConnect {
		strictPersonDetail = "Only a person's local Studio session can connect a new account. No sign-in was started."
	}
	var reply panelChangeReply
	if step == "prepare" {
		value, want := r.Header.Get(panelFormHeader), c.prepareValue(session)
		if len(value) != len(want) || subtle.ConstantTimeCompare([]byte(value), []byte(want)) != 1 {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		if strictPersonAction {
			if c.studioAccountWho(session).Caller != "person" {
				http.Error(w, c.studioStrictPersonRefusal(session, strictPersonDetail), http.StatusForbidden)
				return
			}
			if studioHoldAction(req.Action) {
				reply = c.prepareStudioHold(session, req)
			} else if req.Action == studioActionAccountConnect {
				reply = c.prepareStudioAccountConnect(session, req.Provider, req.Label)
			} else {
				accountID, handle, entry, status, msg := c.resolveStudioAccount(req.Account)
				if status == http.StatusNotFound {
					http.Error(w, msg, http.StatusNotFound)
					return
				}
				switch {
				case msg != "":
					reply = studioAccountRefused(msg)
				case req.Action == studioActionAccountUseLauncher:
					reply = c.prepareStudioLauncher(session, accountID, handle, entry)
				case req.Action == studioActionAccountKeepUpdated:
					reply = c.prepareStudioKeepUpdated(session, accountID, handle, entry)
				case req.Action == studioActionAccountPauseUpdates:
					reply = c.prepareStudioAccountPauseUpdates(session, accountID, handle, entry)
				case req.Action == studioActionAccountCheck:
					reply = c.prepareStudioCheck(session, accountID, handle, entry)
				case req.Action == studioActionAccountRemove:
					reply = c.prepareStudioAccountRemove(session, accountID, handle, entry)
				default:
					reply = c.prepareStudioAccountCLI(session, req.Action, accountID, handle, entry)
				}
			}
		} else {
			reply = c.prepareStudioAccount(session, req)
		}
	} else {
		if strictPersonAction && c.studioAccountWho(session).Caller != "person" {
			http.Error(w, c.studioStrictPersonRefusal(session, strictPersonDetail), http.StatusForbidden)
			return
		}
		reply = c.confirmStudioAccount(session, req.Action, r.Header.Get(panelFormHeader))
	}
	reply.SchemaVersion = 1
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(reply)
}

func studioAccountRefused(text string) panelChangeReply {
	return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: text}}
}

func (c *panelChanges) studioNonPersonRefused(session, detail string) panelChangeReply {
	reason := c.nonPersonSessionReason(session)
	if reason == "" {
		reason = "this Studio session was opened from a supervised or BB thread environment, not a person's terminal; open Studio from a plain terminal or relaunch LooptenderMenu from Finder"
	}
	return studioAccountRefused("refused: " + reason + ". " + detail)
}

func (c *panelChanges) planProjectedStandardRoutes(order []string) (*routeChangeRequest, []dockText, int, *panelResult) {
	path, err := config.StandardRoutesPath()
	if err != nil {
		return nil, nil, 0, &panelResult{Outcome: "refused", Text: "The standard route list cannot be used (" + config.RoutesProblem(err) + "). Nothing was changed."}
	}
	std, err := config.LoadRoutes(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, 0, nil
	}
	if err != nil {
		return nil, nil, 0, &panelResult{Outcome: "refused", Text: "The standard route list could not be read (" + config.RoutesProblem(err) + "). Nothing was changed."}
	}
	if std == nil || len(std.Routes) == 0 {
		return nil, nil, 0, nil
	}
	projected := accounts.ProjectRouteOrder(order, std.Routes)
	var currentOrder []string
	var disabled []string
	for _, rt := range std.Routes {
		currentOrder = append(currentOrder, rt.ID)
		if rt.Disabled {
			disabled = append(disabled, rt.ID)
		}
	}
	if slices.Equal(currentOrder, projected) {
		return nil, []dockText{txt("No route moves: routes only trade places within a provider, and the standard route list already has each provider's routes in this account order. Moving an account across providers changes no route.")}, 0, nil
	}
	req := routeChangeRequest{
		op:       "ladder",
		order:    projected,
		disabled: disabled,
		caller:   c.caller,
		source:   "panel",
		registry: c.registry,
		now:      c.now().UTC(),
	}
	out, _ := routeChange(req, false)
	if out.Refusal != nil {
		return nil, nil, 0, &panelResult{Outcome: "refused", Text: "The standard route list could not be updated (" + out.Refusal.Code + "). Nothing was changed."}
	}
	if out.Outcome != "preview" {
		return nil, nil, 0, nil
	}
	req.expect = out.Expect
	lines := []dockText{txt("Standard route order updates to: " + strings.Join(projected, " → ") + ".")}
	if len(out.Loops) > 0 {
		names := make([]string, 0, len(out.Loops))
		for _, lp := range out.Loops {
			names = append(names, lp.Loop)
		}
		lines = append(lines, txt(fmt.Sprintf("Applies at the next check to %d following loop(s): %s.", len(names), strings.Join(names, ", "))))
	}
	return &req, lines, len(out.Loops), nil
}

func (c *panelChanges) prepareStudioAccount(session string, req studioAccountActionRequest) panelChangeReply {
	dir, err := accountsDirectory(c.reader.accountsDir)
	if err != nil {
		return studioAccountRefused("The accounts catalog could not be opened. Nothing was changed.")
	}
	who := c.studioAccountWho(session)
	person := who.Caller == "person"
	review := &panelStudioAccountReview{action: req.Action, who: who}
	var title, confirm string
	var lines []dockText
	recorded := txt("Recorded as made by " + panelTimingCallerWords[who.Caller] + ", from the panel, with the time.")

	switch req.Action {
	case studioActionSwitching:
		if !person {
			return c.studioNonPersonRefused(session, "Only a person can turn subscription switching on or off. Nothing was changed.")
		}
		want := *req.Enabled
		plan, outcome, refusal, key := routerSwitchingPrepare(c.readerContext(), c.reader.routerDir, c.reader.accountsDir, want)
		if refusal != "" {
			r := &panelResult{Outcome: outcome, Text: refusal, Lines: plan}
			if outcome == "needs_default_login" {
				r.Choices = routerDefaultLoginChoices(c.reader.routerDir, c.reader.accountsDir)
			}
			return panelChangeReply{Result: r}
		}
		review.switchingOn = want
		review.switchingKey = key
		if want {
			title, confirm = "Turn on subscription switching?", "Turn on"
		} else {
			title, confirm = "Turn off subscription switching?", "Turn off"
		}
		for _, l := range plan {
			if l == routerPlanTermsLine {
				lines = append(lines, caveat(l))
				continue
			}
			lines = append(lines, txt(l))
		}
	case studioActionAddDefaultLogin, studioActionAddToRouterSet:
		if !person {
			return c.studioNonPersonRefused(session, "Only a person can add an account for subscription switching. Nothing was changed.")
		}
		kind := routerNeedRouterSet
		if req.Action == studioActionAddDefaultLogin {
			kind = routerNeedDefaultLogin
		}
		plan, outcome, refusal, key := routerSwitchingAddPrepare(c.readerContext(), c.reader.routerDir, c.reader.accountsDir, kind, req.Label, req.Account)
		if refusal != "" {
			return panelChangeReply{Result: &panelResult{Outcome: outcome, Text: refusal}}
		}
		review.addLabel, review.addAccount, review.addKey = req.Label, req.Account, key
		switch {
		case kind == routerNeedDefaultLogin && req.Account != "":
			title, confirm = "Use this account for the default login?", "Use it"
		case kind == routerNeedDefaultLogin:
			title, confirm = "Add the default login as an account?", "Add account"
		default:
			title, confirm = "Add this account to the router's set?", "Add to the set"
		}
		lines = append(lines, plan...)
	case studioActionSetDefaultLogin, studioActionClearDefaultLogin:
		if !person {
			return c.studioNonPersonRefused(session, "Only a person can change which account is the default login. Nothing was changed.")
		}
		clear := req.Action == studioActionClearDefaultLogin
		plan, result, key := routerDefaultLoginMarkPrepare(c.reader.routerDir, c.reader.accountsDir, req.Account, clear)
		if result != nil {
			return panelChangeReply{Result: result}
		}
		review.markAccount, review.markKey = req.Account, key
		if clear {
			title, confirm = "Clear the default login mark?", "Clear it"
		} else {
			title, confirm = "Use this account for the default login?", "Use it"
		}
		lines = append(lines, plan...)
	case studioActionDefaultRouteOrder:
		if !person {
			return c.studioNonPersonRefused(session, "Only a person can change whether Accounts order drives the default route order. Nothing was changed.")
		}
		routing, err := accounts.LoadRouting(dir)
		if err != nil {
			return studioAccountRefused("The account routing setting could not be read. Nothing was changed.")
		}
		want := *req.Enabled
		if routing.DefaultRouteOrder == want {
			state := "off"
			if want {
				state = "on"
			}
			return panelChangeReply{Result: &panelResult{Outcome: "unchanged", Text: "Accounts default route order is already " + state + ". Nothing was changed."}}
		}
		review.beforeDefault = routing.DefaultRouteOrder
		review.afterDefault = want
		if want {
			title, confirm = "Use Accounts order as the default route order?", "Enable default route order"
			lines = []dockText{
				txt("Reordering accounts on the Accounts page will update routes.yaml for every loop following the standard route list."),
				txt("Loops with their own fallbacks.yaml or pinned routes are unaffected. Changes apply at the next check, never mid-turn."),
			}
			if f, err := accounts.Load(dir); err == nil {
				saved, _ := accounts.LoadOrder(dir)
				ordered := accounts.Ordered(f, saved)
				rreq, rlines, affected, refused := c.planProjectedStandardRoutes(ordered)
				if refused != nil {
					return panelChangeReply{Result: refused}
				}
				review.routeReq = rreq
				review.routeLoopAffected = affected
				lines = append(lines, rlines...)
			}
		} else {
			title, confirm = "Stop linking Accounts order to the default route order?", "Disable default route order"
			lines = []dockText{
				txt("Accounts order returns to display-only. Existing routes.yaml and all loops stay as they are."),
			}
		}

	case studioActionAccountOrder:
		if !person {
			return c.studioNonPersonRefused(session, "Only a person can reorder accounts. Nothing was changed.")
		}
		f, err := accounts.Load(dir)
		if err != nil {
			return studioAccountRefused("The accounts catalog could not be read. Nothing was changed.")
		}
		seen := map[string]bool{}
		resolved := make([]string, 0, len(req.IDs))
		for _, rawID := range req.IDs {
			got := accountOrderResolve(f, rawID)
			if got == "" || seen[got] {
				return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "The account list changed. Read it again, then reorder again.", Retry: true}}
			}
			seen[got] = true
			resolved = append(resolved, got)
		}
		saved, _ := accounts.LoadOrder(dir)
		current := accounts.Ordered(f, saved)
		full := append([]string{}, resolved...)
		for _, id := range current {
			if !seen[id] {
				full = append(full, id)
			}
		}
		routing, err := accounts.LoadRouting(dir)
		if err != nil {
			return studioAccountRefused("The account routing setting could not be read. Nothing was changed.")
		}
		review.beforeDefault = routing.DefaultRouteOrder
		review.resolvedIDs = full
		if slices.Equal(current, full) && !routing.DefaultRouteOrder {
			return panelChangeReply{Result: &panelResult{Outcome: "unchanged", Text: "Accounts are already in that order. Nothing was changed."}}
		}
		title, confirm = "Save new account priority order?", "Save order"
		if routing.DefaultRouteOrder {
			lines = []dockText{txt("Saves the new account order and projects it onto the standard route list (routes.yaml), within each provider.")}
			rreq, rlines, affected, refused := c.planProjectedStandardRoutes(full)
			if refused != nil {
				return panelChangeReply{Result: refused}
			}
			review.routeReq = rreq
			review.routeLoopAffected = affected
			lines = append(lines, rlines...)
		} else {
			lines = []dockText{txt("Display order only: routes.yaml and loops are not changed until default route order is enabled.")}
		}

	case studioActionAccountReserve:
		f, err := accounts.Load(dir)
		if err != nil {
			return studioAccountRefused("The accounts catalog could not be read. Nothing was changed.")
		}
		accountID := accountOrderResolve(f, req.Account)
		entry := accounts.Find(&f, accountID)
		if entry == nil {
			return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "That account is no longer in the catalog. Read Accounts again.", Retry: true}}
		}
		reserves, err := accounts.LoadReserves(dir)
		if err != nil {
			return studioAccountRefused("The personal usage reserves file could not be read. Nothing was changed.")
		}
		before := reserves.Reserves[accountID]
		after := *req.ReservePercent
		if before == after {
			return panelChangeReply{Result: &panelResult{Outcome: "unchanged", Text: fmt.Sprintf("Personal reserve for %s is already %d%%. Nothing was changed.", entry.Label, after)}}
		}
		if after < before && !person {
			return c.studioNonPersonRefused(session, "Only a person can lower a personal usage reserve; raising it works here. Nothing was changed.")
		}
		review.accountID = accountID
		review.accountLabel = entry.Label
		review.beforeReserve = before
		review.afterReserve = after
		title = fmt.Sprintf("Change personal usage reserve for %s?", entry.Label)
		confirm = "Save personal reserve"
		lines = []dockText{
			txt(fmt.Sprintf("Personal reserve: %d%% → %d%% across all reported windows on %s.", before, after, entry.Label)),
			txt("Evaluated against fresh structured window readings only; missing or stale readings never trigger a move."),
		}
	}

	lines = append(lines, recorded)
	value, err := panelRandom(32)
	if err != nil {
		return studioAccountRefused("A review could not be created. Nothing was changed.")
	}
	expires := c.now().Add(panelHoldFormTTL)
	c.keep(value, panelForm{session: session, key: "studio-accounts", action: req.Action, expires: expires, studioAccounts: review})
	return panelChangeReply{Preview: &panelPreview{Action: req.Action, Key: "accounts", Title: title, Lines: lines, Confirm: confirm, Form: value, ExpiresAt: expires}}
}

func (c *panelChanges) confirmStudioAccount(session, action, value string) panelChangeReply {
	f, ok := c.take(value)
	if !ok || f.session != session || f.key != "studio-accounts" || f.action != action || f.studioAccounts == nil || !c.now().Before(f.expires) {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This review expired, was already used, or belongs to another page. Review again; nothing was changed.", Retry: true}}
	}
	review := f.studioAccounts
	dir, err := accountsDirectory(c.reader.accountsDir)
	if err != nil {
		return studioAccountRefused("The accounts catalog could not be opened. Nothing was changed.")
	}
	person := c.studioAccountWho(session).Caller == "person"
	now := c.now().UTC()

	switch action {
	case studioActionSwitching:
		if !person {
			return c.studioNonPersonRefused(session, "Only a person can turn subscription switching on or off. Nothing was changed.")
		}
		text, outcome := routerSwitchingApply(c.readerContext(), c.reader.routerDir, c.reader.accountsDir, review.switchingOn, review.switchingKey)
		c.reader.forget()
		return panelChangeReply{Result: &panelResult{Outcome: outcome, Text: text, Retry: outcome == "review_again"}}
	case studioActionAddDefaultLogin, studioActionAddToRouterSet:
		if !person {
			return c.studioNonPersonRefused(session, "Only a person can add an account for subscription switching. Nothing was changed.")
		}
		kind := routerNeedRouterSet
		if action == studioActionAddDefaultLogin {
			kind = routerNeedDefaultLogin
		}
		text, outcome := routerSwitchingAddApply(c.readerContext(), c.reader.routerDir, c.reader.accountsDir, kind, review.addLabel, review.addAccount, review.addKey)
		c.reader.forget()
		return panelChangeReply{Result: &panelResult{Outcome: outcome, Text: text, Retry: outcome == "review_again"}}
	case studioActionSetDefaultLogin, studioActionClearDefaultLogin:
		if !person {
			return c.studioNonPersonRefused(session, "Only a person can change which account is the default login. Nothing was changed.")
		}
		text, outcome := routerDefaultLoginMarkApply(c.reader.routerDir, c.reader.accountsDir, review.markAccount, review.markKey, action == studioActionClearDefaultLogin)
		c.reader.forget()
		return panelChangeReply{Result: &panelResult{Outcome: outcome, Text: text, Retry: outcome == "review_again"}}
	case studioActionDefaultRouteOrder:
		if !person {
			return c.studioNonPersonRefused(session, "Only a person can change whether Accounts order drives the default route order. Nothing was changed.")
		}
		routing, err := accounts.LoadRouting(dir)
		if err != nil {
			return studioAccountRefused("The account routing setting could not be read. Nothing was changed.")
		}
		if routing.DefaultRouteOrder != review.beforeDefault {
			return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "The account routing setting changed since this review. Review again; nothing was changed.", Retry: true}}
		}
		if review.routeReq != nil {
			out, _ := routeChange(*review.routeReq, true)
			if out.Outcome == "review_again" {
				return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "The standard route list or a following loop changed since this review. Review again; nothing was changed.", Retry: true}}
			}
			if out.Refusal != nil {
				return studioAccountRefused("The standard route list could not be updated (" + out.Refusal.Code + "). Nothing was changed.")
			}
		}
		if _, _, err := accounts.SetDefaultRouteOrder(dir, review.afterDefault, review.who, now); err != nil {
			if review.routeReq != nil {
				return studioAccountRefused("The standard route list was updated, but the account routing setting could not be saved. Inspect routes.yaml and review again.")
			}
			if errors.Is(err, lock.ErrHeld) {
				return studioAccountRefused("Another routing change is running. Try again.")
			}
			return studioAccountRefused("The account routing setting could not be saved.")
		}
		c.reader.forget()
		if review.afterDefault {
			return panelChangeReply{Result: &panelResult{Outcome: "done", Text: "Accounts order now drives the default route order."}}
		}
		return panelChangeReply{Result: &panelResult{Outcome: "done", Text: "Accounts order is now display-only."}}

	case studioActionAccountOrder:
		if !person {
			return c.studioNonPersonRefused(session, "Only a person can reorder accounts. Nothing was changed.")
		}
		cat, err := accounts.Load(dir)
		if err != nil {
			return studioAccountRefused("The accounts catalog could not be read. Nothing was changed.")
		}
		for _, id := range review.resolvedIDs {
			if accounts.Find(&cat, id) == nil {
				return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "The account list changed since this review. Read it again, then reorder again.", Retry: true}}
			}
		}
		routing, err := accounts.LoadRouting(dir)
		if err != nil {
			return studioAccountRefused("The account routing setting could not be read. Nothing was changed.")
		}
		if routing.DefaultRouteOrder != review.beforeDefault {
			return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "The default route order toggle changed since this review. Review again; nothing was changed.", Retry: true}}
		}
		if review.routeReq != nil {
			out, _ := routeChange(*review.routeReq, true)
			if out.Outcome == "review_again" {
				return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "The standard route list or a following loop changed since this review. Review again; nothing was changed.", Retry: true}}
			}
			if out.Refusal != nil {
				return studioAccountRefused("The standard route list could not be updated (" + out.Refusal.Code + "). Nothing was changed.")
			}
		}
		if _, err := accounts.SetOrder(dir, review.resolvedIDs); err != nil {
			if review.routeReq != nil {
				return studioAccountRefused("The standard route list was updated, but display-order.json could not be saved. Inspect Accounts and review again.")
			}
			switch {
			case errors.Is(err, lock.ErrHeld):
				return studioAccountRefused("Another order change is running. Try again.")
			case errors.Is(err, accounts.ErrChanged):
				return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "The account list changed. Read it again, then reorder again.", Retry: true}}
			}
			return studioAccountRefused("The account order could not be saved.")
		}
		c.reader.forget()
		if review.beforeDefault && review.routeReq != nil {
			return panelChangeReply{Result: &panelResult{Outcome: "done", Text: "Account priority order saved and projected to the standard route list."}}
		}
		if review.beforeDefault {
			return panelChangeReply{Result: &panelResult{Outcome: "done", Text: "Account priority order saved. The standard route list needed no change."}}
		}
		return panelChangeReply{Result: &panelResult{Outcome: "done", Text: "Order saved. " + accountOrderNote}}

	case studioActionAccountReserve:
		if review.afterReserve < review.beforeReserve && !person {
			return c.studioNonPersonRefused(session, "Only a person can lower a personal usage reserve. Nothing was changed.")
		}
		if _, _, err := accounts.SetReserveFrom(dir, review.accountID, review.beforeReserve, review.afterReserve, person, review.who, now); err != nil {
			switch {
			case errors.Is(err, accounts.ErrReserveMoved):
				return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "The personal usage reserve changed since this review. Review again; nothing was changed.", Retry: true}}
			case errors.Is(err, accounts.ErrPersonRequired):
				return c.studioNonPersonRefused(session, "Only a person can lower a personal usage reserve. Nothing was changed.")
			case errors.Is(err, accounts.ErrChanged):
				return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "That account is no longer in the catalog. Read Accounts again.", Retry: true}}
			case errors.Is(err, lock.ErrHeld):
				return studioAccountRefused("Another reserve change is running. Try again.")
			}
			return studioAccountRefused("The personal usage reserve could not be saved.")
		}
		c.reader.forget()
		return panelChangeReply{Result: &panelResult{Outcome: "done", Text: fmt.Sprintf("Personal reserve for %s set to %d%%.", review.accountLabel, review.afterReserve)}}

	case studioActionAccountRefreshQuota:
		if !person {
			return c.studioNonPersonRefused(session, "Only a person's local Studio session can refresh account quota. Nothing was refreshed.")
		}
		if f.quota == nil {
			return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This quota review expired, changed, or was already used. Review again.", Retry: true}}
		}
		return c.executeAccountQuota(review.accountID, f.quota)

	case studioActionAccountReview:
		if !person {
			return c.studioNonPersonRefused(session, "Only a person's local Studio session can review a selection. Nothing was updated.")
		}
		if f.selection == nil {
			return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This selection review expired, changed, or was already used. Review again.", Retry: true}}
		}
		f.key, f.action = review.accountID, panelAccountSelectionAction
		c.keep(value, f)
		return c.confirmAccountSelection(session, review.accountID, value)

	case studioActionClearAccountHold, studioActionClearRestriction, studioActionNarrowRestriction:
		if !person {
			return c.studioNonPersonRefused(session, studioHoldPersonOnly)
		}
		return c.confirmStudioHold(dir, action, review.hold)

	case studioActionAccountRemove:
		if !person {
			return c.studioNonPersonRefused(session, "Only a person's local Studio session can remove an account from the catalog. Nothing was removed.")
		}
		if f.remove == nil {
			return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This account removal review expired, changed, or was already used. Review again.", Retry: true}}
		}
		f.key, f.action = review.accountID, panelAccountRemoveAction
		c.keep(value, f)
		return c.confirmAccountRemove(session, review.accountID, value)

	case studioActionAccountUseLauncher:
		if !person {
			return c.studioNonPersonRefused(session, "Only a person's local Studio session can change an account's program. Nothing was changed.")
		}
		return c.confirmStudioLauncher(review)

	case studioActionAccountKeepUpdated:
		if !person {
			return c.studioNonPersonRefused(session, "Only a person's local Studio session can turn usage updates on. Nothing was changed.")
		}
		if f.quota == nil {
			return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This review expired, changed, or was already used. Review again.", Retry: true}}
		}
		return c.confirmStudioKeepUpdated(session, value, f)

	case studioActionAccountPauseUpdates:
		if !person {
			return c.studioNonPersonRefused(session, "Only a person's local Studio session can pause automatic usage updates. Usage update settings were not changed.")
		}
		f.key, f.action = review.accountID, panelAccountUsageDisable
		c.keep(value, f)
		return c.confirmAccountUsageUpdates(session, review.accountID, panelAccountUsageDisable, value)

	case studioActionAccountCheck:
		if !person {
			return c.studioNonPersonRefused(session, "Only a person's local Studio session can check an account's sign-in. Nothing was run.")
		}
		return c.runAccountCheck(review.accountID)

	case studioActionAccountReauth:
		if !person {
			return c.studioNonPersonRefused(session, "Only a person's local Studio session can re-authenticate an account. No sign-in was started.")
		}
		if f.connect == nil || f.connect.caller != c.caller {
			return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This sign-in review expired or was already used. Review again.", Retry: true}}
		}
		reply := c.executeAccountConnect(session, review.accountID, f.connect)
		if reply.Connect != nil && reply.Result == nil {
			reply.Result = &panelResult{Outcome: "done", Text: "Sign-in started for " + review.accountLabel + ". Open the sign-in address, or copy it into the browser profile you use for this account."}
		}
		return reply

	case studioActionAccountConnect:
		if !person {
			return c.studioNonPersonRefused(session, "Only a person's local Studio session can connect a new account. No sign-in was started.")
		}
		if f.connect == nil || f.connect.caller != c.caller || f.connect.label == "" {
			return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This sign-in review expired or was already used. Review again.", Retry: true}}
		}
		reply := c.executeAccountConnect(session, review.accountID, f.connect)
		if reply.Connect != nil && reply.Result == nil {
			reply.Result = &panelResult{Outcome: "done", Text: "Sign-in started for " + review.accountLabel + ". Open the sign-in address, or copy it into the browser profile you use for this account."}
		}
		return reply
	}
	return studioAccountRefused("Unknown account action. Nothing was changed.")
}

func decodeStudioLoopRouteRequest(body io.Reader) (string, bool) {
	raw, err := io.ReadAll(body)
	if err != nil {
		return "", false
	}
	var req struct {
		Action string `json:"action"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF || !studioLoopRouteAction[req.Action] {
		return "", false
	}
	return req.Action, true
}

func (c *panelChanges) serveStudioLoopRoute(w http.ResponseWriter, r *http.Request, rest, session string) {
	key, step, ok := strings.Cut(strings.TrimPrefix(rest, studioLoopRoutesPrefix), "/")
	if !ok || !panelKeyPattern.MatchString(key) || (step != "prepare" && step != "confirm") || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	action, ok := decodeStudioLoopRouteRequest(http.MaxBytesReader(w, r.Body, panelMaxBody))
	if !ok {
		http.Error(w, "refused", http.StatusBadRequest)
		return
	}
	var reply panelChangeReply
	if step == "prepare" {
		value, want := r.Header.Get(panelFormHeader), c.prepareValue(session)
		if len(value) != len(want) || subtle.ConstantTimeCompare([]byte(value), []byte(want)) != 1 {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		reply = c.prepareStudioLoopRoute(session, key, action)
	} else {
		reply = c.confirmStudioLoopRoute(session, key, action, r.Header.Get(panelFormHeader))
	}
	reply.SchemaVersion = 1
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}

func (c *panelChanges) prepareStudioLoopRoute(session, key, action string) panelChangeReply {
	if c.studioAccountWho(session).Caller != "person" {
		return c.studioNonPersonRefused(session, "Only a person can change whether a loop follows the default route list. Nothing was changed.")
	}
	entry, _, _, ok := panelEntry(c.registry, key)
	if !ok {
		return studioAccountRefused("This loop is no longer registered. Nothing was changed.")
	}
	file := ""
	if action == "own" {
		file = "fallbacks.yaml"
	}
	req := routeChangeRequest{
		op:       action,
		loop:     entry.Loop,
		caller:   c.caller,
		source:   "panel",
		registry: c.registry,
		now:      c.now().UTC(),
	}
	out, _ := routeSourceChange(req, "", file, false)
	if out.Refusal != nil {
		return studioAccountRefused("The route mode change was refused (" + out.Refusal.Code + "). Nothing was changed.")
	}
	if out.Outcome == "unchanged" {
		return panelChangeReply{Result: &panelResult{Outcome: "unchanged", Text: "This loop already uses that route mode. Nothing was changed."}}
	}
	if out.Outcome != "preview" {
		return studioAccountRefused("The route mode change could not be prepared. Nothing was changed.")
	}
	req.expect = out.Expect
	var title, confirm string
	var lines []dockText
	if action == "own" {
		title = "Pin " + entry.Loop + " to its own route list?"
		confirm = "Use own list"
		lines = []dockText{
			txt("Copies the resolved routes into fallbacks.yaml beside this loop's configuration."),
			txt("Future Accounts page reorders will not affect this loop."),
		}
	} else {
		title = "Follow the Accounts default route order for " + entry.Loop + "?"
		confirm = "Follow default"
		lines = []dockText{
			txt("Switches this loop to loop.routes: standard so it follows the default route order on its next check."),
			txt("Holds, budgets, handoff settings, and conversation-creation limits stay unchanged."),
		}
	}
	value, err := panelRandom(32)
	if err != nil {
		return studioAccountRefused("A review could not be created. Nothing was changed.")
	}
	expires := c.now().Add(panelHoldFormTTL)
	review := &panelStudioLoopRouteReview{entry: entry, req: req, file: file}
	c.keep(value, panelForm{session: session, key: key, action: action, expires: expires, studioLoopRoute: review})
	return panelChangeReply{Preview: &panelPreview{Action: action, Key: key, Title: title, Lines: lines, Confirm: confirm, Form: value, ExpiresAt: expires}}
}

func (c *panelChanges) confirmStudioLoopRoute(session, key, action, value string) panelChangeReply {
	f, ok := c.take(value)
	if !ok || f.session != session || f.key != key || f.action != action || f.studioLoopRoute == nil || !c.now().Before(f.expires) {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This review expired, was already used, or belongs to another page. Review again; nothing was changed.", Retry: true}}
	}
	if c.studioAccountWho(session).Caller != "person" {
		return c.studioNonPersonRefused(session, "Only a person can change whether a loop follows the default route list. Nothing was changed.")
	}
	review := f.studioLoopRoute
	current, _, _, ok := panelEntry(c.registry, key)
	if !ok || current.Loop != review.entry.Loop || current.ConfigPath != review.entry.ConfigPath {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This loop's registration changed since this review. Review again; nothing was changed.", Retry: true}}
	}
	out, _ := routeSourceChange(review.req, "", review.file, true)
	if out.Outcome == "review_again" {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "The loop's configuration or route list changed since this review. Review again; nothing was changed.", Retry: true}}
	}
	if out.Refusal != nil {
		return studioAccountRefused("The route mode change was refused (" + out.Refusal.Code + "). Nothing was changed.")
	}
	c.reader.forget()
	if action == "own" {
		return panelChangeReply{Result: &panelResult{Outcome: "done", Text: review.entry.Loop + " is now pinned to its own fallbacks.yaml."}}
	}
	return panelChangeReply{Result: &panelResult{Outcome: "done", Text: review.entry.Loop + " now follows the default route list."}}
}

func (c *panelChanges) readerContext() context.Context {
	if c.reader != nil && c.reader.ctx != nil {
		return c.reader.ctx
	}
	return context.Background()
}
