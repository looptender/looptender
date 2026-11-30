package main

import (
	"time"

	"github.com/looptender/looptender/internal/config"
)

// What setup writes for loop.progress.idle_spacing in a new loop's
// configuration. These are setup's values, not the key's defaults:
// idle_spacing: {} still means first 10m, max 2h. The cap is kept under an
// assumed one-hour prompt-cache lifetime, so a spaced wake does not start
// its turn after the provider has dropped the conversation's cache. That
// lifetime is an assumption, and the saving is unmeasured.
const (
	setupIdleSpacingFirst = 10 * time.Minute
	setupIdleSpacingMax   = 50 * time.Minute
)

// Fixed reasons setup leaves the key out.
const (
	idleSpacingDeclined = "declined"         // --no-idle-spacing
	idleSpacingObserved = "observed_session" // a session looptender only observes
)

// initIdleSpacing is what setup did about idle spacing, for the plan a
// person reviews and the JSON a client reads. Text is the whole sentence.
type initIdleSpacing struct {
	Written bool   `json:"written"`
	First   string `json:"first,omitempty"`
	Max     string `json:"max,omitempty"`
	// Reason is why the key was left out: declined or observed_session.
	Reason string `json:"reason,omitempty"`
	Text   string `json:"text"`
}

const (
	setupIdleSpacingNote = "The 50-minute cap sits under an assumed one-hour prompt-cache lifetime; the saving is unmeasured."
	setupIdleSpacingOn   = "Idle wakes: spaced when the previous one changed nothing looptender can see (progress.idle_spacing: first 10m0s, max 50m0s; no hold). " +
		setupIdleSpacingNote + " Leave it out with --no-idle-spacing, or remove the key from the configuration later."
	setupIdleSpacingOff      = "Idle wakes: not spaced (--no-idle-spacing): an idle session is woken at every eligible check. Add progress.idle_spacing to the configuration to space them."
	setupIdleSpacingObserved = "Idle wakes: no spacing written: looptender only observes this session and sends it nothing, so there is no idle wake to space."
)

// setupIdleSpacing returns the key setup writes for a woken target, or nil
// with the reason it is left out.
func setupIdleSpacing(declined, observed bool) (*config.IdleSpacing, initIdleSpacing) {
	switch {
	case observed:
		return nil, initIdleSpacing{Reason: idleSpacingObserved, Text: setupIdleSpacingObserved}
	case declined:
		return nil, initIdleSpacing{Reason: idleSpacingDeclined, Text: setupIdleSpacingOff}
	}
	return &config.IdleSpacing{First: config.Duration{Duration: setupIdleSpacingFirst}, Max: config.Duration{Duration: setupIdleSpacingMax}},
		initIdleSpacing{Written: true, First: setupIdleSpacingFirst.String(), Max: setupIdleSpacingMax.String(), Text: setupIdleSpacingOn}
}

// setupIdleSpacingComment heads a configuration file in which setup wrote
// the key, so the reason for the cap is beside it.
const setupIdleSpacingComment = "# progress.idle_spacing was written by setup: an idle session whose last wake changed nothing\n" +
	"# looptender can see is woken after 10m, then 20m, then 40m, then every 50m, instead of at every check.\n" +
	"# The 50m cap sits under an assumed one-hour prompt-cache lifetime; the saving is unmeasured.\n" +
	"# Remove the key to wake at every check again. `idle_spacing: {}` means first 10m, max 2h.\n"

// observedIdleSpacing is the report for a session setup only observes.
func observedIdleSpacing() initIdleSpacing {
	_, r := setupIdleSpacing(false, true)
	return r
}
