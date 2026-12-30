package nativelane

import (
	"fmt"

	"github.com/looptender/looptender/internal/config"
)

type RouteRefusalReason string

const (
	RefusedProvider      RouteRefusalReason = "provider"
	RefusedUnsupported   RouteRefusalReason = "unsupported"
	RefusedCodexSandbox  RouteRefusalReason = "codex_sandbox"
	RefusedCodexArgument RouteRefusalReason = "codex_argument"
	RefusedLaneGitFolder RouteRefusalReason = "lane_git_folder"
)

type RouteRefusal struct {
	Reason       RouteRefusalReason
	Provider     string
	LaneProvider string
	Argument     string
	err          error
}

func (r *RouteRefusal) Error() string { return r.err.Error() }

func (r *RouteRefusal) Unwrap() error { return r.err }

func unsupportedRoute(a config.Agent) error {
	return &RouteRefusal{Reason: RefusedUnsupported, err: fmt.Errorf("native lanes: route adapter %q (provider %q) is not supported yet; this build runs headless Claude Code and Codex lanes only", a.Adapter, RouteProvider(a))}
}

func checkBounds(r Request) error {
	provider := r.Agent.Provider
	if provider == "" {
		provider = RouteProvider(r.Agent)
	}
	if err := r.Bounds.Check(r.Route, provider, r.Agent.Model(), r.Agent.Effort()); err != nil {
		return fmt.Errorf("native lanes: %w", err)
	}
	return nil
}
