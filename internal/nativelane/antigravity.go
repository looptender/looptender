package nativelane

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/factory"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

const AntigravityLanesVerified = false

var ErrAntigravityTrial = errors.New("native lanes: Antigravity lanes are unavailable until a live turn confirms an edit and a handoff")

func checkAntigravityRoute(a config.Antigravity) error {
	if a.Mode != "accept-edits" {
		return errors.New("native lanes: an Antigravity lane needs a person to set antigravity.mode: accept-edits on the route")
	}
	if config.AntigravityOpusModel(a.Model) {
		return errors.New(config.AntigravityOpusRefusal)
	}
	return nil
}

func antigravityRoom(ctx context.Context, r Request, now time.Time) error {
	c := factory.AntigravityConfig(*r.Agent.Antigravity)
	family := config.AntigravityModelFamily(c.Model)
	if family == "" {
		return nil
	}
	buckets, err := c.ReadUsage(ctx)
	if err != nil {
		return errors.New("native lanes: the Antigravity usage reading is unavailable, so the lane cannot start")
	}
	if room := runner.AntigravityFamilyLimit(buckets, family, now); room.Spent {
		return fmt.Errorf("%w: route %s is at a usage limit until %s", ErrWindowSpent, r.Route, room.Resets.UTC().Format(time.RFC3339))
	}
	return nil
}

func startAntigravity(ctx context.Context, a config.Agent, dir, prompt string) error {
	if err := CheckRoute(a, "antigravity"); err != nil {
		return err
	}
	return runner.NewAntigravity(factory.AntigravityConfig(*a.Antigravity), dir).Send(ctx, prompt, adapter.ModeAuto)
}

func inspectAntigravity(ctx context.Context, dir string) Turn {
	obs, err := runner.NewAntigravity(runner.AntigravityConfig{}, dir).Observe(ctx)
	if err != nil || obs.State != decide.Idle && obs.State != decide.Error {
		return Turn{}
	}
	ended, _ := runner.Dir(dir).FinishedAt()
	return Turn{Read: true, EndedAt: ended, Clean: obs.State == decide.Idle, Class: obs.ErrorClass, NeedsPerson: obs.DeferredInteraction}
}

func (l Lane) PersonBlocked(stateDir string) bool {
	if l.Adapter != "antigravity" || l.State != Settled || l.Outcome != "waiting" {
		return false
	}
	root, err := filepath.EvalSymlinks(stateDir)
	if err != nil {
		return false
	}
	held, err := runner.Dir(l.currentTurn(root)).InspectAntigravityPermission(l.SessionID)
	return err == nil && held
}
