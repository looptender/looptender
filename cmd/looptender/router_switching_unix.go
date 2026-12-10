//go:build unix

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/router/login"
)

func routerSwitchingInputs(routerDir string) (string, routerOnInputs, routerStateFile, *pointerStateFile) {
	dir, err := resolveRouterDir(routerDir)
	if err != nil {
		return "", routerOnInputs{}, routerStateFile{}, nil
	}
	rec, recorded, _ := readRouterServiceRecord(dir)
	accDir := rec.AccountsDir
	if accDir == "" {
		accDir, _ = accountsDirectory("")
	}
	var cat *accounts.File
	if f, err := loadRouterCatalog(accDir); err == nil {
		cat = &f
	}
	st, _ := readRouterState(dir)
	ps, _ := readPointerState(dir)
	userHome, _ := os.UserHomeDir()
	return dir, routerOnInputs{Record: rec, Recorded: recorded, Catalog: cat, Set: st.Accounts, UserHome: userHome}, st, ps
}

func routerSwitchingSummary(ctx context.Context, routerDir string) *studioSwitching {
	dir, in, st, ps := routerSwitchingInputs(routerDir)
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
	plan, refusal := planRouterOn(in)
	switch {
	case out.On:
		dirs := []string{}
		for _, pe := range ps.Entries {
			dirs = append(dirs, filepath.Dir(pe.Path))
		}
		out.Text = "On for Claude Code sessions in " + strings.Join(dirs, ", ") + "."
		if refusal == "" {
			out.Text += " Order: " + strings.Join(plan.Order, ", ") + "."
		}
		if status := readRouterStatus(dir); status.Answering {
			for _, s := range status.Subscriptions {
				if s.Login != login.StateReadable && s.Login != "not_read" {
					out.Problems = append(out.Problems, s.Label+": "+s.Text+".")
				}
			}
		} else {
			out.Problems = append(out.Problems, "The router is not answering, so every session is on its own subscription. Check it with `looptender router service status`.")
		}
	case refusal != "":
		out.Text = "Off. To turn it on: " + refusal + "."
	default:
		out.Text = "Off. Ready to turn on for " + plan.ClaudeDir + ", order " + strings.Join(plan.Order, ", ") + "."
	}
	return out
}

func routerPlanKey(p routerOnPlan) string {
	return p.Settings + "\x00" + p.FrontURL + "\x00" + strings.Join(p.IDs, ",")
}

func routerSwitchingPrepare(ctx context.Context, routerDir string, want bool) ([]string, string, string, string) {
	dir, in, st, ps := routerSwitchingInputs(routerDir)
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
		}, "", "", ""
	}
	plan, refusal := planRouterOn(in)
	if refusal != "" {
		return nil, "refused", "Not turned on: " + refusal + ". Nothing was changed.", ""
	}
	if !routerFrontAnswers(ctx, plan.FrontURL, filepath.Join(dir, routerFrontCertName)) {
		return nil, "refused", "Not turned on: the router service is installed but its front does not answer at " + plan.FrontURL + ". Check it with `looptender router service status`. Nothing was changed.", ""
	}
	return []string{
		"Points " + plan.Settings + " at the local router, so Claude Code sessions that use " + plan.ClaudeDir + ", including BB's Claude threads, continue on the next subscription with room when theirs is at a limit.",
		"Order: " + strings.Join(plan.Order, ", ") + ". New sessions are covered; sessions already running are covered after they restart.",
		"A refusal, a policy block or an account restriction never moves a session.",
		routerPlanTermsLine,
	}, "", "", routerPlanKey(plan)
}

func routerSwitchingApply(ctx context.Context, routerDir string, want bool, key string) (string, string) {
	if want {
		_, in, _, _ := routerSwitchingInputs(routerDir)
		if plan, refusal := planRouterOn(in); refusal != "" || routerPlanKey(plan) != key {
			return "The subscriptions, their order or the router changed since this review. Review again; nothing was changed.", "review_again"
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
		return "Not changed: " + msg, "refused"
	}
	if want {
		return "Subscription switching is on. Turn it off here or with `looptender router off`.", "done"
	}
	return "Subscription switching is off. Sessions use their own subscription.", "done"
}
