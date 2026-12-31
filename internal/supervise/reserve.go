package supervise

import (
	"math"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
)

func (t *tick) probeMaxAge() time.Duration {
	if t.fb != nil && t.fb.Probe.TTL.Duration > 0 {
		return t.fb.Probe.TTL.Duration
	}
	return config.DefaultProbeTTL
}

func (t *tick) accountReservePercent(accountID string) (int, bool) {
	if accountID == "" || t.opts.AccountReserve == nil {
		return 0, false
	}
	pct, ok := t.opts.AccountReserve(accountID)
	if !ok || pct <= 0 || !decide.ValidPersonalReservePercent(pct) {
		return 0, false
	}
	return pct, true
}

func (t *tick) candidateAccount(target string, cand config.Candidate) string {
	if cand.Account != "" {
		return cand.Account
	}
	if target == state.Primary || t.st.TargetSetBy == state.SetByTiming {
		return t.loop.Account
	}
	return ""
}

func (t *tick) targetAccount(target string) string {
	if target == state.Primary {
		return t.loop.Account
	}
	if t.fb != nil {
		if c, ok := t.fb.Find(target); ok {
			return t.candidateAccount(target, c)
		}
	}
	if t.st.TargetSetBy == state.SetByTiming {
		return t.loop.Account
	}
	return ""
}

func (t *tick) effectiveReserve(target string, cand config.Candidate) (float64, bool) {
	pct, ok := t.accountReservePercent(t.candidateAccount(target, cand))
	if !ok {
		return 0, false
	}
	r := float64(pct) / 100.0
	if (target == state.Primary || t.st.TargetSetBy == state.SetByTiming) && t.loop.Timing != nil {
		tr := t.loop.Timing.Reserve
		if !math.IsNaN(tr) && !math.IsInf(tr, 0) && tr > r && tr <= decide.MaxPersonalReserve {
			r = tr
		}
	}
	return r, true
}

func probeToReserveWindows(u *probe.Usage) []decide.ReserveWindow {
	if u == nil || len(u.Windows) == 0 {
		return nil
	}
	out := make([]decide.ReserveWindow, len(u.Windows))
	for i, w := range u.Windows {
		out[i] = decide.ReserveWindow{
			Key:      w.Key,
			Used:     w.Used,
			ResetsAt: w.ResetsAt,
		}
	}
	return out
}

func usageUsable(u *probe.Usage, now time.Time, maxAge time.Duration) bool {
	if u == nil || u.At.IsZero() || len(u.Windows) == 0 || maxAge <= 0 {
		return false
	}
	age := now.Sub(u.At)
	if age < 0 || age > maxAge {
		return false
	}
	for _, w := range u.Windows {
		if w.ResetsAt != nil && !w.ResetsAt.After(now) {
			continue
		}
		if math.IsNaN(w.Used) || math.IsInf(w.Used, 0) || w.Used < 0 || w.Used > 1 {
			continue
		}
		return true
	}
	return false
}

func (t *tick) candidateUsage(target string, cand config.Candidate, extra *probe.Usage) *probe.Usage {
	maxAge := t.probeMaxAge()
	identity := probe.UsageIdentity(cand)
	var bestUsable *probe.Usage
	var fallback *probe.Usage
	consider := func(u *probe.Usage) {
		u = u.ForModel(cand.Model())
		if u == nil {
			return
		}
		if usageUsable(u, t.now, maxAge) {
			if bestUsable == nil || u.At.After(bestUsable.At) {
				bestUsable = u
			}
			return
		}
		if fallback == nil || u.At.After(fallback.At) {
			fallback = u
		}
	}
	if extra != nil && (extra.Identity == "" || extra.For(identity)) {
		consider(extra)
	}
	if t.reg != nil {
		if e := t.reg.Candidates[cand.ID]; e != nil && e.Usage.For(identity) {
			consider(e.Usage)
		}
		if target != state.Primary && t.st.TargetSetBy == state.SetByTiming {
			primary := t.loop.PrimaryCandidate()
			pid := probe.UsageIdentity(primary)
			if e := t.reg.Candidates[primary.ID]; e != nil && e.Usage.For(pid) {
				consider(e.Usage)
			}
		}
	}
	acct := t.candidateAccount(target, cand)
	if acct != "" && t.opts.AccountQuota != nil {
		if au, ok := t.opts.AccountQuota(acct); ok && accountQuotaMatchesProvider(cand.Provider, au.Source) {
			cp := au
			consider(&cp)
		}
	}
	if bestUsable != nil {
		return bestUsable
	}
	return fallback
}

