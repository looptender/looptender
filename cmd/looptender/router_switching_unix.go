//go:build unix

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/router/login"
)

const routerSwitchingBuilt = true

func routerSwitchingInputs(routerDir, accountsDir string) (string, routerOnInputs, routerStateFile, *pointerStateFile, string) {
	dir, err := resolveRouterDir(routerDir)
	if err != nil {
		return "", routerOnInputs{}, routerStateFile{}, nil, ""
	}
	rec, recorded, _ := readRouterServiceRecord(dir)
	defAcc, _ := accountsDirectory(accountsDir)
	accDir := rec.AccountsDir
	if accDir == "" {
		accDir = defAcc
	}
	var cat *accounts.File
	if f, err := loadRouterCatalog(accDir); err == nil {
		cat = &f
	}
	st, _ := readRouterState(dir)
	ps, _ := readPointerState(dir)
	userHome, _ := os.UserHomeDir()
	return dir, routerOnInputs{Record: rec, Recorded: recorded, Catalog: cat, Set: st.Accounts, UserHome: userHome, Managed: routerManagedRefusal()}, st, ps, defAcc
}

func routerSwitchingService(ctx context.Context, dir, defAcc string, in *routerOnInputs, probe bool) (routerServiceFix, bool) {
	fix, ok := routerServiceFixFor(ctx, routerSwitchingHost(), dir, defAcc, probe)
	if ok && fix.need != "" {
		if fix.record.AccountsDir != in.Record.AccountsDir {
			in.Catalog = nil
			if f, err := loadRouterCatalog(fix.record.AccountsDir); err == nil {
				in.Catalog = &f
			}
		}
		in.Record, in.Recorded = fix.record, true
	}
	return fix, ok
}

func routerSwitchingPointed(st routerStateFile, ps *pointerStateFile) (bool, []string) {
	if !st.Enabled || ps == nil || len(ps.Entries) == 0 {
		return false, nil
	}
	dirs := make([]string, 0, len(ps.Entries))
	for _, pe := range ps.Entries {
		if pe.Record.Unpointed {
			continue
		}
		dirs = append(dirs, canonicalDir(filepath.Dir(pe.Path)))
	}
	return true, dirs
}

func routerSwitchingRecorded(routerDir, accountsDir string) *studioSwitching {
	dir, _, st, ps, _ := routerSwitchingInputs(routerDir, accountsDir)
	if dir == "" {
		return nil
	}
	out := &studioSwitching{}
	out.On, out.pointed = routerSwitchingPointed(st, ps)
	return out
}

