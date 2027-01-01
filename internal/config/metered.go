package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/lock"
	snapfile "github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/userdir"
)

const MeteredNotAllowed = decide.MeteredNotAllowed + ": a metered route is used only by a loop that lists it under loop.metered.allow, with a daily spend ceiling for the route and one for the loop"

const MeteredNotApproved = "metered_not_approved"

const MeteredOwnBudget = "metered_own_budget: extra_args sets --max-budget-usd, which would replace the cap Looptender sets on each metered turn; use claude.max_budget_usd"

type Metered struct {
	DailyCeilingUSD float64        `yaml:"daily_ceiling_usd"`
	Allow           []MeteredAllow `yaml:"allow"`
}

type MeteredAllow struct {
	Route           string  `yaml:"route"`
	DailyCeilingUSD float64 `yaml:"daily_ceiling_usd"`
}

func (l Loop) MeteredPolicy() decide.MeteredPolicy {
	p := decide.MeteredPolicy{Routes: map[string]float64{}}
	if l.Metered == nil {
		return p
	}
	p.LoopDailyCeilingUSD = l.Metered.DailyCeilingUSD
	for _, a := range l.Metered.Allow {
		p.Routes[a.Route] = a.DailyCeilingUSD
	}
	return p
}

func (l Loop) meteredProblems() []string {
	if l.Metered == nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	if len(l.Metered.Allow) == 0 {
		out = append(out, "allow must list at least one route; remove loop.metered to allow none")
	}
	for i, a := range l.Metered.Allow {
		switch {
		case !ValidRouteID(a.Route):
			out = append(out, fmt.Sprintf("allow[%d].route must be a route ID, or primary for the loop's first route", i))
		case seen[a.Route]:
			out = append(out, fmt.Sprintf("allow[%d].route %s is repeated", i, a.Route))
		}
		seen[a.Route] = true
	}
	return append(out, l.MeteredPolicy().Problems()...)
}

func (l Loop) meteredSkip(id string, a Agent) string {
	if a.BillingBasis() != billing.Metered {
		return ""
	}
	if ok, _ := l.MeteredPolicy().Admit(id); !ok {
		return MeteredNotAllowed
	}
	if a.Claude != nil {
		for _, arg := range a.Claude.ExtraArgs {
			if arg == "--max-budget-usd" || strings.HasPrefix(arg, "--max-budget-usd=") {
				return MeteredOwnBudget
			}
		}
	}
	return ""
}

const MeteredApprovalsFileName = "metered-approvals.json"

const meteredApprovalsLimit = 1 << 20

var MeteredApprovalsPath = func() (string, error) { return userdir.Config(MeteredApprovalsFileName) }

var ErrMeteredWithdrawn = errors.New("the approval was withdrawn while this one was being made")

var ErrMeteredApprovalsUnreadable = errors.New(MeteredApprovalsFileName + " could not be read")

type MeteredApprovals struct {
	Version int                        `json:"version"`
	Loops   map[string]MeteredApproval `json:"loops"`

	Withdrawals map[string]int `json:"withdrawals,omitempty"`
}

type MeteredApproval struct {
	Loop            string                          `json:"loop"`
	DailyCeilingUSD float64                         `json:"dailyCeilingUsd"`
	Routes          map[string]MeteredRouteApproval `json:"routes"`
	By              string                          `json:"by"`
	At              time.Time                       `json:"at"`
}

type MeteredRouteApproval struct {
	DailyCeilingUSD float64 `json:"dailyCeilingUsd"`
	AccountDir      string  `json:"accountDir"`
}

func LoadMeteredApprovals(path string) (MeteredApprovals, error) {
	f, err := snapfile.OpenRegular(path)
	if errors.Is(err, os.ErrNotExist) {
		return MeteredApprovals{Version: 1, Loops: map[string]MeteredApproval{}}, nil
	}
	if err != nil {
		return MeteredApprovals{}, ErrMeteredApprovalsUnreadable
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, meteredApprovalsLimit+1))
	var a MeteredApprovals
	if err != nil || len(b) > meteredApprovalsLimit || json.Unmarshal(b, &a) != nil || a.Version != 1 {
		return MeteredApprovals{}, ErrMeteredApprovalsUnreadable
	}
	if a.Loops == nil {
		a.Loops = map[string]MeteredApproval{}
	}
	return a, nil
}