func (t *tick) personalReserveInput(target string, obs decide.Observation, gate decide.Control) (decide.PersonalReserve, *time.Time) {
	var cand config.Candidate
	if target == state.Primary {
		cand = t.loop.PrimaryCandidate()
	} else if t.fb != nil {
		c, ok := t.fb.Find(target)
		if !ok {
			return decide.PersonalReserve{}, nil
		}
		cand = c
	} else {
		return decide.PersonalReserve{}, nil
	}
	reserve, ok := t.effectiveReserve(target, cand)
	if !ok {
		return decide.PersonalReserve{}, nil
	}
	maxAge := t.probeMaxAge()
	u := t.candidateUsage(target, cand, nil)
	if u == nil {
		return decide.PersonalReserve{Reserve: reserve, MaxAge: maxAge}, nil
	}
	eval := decide.EvaluateReserveWindows(probeToReserveWindows(u), reserve, u.At, t.now, maxAge)
	return decide.PersonalReserve{
		Reserve:           reserve,
		ReadingAvailable:  eval.ReadingAvailable,
		HighestUsed:       eval.HighestUsed,
		ReadingAge:        eval.ReadingAge,
		MaxAge:            maxAge,
		Stale:             eval.Stale,
		Window:            eval.MostConstrainedWindow,
		WindowName:        accounts.QuotaWindowName(eval.MostConstrainedWindow),
		TimingStepDownDue: t.timingStepDownDue(obs, gate),
	}, eval.LatestReset
}

func (t *tick) returnReserveFor(id string) decide.ReturnReserve {
	var cand config.Candidate
	if id == state.Primary {
		cand = t.loop.PrimaryCandidate()
	} else if t.fb != nil {
		c, ok := t.fb.Find(id)
		if !ok {
			return decide.ReturnReserve{}
		}
		cand = c
	} else {
		return decide.ReturnReserve{}
	}
	reserve, ok := t.effectiveReserve(id, cand)
	if !ok {
		return decide.ReturnReserve{}
	}
	maxAge := t.probeMaxAge()
	u := t.candidateUsage(id, cand, nil)
	if u == nil {
		return decide.ReturnReserve{Reserve: reserve, MaxAge: maxAge}
	}
	eval := decide.EvaluateReserveWindows(probeToReserveWindows(u), reserve, u.At, t.now, maxAge)
	return decide.ReturnReserve{
		Reserve:          reserve,
		ReadingAvailable: eval.ReadingAvailable,
		Stale:            eval.Stale,
		HighestUsed:      eval.HighestUsed,
		ReadingAt:        u.At,
		ReadingAge:       eval.ReadingAge,
		MaxAge:           maxAge,
	}
}

func (t *tick) reserveTargetSkip(from string, c config.Candidate, extra *probe.Usage, afterProbe bool) string {
	if fromAcct := t.targetAccount(from); fromAcct != "" && c.Account == fromAcct {
		return "same account as breached reserve"
	}
	pct, ok := t.accountReservePercent(c.Account)
	if !ok {
		return ""
	}
	reserve := float64(pct) / 100.0
	maxAge := t.probeMaxAge()
	u := t.candidateUsage(c.ID, c, extra)
	if u == nil {
		if afterProbe || t.opts.DryRun {
			return reserveRoomUnread
		}
		return ""
	}
	eval := decide.EvaluateReserveWindows(probeToReserveWindows(u), reserve, u.At, t.now, maxAge)
	if !eval.ReadingAvailable || eval.Stale {
		if afterProbe || t.opts.DryRun {
			return reserveRoomUnread
		}
		return ""
	}
	if eval.Breached {
		return "account at or past personal reserve"
	}
	return ""
}

func (t *tick) switchBackBlockedByProbeReserve(to string, cand config.Candidate, probeUsage *probe.Usage) bool {
	reserve, ok := t.effectiveReserve(to, cand)
	if !ok {
		return false
	}
	u := t.candidateUsage(to, cand, probeUsage)
	if u == nil {
		return false
	}
	maxAge := t.probeMaxAge()
	eval := decide.EvaluateReserveWindows(probeToReserveWindows(u), reserve, u.At, t.now, maxAge)
	return decide.ReserveBlocksReturn(decide.ReturnReserve{
		Reserve:          reserve,
		ReadingAvailable: eval.ReadingAvailable,
		Stale:            eval.Stale,
		HighestUsed:      eval.HighestUsed,
		ReadingAt:        u.At,
		ReadingAge:       eval.ReadingAge,
		MaxAge:           maxAge,
	})
}