func routerSwitchingSummary(ctx context.Context, routerDir, accountsDir string) *studioSwitching {
	dir, in, st, ps, defAcc := routerSwitchingInputs(routerDir, accountsDir)
	if dir == "" {
		return nil
	}
	if _, err := os.Lstat(dir); err != nil && !in.Recorded {
		if in.Catalog == nil {
			return nil
		}
		if len(routerAllEntries(*in.Catalog)) == 0 {
			return nil
		}
	}
	out := &studioSwitching{Available: in.Recorded, Provider: login.ProviderClaude, ProviderName: studioProviderName(login.ProviderClaude)}
	if in.Catalog != nil {
		order, _, _ := routerSubscriptions(*in.Catalog, in.Set, in.UserHome, login.ProviderClaude)
		n := len(order)
		out.Accounts = &n
	}
	out.On, out.pointed = routerSwitchingPointed(st, ps)
	fix, _ := routerSwitchingService(ctx, dir, defAcc, &in, false)
	plan, refusal, need := planRouterOnNeed(in)
	step := routerSwitchingNeedStep(in, need)
	switch {
	case out.On:
		dirs, direct := []string{}, []string{}
		for _, pe := range ps.Entries {
			if pe.Record.Unpointed {
				direct = append(direct, filepath.Dir(pe.Path))
				continue
			}
			dirs = append(dirs, filepath.Dir(pe.Path))
		}
		out.Text = "On for Claude Code sessions in " + strings.Join(dirs, ", ") + "."
		if len(dirs) == 0 {
			out.Text = "On, but no session is switched now."
		}
		if len(direct) > 0 {
			out.Problems = append(out.Problems, "The router's front could not be used, so sessions in "+strings.Join(direct, ", ")+" go direct to the provider and are not switched. Turn switching off and on again to repair it.")
		}
		if refusal == "" {
			out.Text += " Order: " + strings.Join(plan.Order, ", ") + "."
		}
		if in.Managed != "" {
			out.Problems = append(out.Problems, "Account router: "+in.Managed+".")
		}
		found := observeRouterPointers(ctx, dir)
		for _, p := range found.Problems {
			out.Problems = append(out.Problems, "Account router: "+p+".")
		}
		for _, f := range found.Foreign {
			out.Problems = append(out.Problems, f.text()+".")
		}
		if status := readRouterStatus(dir); status.Answering {
			if status.ServingAt != nil && in.Catalog != nil {
				out.serving, out.servingAt = in.Catalog.Handle(status.Serving), *status.ServingAt
			}
			if in.Catalog != nil {
				out.router = studioRouterViewOf(*in.Catalog, status)
			}
			if status.DefaultLoginHeld != "" {
				out.Problems = append(out.Problems, status.DefaultLoginHeld+".")
			}
			for _, s := range status.Subscriptions {
				if s.Restricted != nil || (s.Login != login.StateReadable && s.Login != "not_read") {
					out.Problems = append(out.Problems, s.Label+": "+s.Text+".")
				}
				if s.DefaultLogin != nil && s.DefaultLogin.Held != nil {
					out.Problems = append(out.Problems, "Default login (stated as "+s.Label+", not checked): refused by the provider, so its sessions stay on their own login and are never moved until a person lifts it with `looptender router retry --default-login --lift-restriction`.")
				}
			}
		} else {
			out.Problems = append(out.Problems, "The router is not answering, so every session is on its own subscription. Turn switching off and on again to repair it.")
		}
	case fix.problem != "":
		out.Text = "Off. To turn it on: " + fix.problem + "."
	case step != "":
		out.Text = "Off · 1 step left: " + step
	case refusal != "":
		out.Text = "Off. To turn it on: " + refusal + "."
	default:
		out.Text = "Off. Ready to turn on for " + plan.ClaudeDir + ", order " + strings.Join(plan.Order, ", ") + "."
		switch fix.need {
		case routerFixInstall:
			out.Text += " Turning it on also installs the router service."
		case routerFixRepair:
			out.Text += " Turning it on also repairs the router service."
		}
	}
	return out
}

func routerPlanKey(p routerOnPlan) string {
	return p.Settings + "\x00" + p.FrontURL + "\x00" + strings.Join(p.IDs, ",")
}

