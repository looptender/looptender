package main

import (
	"errors"
	"fmt"

	"github.com/looptender/looptender/internal/nativelane"
)

type studioPlainRefusal string

func (r studioPlainRefusal) Error() string { return string(r) }

func studioPlainLaneRefusal(err error, subject string) error {
	if errors.Is(err, nativelane.ErrMetered) {
		return studioPlainRefusal(subject + " is billed per use, and a lane's spend would not count against the loop's ceilings. Choose another route.")
	}
	var refusal *nativelane.RouteRefusal
	if !errors.As(err, &refusal) {
		return err
	}
	switch refusal.Reason {
	case nativelane.RefusedProvider:
		text := fmt.Sprintf("%s runs on %s, but this loop's lanes run on %s. Choose another route", subject, studioProviderName(refusal.Provider), studioProviderName(refusal.LaneProvider))
		if nativelane.SupportedProvider(refusal.Provider) && (refusal.Provider != "antigravity" || nativelane.AntigravityLanesVerified) {
			text += fmt.Sprintf(", or change the lane provider from a terminal with `looptender lanes enable --provider %s`", refusal.Provider)
		}
		return studioPlainRefusal(text + ".")
	case nativelane.RefusedUnsupported:
		return studioPlainRefusal(subject + " cannot run a Looptender lane, which needs a headless Claude Code or Codex route. Choose another route.")
	case nativelane.RefusedCodexSandbox:
		return studioPlainRefusal(fmt.Sprintf("%s does not use the %s sandbox, which a Codex lane needs. Choose another route, or change this route's sandbox.", subject, nativelane.CodexLaneSandbox))
	case nativelane.RefusedCodexArgument:
		return studioPlainRefusal(fmt.Sprintf("%s sets %s in its extra arguments, which a lane may not do. Choose another route, or remove it from this one.", subject, refusal.Argument))
	case nativelane.RefusedLaneGitFolder:
		return studioPlainRefusal("This loop's lanes use lane Git, which cannot be set up in the loop's state folder. Turn lane Git off from a terminal with `looptender lanes enable`, without `--lane-git`.")
	}
	return err
}

func studioRouteUnavailable(err error) string {
	var plain studioPlainRefusal
	if errors.As(studioPlainLaneRefusal(err, "This route"), &plain) {
		return plain.Error() + " Nothing was started."
	}
	return "Route unavailable: " + err.Error() + ". Nothing was started."
}

func studioLaneStartFailure(lead string, err error) string {
	var plain studioPlainRefusal
	if errors.As(studioPlainLaneRefusal(err, "This route"), &plain) {
		return lead + ". " + plain.Error()
	}
	return lead + ": " + err.Error()
}
