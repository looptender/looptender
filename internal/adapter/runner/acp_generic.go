package runner

import (
	"encoding/json"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
)

const (
	ACPProfileGeneric   = "generic"
	genericACPFactsName = "acp-generic-facts.json"
)

var _ adapter.TurnEndReader = (*Antigravity)(nil)

func NewGenericACP(cfg AntigravityConfig, dir string) *Antigravity {
	cfg.Profile = ACPProfileGeneric
	return NewAntigravity(cfg, dir)
}

type genericACPFacts struct {
	turn                       string
	refused                    bool
	authRequired               bool
	sessionNotFound            bool
	quotaExceeded              bool
	quotaResetsAt              time.Time
	noSessionCapability        bool
	unsupportedProtocolVersion bool
	optionUnavailable          bool
}

func (d Dir) saveGenericACPFacts(f genericACPFacts) error {
	var resets int64
	if f.quotaExceeded && !f.quotaResetsAt.IsZero() {
		resets = f.quotaResetsAt.UnixMilli()
	}
	b, err := json.Marshal(struct {
		Version                    int    `json:"version"`
		Turn                       string `json:"turn"`
		Refused                    bool   `json:"refused"`
		AuthRequired               bool   `json:"authRequired"`
		SessionNotFound            bool   `json:"sessionNotFound"`
		QuotaExceeded              bool   `json:"quotaExceeded"`
		ResetsAtMs                 int64  `json:"resetsAtMs"`
		NoSessionCapability        bool   `json:"noSessionCapability"`
		UnsupportedProtocolVersion bool   `json:"unsupportedProtocolVersion"`
		OptionUnavailable          bool   `json:"optionUnavailable,omitempty"`
	}{1, f.turn, f.refused, f.authRequired, f.sessionNotFound, f.quotaExceeded, resets, f.noSessionCapability, f.unsupportedProtocolVersion, f.optionUnavailable})
	if err != nil {
		return err
	}
	_, err = d.publishAntigravityOnce(genericACPFactsName, b)
	return err
}

func (d Dir) genericACPFacts(turn string) (genericACPFacts, bool) {
	fields, err := d.readAntigravityObject(genericACPFactsName, 10)
	option := err == nil
	if err != nil {
		fields, err = d.readAntigravityObject(genericACPFactsName, 9)
	}
	handshake := err == nil
	if err != nil {
		fields, err = d.readAntigravityObject(genericACPFactsName, 7)
	}
	if err != nil || fields == nil {
		return genericACPFacts{}, false
	}
	var f genericACPFacts
	var resets int64
	if handshake && (!acpFlag(fields, "noSessionCapability", &f.noSessionCapability) || !acpFlag(fields, "unsupportedProtocolVersion", &f.unsupportedProtocolVersion)) {
		return genericACPFacts{}, false
	}
	if option && !acpFlag(fields, "optionUnavailable", &f.optionUnavailable) {
		return genericACPFacts{}, false
	}
	if !acpString(fields, "turn", &f.turn) || f.turn != turn ||
		!acpFlag(fields, "refused", &f.refused) ||
		!acpFlag(fields, "authRequired", &f.authRequired) ||
		!acpFlag(fields, "sessionNotFound", &f.sessionNotFound) ||
		!acpFlag(fields, "quotaExceeded", &f.quotaExceeded) ||
		!acpInt(fields, "resetsAtMs", &resets) || resets < 0 || (resets > 0 && !f.quotaExceeded) {
		return genericACPFacts{}, false
	}
	if resets > 0 {
		f.quotaResetsAt = time.UnixMilli(resets).UTC()
	}
	return f, true
}

func (a *Antigravity) classifyGenericACP(v antigravityView, failed decide.Observation) decide.Observation {
	if !v.hasTurn || (v.hasHold && v.hold.NeedsUser) {
		return failed
	}
	facts, ok := v.turnDir.genericACPFacts(v.turn)
	if !ok {
		return failed
	}
	exit := failed.Evidence.ExitCode
	switch {
	case facts.sessionNotFound:
		failed.SessionLost = !v.reset
		failed.Evidence = evidence.Clean(evidence.Detail{Source: "acp", Code: "not_found_error", ExitCode: exit})
	case facts.refused:
		failed.ErrorClass = decide.ErrRefused
		failed.Evidence = evidence.Clean(evidence.Detail{Source: "acp", Code: "refusal", ExitCode: exit})
	case facts.authRequired:
		failed.ErrorClass = decide.ErrAuth
		failed.Evidence = evidence.Clean(evidence.Detail{Source: "acp", Code: "unauthenticated", ExitCode: exit})
	case facts.quotaExceeded:
		failed.ErrorClass = decide.ErrRateLimit
		if at, ok := acpFutureReset(facts.quotaResetsAt, time.Now()); ok {
			failed.ResetsAt = at
		} else {
			failed.ResetUnknown = true
		}
		failed.Evidence = evidence.Clean(evidence.Detail{Source: "acp", Code: "quota_exceeded", ExitCode: exit})
	case facts.noSessionCapability:
		failed.Evidence = evidence.Clean(evidence.Detail{Source: "acp", Code: "no_session_capability", ExitCode: exit})
	case facts.unsupportedProtocolVersion:
		failed.Evidence = evidence.Clean(evidence.Detail{Source: "acp", Code: "unsupported_protocol_version", ExitCode: exit})
	case facts.optionUnavailable:
		failed.Evidence = evidence.Clean(evidence.Detail{Source: "acp", Code: "option_unavailable", ExitCode: exit})
	}
	return failed
}
