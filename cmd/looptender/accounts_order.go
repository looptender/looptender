package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/lock"
)

// accountOrderNote says, wherever the order is shown or changed, what it does
// not change.
const accountOrderNote = "Display order only: no route order, loop, revision or binding was changed."

// accountOrderResolve maps a catalog ID or a handle from accounts list to the
// catalog ID, or "" when the catalog names neither.
func accountOrderResolve(f accounts.File, value string) string {
	if accounts.Find(&f, value) != nil {
		return value
	}
	if id, ok := f.ByHandle(value); ok {
		return id
	}
	return ""
}

// accountOrderMove returns order with id moved one place up or down, or to
// the first or last place.
func accountOrderMove(order []string, id, move string) ([]string, bool) {
	at := -1
	for i, x := range order {
		if x == id {
			at = i
		}
	}
	if at < 0 {
		return nil, false
	}
	to := at
	switch move {
	case "up":
		to = max(at-1, 0)
	case "down":
		to = min(at+1, len(order)-1)
	case "first":
		to = 0
	case "last":
		to = len(order) - 1
	default:
		return nil, false
	}
	out := append(append([]string{}, order[:at]...), order[at+1:]...)
	out = append(out[:to], append([]string{id}, out[to:]...)...)
	return out, true
}

// accountsOrder shows or sets the order Accounts shows entries in. With
// nothing to change it prints the current order.
func accountsOrder(e env, dir, set, id, move string, reset, asJSON bool) int {
	f, err := accounts.Load(dir)
	if err != nil {
		e.errf("accounts order: catalog unavailable")
		return exitFailed
	}
	saved, err := accounts.LoadOrder(dir)
	if err != nil && set == "" && move == "" && !reset {
		e.errf("accounts order: the saved order is unreadable; set it again or reset it")
		return exitFailed
	}
	changed := false
	switch {
	case reset:
		if set != "" || move != "" || id != "" {
			return exitUsage
		}
		err = accounts.ResetOrder(dir)
		changed = true
	case set != "":
		if move != "" || id != "" {
			return exitUsage
		}
		var ids []string
		for _, v := range strings.Split(set, ",") {
			got := accountOrderResolve(f, strings.TrimSpace(v))
			if got == "" {
				e.errf("accounts order: %q is not a catalog ID or handle", strings.TrimSpace(v))
				return exitUsage
			}
			ids = append(ids, got)
		}
		_, err = accounts.SetOrder(dir, ids)
		changed = true
	case move != "":
		target := accountOrderResolve(f, id)
		if target == "" {
			e.errf("accounts order: --move needs --id with a catalog ID or handle")
			return exitUsage
		}
		next, ok := accountOrderMove(accounts.Ordered(f, saved), target, move)
		if !ok {
			e.errf("accounts order: --move is up, down, first or last")
			return exitUsage
		}
		_, err = accounts.SetOrder(dir, next)
		changed = true
	case id != "":
		return exitUsage
	}
	if err != nil {
		switch {
		case errors.Is(err, lock.ErrHeld):
			e.errf("accounts order: another order change is running")
			return exitSkipped
		case errors.Is(err, accounts.ErrChanged):
			e.errf("accounts order: an ID is listed twice or is not in the catalog; nothing was changed")
			return exitUsage
		}
		e.errf("accounts order: the order could not be saved; nothing was changed")
		return exitFailed
	}
	if changed {
		if f, err = accounts.Load(dir); err != nil {
			e.errf("accounts order: catalog unavailable")
			return exitFailed
		}
		if saved, err = accounts.LoadOrder(dir); err != nil {
			saved = nil
		}
	}
	order := accounts.Ordered(f, saved)
	if asJSON {
		type item struct {
			ID       string `json:"id"`
			Handle   string `json:"handle,omitempty"`
			Label    string `json:"label"`
			Provider string `json:"provider"`
		}
		out := struct {
			SchemaVersion int    `json:"schemaVersion"`
			Saved         bool   `json:"saved"`
			Changed       bool   `json:"changed"`
			Accounts      []item `json:"accounts"`
		}{SchemaVersion: 1, Saved: saved != nil, Changed: changed, Accounts: []item{}}
		for _, x := range order {
			c := accounts.Find(&f, x)
			out.Accounts = append(out.Accounts, item{x, f.Handle(x), c.Label, c.Provider})
		}
		if json.NewEncoder(e.stdout).Encode(out) != nil {
			return exitFailed
		}
		return exitOK
	}
	for i, x := range order {
		c := accounts.Find(&f, x)
		fmt.Fprintf(e.stdout, "%d. %s  %s  %s\n", i+1, c.Label, c.Provider, x)
	}
	if saved == nil {
		fmt.Fprintln(e.stdout, "No order is saved; accounts show in the order they were added.")
	}
	fmt.Fprintln(e.stdout, accountOrderNote)
	return exitOK
}
