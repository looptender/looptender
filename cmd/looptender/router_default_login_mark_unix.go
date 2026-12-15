//go:build unix

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/router/login"
)

const routerDefaultLoginQuestion = "Which account is the default claude login?"

type routerDefaultLoginMarkPlan struct {
	catalog string
	key     string
	marked  *accounts.Entry
	target  *accounts.Entry
	choices []routerDefaultLoginChoice
}

func routerDefaultLoginMarkFor(routerDir, accountsDir, account string, clear bool) (routerDefaultLoginMarkPlan, string, string) {
	_, in, _, _, defAcc := routerSwitchingInputs(routerDir, accountsDir)
	catDir := in.Record.AccountsDir
	if catDir == "" {
		catDir = defAcc
	}
	if catDir == "" || in.Catalog == nil {
		return routerDefaultLoginMarkPlan{}, "refused", "The accounts catalog could not be read. Nothing was changed."
	}
	cat := *in.Catalog
	if account != "" {
		account = accountOrderResolve(cat, account)
		if account == "" {
			return routerDefaultLoginMarkPlan{}, "review_again", "That account is no longer in the catalog. Read Accounts again; nothing was changed."
		}
	}
	p := routerDefaultLoginMarkPlan{catalog: catDir, marked: accounts.DefaultLoginEntry(cat)}
	if p.marked == nil {
		return p, "review_again", "No account is marked as the default login now. Read Accounts again; nothing was changed."
	}
	for _, c := range routerDefaultLoginCandidates(cat, in.UserHome) {
		if c.ID != p.marked.ID {
			p.choices = append(p.choices, c)
		}
	}
	parts := []string{catDir, p.marked.ID}
	for _, e := range cat.Entries {
		parts = append(parts, e.ID+"/"+e.Revision)
	}
	p.key = strings.Join(parts, "\n")
	if clear {
		if account != p.marked.ID {
			return p, "review_again", "The default login mark changed. Read Accounts again; nothing was changed."
		}
		return p, "", ""
	}
	if account == "" {
		return p, "", ""
	}
	for _, c := range p.choices {
		if c.ID == account {
			for i := range cat.Entries {
				if cat.Entries[i].ID == account {
					p.target = &cat.Entries[i]
				}
			}
		}
	}
	if p.target == nil {
		return p, "review_again", "That account cannot be the default login now. Read Accounts again; nothing was changed."
	}
	return p, "", ""
}

func routerDefaultLoginMarkPrepare(routerDir, accountsDir, account string, clear bool) ([]dockText, *panelResult, string) {
	if supervisedCaller() {
		return nil, &panelResult{Outcome: "refused", Text: "Only a person can change which account is the default login, from Studio opened outside BB. Nothing was changed."}, ""
	}
	p, outcome, refusal := routerDefaultLoginMarkFor(routerDir, accountsDir, account, clear)
	if refusal != "" {
		return nil, &panelResult{Outcome: outcome, Text: refusal, Retry: outcome == "review_again"}, ""
	}
	home, _ := os.UserHomeDir()
	folder := filepath.Join(home, ".claude")
	if !clear && p.target == nil {
		if len(p.choices) == 0 {
			return nil, &panelResult{Outcome: "refused", Text: "No other Claude Code account has a login folder of its own. Nothing was changed."}, ""
		}
		return nil, &panelResult{Outcome: "choose_default_login", Text: routerDefaultLoginQuestion, Lines: []string{"Login folder: " + folder, "Not checked: no sign-in runs."}, Choices: p.choices}, ""
	}
	if clear {
		return []dockText{
			txt("Stops treating " + p.marked.Label + " as this computer's default Claude Code login (" + folder + ")."),
			txt("If switching is on, sessions on the default login stop switching until the default login is named again."),
			txt("Writes the lowest accounts-file schema the remaining accounts need. Reads no credential and signs nothing in."),
			txt("A provider refusal the router holds on the default login stays recorded, and applies again if an account is marked, until a person lifts it with `looptender router retry --default-login --lift-restriction`."),
		}, nil, p.key
	}
	return []dockText{
		txt("Marks " + p.target.Label + " instead of " + p.marked.Label + " as this computer's default Claude Code login (" + folder + "). Adds no account."),
		caveat("Not checked: it is your statement. If it is wrong, sessions on the default login only miss switching; they are never charged to " + p.target.Label + "."),
		txt("Reads no credential and signs nothing in."),
		caveat("Older looptender builds refuse the accounts file until the mark is cleared."),
	}, nil, p.key
}

func routerDefaultLoginMarkApply(routerDir, accountsDir, account, key string, clear bool) (string, string) {
	if supervisedCaller() {
		return "Only a person can change which account is the default login, from Studio opened outside BB. Nothing was changed.", "refused"
	}
	p, _, refusal := routerDefaultLoginMarkFor(routerDir, accountsDir, account, clear)
	if refusal != "" || key != p.key || (!clear && p.target == nil) {
		return "The accounts changed since this review. Review again; nothing was changed.", "review_again"
	}
	err := accounts.Update(p.catalog, func(f *accounts.File) error {
		m := accounts.DefaultLoginEntry(*f)
		if m == nil || m.ID != p.marked.ID {
			return accounts.ErrChanged
		}
		m.DefaultLogin = false
		if clear {
			return nil
		}
		t := accounts.Find(f, p.target.ID)
		if t == nil || t.Provider != login.ProviderClaude || t.Mode != "explicit_directory" {
			return accounts.ErrChanged
		}
		t.DefaultLogin = true
		return nil
	})
	if err != nil {
		if errors.Is(err, accounts.ErrChanged) {
			return "The accounts changed since this review. Review again; nothing was changed.", "review_again"
		}
		return "The default login mark could not be changed. Nothing was changed.", "refused"
	}
	if clear {
		return p.marked.Label + " is no longer treated as the default login. If switching is on, sessions on the default login stop switching until it is named again.", "done"
	}
	return p.target.Label + " is now this computer's default Claude Code login, as you stated; not checked.", "done"
}
