package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const (
	initAgreementUnset    = "unset"
	initAgreementSet      = "set"
	initAgreementExisting = "existing"
)

type initAgreementPlan struct {
	State      string
	Slug       string
	ProjectDir string
	Answers    agreementAnswers
}

func initAgreementFlagsGiven(visited map[string]bool) bool {
	return visited["agreement-preset"] || visited["goal"] || visited["done-when"]
}

func planInitAgreement(o *initOptions, visited map[string]bool) error {
	given := initAgreementFlagsGiven(visited)
	if given && !agreementByPerson() {
		return fmt.Errorf("the working agreement refused: %w", errAgreementNotPerson)
	}
	if given && !visited["agreement-preset"] {
		return errors.New("--goal and --done-when need --agreement-preset standard|local")
	}
	var answers agreementAnswers
	if given {
		var err error
		if answers, err = validAgreementAnswers(agreementAnswers{Preset: o.agreementPreset, Goal: o.agreementGoal, DoneWhen: o.agreementDoneWhen}); err != nil {
			return fmt.Errorf("the working agreement: %w", err)
		}
	}
	m := o.memoryDir
	if m == nil || m.Source != memoryDirCortex {
		if given {
			return errors.New("--agreement-preset needs a loop bound to a registered Cortex project; run looptender cortex init for the project first")
		}
		return nil
	}
	plan := &initAgreementPlan{Slug: m.From, ProjectDir: filepath.Dir(m.Path), State: initAgreementUnset}
	if _, err := os.Lstat(filepath.Join(plan.ProjectDir, agreementFileName)); err == nil {
		if given {
			return fmt.Errorf("Cortex project %s already has a working agreement; a person changes it with looptender project agreement set", plan.Slug)
		}
		plan.State = initAgreementExisting
		o.agreement = plan
		return nil
	}
	switch {
	case given:
		plan.State, plan.Answers = initAgreementSet, answers
	case !o.nonInteractive && o.prompter.r != nil && agreementByPerson():
		asked, err := askAgreement(o.prompter, plan.Slug)
		if err != nil {
			return err
		}
		if plan.Answers, err = validAgreementAnswers(asked); err != nil {
			return err
		}
		plan.State = initAgreementSet
	}
	o.agreement = plan
	return nil
}

func printInitAgreement(w io.Writer, o initOptions) {
	a := o.agreement
	if a == nil {
		return
	}
	switch a.State {
	case initAgreementSet:
		fmt.Fprintf(w, "Working agreement for %s: %s, written with the loop.\n", a.Slug, agreementPresetLabel(a.Answers.Preset))
	case initAgreementExisting:
		fmt.Fprintf(w, "Working agreement for %s: already recorded; show it with looptender project agreement show --slug %s.\n", a.Slug, a.Slug)
	default:
		fmt.Fprintf(w, "Working agreement for %s: unset; agents follow the shared defaults, which match Standard. A person sets it with looptender project agreement set --slug %s.\n", a.Slug, a.Slug)
	}
}

func initRecordAgreement(e env, o initOptions, tell io.Writer) {
	a := o.agreement
	if a == nil || a.State != initAgreementSet {
		return
	}
	if !agreementByPerson() {
		e.errf("init: warning: the working agreement was not written: %v", errAgreementNotPerson)
		return
	}
	if err := writeAgreement(a.ProjectDir, buildAgreement(a.Slug, a.Answers, agreementNow())); err != nil {
		e.errf("init: warning: the working agreement was not written: %v; a person sets it with looptender project agreement set --slug %s", err, a.Slug)
		return
	}
	fmt.Fprintf(tell, "Working agreement for %s written (%s).\n", a.Slug, agreementPresetLabel(a.Answers.Preset))
}