func routerSwitchingPrepare(ctx context.Context, routerDir, accountsDir string, want bool) ([]string, string, string, string) {
	if supervisedCaller() {
		return nil, "refused", "Only a person can turn subscription switching on or off, from Studio opened outside BB. Nothing was changed.", ""
	}
	dir, in, st, ps, defAcc := routerSwitchingInputs(routerDir, accountsDir)
	if dir == "" {
		return nil, "refused", "The router's directory cannot be found. Nothing was changed.", ""
	}
	on := st.Enabled && ps != nil && len(ps.Entries) > 0
	if on == want {
		state := "off"
		if want {
			state = "on"
		}
		return nil, "unchanged", "Subscription switching is already " + state + ". Nothing was changed.", ""
	}
	if !want {
		return []string{
			"Claude Code sessions go back to their own subscription at once: the pointer in their settings is rewritten to the provider's own address.",
			"Running sessions that started while it was on stay on their own login; nothing is cut.",
			"The router service stays installed and idle, so turning switching on again needs no setup.",
		}, "", "", ""
	}
	fix, managed := routerSwitchingService(ctx, dir, defAcc, &in, true)
	if fix.problem != "" {
		return nil, "refused", "Not turned on: " + fix.problem + ". Nothing was changed.", ""
	}
	plan, refusal, need := planRouterOnNeed(in)
	if text, lines := routerSwitchingNeedText(in, need); text != "" {
		return lines, routerSwitchingNeedOutcome[need.kind], text, ""
	}
	if refusal != "" {
		return nil, "refused", "Not turned on: " + refusal + ". Nothing was changed.", ""
	}
	if !managed {
		if refusal := ownFrontRefusal(ctx, dir, plan.FrontURL); refusal != "" {
			return nil, "refused", "Not turned on: " + refusal + ". Nothing was changed.", ""
		}
	}
	lines := []string{}
	host := routerSwitchingHost()
	switch fix.need {
	case routerFixInstall:
		lines = append(lines, "First installs the router service: two "+host.managerWords()+" that run "+fix.record.Executable+", start at login and keep running when BB or Studio quits. The front listens on "+plan.FrontURL+" only, with a certificate made on this computer, and forwards to the provider's own address.")
	case routerFixRepair:
		lines = append(lines, "First repairs the router service: registers its two "+host.managerWords()+" again to run "+fix.record.Executable+". The front listens on "+plan.FrontURL+" only, with a certificate made on this computer, and forwards to the provider's own address.")
	}
	if managed && in.Record.AccountsDir != "" {
		lines = append(lines, "Subscriptions come from the accounts catalog in "+in.Record.AccountsDir+".")
	}
	lines = append(lines,
		"Points "+plan.Settings+" at the local router, so Claude Code sessions that use "+plan.ClaudeDir+" continue on the next subscription with room when theirs is at a limit. BB's Claude threads are among them when BB's CLAUDE_CONFIG_DIR is unset or is that folder.",
		"The same settings name the front's certificate, so those sessions refuse any other program on its port. It covers 127.0.0.1 and localhost only.",
		"Order: "+strings.Join(plan.Order, ", ")+". New sessions are covered; sessions already running are covered after they restart.",
		routerSpreadLine,
		"A refusal, a policy block or an account restriction never moves a session.",
		routerPlanTermsLine,
	)
	if note := routerTrustReplaced("where Studio runs", plan.Settings); note != "" {
		lines = append(lines, note)
	}
	return lines, "", "", routerPlanKey(plan) + "\x00" + fix.key()
}

func routerSwitchingApply(ctx context.Context, routerDir, accountsDir string, want bool, key string) (string, string) {
	if want && supervisedCaller() {
		return "Only a person can turn subscription switching on or off, from Studio opened outside BB. Nothing was changed.", "refused"
	}
	ctx, cancel := context.WithTimeout(ctx, routerApplyBudget)
	defer cancel()
	installed := false
	if want {
		dir, in, _, _, defAcc := routerSwitchingInputs(routerDir, accountsDir)
		if dir == "" {
			return "The router's directory cannot be found. Nothing was changed.", "refused"
		}
		fix, _ := routerSwitchingService(ctx, dir, defAcc, &in, true)
		plan, refusal := planRouterOn(in)
		if fix.problem != "" || refusal != "" || key != routerPlanKey(plan)+"\x00"+fix.key() {
			return "The subscriptions, their order or the router changed since this review. Review again; nothing was changed.", "review_again"
		}
		if fix.need != "" {
			if msg := routerServiceApplyFix(ctx, routerSwitchingHost(), fix); msg != "" {
				return "Not turned on: the router service could not be set up (" + msg + "). Switching stays off.", "refused"
			}
			installed = true
		}
	}
	var out, errOut bytes.Buffer
	e := env{ctx: ctx, stdout: &out, stderr: &errOut}
	args := []string{}
	if routerDir != "" {
		args = append(args, "--dir", routerDir)
	}
	var code int
	if want {
		code = routerOnCommand(e, args)
	} else {
		code = routerOffCommand(e, args)
	}
	if code != exitOK {
		msg := strings.TrimSpace(errOut.String())
		msg = strings.TrimPrefix(msg, "router: ")
		if msg == "" {
			msg = "the router command failed"
		}
		if installed {
			return "The router service is set up, but switching was not turned on: " + msg, "refused"
		}
		return "Not changed: " + msg, "refused"
	}
	if want {
		if installed {
			return "Subscription switching is on. The router service is set up and keeps running when BB or Studio quits.", "done"
		}
		return "Subscription switching is on.", "done"
	}
	return "Subscription switching is off. Sessions use their own subscription.", "done"
}

