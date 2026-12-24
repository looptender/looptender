package main

import (
	"errors"
	"regexp"
	"runtime"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/accountuse"
	"github.com/looptender/looptender/internal/lock"
)

const panelAccountQuotaAction = "subscription_quota"

func panelQuotaProvidersFor(goos, goarch string) []string {
	providers := []string{"codex", "antigravity", "cursor"}
	if goos == "darwin" && goarch == "arm64" {
		providers = append(providers, "claude-code")
	}
	return providers
}
func panelQuotaProviderSupported(provider string) bool {
	for _, p := range panelQuotaProvidersFor(runtime.GOOS, runtime.GOARCH) {
		if p == provider {
			return true
		}
	}
	return false
}

var panelAccountID = regexp.MustCompile(`^[a-f0-9]{32}$`)

var panelAccountsDir string

func panelAccountByIDOrHandle(accountsDir, value string) string {
	dir, err := accountsDirectory(accountsDir)
	if err != nil {
		return value
	}
	f, err := accounts.Load(dir)
	if err != nil {
		return value
	}
	for _, e := range f.Entries {
		if e.ID == value {
			return value
		}
	}
	if id, ok := f.ByHandle(value); ok {
		return id
	}
	return value
}

func panelAccountHandle(accountsDir, value string) string {
	dir, err := accountsDirectory(accountsDir)
	if err != nil {
		return value
	}
	f, err := accounts.Load(dir)
	if err != nil {
		return value
	}
	id := value
	if byHandle, ok := f.ByHandle(value); ok {
		id = byHandle
	}
	logins, _ := accounts.LoadLogins(dir)
	if h, ok := accountuse.RowHandle(f, logins, id); ok {
		return h
	}
	return value
}

