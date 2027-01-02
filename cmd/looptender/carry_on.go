package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/state"
)

const (
	carryOnReady       = "ready"
	carryOnNeedsSetup  = "needs_setup"
	carryOnRoutesSpent = "routes_spent"
)

type carryOnStep struct {
	State          string     `json:"state"`
	Text           string     `json:"text"`
	ResetsAt       *time.Time `json:"resetsAt,omitempty"`
	Route          string     `json:"route,omitempty"`
	Brief          string     `json:"brief,omitempty"`
	BriefChangedAt *time.Time `json:"briefChangedAt,omitempty"`
	Command        string     `json:"command,omitempty"`
}

func (s carryOnStep) line() string {
	if s.Command == "" {
		return s.Text
	}
	brief := "not written yet"
	if s.BriefChangedAt != nil {
		brief = "last changed " + s.BriefChangedAt.UTC().Format(time.RFC3339)
	}
	return fmt.Sprintf("%s Brief: %s (%s). Start it from a terminal of your own: %s", s.Text, s.Brief, brief, s.Command)
}

func carryOnBriefPath(cfg *config.Config) string {
	return filepath.Join(filepath.Dir(cfg.Path()), cfg.Loop.Name+"-carry-on.md")
}

func carryOnLimited(journal *incident.Journal, check *state.Check, now time.Time, staleAfter time.Duration) bool {
	if journal == nil || check == nil || check.Outcome != "succeeded" || now.Sub(check.At) > staleAfter {
		return false
	}
	for i := len(journal.Records) - 1; i >= 0; i-- {
		r := journal.Records[i]
		if r.Kind != "tick" {
			continue
		}
		return r.CheckStartedAt.Equal(check.At) && !r.DryRun && r.Observation.Availability == "observed" &&
			r.Observation.State == string(decide.Error) && r.Observation.ErrorClass == string(decide.ErrRateLimit)
	}
	return false
}

func carryOnOf(cfg *config.Config, ctl control.File, st state.File, journal *incident.Journal, now time.Time, staleAfter time.Duration) *carryOnStep {
	l := cfg.Loop
	harness, _, ok := observedSessionRef(cfg)
	if !ok || harness != claudeCodeHarness || ctl.Summary() != "enabled" || !carryOnLimited(journal, st.LastCheck, now, staleAfter) {
		return nil
	}
	resetsAt, passed := sessionpipe.SavedReset(*l.Sessionpipe, filepath.Join(l.StateDir, "targets", state.Primary), now)
	if passed {
		return nil
	}
	lanes, _, err := nativelane.Load(l.StateDir)
	if err != nil {
		return nil
	}
	for _, lane := range lanes.Lanes {
		if !lane.Finished() {
			return nil
		}
	}
	if n, err := nativelane.PendingCount(l.StateDir); err != nil || n > 0 {
		return nil
	}
	out := &carryOnStep{}
	limit := "The observed session is at a usage limit with no known reset time."
	if !resetsAt.IsZero() {
		at := resetsAt.UTC()
		out.ResetsAt = &at
		limit = "The observed session is at a usage limit that resets at " + at.Format(time.RFC3339) + "."
	}
	repos := nativelane.LoopRepos(cfg)
	route, usable := "", false
	if lanes.Enabled {
		for _, r := range lanesReviewRoutes(cfg, lanes.Provider()) {
			if !r.laneOnly || r.err != nil {
				continue
			}
			usable = true
			if until, err := nativelane.SpentUntil(l.StateDir, r.id, now); err == nil && !until.After(now) {
				route = r.id
				break
			}
		}
	}
	switch {
	case !usable || len(repos) == 0:
		out.State = carryOnNeedsSetup
		out.Text = limit + " To carry on meanwhile in a lane, the loop needs a lane route, its repository under progress.repositories, and lanes enabled: see docs/native-lanes.md, Lanes for an observed coordinator."
		return out
	case route == "":
		out.State = carryOnRoutesSpent
		out.Text = limit + " No lane route of this loop can start now: each is at its own usage limit, or its limit record cannot be read."
		return out
	}
	out.State, out.Route, out.Brief = carryOnReady, route, carryOnBriefPath(cfg)
	out.Text = limit + " To carry on meanwhile, write a brief and start a lane on a route with its own limit. It starts from the last commit; uncommitted changes stay behind."
	if info, err := os.Stat(out.Brief); err == nil && info.Mode().IsRegular() {
		at := info.ModTime().UTC()
		out.BriefChangedAt = &at
	}
	id := ""
	for n := 1; ; n++ {
		id = fmt.Sprintf("carry-on-%d", n)
		if _, taken := lanes.Find(id); !taken {
			break
		}
	}
	sh := currentShell(exec.LookPath)
	out.Command = sh.command(cfg.Path(), "lanes", "spawn", "--id", id, "--route", route, "--repo", sh.path(repos[0]),
		"--base", "HEAD", "--branch", "lt/"+id, "--prompt-file", sh.path(out.Brief))
	return out
}

func doctorCarryOn(r *doctorReport, cfg *config.Config, ctl control.File, st state.File, now time.Time, staleAfter time.Duration) {
	journal, err := incident.Load(cfg.Loop.StateDir)
	if err != nil {
		return
	}
	step := carryOnOf(cfg, ctl, st, &journal, now, staleAfter)
	if step == nil {
		return
	}
	fix := ""
	if step.Command != "" {
		fix = "Brief: " + step.Brief + ". Then, from a terminal of your own: " + step.Command
	}
	r.add("lanes.carry_on", "warning", step.Text, fix)
}

type studioCarryOn struct {
	State    string     `json:"state"`
	Text     string     `json:"text"`
	ResetsAt *time.Time `json:"resetsAt,omitempty"`
	HasBrief bool       `json:"hasBrief,omitempty"`
	Command  string     `json:"command,omitempty"`
}

func studioCarryOnOf(s *carryOnStep, identifiers bool) *studioCarryOn {
	if s == nil {
		return nil
	}
	out := &studioCarryOn{State: s.State, Text: s.Text, ResetsAt: studioTimeOf(s.ResetsAt), HasBrief: s.BriefChangedAt != nil}
	if identifiers {
		out.Command = s.Command
	}
	return out
}