func ApproveMetered(path, stateDir string, approval MeteredApproval, withdrawalsSeen int) error {
	return changeMeteredApprovals(path, func(a *MeteredApprovals) error {
		if a.Withdrawals[stateDir] != withdrawalsSeen {
			return ErrMeteredWithdrawn
		}
		a.Loops[stateDir] = approval
		return nil
	})
}

func WithdrawMetered(path, stateDir string) error {
	return changeMeteredApprovals(path, func(a *MeteredApprovals) error {
		if a.Withdrawals == nil {
			a.Withdrawals = map[string]int{}
		}
		a.Withdrawals[stateDir]++
		delete(a.Loops, stateDir)
		return nil
	})
}

const meteredApprovalsLock = "metered-approvals"

const meteredApprovalsWait = 10 * time.Second

func changeMeteredApprovals(path string, change func(*MeteredApprovals) error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	var guard *lock.Lock
	var err error
	for until := time.Now().Add(meteredApprovalsWait); ; time.Sleep(20 * time.Millisecond) {
		if guard, err = lock.AcquireNamed(filepath.Dir(path), meteredApprovalsLock); !errors.Is(err, lock.ErrHeld) || time.Now().After(until) {
			break
		}
	}
	if err != nil {
		return err
	}
	defer guard.Release()
	a, err := LoadMeteredApprovals(path)
	if err != nil {
		return err
	}
	if err := change(&a); err != nil {
		return err
	}
	b, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(b, '\n'))
}

func meteredAccountDir(a Agent) string {
	if a.Claude == nil {
		return ""
	}
	return a.Claude.Env["CLAUDE_CONFIG_DIR"]
}

type MeteredRoute struct {
	ID              string
	AccountDir      string
	DailyCeilingUSD float64
}

func (c *Config) MeteredRoutes() []MeteredRoute {
	var out []MeteredRoute
	add := func(id string, a Agent) {
		if a.BillingBasis() == billing.Metered && c.Loop.meteredSkip(id, a) == "" {
			out = append(out, MeteredRoute{ID: id, AccountDir: meteredAccountDir(a), DailyCeilingUSD: c.Loop.MeteredPolicy().Routes[id]})
		}
	}
	add("primary", c.Loop.Agent)
	if c.FallbackSet != nil {
		for _, cand := range c.FallbackSet.Candidates {
			add(cand.ID, cand.Agent)
		}
	}
	return out
}

func (l Loop) ApprovedMeteredPolicy(approvals MeteredApprovals, readErr error, agents map[string]Agent) (decide.MeteredPolicy, map[string]string) {
	p, refused := l.MeteredPolicy(), map[string]string{}
	approval, found := approvals.Loops[l.StateDir]
	for id, a := range agents {
		if _, allowed := p.Routes[id]; !allowed {
			continue
		}
		why := ""
		route, ok := approval.Routes[id]
		switch {
		case readErr != nil:
			why = MeteredNotApproved + ": " + readErr.Error() + ", so metered route " + id + " is not used"
		case !found || !ok:
			why = MeteredNotApproved + ": a person has not approved metered route " + id + " for this loop; a person runs looptender metered approve from an ordinary terminal"
		case route.AccountDir != meteredAccountDir(a):
			why = MeteredNotApproved + ": metered route " + id + " uses another account directory than the one a person approved; a person runs looptender metered approve again"
		}
		if why != "" {
			delete(p.Routes, id)
			refused[id] = why
			continue
		}
		p.Routes[id] = math.Min(p.Routes[id], route.DailyCeilingUSD)
	}
	if found {
		p.LoopDailyCeilingUSD = math.Min(p.LoopDailyCeilingUSD, approval.DailyCeilingUSD)
	}
	return p, refused
}