func (c *panelChanges) accountQuotaPrepareSelection(id string) (accountQuotaSelection, bool) {
	dir, err := accountsDirectory(c.reader.accountsDir)
	if err != nil {
		return accountQuotaSelection{}, false
	}
	s, err := accountQuotaCapture(dir, id, c.quotaEnv)
	if err != nil || !panelQuotaProviderSupported(s.Entry.Provider) {
		return accountQuotaSelection{}, false
	}
	switch s.Entry.Provider {
	case "claude-code":
		if _, err := accounts.LoadClaudeQuota(dir); err != nil {
			return accountQuotaSelection{}, false
		}
	case "antigravity":
		if _, err := accounts.LoadAntigravityQuota(dir); err != nil {
			return accountQuotaSelection{}, false
		}
	case "cursor":
		if _, err := accounts.LoadGrokQuota(dir); err != nil {
			return accountQuotaSelection{}, false
		}
	default:
		if _, err := accounts.LoadQuota(dir); err != nil {
			return accountQuotaSelection{}, false
		}
	}
	return s, true
}
func (c *panelChanges) refreshAccountQuotaDirect(id string) panelChangeReply {
	s, ok := c.accountQuotaPrepareSelection(id)
	if !ok {
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "The selected context or its private quota evidence is unavailable. Nothing was refreshed."}}
	}
	return c.executeAccountQuota(id, &s)
}
func (c *panelChanges) prepareAccountQuota(session, id string) panelChangeReply {
	refuse := func() panelChangeReply {
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "The selected context or its private quota evidence is unavailable. Nothing was refreshed."}}
	}
	s, ok := c.accountQuotaPrepareSelection(id)
	if !ok {
		return refuse()
	}
	value, err := panelRandom(32)
	if err != nil {
		return refuse()
	}
	expires := c.now().UTC().Add(panelHoldFormTTL)
	c.keep(value, panelForm{session: session, key: id, action: panelAccountQuotaAction, expires: expires, quota: &s})
	lines := []dockText{txt("Contacts the selected Codex context to read its subscription windows. No model request or login is started."), txt("This reading belongs to this selection. Route observations and token totals remain separate.")}
	title, confirm := "Read subscription quota for "+s.Entry.Label+"?", "Read subscription quota"
	if s.Entry.Provider == "claude-code" {
		title, confirm = "Retrieve usage for "+s.Entry.Label+"?", "Retrieve usage"
		lines = []dockText{txt("Retrieves usage through an inspected native Claude Code 2.1.326 image on Darwin arm64. Unverified images or unavailable isolation refuse before a usage request."), txt("The parked exchange disables hooks and sends no model request, user message, session claim or transcript scan. No login is started."), txt("Provider freshness is unknown: retrieval may return cached or seeded usage. Retrieval time is not the provider's observation time. Route observations remain separate.")}
	}
	if s.Entry.Provider == "antigravity" {
		title, confirm = "Retrieve Antigravity usage for "+s.Entry.Label+"?", "Retrieve usage"
		lines = []dockText{txt("Retrieves Antigravity /usage through the selected agy CLI in read-only plan mode. This is a model-free slash command: no ordinary turn is started and no login is started."), txt("Provider freshness is unknown: retrieval may return cached usage. Retrieval time is not the provider's observation time. Route observations remain separate.")}
	}
	if s.Entry.Provider == "cursor" {
		title, confirm = "Retrieve Grok Build usage for "+s.Entry.Label+"?", "Retrieve usage"
		lines = []dockText{txt("Runs grok usage --json with the grok program on this device's PATH, exactly as Grok decides to answer it. Looptender starts no background service, changes no Grok setting and reads no Grok login file. No model request and no login is started."), txt("Grok answers on its background-service route only on some installs; elsewhere it gives no reading and nothing is shown. Provider freshness is unknown, and which Grok login answered is not verified.")}
	}
	return panelChangeReply{Preview: &panelPreview{Action: panelAccountQuotaAction, Key: id, Title: title, Confirm: confirm, Form: value, ExpiresAt: expires,
		Lines: lines,
		Lost:  "The quota refresh reply was lost. Read the cached state before trying again; nothing is retried automatically.", Refused: "The quota request was refused before it ran. Nothing was refreshed."}}
}
func (c *panelChanges) confirmAccountQuota(session, id, value string) panelChangeReply {
	f, ok := c.take(value)
	if !ok || f.session != session || f.key != id || f.action != panelAccountQuotaAction || f.quota == nil || !c.now().Before(f.expires) {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This quota review expired, changed, or was already used. Review again.", Retry: true}}
	}
	return c.executeAccountQuota(id, f.quota)
}
func (c *panelChanges) executeAccountQuota(id string, quota *accountQuotaSelection) panelChangeReply {
	dir, err := accountsDirectory(c.reader.accountsDir)
	if err != nil || !panelQuotaProviderSupported(quota.Entry.Provider) {
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "The private account catalog is unavailable. Nothing was refreshed."}}
	}
	run := c.quotaRun
	if run == nil {
		run = accountQuotaRead
	}
	v, err := accountQuotaRefresh(c.ctx, dir, id, quota, run, c.quotaEnv, c.now)
	c.reader.forget()
	result := panelResult{Outcome: "done", Text: "Subscription quota reading saved for this selected context."}
	if err != nil {
		result = panelResult{Outcome: "refused", Text: "The selected context changed or its private evidence is unavailable. No quota reading was replaced.", Retry: true}
		if errors.Is(err, lock.ErrHeld) {
			result.Text = "A check or quota refresh is already running for this selection. Wait, then read the cached state."
		}
	} else if v.FailedRefreshAt != nil {
		result.Text = "Quota refresh unavailable. Any earlier reading retains its original timestamp."
	} else if quota.Entry.Provider == "claude-code" || quota.Entry.Provider == "antigravity" || quota.Entry.Provider == "cursor" {
		result.Text = "Usage retrieved for this selected context. Provider freshness remains unknown; the reply may contain cached or seeded usage."
	}
	return panelChangeReply{Result: &result}
}
