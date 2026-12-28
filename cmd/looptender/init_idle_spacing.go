package main

import (
	"time"

	"github.com/looptender/looptender/internal/config"
)

const (
	setupIdleSpacingFirst = 10 * time.Minute
	setupIdleSpacingMax   = 50 * time.Minute
)

const (
	idleSpacingDeclined = "declined"
	idleSpacingObserved = "observed_session"
)

type initIdleSpacing struct {
	Written bool   `json:"written"`
	First   string `json:"first,omitempty"`
	Max     string `json:"max,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Text    string `json:"text"`
}

const (
	setupIdleSpacingNote = "The 50-minute cap sits under an assumed one-hour prompt-cache lifetime; the saving is unmeasured."
	setupIdleSpacingOn   = "Idle wakes: spaced when no commit or tracked-file change is seen after the previous one; files Git does not track yet are not counted (progress.idle_spacing: first 10m0s, max 50m0s; no hold). " +
		setupIdleSpacingNote + " Leave it out with --no-idle-spacing, or remove the key from the configuration later."
	setupIdleSpacingOff      = "Idle wakes: not spaced (--no-idle-spacing): an idle session is woken at every eligible check. Add progress.idle_spacing to the configuration to space them."
	setupIdleSpacingObserved = "Idle wakes: no spacing written: looptender only observes this session and sends it nothing, so there is no idle wake to space."
)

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

const setupIdleSpacingComment = "# progress.idle_spacing was written by setup: after an idle wake with no commit or tracked-file\n" +
	"# change seen (files Git does not track yet are not counted), an idle session is woken after 10m, then 20m, then 40m, then every 50m, instead of at every check.\n" +
	"# The 50m cap sits under an assumed one-hour prompt-cache lifetime; the saving is unmeasured.\n" +
	"# Remove the key to wake at every check again. `idle_spacing: {}` means first 10m, max 2h.\n"

func observedIdleSpacing() initIdleSpacing {
	_, r := setupIdleSpacing(false, true)
	return r
}