func studioRouterViewOf(catalog accounts.File, status routerStatusOut) *studioRouterView {
	v := &studioRouterView{rooms: map[string]string{}, model: map[string]bool{}, held: map[string]bool{}, restricted: map[string]time.Time{}, unsaved: map[string]bool{}, stateHeld: map[string]time.Time{}, stateSafe: map[string]bool{}, disagrees: map[string]bool{}, nextState: status.NextState}
	provider := map[string]string{}
	for _, e := range catalog.Entries {
		provider[e.ID] = e.Provider
	}
	for _, s := range status.Subscriptions {
		h := catalog.Handle(s.ID)
		if h == "" {
			return nil
		}
		if s.Restricted != nil {
			v.restricted[h] = *s.Restricted
			v.unsaved[h] = s.Unsaved
		}
		if s.DefaultLogin != nil && s.DefaultLogin.Held != nil {
			v.stateHeld[h] = s.DefaultLogin.Held.At
			v.stateSafe[h] = !s.DefaultLogin.HeldUnsaved
		}
		if s.DefaultLogin != nil && s.DefaultLogin.Disagrees {
			v.disagrees[h] = true
		}
		if provider[s.ID] != login.ProviderClaude {
			continue
		}
		v.order = append(v.order, h)
		v.rooms[h], v.model[h], v.held[h] = s.Room, s.Model, s.Held
	}
	if status.Next != "" {
		v.next = catalog.Handle(status.Next)
	}
	return v
}

var routerSwitchingNeedOutcome = map[string]string{
	routerNeedDefaultLogin: "needs_default_login",
	routerNeedRouterSet:    "needs_router_set",
}

func routerSwitchingNeedText(in routerOnInputs, need routerOnNeed) (string, []string) {
	switch need.kind {
	case routerNeedDefaultLogin:
		return "Which account is the default claude login?", []string{
			"Login folder: " + filepath.Join(in.UserHome, ".claude"),
			"Not checked: no sign-in runs. Pick the account that login is signed in to; a new name lists it as a separate subscription.",
		}
	case routerNeedRouterSet:
		if in.Catalog == nil {
			return "", nil
		}
		return "Not turned on yet: " + routerEntryLabel(routerAllEntries(*in.Catalog), need.id) + " holds the login the claude command uses by default on this computer, but it is not in the router's set. Nothing was changed.", nil
	}
	return "", nil
}

type routerDefaultLoginChoice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

func routerDefaultLoginCandidates(cat accounts.File, home string) []routerDefaultLoginChoice {
	def := ""
	if home != "" {
		def = canonicalDir(filepath.Join(home, ".claude"))
	}
	var out []routerDefaultLoginChoice
	for _, e := range routerAllEntries(cat) {
		if e.Mode != "explicit_directory" || e.Directory == "" || canonicalDir(e.Directory) == def {
			continue
		}
		out = append(out, routerDefaultLoginChoice{ID: e.ID, Label: e.Label})
	}
	return out
}

func routerDefaultLoginChoices(routerDir, accountsDir string) []routerDefaultLoginChoice {
	_, in, _, _, _ := routerSwitchingInputs(routerDir, accountsDir)
	if in.Catalog == nil {
		return nil
	}
	return routerDefaultLoginCandidates(*in.Catalog, in.UserHome)
}

