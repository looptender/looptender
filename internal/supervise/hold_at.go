package supervise

import (
	"math"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
)

func (t *tick) quotaHoldInput(target string) decide.QuotaHold {
	h := t.loop.HoldAt
	if h == nil || math.IsNaN(h.Share) || math.IsInf(h.Share, 0) || h.Share <= 0 || h.Share > 1 {
		return decide.QuotaHold{}
	}
	var cand config.Candidate
	if target == state.Primary {
		cand = t.loop.PrimaryCandidate()
	} else if t.fb != nil {
		c, ok := t.fb.Find(target)
		if !ok {
			return decide.QuotaHold{}
		}
		cand = c
	} else {
		return decide.QuotaHold{}
	}
	maxAge := t.probeMaxAge()

	var probeUsage *probe.Usage
	reg := t.reg
	if reg == nil && t.loop.StateDir != "" {
		if loaded, err := health.Load(t.loop.StateDir); err == nil {
			reg = loaded
		}
	}
	if reg != nil {
		identity := probe.UsageIdentity(cand)
		if e := reg.Candidates[cand.ID]; e != nil && e.Usage.For(identity) {
			probeUsage = e.Usage
		}
	}
	pQH, pUsable := evalQuotaHoldUsage(probeUsage.ForModel(cand.Model()), h.Share, h.Window, t.now, maxAge)

	acct := t.candidateAccount(target, cand)
	if acct != "" && t.opts.AccountQuota != nil {
		if au, ok := t.opts.AccountQuota(acct); ok && accountQuotaMatchesProvider(cand.Provider, au.Source) {
			aQH, aUsable := evalQuotaHoldUsage(au.ForModel(cand.Model()), h.Share, h.Window, t.now, maxAge)
			if aUsable && (!pUsable || au.At.After(probeUsage.At)) {
				return aQH
			}
		}
	}

	if probeUsage != nil {
		return pQH
	}
	return decide.QuotaHold{Threshold: h.Share, Window: h.Window, MaxAge: maxAge}
}

func evalQuotaHoldUsage(u *probe.Usage, threshold float64, window string, now time.Time, maxAge time.Duration) (decide.QuotaHold, bool) {
	if u == nil || u.At.IsZero() || len(u.Windows) == 0 {
		return decide.QuotaHold{Threshold: threshold, Window: window, MaxAge: maxAge}, false
	}
	age := now.Sub(u.At)
	if window != "" {
		var matched bool
		var used float64
		var expired bool
		for _, w := range u.Windows {
			if w.Key != window {
				continue
			}
			if w.ResetsAt != nil && !w.ResetsAt.After(now) {
				expired = true
				continue
			}
			if math.IsNaN(w.Used) || math.IsInf(w.Used, 0) || w.Used < 0 || w.Used > 1 {
				continue
			}
			if !matched || w.Used > used {
				used = w.Used
				matched = true
			}
		}
		if !matched {
			return decide.QuotaHold{
				Threshold:        threshold,
				Window:           window,
				ReadingAvailable: false,
				ReadingAge:       age,
				MaxAge:           maxAge,
				Stale:            expired,
			}, false
		}
		qh := decide.QuotaHold{
			Threshold:        threshold,
			Window:           window,
			ReadingAvailable: true,
			Used:             used,
			ReadingAge:       age,
			MaxAge:           maxAge,
			Stale:            false,
			MatchedWindow:    window,
			WindowName:       accounts.QuotaWindowName(window),
		}
		usable := maxAge > 0 && age >= 0 && age <= maxAge
		return qh, usable
	}

	var highest float64
	var winKey string
	activeWindows := 0
	for _, w := range u.Windows {
		if w.ResetsAt != nil && !w.ResetsAt.After(now) {
			continue
		}
		if math.IsNaN(w.Used) || math.IsInf(w.Used, 0) || w.Used < 0 || w.Used > 1 {
			continue
		}
		activeWindows++
		if activeWindows == 1 || w.Used > highest {
			highest = w.Used
			winKey = w.Key
		}
	}
	qh := decide.QuotaHold{
		Threshold:        threshold,
		Window:           window,
		ReadingAvailable: activeWindows > 0,
		Used:             highest,
		ReadingAge:       age,
		MaxAge:           maxAge,
		Stale:            activeWindows == 0,
		MatchedWindow:    winKey,
		WindowName:       accounts.QuotaWindowName(winKey),
	}
	usable := activeWindows > 0 && maxAge > 0 && age >= 0 && age <= maxAge
	return qh, usable
}
