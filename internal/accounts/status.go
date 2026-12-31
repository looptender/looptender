package accounts

import (
	"errors"
	"io/fs"
	"os"
)

type Status struct {
	State      string `json:"state"`
	Text       string `json:"text"`
	Action     string `json:"action,omitempty"`
	ActionText string `json:"actionText,omitempty"`
}

const (
	StatusSignedIn       = "signed_in"
	StatusNotSignedIn    = "not_signed_in"
	StatusNeedsReview    = "needs_review"
	StatusCheckFailed    = "check_failed"
	StatusNotChecked     = "not_checked"
	StatusUnsupported    = "unsupported"
	StatusProgramMissing = "program_missing"
)

func ProgramMissing(e Entry) bool {
	if !supported(e.Provider) || e.CLI == "" {
		return false
	}
	_, err := os.Stat(ProgramPath(e))
	return errors.Is(err, fs.ErrNotExist)
}

func AttachProgramPresence(v *View, f File) {
	for i := range v.Cards {
		e := Find(&f, v.Cards[i].ID)
		if e == nil || !ProgramMissing(*e) {
			continue
		}
		v.Cards[i].ProgramMissing = true
		v.Cards[i].Status = cardStatus(v.Cards[i])
	}
}

var checkFailedText = map[string]string{
	"version_unavailable": "the selected CLI did not report its version",
	"command_unavailable": "the selected CLI could not be run",
	"timeout":             "the status command timed out",
	"cancelled":           "the check was cancelled",
	"status_unavailable":  "the status command failed",
	"schema_unavailable":  "the status output was not recognized",
}

var cursorCheckFailedText = map[string]string{
	"command_unavailable": "the agent command was not found on PATH",
	"status_unavailable":  "Grok Build (formerly Cursor) did not confirm an account (stored credentials without an account, or the status command failed)",
	"not_checked":         "CURSOR_API_KEY or CURSOR_AUTH_TOKEN is set, so the stored login was not checked",
}

func cardStatus(c Card) Status {
	review := c.Attention == "context_changed"
	if c.Quota != nil {
		review = c.Quota.unbound
	} else if c.unbound != nil {
		review = *c.unbound
	}
	switch {
	case c.ProgramMissing && supported(c.Provider):
		s := Status{State: StatusProgramMissing, Text: "The selected program no longer exists.", Action: "update_selection",
			ActionText: "Select the current one with looptender accounts update, keeping the other fields, then check again. A review cannot fix this."}
		if c.Provider == "claude-code" {
			s.Text = "The selected Claude Code program no longer exists: Claude Code removes old versions when it updates."
			s.ActionText = "Select the launcher (~/.local/bin/claude) with looptender accounts update, keeping the other fields, then check again; the launcher follows later updates. A review cannot fix this."
		}
		if c.Provider == "codex" {
			s.Text = "The selected Codex program no longer exists: a Codex update can remove the version it replaces."
			s.ActionText = "Select the current codex with looptender accounts update, keeping the other fields, then check again; the standalone Codex launcher (~/.local/bin/codex) follows later updates. A review cannot fix this."
		}
		return s
	case review && (supported(c.Provider) || SignInCheckedExternally(c.Provider)):
		s := Status{State: StatusNeedsReview, Text: "Needs review: its selection was recorded in a different environment.", Action: "review_selection",
			ActionText: "Review the selection once; it then holds from any environment with the same login settings."}
		if c.Selection == "inherited" && explicitDirectorySupported(c.Provider) {
			s.ActionText = "Review the selection, or select its account directory explicitly: inherited sign-in follows whichever environment starts looptender."
		}
		return s
	case !SignInCheckedExternally(c.Provider) && (c.Reason == "unsupported" || !supported(c.Provider)):
		return Status{State: StatusUnsupported, Text: "Sign-in is not checked for this provider."}
	case c.Attention == "context_changed":
		return Status{State: StatusNotChecked, Text: "The last check ran in a different environment.", Action: "check", ActionText: "Check again."}
	case c.Attention == "check_failed":
		why := checkFailedText[c.Reason]
		if c.Provider == "cursor" && cursorCheckFailedText[c.Reason] != "" {
			why = cursorCheckFailedText[c.Reason]
		}
		if why == "" {
			why = "it did not establish a result"
		}
		return Status{State: StatusCheckFailed, Text: "Last check failed: " + why + ".", Action: "check", ActionText: "Check again."}
	case c.Auth.State == "reported_absent":
		return Status{State: StatusNotSignedIn, Text: "Not signed in.", Action: "sign_in", ActionText: "Sign in with the provider's own tool for this selection, then check again."}
	case c.Auth.State == "reported_present":
		s := Status{State: StatusSignedIn, Text: "Signed in."}
		if c.Plan.Value != "" {
			s.Text = "Signed in · " + c.Plan.Text + " plan."
		}
		if c.Auth.CheckAgain {
			s.Action, s.ActionText = "check", "Check again to confirm; the last check is over a day old."
		}
		return s
	}
	return Status{State: StatusNotChecked, Text: "Not checked yet.", Action: "check", ActionText: "Check this account."}
}
