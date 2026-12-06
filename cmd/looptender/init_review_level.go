package main

import (
	"fmt"
	"io"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

// A loop that continues another (init --succeeds, or the panel's Continue
// existing) takes the earlier loop's review level when that is standard or
// thorough: the same or higher scrutiny than the default needs no person.
// light is not carried: a person lowered it for the earlier loop, and a
// successor starts at standard until a person lowers it again. An
// unreadable record carries nothing, as the earlier loop's wakes already
// reviewed at standard. Every case that is not "no record" is said in the
// setup preview.

type reviewLevelCarryPlan struct {
	From  string
	Level control.ReviewLevel // "" when nothing is carried
	Text  string
}

// reviewLevelCarryFrom is what a successor of loop name (state in dir)
// takes; nil when that loop has no record.
func reviewLevelCarryFrom(name, dir string) *reviewLevelCarryPlan {
	r, err := control.LoadReviewLevel(dir)
	switch {
	case err != nil:
		return &reviewLevelCarryPlan{From: name, Text: fmt.Sprintf("Review level: loop %s's review level could not be read, so none is carried over; this loop reviews at standard. Raise it with looptender review-level set.", name)}
	case r == nil:
		return nil
	case r.Level == control.ReviewLight:
		return &reviewLevelCarryPlan{From: name, Text: fmt.Sprintf("Review level: loop %s is at light, which is not carried over; this loop reviews at standard until a person sets light again from their own terminal.", name)}
	}
	return &reviewLevelCarryPlan{From: name, Level: r.Level, Text: fmt.Sprintf("Review level: %s, carried over from loop %s.", r.Level, name)}
}

// planReviewLevelCarry is the plan for init --succeeds CONFIG; nil without
// one, or when the earlier loop's configuration cannot be read (the
// succession itself reports that).
func planReviewLevelCarry(succeeds string) *reviewLevelCarryPlan {
	if succeeds == "" {
		return nil
	}
	pred, err := config.Load(succeeds)
	if err != nil {
		return nil
	}
	return reviewLevelCarryFrom(pred.Loop.Name, pred.Loop.StateDir)
}

func printReviewLevelCarry(w io.Writer, p *reviewLevelCarryPlan) {
	if p != nil {
		fmt.Fprintln(w, p.Text)
	}
}

// recordReviewLevelCarry saves the carried level for the new loop.
func recordReviewLevelCarry(p *reviewLevelCarryPlan, stateDir string) error {
	if p == nil || p.Level == "" {
		return nil
	}
	return control.SaveReviewLevel(stateDir, control.ReviewLevelRecord{Level: p.Level, By: "setup", SetAt: time.Now().UTC()})
}

// initRecordReviewLevel is recordReviewLevelCarry for init; a failure is a
// warning, and the new loop reviews at standard.
func initRecordReviewLevel(e env, o initOptions, stateDir string) {
	if err := recordReviewLevelCarry(o.reviewCarry, stateDir); err != nil {
		e.errf("init: warning: the review level was not carried over: %v; this loop reviews at standard until it is set with looptender review-level set", err)
	}
}
