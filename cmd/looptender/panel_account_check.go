package main

import (
	"errors"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/lock"
)

const panelAccountCheckAction = "account_check"
const panelAccountCheckBusy = "Another check or refresh is already running for this selection."

func (c *panelChanges) runAccountCheck(id string) panelChangeReply {
	dir, err := accountsDirectory(c.reader.accountsDir)
	if err != nil {
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "The account catalog is unavailable."}}
	}
	runner := c.checkRun
	if runner == nil {
		runner = accountExec
	}
	checkedWith, err := accountCheckRun(c.ctx, dir, id, c.caller, runner, func() []string { return c.quotaEnv }, c.now().UTC())
	if err != nil {
		switch {
		case errors.Is(err, lock.ErrHeld):
			return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: panelAccountCheckBusy}}
		case errors.Is(err, accounts.ErrChanged):
			return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This account selection changed; read the saved state again."}}
		default:
			return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "Account check could not run for this selection."}}
		}
	}
	c.reader.forget()
	f, loadErr := accounts.Load(dir)
	if loadErr != nil {
		return panelChangeReply{Result: &panelResult{Outcome: "done", Text: "Account check completed."}}
	}
	e := accounts.Find(&f, id)
	if e != nil && e.Attempt != nil && e.Attempt.Reason == "context_changed" && !accountContextExists(*e) {
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "This selection's executable, working directory or account directory no longer exists as recorded. Update the selection with looptender accounts update, then check again."}}
	}
	if e != nil && e.Attempt != nil && e.Attempt.Reason == "context_changed" {
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "Selection context differs from this panel. Review the selection before checking again."}}
	}
	if checkedWith != "" {
		return panelChangeReply{Result: &panelResult{Outcome: "done", Text: "Account login check completed with " + checkedWith + ", found on PATH."}}
	}
	if e != nil && e.Provider != "claude-code" && e.Provider != "codex" && e.Provider != "cursor" {
		return panelChangeReply{Result: &panelResult{Outcome: "done", Text: "Selection checked in this environment. Sign-in is not checked for this provider."}}
	}
	return panelChangeReply{Result: &panelResult{Outcome: "done", Text: "Account login check completed."}}
}
