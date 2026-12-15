package main

import (
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

const studioSignInCheckFor = 10 * time.Minute

type studioSignInCheck struct {
	Outcome string    `json:"outcome"`
	Text    string    `json:"text"`
	At      time.Time `json:"at"`
}

func accountSignInCheck(e accounts.Entry, logins map[string]accounts.LoginEntry, now time.Time) *studioSignInCheck {
	a := e.Attempt
	if a == nil || a.At.IsZero() || now.Sub(a.At) >= studioSignInCheckFor || a.At.After(now.Add(time.Minute)) {
		return nil
	}
	found := func(outcome, text string) *studioSignInCheck {
		return &studioSignInCheck{Outcome: outcome, Text: text + " Nothing was recorded.", At: a.At}
	}
	switch a.Auth {
	case "reported_absent":
		return found("failed", "the provider reports no login for this entry.")
	case "reported_present":
		if e.Provider != "claude-code" || logins == nil {
			return nil
		}
		if last := logins[e.ID].Last; last.Fingerprint == "" || !last.At.Equal(a.At) {
			return found("uncertain", "the provider says this entry is signed in, but not which account.")
		}
		return nil
	}
	switch a.Reason {
	case "timeout":
		return found("uncertain", "the provider's status command did not answer in time.")
	case "context_changed":
		return found("uncertain", "the entry's program or folders changed since it was set up, so it was not checked.")
	}
	return found("uncertain", "the provider did not say whether this entry is signed in.")
}

func (c *panelChanges) studioAccountCheck(accountID string) panelChangeReply {
	reply := c.runAccountCheck(accountID)
	if reply.Result == nil || reply.Result.Outcome != "done" {
		return reply
	}
	dir, err := accountsDirectory(c.reader.accountsDir)
	if err != nil {
		return reply
	}
	f, err := accounts.Load(dir)
	if err != nil {
		return reply
	}
	e := accounts.Find(&f, accountID)
	if e == nil {
		return reply
	}
	label := studioAccountLabel(e.Label, e.Provider)
	logins, err := accounts.LoadLogins(dir)
	if err != nil {
		return panelChangeReply{Result: &panelResult{Outcome: "uncertain", Text: label + ": the check ran, but its record could not be read."}}
	}
	if found := accountSignInCheck(*e, logins, c.now().UTC()); found != nil {
		return panelChangeReply{Result: &panelResult{Outcome: found.Outcome, Text: label + ": " + found.Text}}
	}
	if e.Provider != "claude-code" {
		return panelChangeReply{Result: &panelResult{Outcome: "done", Text: label + " is signed in. Which account it is, is not recorded for this provider."}}
	}
	return panelChangeReply{Result: &panelResult{Outcome: "done", Text: "Checked the sign-in for " + label + "."}}
}
