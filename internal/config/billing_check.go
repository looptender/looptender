package config

import (
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/billing"
	filesnapshot "github.com/looptender/looptender/internal/snapshot"
)

const BillingMismatch = "billing_mismatch"

type AccountBilling struct {
	Declared   billing.Basis
	Check      billing.Check
	Unreadable bool
}

func (a AccountBilling) Refused() bool { return !a.Unreadable && a.Check.Refused() }

func CheckAccountBilling(a Agent) (AccountBilling, bool) {
	if a.Claude == nil {
		return AccountBilling{}, false
	}
	dir := a.Claude.Env["CLAUDE_CONFIG_DIR"]
	if dir == "" {
		return AccountBilling{}, false
	}
	out := AccountBilling{Declared: a.BillingBasis()}
	s, err := ReadAccountSettings(dir)
	if err != nil {
		out.Unreadable = true
		return out, true
	}
	out.Check = billing.CrossCheck(out.Declared, s, a.Claude.Env[billing.BaseURLName])
	return out, true
}

func CheckRouteBilling(rt Route) (AccountBilling, bool) {
	if rt.Provider != "claude-code" || rt.Enter != EnterHeadless || rt.AccountDir == "" {
		return AccountBilling{}, false
	}
	return CheckAccountBilling(Agent{Billing: rt.Billing, Claude: &Claude{Env: map[string]string{"CLAUDE_CONFIG_DIR": rt.AccountDir}}})
}

func DerivedRouteBilling(rt Route) string {
	if rt.Provider != "claude-code" || rt.Enter != EnterHeadless || rt.AccountDir == "" {
		return ""
	}
	s, err := ReadAccountSettings(rt.AccountDir)
	if err != nil {
		return ""
	}
	d, err := billing.Derive(s)
	if err != nil || d.Basis == billing.Subscription {
		return ""
	}
	return string(d.Basis)
}

func openAccountSettings(dir string) (*os.File, os.FileInfo, error) {
	return openClaudeSettings(dir, "settings.json")
}

func ReadClaudeSettingsFile(dir, name string) ([]byte, error) {
	f, _, err := openClaudeSettings(dir, name)
	if err != nil || f == nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, billing.MaxSettingsBytes+1))
	if err == nil && len(raw) > billing.MaxSettingsBytes {
		err = billing.ErrSettings
	}
	return raw, err
}

func openClaudeSettings(dir, name string) (*os.File, os.FileInfo, error) {
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return nil, nil, errors.New("account directory unavailable")
	}
	path := filepath.Join(dir, name)
	info, err := filesnapshot.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, errors.New("not a regular file")
	}
	f, err := openSettingsFile(path)
	if err != nil {
		return nil, nil, err
	}
	if opened, err := f.Stat(); err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		f.Close()
		return nil, nil, errors.New("not a regular file")
	}
	return f, info, nil
}

func ReadAccountSettings(dir string) (billing.ClaudeSettings, error) {
	f, info, err := openAccountSettings(dir)
	if err != nil || f == nil {
		return billing.ClaudeSettings{}, err
	}
	defer f.Close()
	s, err := billing.ReadClaudeSettings(f)
	if err == nil && s.MayBeRouterFront() {
		s.Router = routerFrontFor(info, s.BaseURL)
	}
	return s, err
}

func billingSkip(a Agent) string {
	if r, ok := CheckAccountBilling(a); ok && r.Refused() {
		return BillingMismatch + ": " + r.Check.Problem
	}
	return ""
}

func (c *Config) leaveOutBillingMismatches() {
	fb := c.FallbackSet
	if fb == nil || c.RouteList.Source == RoutesStandard {
		return
	}
	kept := fb.Candidates[:0:0]
	for _, cand := range fb.Candidates {
		why := c.Loop.meteredSkip(cand.ID, cand.Agent)
		if why == "" {
			why = billingSkip(cand.Agent)
		}
		if why != "" {
			c.RouteList.Skipped = append(c.RouteList.Skipped, RouteSkip{ID: cand.ID, Reason: why, Candidate: &cand})
			continue
		}
		kept = append(kept, cand)
	}
	if len(kept) == len(fb.Candidates) {
		return
	}
	trimmed := *fb
	trimmed.Candidates = kept
	c.FallbackSet = &trimmed
}
