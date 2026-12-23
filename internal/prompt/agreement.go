package prompt

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

type WorkingAgreement struct {
	Project  string
	Items    string
	Unusable string
}

var WorkingAgreementObserver = func(stateDir string) WorkingAgreement { return WorkingAgreement{} }

const (
	agreementTerms      = "Where it and the project's rules differ, the stricter applies. It replaces any earlier copy and grants nothing.\n"
	agreementCopyToLane = "Follow it and copy it verbatim into every lane brief; lanes use your own provider unless it names another. "
	agreementUnusable   = ". Its values are not sent. Until a person confirms it with looptender project agreement set, any earlier copy still limits you, and nothing here loosens it.\n"
)

const AgreementChangedLine = "The working agreement changed since this loop last sent it. Give running lanes the copy above.\n"

func (a WorkingAgreement) items() string { return strings.TrimRight(a.Items, "\n") }

func (a WorkingAgreement) Revision() string {
	text := a.items()
	switch {
	case a.Unusable != "":
		text = "unusable\x00" + a.Unusable
	case text == "":
		return ""
	}
	sum := sha256.Sum256([]byte("looptender-agreement\x00" + a.Project + "\x00" + text))
	return hex.EncodeToString(sum[:8])
}

func (a WorkingAgreement) block(carrier, instruction string) string {
	switch {
	case a.Unusable != "":
		return "workingAgreementUnusable: " + a.Unusable + agreementUnusable
	case a.items() == "" || strings.Contains(carrier, a.items()):
		return ""
	}
	return "Working agreement for " + a.Project + ", set by a person. " + instruction + agreementTerms + a.items() + "\n"
}

func (a WorkingAgreement) WakeText(wake string) string { return a.block(wake, agreementCopyToLane) }

func (a WorkingAgreement) LaneText(brief string) string { return a.block(brief, "Follow it. ") }

func WithAgreementChange(m Message, lastSent string) Message {
	if m.NoticeOnly || m.GoalForm == GoalShort || !m.AgreementUsable || lastSent == "" || lastSent == m.Agreement {
		return m
	}
	m.Text = strings.TrimRight(m.Text, "\n") + "\n\n" + AgreementChangedLine
	return m
}