func routerSwitchingNeedStep(in routerOnInputs, need routerOnNeed) string {
	switch need.kind {
	case routerNeedDefaultLogin:
		return "name the default login"
	case routerNeedRouterSet:
		if in.Catalog == nil {
			return ""
		}
		return "add " + routerEntryLabel(routerAllEntries(*in.Catalog), need.id) + " to the router's set"
	}
	return ""
}

type routerSwitchingAddition struct {
	kind     string
	catalog  string
	router   string
	entry    accounts.Entry
	template string
	id       string
	label    string
	mark     bool
	joinSet  bool
	key      string
}

var (
	routerSwitchingEnviron = os.Environ
	routerSetWrite         = writePrivateJSON
)

const (
	routerAddNameRefused = "name_refused"
	routerAddedNotInSet  = "added_not_in_set"
)

func routerSwitchingAdditionFor(ctx context.Context, routerDir, accountsDir, kind, label, account string) (routerSwitchingAddition, string, string) {
	dir, in, st, _, defAcc := routerSwitchingInputs(routerDir, accountsDir)
	if dir == "" {
		return routerSwitchingAddition{}, "refused", "The router's directory cannot be found. Nothing was changed."
	}
	routerSwitchingService(ctx, dir, defAcc, &in, false)
	_, _, need := planRouterOnNeed(in)
	if need.kind != kind || in.Catalog == nil {
		return routerSwitchingAddition{}, "refused", "Switching no longer needs this. Turn the switch on again to see what it needs. Nothing was changed."
	}
	catDir := in.Record.AccountsDir
	if catDir == "" {
		catDir = defAcc
	}
	a := routerSwitchingAddition{kind: kind, catalog: catDir, router: dir, joinSet: st.Accounts != nil}
	cat := *in.Catalog
	keyParts := []string{kind, catDir, dir, strings.Join(st.Accounts, ",")}
	for _, e := range cat.Entries {
		keyParts = append(keyParts, e.ID+"/"+e.Revision)
	}
	switch kind {
	case routerNeedRouterSet:
		a.id = need.id
		a.label = routerEntryLabel(routerAllEntries(cat), need.id)
		if !a.joinSet {
			return routerSwitchingAddition{}, "refused", "The router has no set of its own to add to. Nothing was changed."
		}
	case routerNeedDefaultLogin:
		if account != "" {
			if label != "" {
				return routerSwitchingAddition{}, "refused", "Choose a listed account or a new name, not both. Nothing was changed."
			}
			var chosen *routerDefaultLoginChoice
			for _, c := range routerDefaultLoginCandidates(cat, in.UserHome) {
				if c.ID == account {
					chosen = &c
					break
				}
			}
			if chosen == nil {
				return routerSwitchingAddition{}, "refused", "That account cannot be the default login: it is not a Claude Code account with a login folder of its own. Nothing was changed."
			}
			if refusal := routerDefaultLoginSettingRefusal(in); refusal != "" {
				return routerSwitchingAddition{}, "refused", refusal
			}
			a.id, a.label, a.mark = chosen.ID, chosen.Label, true
			keyParts = append(keyParts, "mark", chosen.ID)
			break
		}
		switch {
		case !accounts.Text(label, 120) || strings.TrimSpace(label) != label || label == "":
			return routerSwitchingAddition{}, routerAddNameRefused, "Give the account a name: plain text of at most 120 bytes (a letter outside English can take two to four), with no space at either end. Nothing was changed."
		case !accountConnectLabelAvailable(cat, label):
			return routerSwitchingAddition{}, routerAddNameRefused, "Another account is already named " + label + ". Choose another name. Nothing was changed."
		case len(cat.Entries) >= accounts.MaxEntries:
			return routerSwitchingAddition{}, "refused", "The account catalog is full. Nothing was changed."
		}
		if refusal := routerDefaultLoginSettingRefusal(in); refusal != "" {
			return routerSwitchingAddition{}, "refused", refusal
		}
		tmpl, err := accountConnectTemplate(cat, accountConnectOptions{provider: login.ProviderClaude})
		if err == nil && tmpl.ID == "" && in.UserHome != "" {
			tmpl, err = accountConnectTemplate(cat, accountConnectOptions{provider: login.ProviderClaude, cli: tmpl.CLI, workdir: in.UserHome})
		}
		if err != nil {
			return routerSwitchingAddition{}, "refused", "Claude Code's program could not be found for this account. Nothing was changed."
		}
		if info, err := os.Stat(tmpl.CLI); err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
			return routerSwitchingAddition{}, "refused", "Claude Code's program " + tmpl.CLI + " is not there or cannot run. Nothing was changed."
		}
		wd, err := existingDirectory(tmpl.Workdir)
		if err != nil {
			return routerSwitchingAddition{}, "refused", "The working directory " + tmpl.Workdir + " is not there. Nothing was changed."
		}
		if tmpl.ID != "" {
			a.template = tmpl.Label
		}
		a.label = label
		a.entry = accounts.Entry{Label: label, Provider: login.ProviderClaude, Mode: "inherited", CLI: tmpl.CLI, Workdir: wd}
		keyParts = append(keyParts, label, tmpl.CLI, wd)
	default:
		return routerSwitchingAddition{}, "refused", "Nothing was changed."
	}
	a.key = strings.Join(keyParts, "\x00")
	return a, "", ""
}

