package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
)

type accountDefaultLoginOut struct {
	Outcome string `json:"outcome"`
	Account string `json:"account,omitempty"`
}

func accountsDefaultLoginCommand(e env, path string, clear, asJSON bool) int {
	if !clear {
		f, err := accounts.Load(path)
		if err != nil {
			e.errf("accounts default-login: catalog unavailable")
			return exitFailed
		}
		out := accountDefaultLoginOut{Outcome: "none"}
		if m := accounts.DefaultLoginEntry(f); m != nil {
			out = accountDefaultLoginOut{Outcome: "marked", Account: m.Label}
		}
		return accountDefaultLoginPrint(e, out, asJSON)
	}
	if os.Getenv("BB_THREAD_ID") != "" || os.Getenv(control.SupervisedLoopVar) != "" || menuOriginMarked() {
		e.errf("accounts default-login: only a person can change which account is this computer's default Claude Code login; nothing changed")
		return exitFailed
	}
	out := accountDefaultLoginOut{Outcome: "none"}
	err := accounts.Update(path, func(f *accounts.File) error {
		if m := accounts.DefaultLoginEntry(*f); m != nil {
			out = accountDefaultLoginOut{Outcome: "cleared", Account: m.Label}
			m.DefaultLogin = false
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, lock.ErrHeld) {
			e.errf("accounts default-login: operation already running")
			return exitSkipped
		}
		e.errf("accounts default-login: catalog unavailable; nothing changed")
		return exitFailed
	}
	return accountDefaultLoginPrint(e, out, asJSON)
}

func accountDefaultLoginPrint(e env, out accountDefaultLoginOut, asJSON bool) int {
	if asJSON {
		raw, _ := json.Marshal(out)
		e.stdout.Write(append(raw, '\n'))
		return exitOK
	}
	switch out.Outcome {
	case "marked":
		fmt.Fprintf(e.stdout, "%s is this computer's default Claude Code login, as stated by a person, not checked.\n", out.Account)
	case "cleared":
		fmt.Fprintf(e.stdout, "%s is no longer treated as this computer's default Claude Code login. If switching is on, sessions on the default login stop switching until the default login is named again in Studio. A provider refusal the router holds on the default login stays recorded until a person lifts it with looptender router retry --default-login --lift-restriction.\n", out.Account)
	default:
		fmt.Fprintf(e.stdout, "No account is marked as this computer's default Claude Code login.\n")
	}
	return exitOK
}
