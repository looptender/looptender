package accounts

// Status is a card's one plain line: the state of the account as this reader
// sees it, and the one action that changes it. It is derived from the card's
// login evidence and, once quota is attached, from whether the current
// environment still matches the entry's binding. It never implies a quota
// reading; quota stays on the card's Quota.
type Status struct {
	// State is one of the Status* values.
	State string `json:"state"`
	Text  string `json:"text"`
	// Action names what fixes it: "review_selection", "sign_in", "check",
	// or "" when nothing is needed.
	Action     string `json:"action,omitempty"`
	ActionText string `json:"actionText,omitempty"`
}

const (
	StatusSignedIn    = "signed_in"
	StatusNotSignedIn = "not_signed_in"
	StatusNeedsReview = "needs_review"
	StatusCheckFailed = "check_failed"
	StatusNotChecked  = "not_checked"
	StatusUnsupported = "unsupported"
)

var checkFailedText = map[string]string{
	"version_unavailable": "the selected CLI did not report its version",
	"command_unavailable": "the selected CLI could not be run",
	"timeout":             "the status command timed out",
	"cancelled":           "the check was cancelled",
	"status_unavailable":  "the status command failed",
	"schema_unavailable":  "the status output was not recognized",
}

// cursorCheckFailedText replaces checkFailedText where Cursor's check means
// something narrower. The reasons are the catalog's existing ones, so a build
// that predates the Cursor check still reads the record.
var cursorCheckFailedText = map[string]string{
	"command_unavailable": "the agent command was not found on PATH",
	"status_unavailable":  "Grok Build (formerly Cursor) did not confirm an account (stored credentials without an account, or the status command failed)",
	"not_checked":         "CURSOR_API_KEY or CURSOR_AUTH_TOKEN is set, so the stored login was not checked",
}

// cardStatus says what a person needs to know about c. A binding that does
// not hold in this reader's environment needs review, whatever an earlier
// check from elsewhere recorded; it is said before "unsupported", since a
// provider whose sign-in is not checked still has a binding and quota.
func cardStatus(c Card) Status {
	// Whether this reader's environment matches the binding: from Bound
	// (QuotaViews) once quota is attached, else from the recorded check.
	review := c.Attention == "context_changed"
	if c.Quota != nil {
		review = c.Quota.unbound
	} else if c.unbound != nil {
		review = *c.unbound
	}
	switch {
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
		// Recorded by a check from another environment; this one matches.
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