func routerDefaultLoginSettingRefusal(in routerOnInputs) string {
	if setting := accounts.EntryLoginSetting(accounts.Entry{Provider: login.ProviderClaude, Mode: "inherited"}, in.UserHome); setting != "" {
		return "Not added: " + setting + " can choose how Claude Code signs in with this computer's default login, so it could not be tracked as one subscription. Nothing was changed."
	}
	if name := accounts.LoginSelector(login.ProviderClaude, accounts.EnvironmentNames(routerSwitchingEnviron())); name != "" {
		return "Not added: " + name + " is set where Studio runs and can choose how Claude Code signs in, so this login could not be tracked as one subscription. Nothing was changed."
	}
	return ""
}

func routerSwitchingAddPrepare(ctx context.Context, routerDir, accountsDir, kind, label, account string) ([]dockText, string, string, string) {
	if supervisedCaller() {
		return nil, "refused", "Only a person can add an account for subscription switching, from Studio opened outside BB. Nothing was changed.", ""
	}
	a, outcome, refusal := routerSwitchingAdditionFor(ctx, routerDir, accountsDir, kind, label, account)
	if refusal != "" {
		return nil, outcome, refusal, ""
	}
	var lines []dockText
	if a.mark {
		home, _ := os.UserHomeDir()
		lines = append(lines,
			txt("Marks "+a.label+" as this computer's default Claude Code login ("+filepath.Join(home, ".claude")+"). Adds no account."),
			txt("Switching treats the two as one subscription: a session on the default login is on "+a.label+", and is never moved to "+a.label+"."),
			caveat("Not checked: it is your statement. If it is wrong, sessions on the default login only miss switching; they are never charged to "+a.label+"."),
			txt("Reads no credential and signs nothing in. Change or clear it later from "+a.label+" in Accounts."),
			caveat("Older looptender builds refuse the accounts file until the mark is cleared."),
		)
		if a.joinSet {
			lines = append(lines, txt("Adds "+a.label+" to the router's set if it is not in it."))
		}
	} else if kind == routerNeedDefaultLogin {
		home, _ := os.UserHomeDir()
		from := "found on this computer"
		if a.template != "" {
			from = "taken from " + a.template
		}
		lines = append(lines,
			txt("Adds a Claude Code account named "+a.label+" for this computer's default login, "+filepath.Join(home, ".claude")+", with CLAUDE_CONFIG_DIR unset (selection inherited), to the accounts catalog in "+a.catalog+"."),
			txt("Runs Claude Code from "+a.entry.CLI+" in "+a.entry.Workdir+", "+from+"."),
			txt("Reads no credential and signs nothing in. Its sign-in and usage are checked later, like any other account's."),
		)
		if a.joinSet {
			lines = append(lines, txt("Adds it to the router's set, so switching can bring this login's sessions back to it."))
		}
	} else {
		lines = append(lines, txt("Adds "+a.label+" to the router's set, so switching can bring this computer's default Claude Code sessions back to it."))
	}
	lines = append(lines, txt("Switching stays off. Next, the review for turning it on opens."))
	return lines, "", "", a.key
}

