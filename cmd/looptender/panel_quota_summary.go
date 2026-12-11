package main

import "github.com/looptender/looptender/internal/accounts"

type panelQuotaList struct {
	WorkerEligible bool                `json:"workerEligible,omitempty"`
	State          string              `json:"state"`
	Complete       bool                `json:"complete"`
	Accounts       []panelQuotaAccount `json:"accounts"`
	Omitted        int                 `json:"omitted"`
}
type panelQuotaAccount struct {
	UsageUpdating *accounts.UsageUpdating `json:"usageUpdating,omitempty"`
	ID            string                  `json:"id,omitempty"`
	Label         string                  `json:"label"`
	Provider      string                  `json:"provider"`
	Summary       accounts.QuotaSummary   `json:"summary"`
}

var menuUsageStates = []string{"off", "unavailable", "paused", "waiting", "enabled", "backoff"}

func menuUsageUpdating(u *accounts.UsageUpdating) *accounts.UsageUpdating {
	if u == nil {
		return nil
	}
	out := *u
	switch out.State {
	case "default_pending":
		out.State = "waiting"
	case "stopped":
		out.State = "backoff"
	}
	for _, s := range menuUsageStates {
		if out.State == s {
			return &out
		}
	}
	return nil
}

func panelQuotaSummary(r dockReport) *panelQuotaList {
	out := &panelQuotaList{State: "unavailable", Accounts: []panelQuotaAccount{}}
	if r.Accounts == nil {
		return out
	}
	out.State = r.Accounts.State
	out.Complete = r.Accounts.Complete
	for _, c := range r.Accounts.Cards {
		if c.Provider != "codex" && c.Provider != "claude-code" && c.Provider != "antigravity" {
			continue
		}
		if c.UsageUpdating != nil {
			switch c.UsageUpdating.State {
			case "enabled", "waiting", "backoff", "default_pending", "stopped":
				out.WorkerEligible = true
			}
		}
		if len(out.Accounts) >= 16 {
			out.Omitted++
			continue
		}
		q := c.Quota
		if q == nil {
			q = &accounts.QuotaView{State: "unavailable", Reason: "unsupported_provider", Freshness: "unavailable"}
		}
		out.Accounts = append(out.Accounts, panelQuotaAccount{UsageUpdating: menuUsageUpdating(c.UsageUpdating), ID: c.Handle, Label: clip(c.Label, 120), Provider: c.Provider, Summary: accounts.SummarizeQuota(q.Polled(), r.ReadAt)})
	}
	return out
}
