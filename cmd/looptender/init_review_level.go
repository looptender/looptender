package main

import (
	"fmt"
	"io"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

type reviewLevelCarryPlan struct {
	From  string
	Level control.ReviewLevel
	Text  string
}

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

func recordReviewLevelCarry(p *reviewLevelCarryPlan, stateDir string) error {
	if p == nil || p.Level == "" {
		return nil
	}
	return control.SaveReviewLevel(stateDir, control.ReviewLevelRecord{Level: p.Level, By: "setup", SetAt: time.Now().UTC()})
}

func initRecordReviewLevel(e env, o initOptions, stateDir string) {
	if err := recordReviewLevelCarry(o.reviewCarry, stateDir); err != nil {
		e.errf("init: warning: the review level was not carried over: %v; this loop reviews at standard until it is set with looptender review-level set", err)
	}
}
