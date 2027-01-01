package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/lock"
)

type restrictionNarrowOut struct {
	SchemaVersion int              `json:"schemaVersion"`
	Outcome       string           `json:"outcome"`
	Reason        string           `json:"reason,omitempty"`
	Provider      string           `json:"provider"`
	Account       string           `json:"account,omitempty"`
	AccountLabel  string           `json:"accountLabel,omitempty"`
	RecordedAt    *time.Time       `json:"recordedAt,omitempty"`
	Evidence      *evidence.Detail `json:"evidence,omitempty"`
}

var narrowRefusals = map[decide.NarrowVerdict]string{
	decide.NarrowNoAccount:       "the refused route stated no account, so there is no account to hold instead",
	decide.NarrowSeveralAccounts: "more than one account was refused, or a refused route stated none",
	decide.NarrowRealRestriction: "the provider reported an account on hold or a policy block, not a plan or billing gap",
}

func accountsNarrowRestrictionCommand(e env, path, provider, account string, accountGiven, asJSON bool) int {
	const op = "accounts narrow-restriction"
	prov := accounts.CanonicalProvider(provider)
	if prov == "" {
		e.errf("%s: --provider is required (for example claude-code or codex)", op)
		return exitUsage
	}
	if accountGiven && !config.ValidAccountID(account) {
		e.errf("%s: --account takes the catalog ID that the review without --account prints", op)
		return exitUsage
	}
	if fromAgentSession() {
		e.errf("%s: only a person from an ordinary terminal outside BB and supervised sessions may narrow a provider restriction; nothing changed", op)
		return exitFailed
	}
	var n accounts.Narrowing
	var err error
	if accountGiven {
		n, err = accounts.NarrowProviderRestriction(path, prov, account)
	} else {
		n, err = accounts.ReviewNarrowing(path, prov)
	}
	if err != nil {
		if errors.Is(err, lock.ErrHeld) {
			e.errf("%s: operation already running", op)
			return exitSkipped
		}
		e.errf("%s: the restriction or hold record could not be read or updated; the provider stays held", op)
		return exitFailed
	}
	r := n.Restriction
	label := accountLabelIn(path, r.Account)
	out := restrictionNarrowOut{SchemaVersion: 1, Outcome: "none", Provider: prov}
	code := exitOK
	if n.Found {
		at := r.RecordedAt.UTC()
		out.Account, out.AccountLabel, out.RecordedAt, out.Evidence = r.Account, label, &at, r.Evidence
		switch {
		case n.Narrowed:
			out.Outcome = "narrowed"
		case n.Verdict != decide.NarrowAllowed:
			out.Outcome, out.Reason, code = "refused", string(n.Verdict), exitFailed
		case accountGiven:
			out.Outcome, out.Reason, code = "refused", "different_account", exitFailed
		default:
			out.Outcome = "review"
		}
	}
	if asJSON {
		raw, _ := json.Marshal(out)
		e.stdout.Write(append(raw, '\n'))
		return code
	}
	name := shownAccount(r.Account, label)
	switch out.Outcome {
	case "none":
		fmt.Fprintf(e.stdout, "No provider-wide restriction is recorded for %s; nothing changed.\n", prov)
	case "narrowed":
		fmt.Fprintf(e.stdout, "Only account %s is held now; the provider-wide restriction for %s is gone. Resume the held loops on other accounts with looptender resume. Clear this hold later with looptender accounts clear-hold --account %s.\n", name, prov, r.Account)
	case "refused":
		why := narrowRefusals[n.Verdict]
		if n.Verdict == decide.NarrowAllowed {
			why = "the refused account is " + name + ", not the one given"
		}
		e.errf("%s: %s; nothing changed", op, why)
	case "review":
		fmt.Fprintf(e.stdout, "%s has been restricted since %s, refused on account %s%s.\n", prov, out.RecordedAt.Format(time.RFC3339), name, restrictionSignal(r.Evidence))
		fmt.Fprintln(e.stdout, "Looptender cannot tell from this signal whether the refusal is about this account's plan or about you. Read the provider's message in the refused session first.")
		fmt.Fprintf(e.stdout, "If it is only about this account's plan or billing, this holds that account and lets loops on other %s accounts carry on:\n", prov)
		fmt.Fprintf(e.stdout, "  looptender accounts narrow-restriction --provider %s --account %s\n", prov, r.Account)
		fmt.Fprintln(e.stdout, "Nothing changed.")
	}
	return code
}

func restrictionSignal(d *evidence.Detail) string {
	if d == nil {
		return ""
	}
	text := ""
	if d.Code != "" && d.Code != "unavailable" {
		text = ", code " + d.Code
	}
	if d.HTTPStatus != nil {
		text += fmt.Sprintf(", HTTP %d", *d.HTTPStatus)
	}
	return text
}
