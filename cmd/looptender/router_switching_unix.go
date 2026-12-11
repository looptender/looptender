//go:build unix

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/router/login"
	"github.com/looptender/looptender/internal/router/pointer"
)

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
	return dir, routerOnInputs{Record: rec, Recorded: recorded, Catalog: cat, Set: st.Accounts, UserHome: userHome}, st, ps, defAcc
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
	out := &studioSwitching{Available: in.Recorded}
	pointed := ps != nil && len(ps.Entries) > 0
	out.On = st.Enabled && pointed
	fix, _ := routerSwitchingService(ctx, dir, defAcc, &in, false)
	plan, refusal := planRouterOn(in)
	switch {
	case out.On:
		out.Text = "On for " + routerPointedDescription(ps) + "."
		if refusal == "" {
			out.Text += " Order: " + strings.Join(plan.Order, ", ") + "."
		}
		status := readRouterStatus(dir)
		notes := routerBBCodexLines(status)
		if status.BBCodexFailing || len(status.ChangedPointers) > 0 || len(status.LeftoverPointers) > 0 {
			out.Problems = append(out.Problems, notes...)
		} else if len(notes) > 0 {
			out.Text += " " + strings.Join(notes, " ")
		}
		if status.Answering {
			if status.ServingAt != nil && in.Catalog != nil {
				out.serving, out.servingAt = in.Catalog.Handle(status.Serving), *status.ServingAt
			}
			if in.Catalog != nil {
				out.router = studioRouterViewOf(*in.Catalog, status)
			}
			for _, s := range status.Subscriptions {
				if s.Login != login.StateReadable && s.Login != "not_read" {
					out.Problems = append(out.Problems, s.Label+": "+s.Text+".")
				}
			}
		} else {
			out.Problems = append(out.Problems, "The router is not answering, so every session is on its own subscription. Turn switching off and on again to repair it.")
		}
	case ps != nil && len(ps.Entries) > 0 && len(routerBBCodexLines(readRouterStatus(dir))) > 0:
		out.Text = "Off, but some files still point at the router."
		out.Problems = append(out.Problems, routerBBCodexLines(readRouterStatus(dir))...)
	case fix.problem != "":
		out.Text = "Off. To turn it on: " + fix.problem + "."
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
	plan, refusal := planRouterOn(in)
	if refusal != "" {
		return nil, "refused", "Not turned on: " + refusal + ". Nothing was changed.", ""
	}
	if !managed && !routerFrontAnswers(ctx, plan.FrontURL, filepath.Join(dir, routerFrontCertName)) {
		return nil, "refused", "Not turned on: the router service is installed but its front does not answer at " + plan.FrontURL + ". Check it with `looptender router service status`. Nothing was changed.", ""
	}
	lines := []string{}
	host := routerSwitchingHost()
	switch fix.need {
	case routerFixInstall:
		lines = append(lines, "First installs the router service: two "+host.managerWords()+" that run "+fix.record.Executable+", start at login and keep running when BB or Studio quits. The front listens on "+plan.FrontURL+" only and forwards to the provider's own address.")
	case routerFixRepair:
		lines = append(lines, "First repairs the router service: registers its two "+host.managerWords()+" again to run "+fix.record.Executable+". The front listens on "+plan.FrontURL+" only and forwards to the provider's own address.")
	}
	if managed && in.Record.AccountsDir != "" {
		lines = append(lines, "Subscriptions come from the accounts catalog in "+in.Record.AccountsDir+".")
	}
	lines = append(lines,
		"Points "+plan.Settings+" at the local router, so Claude Code sessions that use "+plan.ClaudeDir+", including BB's Claude threads, continue on the next subscription with room when theirs is at a limit.",
		"Order: "+strings.Join(plan.Order, ", ")+". New sessions are covered; sessions already running are covered after they restart.",
		"A refusal, a policy block or an account restriction never moves a session.",
		routerPlanTermsLine,
	)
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
	if notes := routerOffNotes(out.String()); notes != "" {
		return "Subscription switching is off.\n" + notes, "done"
	}
	return "Subscription switching is off. Sessions use their own subscription.", "done"
}

func routerOffNotes(stdout string) string {
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) > 0 && lines[0] == "router: off" {
		lines = lines[1:]
	} else if len(lines) > 0 && strings.HasPrefix(lines[0], "router: off, but ") {
		lines[0] = "It is off, but " + strings.TrimPrefix(lines[0], "router: off, but ") + "."
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func routerPointedDescription(ps *pointerStateFile) string {
	var parts []string
	for _, pe := range ps.Entries {
		dir := filepath.Dir(pe.Path)
		switch pe.Record.Kind {
		case pointer.KindCodexConfig:
			parts = append(parts, "BB's Codex threads in "+dir)
		case pointer.KindCodex:
			parts = append(parts, "Codex sessions started with -p "+pointer.CodexProfile+" in "+dir)
		default:
			parts = append(parts, "Claude Code sessions in "+dir)
		}
	}
	sort.Strings(parts)
	return strings.Join(parts, "; ")
}

func studioRouterViewOf(catalog accounts.File, status routerStatusOut) *studioRouterView {
	v := &studioRouterView{rooms: map[string]string{}, model: map[string]bool{}, held: map[string]bool{}, nextState: status.NextState}
	provider := map[string]string{}
	for _, e := range catalog.Entries {
		provider[e.ID] = e.Provider
	}
	for _, s := range status.Subscriptions {
		h := catalog.Handle(s.ID)
		if h == "" {
			return nil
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
