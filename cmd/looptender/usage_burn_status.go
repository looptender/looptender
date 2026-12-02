package main

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/usageburn"
)

// usageWatchAccountsDir is the accounts catalog the usage watch reads; empty
// is the user's own. Tests set it.
var usageWatchAccountsDir string

// usageWatchQuotaRead is the read a check's usage watch makes: the catalog's
// quota read of the one entry, with no model request.
var usageWatchQuotaRead accountQuotaRun = accountQuotaRead

func tickUsageRead(ctx context.Context, account string) (accounts.QuotaView, error) {
	dir, err := accountsDirectory(usageWatchAccountsDir)
	if err != nil {
		return accounts.QuotaView{}, err
	}
	return accountQuotaRefresh(ctx, dir, account, nil, usageWatchQuotaRead, os.Environ(), time.Now)
}

// accountQuotaNow returns wall time for saved account-quota lookups; tests may override it.
var accountQuotaNow = time.Now

// tickAccountQuota reads the latest saved subscription quota for an accounts
// catalog ID from local state without spawning any provider CLI or reading
// credentials. Fails closed (returns false) on missing, unbound, stale,
// failed, or expired readings.
func tickAccountQuota(accountID string) (probe.Usage, bool) {
	if !config.ValidAccountID(accountID) {
		return probe.Usage{}, false
	}
	dir, err := accountsDirectory(usageWatchAccountsDir)
	if err != nil {
		return probe.Usage{}, false
	}
	f, err := accounts.Load(dir)
	if err != nil {
		return probe.Usage{}, false
	}
	e := accounts.Find(&f, accountID)
	if e == nil {
		return probe.Usage{}, false
	}
	now := accountQuotaNow().UTC()
	qv, ok := accounts.QuotaViews(dir, f, os.Environ(), now)[accountID]
	if !ok {
		return probe.Usage{}, false
	}
	return quotaViewToProbeUsage(e.Provider, qv, now)
}

// quotaViewToProbeUsage converts a reported, non-stale saved QuotaView into a
// probe.Usage containing only valid, active (non-ended) windows. Fails closed
// for providers other than claude-code and codex.
func quotaViewToProbeUsage(provider string, qv accounts.QuotaView, now time.Time) (probe.Usage, bool) {
	var source string
	switch provider {
	case "claude-code":
		source = probe.UsageSourceClaude
	case "codex":
		source = probe.UsageSourceCodex
	default:
		return probe.Usage{}, false
	}
	if qv.State != "reported" || qv.Summary == nil || qv.Summary.State != "reported" {
		return probe.Usage{}, false
	}
	if qv.Freshness == "stale" || qv.Freshness == "unavailable" {
		return probe.Usage{}, false
	}
	at := qv.ObservedAt
	if at == nil {
		at = qv.RetrievedAt
	}
	if at == nil || at.IsZero() || at.After(now) {
		return probe.Usage{}, false
	}
	var windows []probe.UsageWindow
	if qv.Details != nil {
		for _, b := range qv.Details.Buckets {
			for _, w := range b.Windows {
				if w.ResetsAt != nil && !w.ResetsAt.After(now) {
					continue
				}
				if math.IsNaN(w.UsedPercent) || math.IsInf(w.UsedPercent, 0) || w.UsedPercent < 0 || w.UsedPercent > 100 {
					continue
				}
				key := w.Name
				if b.Key != "" && b.Key != "codex" {
					key = b.Key
					if len(b.Windows) > 1 && w.Name != "" {
						key = b.Key + "." + w.Name
					}
				}
				var reset *time.Time
				if w.ResetsAt != nil {
					t := w.ResetsAt.UTC()
					reset = &t
				}
				windows = append(windows, probe.UsageWindow{
					Key:      key,
					Used:     w.UsedPercent / 100.0,
					ResetsAt: reset,
				})
			}
		}
	} else {
		for _, w := range qv.Windows {
			if w.ResetsAt != nil && !w.ResetsAt.After(now) {
				continue
			}
			if w.UsedPercent < 0 || w.UsedPercent > 100 {
				continue
			}
			var reset *time.Time
			if w.ResetsAt != nil {
				t := w.ResetsAt.UTC()
				reset = &t
			}
			windows = append(windows, probe.UsageWindow{
				Key:      w.Name,
				Used:     float64(w.UsedPercent) / 100.0,
				ResetsAt: reset,
			})
		}
	}
	if len(windows) == 0 {
		return probe.Usage{}, false
	}
	return probe.Usage{
		At:      at.UTC(),
		Source:  source,
		Windows: windows,
	}, true
}

// usageBurnView is what status and the panel say of the usage watch: shown
// only while, at the weekly window's rate so far, it runs out before it
// resets, from a reading no older than twice the watch's interval.
type usageBurnView struct {
	Words       string    `json:"words"`
	UsedPercent int       `json:"usedPercent"`
	Hours       int       `json:"hours"`
	ExhaustsAt  time.Time `json:"exhaustsAt"`
	ResetsAt    time.Time `json:"resetsAt"`
	ReadAt      time.Time `json:"readAt"`
	Warned      bool      `json:"warned,omitempty"`
}

func describeUsageBurn(stateDir string, now time.Time) *usageBurnView {
	w, err := state.LoadUsageWatchSetting(stateDir)
	if err != nil || w == nil {
		return nil
	}
	every, _, _ := w.Durations()
	rec, err := state.LoadUsageWatch(stateDir)
	if err != nil || rec == nil || rec.Account != w.Account || rec.ExhaustsAt.IsZero() || !now.Before(rec.ResetsAt) ||
		rec.ReadAt.After(now) || now.Sub(rec.ReadAt) > 2*every {
		return nil
	}
	h := usageburn.Hours(rec.ExhaustsAt, now)
	if !now.Before(rec.ExhaustsAt) {
		h = 0
	}
	v := &usageBurnView{UsedPercent: int(rec.UsedPercent), Hours: h, ExhaustsAt: rec.ExhaustsAt, ResetsAt: rec.ResetsAt, ReadAt: rec.ReadAt, Warned: rec.Warned(rec.ResetsAt)}
	v.Words = fmt.Sprintf("At this rate the weekly window is used up in about %d h, before it resets.", h)
	if h == 0 {
		v.Words = "At this rate the weekly window is used up now, before it resets."
	}
	return v
}

func printUsageBurn(w io.Writer, v *usageBurnView) {
	if v == nil {
		return
	}
	fmt.Fprintf(w, "usage: %s %d%% used, read %s; resets %s\n", v.Words, v.UsedPercent, v.ReadAt.Format(time.RFC3339), v.ResetsAt.Format(time.RFC3339))
}
