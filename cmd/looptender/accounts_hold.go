package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/lock"
)

func fromAgentSession() bool {
	return os.Getenv("BB_THREAD_ID") != "" || os.Getenv(control.SupervisedLoopVar) != "" || os.Getenv("KEEPGOING_SUPERVISED_LOOP") != "" || menuOriginMarked()
}

type accountHoldClearOut struct {
	SchemaVersion int        `json:"schemaVersion"`
	Outcome       string     `json:"outcome"`
	Account       string     `json:"account"`
	AccountLabel  string     `json:"accountLabel,omitempty"`
	RecordedAt    *time.Time `json:"recordedAt,omitempty"`
}

func accountsClearHoldCommand(e env, path, account string, asJSON bool) int {
	if !config.ValidAccountID(account) {
		e.errf("accounts clear-hold: --account is required: the account's catalog ID, as looptender status prints it")
		return exitUsage
	}
	if fromAgentSession() {
		e.errf("accounts clear-hold: only a person from an ordinary terminal outside BB and supervised sessions may clear an account hold; nothing changed")
		return exitFailed
	}
	removed, cleared, err := accounts.ClearAccountHold(path, account)
	if err != nil {
		if errors.Is(err, lock.ErrHeld) {
			e.errf("accounts clear-hold: operation already running")
			return exitSkipped
		}
		e.errf("accounts clear-hold: account-holds.json could not be read or updated; nothing changed")
		return exitFailed
	}
	label := accountLabelIn(path, account)
	out := accountHoldClearOut{SchemaVersion: 1, Outcome: "none", Account: account, AccountLabel: label}
	if cleared {
		at := removed.RecordedAt.UTC()
		out.Outcome, out.RecordedAt = "cleared", &at
	}
	if asJSON {
		raw, _ := json.Marshal(out)
		e.stdout.Write(append(raw, '\n'))
		return exitOK
	}
	name := shownAccount(account, label)
	if cleared {
		fmt.Fprintf(e.stdout, "Cleared the hold on account %s (recorded %s). Resume held loops with looptender resume.\n", name, out.RecordedAt.Format(time.RFC3339))
	} else {
		fmt.Fprintf(e.stdout, "No hold is recorded for account %s; nothing changed.\n", name)
	}
	return exitOK
}

type accountHoldStatus struct {
	Account      string           `json:"account,omitempty"`
	AccountLabel string           `json:"accountLabel,omitempty"`
	Provider     string           `json:"provider,omitempty"`
	Active       bool             `json:"active"`
	RecordedAt   *time.Time       `json:"recordedAt,omitempty"`
	Loop         string           `json:"loop,omitempty"`
	SetBy        string           `json:"setBy,omitempty"`
	Evidence     *evidence.Detail `json:"evidence,omitempty"`
	Unreadable   bool             `json:"unreadable,omitempty"`
	Error        string           `json:"error,omitempty"`
}

func describeAccountHold(a config.Agent) *accountHoldStatus {
	dir := providerRestrictionsDir()
	if dir == "" {
		return nil
	}
	f, err := accounts.LoadAccountHolds(dir)
	if err != nil {
		return &accountHoldStatus{Unreadable: true, Error: "account-holds.json could not be read; checks hold until it is fixed"}
	}
	h, held := f.Holds[a.Account]
	if !held {
		return nil
	}
	at := h.RecordedAt.UTC()
	return &accountHoldStatus{Account: h.Account, AccountLabel: accountLabelIn(dir, h.Account), Provider: h.Provider, Active: true,
		RecordedAt: &at, Loop: h.Loop, SetBy: h.SetBy, Evidence: h.Evidence}
}

func printAccountHold(w io.Writer, h *accountHoldStatus) {
	switch {
	case h == nil:
	case h.Unreadable:
		fmt.Fprintf(w, "account:   hold record unreadable (%s)\n", h.Error)
	case h.Active:
		why := "refused for a plan or billing reason"
		if h.SetBy == accounts.HoldSetByPerson {
			why = "narrowed by a person from a provider-wide restriction"
		}
		fmt.Fprintf(w, "account:   %s held since %s, %s (held for a person; clear with looptender accounts clear-hold --account %s)\n",
			shownAccount(h.Account, h.AccountLabel), h.RecordedAt.Format(time.RFC3339), why, h.Account)
	}
}