func routerSwitchingAddApply(ctx context.Context, routerDir, accountsDir, kind, label, account, key string) (string, string) {
	if supervisedCaller() {
		return "Only a person can add an account for subscription switching, from Studio opened outside BB. Nothing was changed.", "refused"
	}
	a, _, refusal := routerSwitchingAdditionFor(ctx, routerDir, accountsDir, kind, label, account)
	if refusal != "" || key != a.key {
		return "The accounts, the router's set or Claude Code's program changed since this review. Review again; nothing was changed.", "review_again"
	}
	id := a.id
	if a.mark {
		err := accounts.Update(a.catalog, func(f *accounts.File) error {
			if accounts.DefaultLoginEntry(*f) != nil {
				return accounts.ErrChanged
			}
			for _, e := range f.Entries {
				if e.Provider == login.ProviderClaude && e.Mode == "inherited" {
					return accounts.ErrChanged
				}
			}
			e := accounts.Find(f, a.id)
			if e == nil || e.Provider != login.ProviderClaude || e.Mode != "explicit_directory" {
				return accounts.ErrChanged
			}
			e.DefaultLogin = true
			return nil
		})
		if err != nil {
			if errors.Is(err, accounts.ErrChanged) {
				return "The accounts changed since this review. Review again; nothing was changed.", "review_again"
			}
			return "The account could not be marked. Nothing was changed.", "refused"
		}
		if !a.joinSet {
			return a.label + " is now this computer's default Claude Code login.", "done"
		}
	} else if kind == routerNeedDefaultLogin {
		err := accounts.Update(a.catalog, func(f *accounts.File) error {
			if len(f.Entries) >= accounts.MaxEntries || !accountConnectLabelAvailable(*f, a.label) {
				return accounts.ErrChanged
			}
			for _, e := range f.Entries {
				if e.Provider == login.ProviderClaude && e.Mode == "inherited" {
					return accounts.ErrChanged
				}
			}
			e := accounts.NewEntry(*f, a.entry, "", time.Now().UTC(), routerSwitchingEnviron())
			f.Entries = append(f.Entries, e)
			id = e.ID
			return nil
		})
		if err != nil {
			if errors.Is(err, accounts.ErrChanged) {
				return "The accounts changed since this review. Review again; nothing was changed.", "review_again"
			}
			return "The account could not be added. Nothing was changed.", "refused"
		}
		if !a.joinSet {
			return "Added " + a.label + " as this computer's default Claude Code login.", "done"
		}
	}
	st, err := readRouterState(a.router)
	if err == nil && !routerInSet(st.Accounts, id) {
		st.Accounts = append(st.Accounts, id)
		err = routerSetWrite(filepath.Join(a.router, routerStateFileName), st)
	}
	if err != nil {
		if a.mark {
			return a.label + " is now this computer's default Claude Code login, but it could not be added to the router's set. Turn the switch on again to add it.", routerAddedNotInSet
		}
		if kind == routerNeedDefaultLogin {
			return "Added " + a.label + " as an account, but it could not be added to the router's set. Turn the switch on again to add it.", routerAddedNotInSet
		}
		return "The router's set could not be saved. Nothing was changed.", "refused"
	}
	if a.mark {
		return a.label + " is now this computer's default Claude Code login, in the router's set.", "done"
	}
	if kind == routerNeedDefaultLogin {
		return "Added " + a.label + " as this computer's default Claude Code login, in the router's set.", "done"
	}
	return "Added " + a.label + " to the router's set.", "done"
}
