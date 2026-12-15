package main

import (
	"github.com/looptender/looptender/internal/accounts"
)

func (c *panelChanges) studioAccountCheck(accountID string) panelChangeReply {
	var before accounts.LoginMark
	if dir, err := accountsDirectory(c.reader.accountsDir); err == nil {
		if f, err := accounts.Load(dir); err == nil {
			if e := accounts.Find(&f, accountID); e != nil {
				if logins, err := accounts.LoadLogins(dir); err == nil {
					before = logins[e.ID].Last
				}
			}
		}
	}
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
	auth := ""
	if e.Attempt != nil {
		auth = e.Attempt.Auth
	}
	switch auth {
	case "reported_absent":
		return panelChangeReply{Result: &panelResult{Outcome: "failed", Text: label + ": the provider reports no login for this entry. Nothing was recorded."}}
	case "reported_present":
	default:
		return panelChangeReply{Result: &panelResult{Outcome: "uncertain", Text: label + ": the provider did not say whether this entry is signed in. Nothing was recorded."}}
	}
	if e.Provider != "claude-code" {
		return panelChangeReply{Result: &panelResult{Outcome: "done", Text: label + " is signed in. Which account it is, is not recorded for this provider."}}
	}
	logins, err := accounts.LoadLogins(dir)
	if after := logins[e.ID].Last; err != nil || after.Fingerprint == "" || after == before {
		return panelChangeReply{Result: &panelResult{Outcome: "uncertain", Text: label + " is signed in, but the provider did not say which account. Nothing was recorded."}}
	}
	return panelChangeReply{Result: &panelResult{Outcome: "done", Text: "Checked the sign-in for " + label + "."}}
}
