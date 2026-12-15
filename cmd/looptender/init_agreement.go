package main

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
)

const (
	initAgreementUnset       = "unset"
	initAgreementPlanned     = "planned"
	initAgreementSet         = "set"
	initAgreementExisting    = "existing"
	initAgreementFailed      = "failed"
	initAgreementUnavailable = "unavailable"
	initAgreementUnconfirmed = "unconfirmed"
)

type initAgreementPlan struct {
	State      string
	Slug       string
	ProjectDir string
	Reason     string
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
	if state, reason := initAgreementOnDisk(plan.ProjectDir, plan.Slug); state != initAgreementUnset {
		if given && state == initAgreementExisting {
			return fmt.Errorf("Cortex project %s already has a working agreement; a person changes it with looptender project agreement set", plan.Slug)
		}
		if given {
			return fmt.Errorf("the working agreement of Cortex project %s is unavailable: %s", plan.Slug, reason)
		}
		plan.State, plan.Reason = state, reason
		o.agreement = plan
		return nil
	}
	switch {
	case given:
		plan.State, plan.Answers = initAgreementPlanned, answers
	case !o.nonInteractive && o.prompter.r != nil && agreementByPerson():
		asked, err := askAgreement(o.prompter, plan.Slug)
		if err != nil {
			return err
		}
		if plan.Answers, err = validAgreementAnswers(asked); err != nil {
			return err
		}
		plan.State = initAgreementPlanned
	}
	o.agreement = plan
	return nil
}

func initAgreementOnDisk(projectDir, slug string) (string, string) {
	rep := agreementShow(projectDir, slug)
	switch rep.Status {
	case agreementStatusUnset:
		return initAgreementUnset, ""
	case agreementStatusUnavail:
		return initAgreementUnavailable, rep.Reason
	}
	return initAgreementExisting, ""
}

func printInitAgreement(w io.Writer, o initOptions) {
	a := o.agreement
	if a == nil {
		return
	}
	switch a.State {
	case initAgreementPlanned:
		fmt.Fprintf(w, "Working agreement for %s: %s, written with the loop.\n", a.Slug, agreementPresetLabel(a.Answers.Preset))
	case initAgreementExisting:
		fmt.Fprintf(w, "Working agreement for %s: already recorded; show it with looptender project agreement show --slug %s.\n", a.Slug, a.Slug)
	case initAgreementUnavailable:
		fmt.Fprintf(w, "Working agreement for %s: unavailable (%s); nothing is asked or written.\n", a.Slug, a.Reason)
	default:
		fmt.Fprintf(w, "Working agreement for %s: unset; agents follow the shared defaults, which match Standard. A person sets it with looptender project agreement set --slug %s.\n", a.Slug, a.Slug)
	}
}

func initRecordAgreement(e env, o initOptions, tell io.Writer) {
	a := o.agreement
	if a == nil || a.State != initAgreementPlanned {
		return
	}
	fail := func(reason string) {
		a.State, a.Reason = initAgreementFailed, reason
		e.errf("init: warning: the working agreement was not written: %s; a person sets it with looptender project agreement set --slug %s", reason, a.Slug)
		fmt.Fprintf(tell, "Working agreement for %s: not written (%s).\n", a.Slug, reason)
	}
	if !agreementByPerson() {
		fail(errAgreementNotPerson.Error())
		return
	}
	written, err := writeAgreement(a.ProjectDir, buildAgreement(a.Slug, a.Answers, agreementNow(), agreementFromOf(e.ctx)), true)
	switch {
	case errors.Is(err, errAgreementUnconfirmed):
		a.State, a.Reason = initAgreementUnconfirmed, err.Error()
		e.errf("init: warning: %s; a person confirms it with looptender project agreement set --slug %s", err, a.Slug)
		fmt.Fprintf(tell, "Working agreement for %s: agreement.json written, but not confirmed (%s).\n", a.Slug, err)
	case err != nil:
		fail(err.Error())
	case !written:
		a.State, a.Reason = initAgreementExisting, "another working agreement was recorded while setup ran; it was kept and nothing was written"
		fmt.Fprintf(tell, "Working agreement for %s: %s.\n", a.Slug, a.Reason)
	default:
		a.State = initAgreementSet
		fmt.Fprintf(tell, "Working agreement for %s written (%s).\n", a.Slug, agreementPresetLabel(a.Answers.Preset))
	}
}
