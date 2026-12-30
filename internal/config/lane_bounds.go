package config

import (
	"errors"
	"fmt"
	"strings"
)

const EffortCeilingRule = "owner effort ceiling (" + EffortCeilingFileName + ")"

var ErrLaneOutsideBounds = errors.New("the lane's route is outside the loop's bounds")

type laneBoundsRefusal string

func (r laneBoundsRefusal) Error() string { return string(r) }

func (laneBoundsRefusal) Unwrap() error { return ErrLaneOutsideBounds }

type LaneBounds struct {
	Policy            *ModelPolicy
	Ceiling           string
	CeilingUnreadable bool
}

func ReadLaneBounds(policy *ModelPolicy) LaneBounds {
	b := LaneBounds{Policy: policy}
	path, err := EffortCeilingPath()
	if err != nil || path == "" {
		return b
	}
	c, err := LoadEffortCeiling(path)
	b.Ceiling, b.CeilingUnreadable = c.Effort, err != nil
	return b
}

func (b LaneBounds) Check(route, provider, model, effort string) error {
	run := PolicyRunLabel(provider, model, effort)
	if b.Policy != nil && b.Policy.Check(PolicyRoleLanes, provider, model, effort) == PolicyOutside {
		return laneBoundsRefusal(fmt.Sprintf("model policy (%s): route %s runs %s, which loop.model_policy.lanes does not allow; choose a route inside it, or a person edits the policy; it allows %s",
			b.Policy.Name(), route, run, PolicyAllowedLabel(b.Policy.Lanes)))
	}
	if b.CeilingUnreadable {
		return laneBoundsRefusal(fmt.Sprintf("%s: the file cannot be read, so route %s cannot be shown to be within it; a person replaces it with looptender effort-ceiling set LEVEL or clear", EffortCeilingRule, route))
	}
	switch EffortCeilingVerdict(effort, b.Ceiling) {
	case CeilingAbove:
		return laneBoundsRefusal(fmt.Sprintf("%s: route %s runs %s, above the ceiling %s; choose a route at or below it, or a person raises the ceiling", EffortCeilingRule, route, run, b.Ceiling))
	case CeilingOffScale:
		return laneBoundsRefusal(fmt.Sprintf("%s: route %s runs %s, an effort that is not on the scale %s, so it cannot be shown to be at or below the ceiling %s", EffortCeilingRule, route, run, strings.Join(EffortScale, " < "), b.Ceiling))
	}
	return nil
}

func (p *ModelPolicy) Name() string {
	name := "revision " + p.Digest()
	if p.Label != "" {
		name = p.Label + ", " + name
	}
	return name
}

func PolicyRunLabel(provider, model, effort string) string {
	or := func(s string) string {
		if s == "" {
			return "not stated"
		}
		return s
	}
	return fmt.Sprintf("%s, model %s, effort %s", provider, or(model), or(effort))
}

func PolicyAllowedLabel(entries []ModelAllow) string {
	rows := make([]string, 0, len(entries))
	for _, e := range entries {
		eff := "any effort"
		if len(e.Effort) > 0 {
			eff = "effort " + strings.Join(e.Effort, " or ")
		}
		rows = append(rows, fmt.Sprintf("%s model %s (%s)", e.Provider, e.Model, eff))
	}
	return strings.Join(rows, "; ")
}
