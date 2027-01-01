package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/looptender/looptender/internal/config"
)

const (
	limitsAddFirst  = "add_first"
	limitsAddLast   = "add_last"
	limitsAddBefore = "add_before"
	limitsRemove    = "remove"

	limitsUsualAccount = "usual"
)

type limitsSetupChange struct {
	Op     string            `json:"op"`
	Steps  []limitsSetupStep `json:"steps"`
	Before *limitsSetupPlace `json:"before,omitempty"`
}

type limitsSetupPlace struct {
	Provider string `json:"provider"`
	Model    string `json:"model,omitempty"`
}

type limitsPlanned struct {
	step limitsSetupStep
	from string
	same bool
	at   int
}

type limitsHave struct {
	id   string
	step limitsSetupStep
}

func (r limitsSetupRequest) asked() []limitsSetupStep {
	if r.Change != nil {
		return r.Change.Steps
	}
	return r.Steps
}

func checkLimitsChange(c *limitsSetupChange) error {
	if !slices.Contains([]string{limitsAddFirst, limitsAddLast, limitsAddBefore, limitsRemove}, c.Op) {
		return errors.New("What to do with the list is not known. Add a step or take one out.")
	}
	if (c.Op == limitsAddBefore) != (c.Before != nil) || c.Before != nil && c.Before.Provider == "" {
		return errors.New("Say which step the new one goes before.")
	}
	return nil
}

func (p limitsSetupPlace) words() string {
	if p.Model == "" {
		return studioProviderName(p.Provider)
	}
	return limitsShortWords(p.Provider, p.Model, "")
}

func (c *limitsSetupChange) apply(have []limitsHave) ([]limitsPlanned, error) {
	list := []limitsPlanned{}
	for _, h := range have {
		list = append(list, limitsPlanned{step: h.step, from: h.id, same: true})
	}
	taken := []limitsPlanned{}
	for _, step := range c.Steps {
		found := []limitsPlanned{}
		rest := []limitsPlanned{}
		for _, p := range list {
			if p.step.Provider == step.Provider && strings.EqualFold(p.step.Model, step.Model) && limitsAccountFits(p.step.Account, step.Account) && (step.Kind == "" || p.step.Kind == step.Kind) {
				found = append(found, p)
			} else {
				rest = append(rest, p)
			}
		}
		words := limitsShortWords(step.Provider, step.Model, "")
		if slices.ContainsFunc(found, func(p limitsPlanned) bool { return p.step.Account != found[0].step.Account }) {
			return nil, fmt.Errorf("Its list has %s on more than one account. Change it in the list itself.", words)
		}
		if c.Op == limitsRemove && len(found) == 0 {
			return nil, fmt.Errorf("Its list has no %s to take out. Choose a step it has.", words)
		}
		list = rest
		for _, p := range found {
			taken = append(taken, limitsOverlay(p, step))
		}
		if len(found) == 0 {
			taken = append(taken, limitsPlanned{step: step})
		}
	}
	at := 0
	switch c.Op {
	case limitsRemove:
		taken = nil
	case limitsAddLast:
		at = len(list)
	case limitsAddBefore:
		at = slices.IndexFunc(list, func(p limitsPlanned) bool {
			return p.step.Provider == c.Before.Provider && (c.Before.Model == "" || strings.EqualFold(p.step.Model, c.Before.Model))
		})
		if at < 0 {
			return nil, fmt.Errorf("Its list has no other step on %s to put this before. Choose a step it has, or put it first or last.", c.Before.words())
		}
	}
	list = slices.Insert(list, at, taken...)
	switch {
	case len(list) == 0:
		return nil, errors.New("That would leave it with no fallbacks. Keep at least one step.")
	case len(list) > limitsMaxSteps:
		return nil, fmt.Errorf("A list can have at most %d steps. Take some out first.", limitsMaxSteps)
	}
	return list, nil
}

func limitsAccountFits(have, asked string) bool {
	return asked == "" || have == asked || have == "" && asked == limitsUsualAccount
}

func limitsOverlay(p limitsPlanned, asked limitsSetupStep) limitsPlanned {
	next := p.step
	next.Account = ""
	if asked.Effort != "" {
		next.Effort = asked.Effort
	}
	if asked.Permission != "" {
		next.Permission = asked.Permission
	}
	if asked.Network != nil {
		next.Network = asked.Network
	}
	if asked.Folders != "" {
		next.Folders = asked.Folders
	}
	if asked.NativeLanes != "" {
		next.NativeLanes = asked.NativeLanes
	}
	if asked.Lanes != nil {
		next.Lanes = asked.Lanes
	}
	if asked.SwitchAt != nil {
		next.SwitchAt = asked.SwitchAt
	}
	next.Off = asked.Off
	p.same = next.NativeLanes == p.step.NativeLanes && next.Effort == p.step.Effort && next.Permission == p.step.Permission && next.Network == p.step.Network && next.Folders == p.step.Folders && next.Lanes == p.step.Lanes && next.SwitchAt == p.step.SwitchAt && next.Off == p.step.Off
	if !p.same {
		p.step = next
	}
	return p
}

func (s *limitsSetup) have(c *limitsLoopChange) []limitsHave {
	out := []limitsHave{}
	for _, x := range c.candidates() {
		step := s.shownCandidate(c, x, "", true).limitsSetupStep
		step.Kind = limitsKind(x.Agent, c.cfg.Loop.Agent)
		out = append(out, limitsHave{x.ID, step})
	}
	return out
}

func (s *limitsSetup) planned(have func() []limitsHave) ([]limitsPlanned, error) {
	if s.req.Change != nil {
		return s.req.Change.apply(have())
	}
	out := []limitsPlanned{}
	for _, step := range s.req.Steps {
		out = append(out, limitsPlanned{step: step})
	}
	return out, nil
}

func (s *limitsSetup) defaultPlanned(current *config.Routes) ([]limitsPlanned, error) {
	saved := []limitsHave{}
	for i, step := range s.shownRoutes(current, true) {
		saved = append(saved, limitsHave{current.Routes[i].ID, step.limitsSetupStep})
	}
	out, err := s.planned(func() []limitsHave { return saved })
	if err != nil {
		return nil, errors.New("The default list was not changed. " + err.Error())
	}
	for i := range out {
		step := &out[i].step
		if step.Kind != "" {
			continue
		}
		kinds := limitsSavedKinds(saved, *step)
		if len(kinds) > 1 {
			return nil, fmt.Errorf("Step %d, %s, is in the default list more than once, and each one starts in another way. Say which one is meant.", i+1, step.words())
		}
		if len(kinds) == 0 && step.Account != "" {
			anyAccount := *step
			anyAccount.Account = ""
			kinds = limitsSavedKinds(saved, anyAccount)
		}
		if len(kinds) == 1 {
			step.Kind = kinds[0]
		}
	}
	return out, nil
}

func limitsSavedKinds(saved []limitsHave, step limitsSetupStep) []string {
	kinds := []string{}
	for _, h := range saved {
		if h.step.Provider == step.Provider && strings.EqualFold(h.step.Model, step.Model) && limitsAccountFits(h.step.Account, step.Account) && !slices.Contains(kinds, h.step.Kind) {
			kinds = append(kinds, h.step.Kind)
		}
	}
	return kinds
}
