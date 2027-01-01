package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

type routeChangeOut struct {
	SchemaVersion  int                `json:"schemaVersion"`
	Kind           string             `json:"kind"`
	Outcome        string             `json:"outcome"`
	Op             string             `json:"op"`
	List           string             `json:"list"`
	Loop           string             `json:"loop,omitempty"`
	Route          string             `json:"route"`
	From           int                `json:"from,omitempty"`
	To             int                `json:"to,omitempty"`
	Expect         string             `json:"expect,omitempty"`
	CallerNotOwner bool               `json:"callerNotOwner,omitempty"`
	Before         []string           `json:"before"`
	After          []string           `json:"after"`
	Routes         []standardRouteRow `json:"routes"`
	Loops          []routeChangeLoop  `json:"loops"`
	Warnings       []string           `json:"warnings"`
	Reason         string             `json:"reason,omitempty"`
	Refusal        *routeRefusal      `json:"refusal,omitempty"`
	FailoverOn     *failoverChange    `json:"-"`
	secondAccount  bool               `json:"-"`
	next           []byte
	loopsUnknown   bool
}

type routeChangeLoop struct {
	Loop              string         `json:"loop"`
	Problem           string         `json:"problem,omitempty"`
	Current           string         `json:"current"`
	Before            []string       `json:"before"`
	After             []string       `json:"after"`
	NewlySkipped      []skippedRoute `json:"newlySkipped"`
	CurrentLeavesList bool           `json:"currentLeavesList"`
	NoRouteApplies    bool           `json:"noRouteApplies"`
	ProfileMissing    string         `json:"profileMissing,omitempty"`
	BelowMinHealthy   bool           `json:"belowMinHealthy"`
	entry             registry.Entry
}

type failoverChange struct {
	Before []string `json:"before"`
	After  []string `json:"after"`
}

type routeRefusal struct {
	Code string `json:"code"`
	Text string `json:"text"`
}

func refuseRoute(code, format string, a ...any) *routeRefusal {
	return &routeRefusal{Code: code, Text: fmt.Sprintf(format, a...)}
}

type routeChangeRequest struct {
	dryRun               bool
	op                   string
	id                   string
	to                   int
	at                   int
	route                config.Route
	routes               []config.Route
	like                 string
	handoff              bool
	loop                 string
	order                []string
	disabled             []string
	switchAt             map[string]float64
	expect               string
	caller               string
	source               string
	registry             string
	now                  time.Time
	confirmSecondAccount bool
}

const routesEditUsage = `Show, change or check route lists without editing YAML.

Usage:
  looptender routes list [--json] [--loop NAME | -c looptender.yaml]
  looptender routes add --id ID --provider P --model M --group G --enter E [options] [--at N]
  looptender routes add --like LOOP:ID [--id ID] [options] [--at N]
  looptender routes move ID --to N [--loop NAME]
  looptender routes remove ID [--loop NAME]
  looptender routes off ID [--loop NAME]
  looptender routes on ID [--loop NAME]
  looptender routes check [--loop NAME [ID] [fallbacks check flags]]

Without --loop a change is to the standard route list, which only a person
can make (not a BB thread). With --loop it is to that loop's own list, which
its owner or a person can make. Each change previews its effect on every
loop it applies to and writes only after you answer yes, or with --yes.
--dry-run previews only. --expect binds --yes to a preview's expect value.
These commands run nothing (no agent, model or check), except routes check
--loop, which probes that loop's routes as looptender fallbacks check does.

Flags:
`

func routesEditCommand(e env, op string, args []string) int {
	return routesEdit(e, op, args, os.Stdin)
}

func routesEdit(e env, op string, args []string, input io.Reader) int {
	positional, rest := splitPositional(args)
	fs := flag.NewFlagSet("routes "+op, flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	fs.Usage = func() {
		fmt.Fprint(e.stderr, routesEditUsage)
		fs.PrintDefaults()
	}
	yes := fs.Bool("yes", false, "write without asking")
	dryRun := fs.Bool("dry-run", false, "preview only; write nothing")
	asJSON := fs.Bool("json", false, "print the versioned route_change object; requires --yes or --dry-run")
	expect := fs.String("expect", "", "with --yes: write only if nothing changed since the preview that gave this value")
	loopName := fs.String("loop", "", "change this registered loop's own list instead of the standard list")
	directory := fs.String("directory", "", "private registry directory (default: user config/keepgoing/registry)")
	to := fs.Int("to", 0, "move: the new 1-based place")
	at := fs.Int("at", 0, "add: the 1-based place (default: last)")
	like := fs.String("like", "", "add: start from route ID of registered loop LOOP, as LOOP:ID")
	var rt config.Route
	fs.StringVar(&rt.ID, "id", "", "add: the new route's id (lowercase letters, digits and hyphens; never reused)")
	fs.StringVar(&rt.Provider, "provider", "", "add: claude-code or codex")
	fs.StringVar(&rt.Model, "model", "", "add: the model")
	fs.StringVar(&rt.Effort, "effort", "", "add: the effort, if any")
	fs.StringVar(&rt.Group, "group", "", "add: the usage limit the route draws on")
	fs.StringVar(&rt.Account, "account", "", "add: the accounts catalog ID of the account you state this route uses (looptender accounts list)")
	fs.StringVar(&rt.Billing, "billing", "", "add: subscription (default), metered or local; metered and local need a headless claude-code route with --account-dir")
	fs.StringVar(&rt.Enter, "enter", "", "add: same_conversation, new_conversation or headless")
	fs.StringVar(&rt.PermissionMode, "permission-mode", "", "add: accept-edits, auto or full, for a new_conversation route")
	fs.StringVar(&rt.AccountDir, "account-dir", "", "add: an existing login directory, for a headless route")
	fs.StringVar(&rt.Probe.Model, "probe-model", "", "add: a cheaper model for scheduled checks")
	fs.StringVar(&rt.Probe.AccountDir, "probe-account-dir", "", "add: an existing login for scheduled checks")
	confirmSecondAccount := fs.Bool("confirm-second-account", false, "add: confirm adding a second subscription account of the same provider (may conflict with provider terms)")
	if err := fs.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	positional = append(positional, fs.Args()...)
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	usage := map[string]string{
		"add":    "usage: looptender routes add --id ID --provider P --model M --group G --enter E [--at N], or --like LOOP:ID",
		"move":   "usage: looptender routes move ID --to N [--loop NAME]",
		"remove": "usage: looptender routes remove ID [--loop NAME]",
		"off":    "usage: looptender routes off ID [--loop NAME]",
		"on":     "usage: looptender routes on ID [--loop NAME]",
	}[op]
	addFlags := []string{"at", "like", "id", "provider", "model", "effort", "group", "account", "billing", "enter", "permission-mode", "account-dir", "probe-model", "probe-account-dir", "confirm-second-account"}
	switch {
	case op == "add" && len(positional) != 0, op != "add" && len(positional) != 1:
		e.errf("%s", usage)
		return exitUsage
	case op == "add" && *loopName != "":
		e.errf("routes add --loop: add to a loop's own list with looptender fallbacks add --loop NAME")
		return exitUsage
	case op != "move" && set["to"]:
		e.errf("routes %s: --to applies only to routes move", op)
		return exitUsage
	case op == "move" && !set["to"]:
		e.errf("%s", usage)
		return exitUsage
	case *asJSON && !*yes && !*dryRun:
		e.errf("routes %s: --json requires --yes or --dry-run", op)
		return exitUsage
	case *expect != "" && !*yes:
		e.errf("routes %s: --expect applies only with --yes", op)
		return exitUsage
	}
	if op != "add" {
		for _, name := range addFlags {
			if set[name] {
				e.errf("routes %s: --%s applies only to routes add", op, name)
				return exitUsage
			}
		}
	}
	req := routeChangeRequest{op: op, to: *to, at: *at, loop: *loopName, expect: *expect, caller: os.Getenv("BB_THREAD_ID"), source: "cli", registry: *directory, now: time.Now().UTC(), confirmSecondAccount: *confirmSecondAccount}
	if op != "add" {
		req.id = positional[0]
	}
	out := func(o routeChangeOut, code int) int {
		if *asJSON {
			b, _ := json.MarshalIndent(o, "", "  ")
			fmt.Fprintln(e.stdout, string(b))
			return code
		}
		printRouteChange(e, o)
		return code
	}
	if req.loop == "" && req.caller != "" {
		return out(routeChangeRefused(req, agentIdentityRefusal()), exitUsage)
	}
	if op == "add" {
		if *like != "" {
			req.like = *like
			base, ref := routeLike(*like, req.registry, set["effort"])
			if ref != nil {
				return out(routeChangeRefused(req, ref), exitUsage)
			}
			overrideRoute(&base, rt, set)
			rt = base
		}
		req.route, req.id = rt, rt.ID
		if req.id == "" {
			e.errf("routes add: --id is required (or --like LOOP:ID)")
			return exitUsage
		}
	}
	if req.expect == "" {
		preview, code := routeChange(req, false)
		if preview.Outcome != "preview" || *dryRun {
			if *dryRun && preview.Outcome == "preview" && !*asJSON {
				printRouteChange(e, preview)
				fmt.Fprintln(e.stdout, "\nDry run: nothing written.")
				return exitOK
			}
			return out(preview, code)
		}
		if !*yes {
			if code, ok := confirmRouteChange(e, preview, input, &req); !ok {
				return code
			}
		}
	}
	if err := e.ctx.Err(); err != nil {
		e.errf("routes %s: %v", op, err)
		return exitFailed
	}
	done, code := routeChange(req, true)
	if !*asJSON && done.Outcome == "changed" {
		fmt.Fprintf(e.stdout, "\n%s\n", routeChangeDone(done))
		if done.List == config.RoutesStandard {
			fmt.Fprintln(e.stdout, "Loops that follow the list use it from their next check.")
		} else {
			fmt.Fprintln(e.stdout, "A running daemon uses the change after its next configuration reload.")
		}
		return code
	}
	return out(done, code)
}

func confirmRouteChange(e env, preview routeChangeOut, input io.Reader, req *routeChangeRequest) (int, bool) {
	printRouteChange(e, preview)
	w := &fallbackAddWizard{e: e, r: bufio.NewReader(input)}
	if preview.secondAccount && !req.confirmSecondAccount {
		fmt.Fprintln(e.stdout)
		confirmed, err := w.askYesNo(secondAccountPromptLabel, "no")
		if err != nil {
			e.errf("routes %s: %v; nothing written", req.op, err)
			return exitUsage, false
		}
		if !confirmed {
			fmt.Fprintln(e.stdout, "\nCancelled: nothing written.")
			return exitOK, false
		}
		req.confirmSecondAccount = true
	}
	fmt.Fprintln(e.stdout)
	ok, err := w.askYesNo("Write this change? (yes/no)", "no")
	if err != nil {
		e.errf("routes %s: %v; nothing written", req.op, err)
		return exitUsage, false
	}
	if !ok {
		fmt.Fprintln(e.stdout, "\nCancelled: nothing written.")
		return exitOK, false
	}
	req.expect = preview.Expect
	return exitOK, true
}

func allowedRefusal(err error) *routeRefusal {
	if strings.HasPrefix(err.Error(), "Ownership:") {
		return refuseRoute("not_owner", "This loop is owned by another BB thread, or its ownership cannot be confirmed; only the owning thread or a person can change its list.")
	}
	return refuseRoute("sources_changed", "The loop's configuration changed since it was loaded; run the command again.")
}

func agentIdentityRefusal() *routeRefusal {
	return refuseRoute("agent_identity", "Only a person can change the standard route list: every loop that follows it uses the change. Run this outside a BB thread.")
}

func routeChange(req routeChangeRequest, apply bool) (routeChangeOut, int) {
	if req.loop != "" {
		return ownRouteChange(req, apply)
	}
	if req.caller != "" {
		return routeChangeRefused(req, agentIdentityRefusal()), exitUsage
	}
	path, err := config.StandardRoutesPath()
	if err != nil {
		code := config.RoutesProblem(err)
		return routeChangeRefused(req, refuseRoute(code, "The standard route list cannot be used: %s.", routesProblemText(code))), exitUsage
	}
	if !apply {
		p, ref := planStandardChange(req, path, false)
		if ref != nil {
			return routeChangeRefused(req, ref), exitUsage
		}
		return p.out, exitOK
	}
	if ref := routesWriteLocation(path); ref != nil {
		return routeChangeRefused(req, ref), exitUsage
	}
	l, err := lock.AcquireNamed(filepath.Dir(path), "routes")
	if errors.Is(err, lock.ErrHeld) {
		return routeChangeRefused(req, refuseRoute("busy", "Another change to the standard route list is being written; try again in a moment.")), exitSkipped
	}
	if err != nil {
		return routeChangeRefused(req, refuseRoute("unreadable", "The standard route list's lock could not be taken.")), exitFailed
	}
	defer l.Release()
	p, ref := planStandardChange(req, path, true)
	if ref != nil {
		if req.expect != "" && ref.Code != "second_account_confirmation_required" {
			return routeReviewAgain(newRouteChangeOut(req)), exitSkipped
		}
		return routeChangeRefused(req, ref), exitUsage
	}
	if req.expect != "" && req.expect != p.out.Expect {
		return routeReviewAgain(p.out), exitSkipped
	}
	if p.out.Outcome == "unchanged" {
		return p.out, exitOK
	}
	staged, err := stageRoutesFile(path, p.next)
	if err != nil {
		return routeChangeRefused(req, refuseRoute("write_failed", "The standard route list could not be written; it is unchanged: %v.", err)), exitFailed
	}
	defer staged.discard()
	if err := appendRouteHistory(filepath.Dir(path), routeHistoryRecord{At: req.now, Op: req.op, Route: req.id, To: p.out.To, Before: p.out.Before, After: p.out.After, By: "person", Source: req.source}); err != nil {
		return routeChangeRefused(req, refuseRoute("history_failed", "The change could not be recorded in %s, so nothing was written.", routesHistoryName)), exitFailed
	}
	if err := staged.commit(); err != nil {
		return routeChangeRefused(req, refuseRoute("write_failed", "The standard route list could not be put in place; it is unchanged, and %s records a change that was not made: %v.", routesHistoryName, err)), exitFailed
	}
	p.out.Outcome = "changed"
	return p.out, exitOK
}

func routeChangeRefused(req routeChangeRequest, ref *routeRefusal) routeChangeOut {
	o := newRouteChangeOut(req)
	o.Outcome, o.Refusal = "refused", ref
	return o
}

func routeReviewAgain(o routeChangeOut) routeChangeOut {
	o.Outcome = "review_again"
	o.Refusal = refuseRoute("review_again", "The list, or a loop it applies to, changed since the preview; nothing was written. Review the change again.")
	return o
}

func newRouteChangeOut(req routeChangeRequest) routeChangeOut {
	list := config.RoutesStandard
	if req.loop != "" {
		list = "own"
	}
	return routeChangeOut{SchemaVersion: 1, Kind: "route_change", Op: req.op, List: list, Loop: req.loop, Route: req.id,
		Before: []string{}, After: []string{}, Routes: []standardRouteRow{}, Loops: []routeChangeLoop{}, Warnings: []string{}}
}

type standardPlan struct {
	next []byte
	out  routeChangeOut
}

func planStandardChange(req routeChangeRequest, path string, apply bool) (*standardPlan, *routeRefusal) {
	raw, err := config.ReadRoutesFile(path)
	absent := errors.Is(err, os.ErrNotExist)
	if err != nil && !absent {
		code := config.RoutesProblem(err)
		return nil, refuseRoute(code, "The standard route list cannot be used: %s.", routesProblemText(code))
	}
	if ref := routesWriteLocation(path); ref != nil {
		return nil, ref
	}
	cur := &config.Routes{Version: 1}
	if !absent {
		if cur, err = config.ParseRoutes(raw); err != nil {
			return nil, refuseRoute(config.RoutesInvalid, "The standard route list is not valid; fix it first (looptender routes check shows why).")
		}
	}
	p := &standardPlan{out: newRouteChangeOut(req)}
	o := &p.out
	o.Outcome = "preview"
	for _, rt := range cur.Routes {
		o.Before = append(o.Before, rt.ID)
	}
	at := -1
	for i, rt := range cur.Routes {
		if rt.ID == req.id {
			at = i
		}
	}
	if req.op != "add" && req.op != "ladder" && req.op != "steps" && at < 0 {
		known := "The list has no routes."
		if len(o.Before) > 0 {
			known = "The list has: " + strings.Join(o.Before, ", ") + "."
		}
		return nil, refuseRoute("unknown_route", "No standard route has the id %q. %s", bbLabel(req.id, 40), known)
	}
	want := append([]config.Route{}, cur.Routes...)
	byHand := "The standard route list's routes cannot be changed line by line; edit routes.yaml by hand."
	var file *yamlListFile
	if !absent {
		if file, err = listSpans(raw, "routes", byHand, "The standard route list is not valid YAML."); err != nil {
			return nil, refuseRoute("edit_by_hand", "%v", err)
		}
		if len(file.spans) != len(cur.Routes) {
			return nil, refuseRoute("edit_by_hand", "%s", byHand)
		}
	}
	var lines []string
	switch req.op {
	case "add":
		if at >= 0 {
			return nil, refuseRoute("id_taken", "The standard list already has a route with the id %q. Ids are never reused or renamed; pick another.", bbLabel(req.id, 40))
		}
		used, warning, err := routeHistoryIDs(filepath.Dir(path))
		if err != nil {
			return nil, refuseRoute("history_unreadable", "%s cannot be read, so it is unknown whether the id %q was used before: %v.", routesHistoryName, bbLabel(req.id, 40), err)
		}
		if warning != "" {
			o.Warnings = append(o.Warnings, warning)
		}
		if used[req.id] {
			return nil, refuseRoute("id_used_before", "The id %q was used by an earlier route. An id is never reused, so check results kept for the old route cannot count for a new one; pick another id.", bbLabel(req.id, 40))
		}
		if ref := idInLoopRecords(req, o); ref != nil {
			return nil, ref
		}
		if req.like != "" {
			o.Warnings = append(o.Warnings, "--like copied the route's fields only: its environment other than the account variable, its executable and its working directory were not copied; a following loop uses its own")
		}
		if req.at < 0 || req.at > len(cur.Routes)+1 {
			return nil, refuseRoute("bad_position", "--at must be a place between 1 and %d.", len(cur.Routes)+1)
		}
		if err := routeEffortRefusal(req.route.Provider, req.route.Effort); err != nil {
			return nil, refuseRoute(routeEffortRefused, "%v", err)
		}
		entry, err := flowRoute(req.route)
		if err != nil {
			return nil, refuseRoute("invalid_route", "%v", err)
		}
		if r, ok := config.CheckRouteBilling(req.route); ok && r.Refused() {
			return nil, refuseRoute(config.BillingMismatch, "The route's billing does not match its account directory: %s. Only names and the base URL's host were read.", r.Check.Problem)
		}
		if finding, isSecond := routeAddSecondSubscriptionAccount(cur.Routes, req.route); isSecond {
			o.secondAccount = true
			o.Warnings = append(o.Warnings, secondAccountWarningText([]secondAccountFinding{finding}))
			if apply && req.source != "panel" && !req.confirmSecondAccount {
				return nil, refuseRoute("second_account_confirmation_required", "%s", secondAccountRefusalText([]secondAccountFinding{finding}))
			}
		}
		place := len(want)
		if req.at > 0 {
			place = req.at - 1
		}
		want = append(want[:place], append([]config.Route{req.route}, want[place:]...)...)
		o.To = place + 1
		if absent {
			lines = []string{"version: 1\n", "routes:\n", "  - " + entry + "\n"}
		} else {
			lines = file.insertEntry("routes", entry, req.at)
		}
	case "move":
		if req.to < 1 || req.to > len(cur.Routes) {
			return nil, refuseRoute("bad_position", "--to must be a place between 1 and %d.", len(cur.Routes))
		}
		o.From, o.To = at+1, req.to
		if req.to == at+1 {
			o.Outcome, o.Reason = "unchanged", fmt.Sprintf("Route %s is already at place %d.", req.id, req.to)
		} else {
			moved := want[at]
			want = append(want[:at:at], want[at+1:]...)
			want = append(want[:req.to-1], append([]config.Route{moved}, want[req.to-1:]...)...)
			lines, _ = cutPasteEntry(file.lines, file.spans, at, req.to)
		}
	case "remove":
		o.From = at + 1
		want = append(want[:at:at], want[at+1:]...)
		lines, _ = cutPasteEntry(file.lines, file.spans, at, 0)
	case "off", "on":
		o.From = at + 1
		off := req.op == "off"
		if cur.Routes[at].Disabled == off {
			o.Outcome, o.Reason = "unchanged", fmt.Sprintf("Route %s is already %s.", req.id, req.op)
		} else {
			want[at].Disabled = off
			var ok bool
			if lines, ok = file.setDisabled(at, off); !ok {
				return nil, refuseRoute("edit_by_hand", "Route %s cannot be switched %s line by line; edit routes.yaml by hand.", req.id, req.op)
			}
		}
	case "ladder":
		if absent || len(cur.Routes) == 0 {
			return nil, refuseRoute("unknown_route", "The standard route list has no routes.")
		}
		byID := map[string]config.Route{}
		beforeOrder := make([]string, 0, len(cur.Routes))
		beforeDis := map[string]bool{}
		beforeSwitchAt := map[string]float64{}
		for _, rt := range cur.Routes {
			byID[rt.ID] = rt
			beforeOrder = append(beforeOrder, rt.ID)
			beforeDis[rt.ID] = rt.Disabled
			beforeSwitchAt[rt.ID] = rt.SwitchAt
		}
		if len(req.order) == 0 {
			return nil, refuseRoute("empty_ladder", "The route ladder must keep at least one route.")
		}
		seenOrder := map[string]bool{}
		for _, id := range req.order {
			if id == "" || seenOrder[id] {
				return nil, refuseRoute("invalid_order", "The route order contains an empty or duplicate route ID.")
			}
			if _, ok := byID[id]; !ok {
				return nil, refuseRoute("unknown_route", "No standard route has the id %q.", bbLabel(id, 40))
			}
			seenOrder[id] = true
		}
		disMap := map[string]bool{}
		for _, id := range req.disabled {
			if id == "" || disMap[id] {
				return nil, refuseRoute("invalid_disabled", "The disabled list contains an empty or duplicate route ID.")
			}
			if !seenOrder[id] {
				return nil, refuseRoute("invalid_disabled", "Every disabled route must also appear in the route order.")
			}
			disMap[id] = true
		}
		targetSwitchAt := map[string]float64{}
		if req.switchAt != nil {
			for id, v := range req.switchAt {
				if id == "" || !seenOrder[id] {
					return nil, refuseRoute("invalid_switch_at", "Every switch_at route must appear in the route order.")
				}
				if _, ok := normalizeSwitchAtForSave(v); !ok {
					return nil, refuseRoute("invalid_switch_at", "switch_at must be a finite number between 0 and 1.")
				}
			}
			for _, id := range req.order {
				if v, ok := req.switchAt[id]; ok {
					nv, _ := normalizeSwitchAtForSave(v)
					targetSwitchAt[id] = nv
				} else {
					targetSwitchAt[id] = 0
				}
			}
		} else {
			for _, id := range req.order {
				targetSwitchAt[id] = byID[id].SwitchAt
			}
		}
		want = make([]config.Route, 0, len(req.order))
		for _, id := range req.order {
			rt := byID[id]
			rt.Disabled = disMap[id]
			rt.SwitchAt = targetSwitchAt[id]
			want = append(want, rt)
		}
		if sameRoutes(cur.Routes, want) {
			o.Outcome, o.Reason = "unchanged", "The standard route ladder matches the saved configuration."
		} else {
			edited, editErr := applyBatchYAMLEdit(raw, "routes", byHand, "The standard route list is not valid YAML.", beforeOrder, beforeDis, beforeSwitchAt, req.order, disMap, targetSwitchAt)
			if editErr != nil {
				return nil, refuseRoute("edit_by_hand", "%v", editErr)
			}
			lines = strings.SplitAfter(string(edited), "\n")
			if len(lines) > 0 && lines[len(lines)-1] == "" {
				lines = lines[:len(lines)-1]
			}
		}
	case "steps":
		if len(req.routes) == 0 {
			return nil, refuseRoute("empty_ladder", "The default list must keep at least one step.")
		}
		want = slices.Clone(req.routes)
		for name, ids := range cur.Profiles {
			for _, id := range ids {
				if !slices.ContainsFunc(want, func(rt config.Route) bool { return rt.ID == id }) {
					return nil, refuseRoute("in_profile", "The saved order %q still uses %s, which the new default list leaves out.", name, id)
				}
			}
		}
		var edited []byte
		switch {
		case sameRoutes(cur.Routes, want):
			o.Outcome, o.Reason = "unchanged", "The default list already has these steps."
		case absent:
			edited, err = yaml.Marshal(struct {
				Version int            `yaml:"version"`
				Routes  []config.Route `yaml:"routes"`
			}{1, want})
		default:
			edited, err = limitsReplaceList(raw, "routes", want, cur.Routes, func(rt config.Route) string { return rt.ID })
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, refuseRoute("edit_by_hand", "%s", byHand)
		}
		lines = []string{string(edited)}
	default:
		return nil, refuseRoute("usage", "unknown change %q", req.op)
	}
	next := raw
	after := cur
	if o.Outcome == "preview" {
		next = []byte(strings.Join(lines, ""))
		after, err = config.ParseRoutes(next)
		if err != nil {
			if req.op == "add" {
				return nil, refuseRoute("invalid_route", "The route is not valid: %s", strings.ReplaceAll(err.Error(), "\n", "; "))
			}
			return nil, refuseRoute("edit_by_hand", "%s", byHand)
		}
		if !sameRoutes(after.Routes, want) || (!absent && (after.Version != cur.Version || !reflect.DeepEqual(after.Redundancy, cur.Redundancy) || !reflect.DeepEqual(after.Probe, cur.Probe))) {
			return nil, refuseRoute("edit_by_hand", "%s", byHand)
		}
		p.next, o.next = next, next
	}
	for _, rt := range after.Routes {
		o.After = append(o.After, rt.ID)
		o.Routes = append(o.Routes, standardRouteRow{ID: rt.ID, Provider: rt.Provider, Model: rt.Model, Effort: rt.Effort, Group: rt.Group, Enter: rt.Enter, ProbeModel: rt.Probe.Model, Disabled: rt.Disabled})
	}
	if o.Outcome == "unchanged" {
		o.Before = append([]string{}, o.After...)
	}
	material, ref := standardLoops(req, cur, after, o)
	if ref != nil && o.Outcome == "preview" {
		return nil, ref
	}
	h := sha256.New()
	fmt.Fprintf(h, "route_change/1\x00%s\x00%s\x00%d\x00%d\x00", req.op, req.id, req.to, req.at)
	if req.op == "add" {
		b, _ := json.Marshal(req.route)
		h.Write(b)
	}
	if req.op == "ladder" {
		b, _ := json.Marshal(struct {
			Order    []string           `json:"order"`
			Disabled []string           `json:"disabled"`
			SwitchAt map[string]float64 `json:"switchAt,omitempty"`
		}{req.order, req.disabled, req.switchAt})
		h.Write(b)
	}
	if req.op == "steps" {
		b, _ := json.Marshal(req.routes)
		h.Write(b)
	}
	if absent {
		fmt.Fprint(h, "\x00absent")
	} else {
		fmt.Fprintf(h, "\x00%x", sha256.Sum256(raw))
	}
	h.Write([]byte(material))
	o.Expect = fmt.Sprintf("%x", h.Sum(nil))
	return p, nil
}

func routesWriteLocation(path string) *routeRefusal {
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		target, err := filepath.EvalSymlinks(path)
		if err != nil {
			return refuseRoute("dangling_link", "routes.yaml is a symbolic link to a file that does not exist; point it at an existing file or remove the link.")
		}
		if config.InsideCheckout(target) {
			return checkoutRefusal()
		}
	}
	dir, rest := filepath.Dir(path), filepath.Base(path)
	for {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			if config.InsideCheckout(filepath.Join(real, rest)) {
				return checkoutRefusal()
			}
			return nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return refuseRoute("unreadable", "The standard route list's directory cannot be resolved.")
		}
		rest = filepath.Join(filepath.Base(dir), rest)
		dir = parent
	}
}

func checkoutRefusal() *routeRefusal {
	return refuseRoute(config.RoutesInsideCheckout, "routes.yaml, or a directory above it, is a symbolic link into a Git checkout. The list is read there, but never written there, because it names private account directories; edit it by hand or move it out of the checkout.")
}

func idInLoopRecords(req routeChangeRequest, o *routeChangeOut) *routeRefusal {
	dir, err := registryDirectory(req.registry)
	var reg registry.File
	if err == nil {
		reg, err = registry.Load(dir)
	}
	if err != nil {
		return refuseRoute("registry_unavailable", "The loop registry cannot be read, so it is unknown whether a loop has records under the id %q.", bbLabel(req.id, 40))
	}
	for _, entry := range reg.Entries {
		stateDir, name := entry.StateDir, entry.Loop
		if cfg, err := config.Load(entry.ConfigPath); err == nil {
			if !cfg.Loop.FollowsStandard() {
				continue
			}
			stateDir, name = cfg.Loop.StateDir, cfg.Loop.Name
		}
		found, err := loopRecordsUnder(stateDir, req.id)
		if err != nil {
			return refuseRoute("loop_records_unreadable", "Loop %s's records cannot be read, so it is unknown whether it has any under the id %q.", name, bbLabel(req.id, 40))
		}
		if len(found) > 0 {
			return refuseRoute("id_in_loop_records", "Loop %s still has %s under the id %q, which a new route with that id would take the place of; pick another id.", name, strings.Join(found, ", "), bbLabel(req.id, 40))
		}
	}
	return nil
}

func loopRecordsUnder(stateDir, id string) ([]string, error) {
	if stateDir == "" || !filepath.IsAbs(stateDir) {
		return nil, errors.New("no state directory")
	}
	var found []string
	st, err := state.Load(stateDir)
	if err != nil {
		return nil, err
	}
	if st.Target() == id {
		found = append(found, "its current route")
	}
	if rt, ok := supervise.LoadCurrentRoute(stateDir); ok && rt.ID == id {
		found = append(found, "the record of the route it is on")
	}
	reg, err := health.Load(stateDir)
	if err != nil {
		return nil, err
	}
	if _, ok := reg.Candidates[id]; ok {
		found = append(found, "check results")
	}
	if _, ok := st.HandoffBriefs[id]; ok {
		found = append(found, "a rejected-handoff count")
	}
	if _, err := os.Lstat(filepath.Join(stateDir, "targets", id)); err == nil {
		found = append(found, "a session")
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return found, nil
}

func sameRoutes(got, want []config.Route) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if !reflect.DeepEqual(got[i], want[i]) {
			return false
		}
	}
	return true
}

func flowRoute(rt config.Route) (string, error) {
	var n yaml.Node
	if err := n.Encode(rt); err != nil {
		return "", errors.New("the route cannot be written as YAML")
	}
	var flow func(*yaml.Node)
	flow = func(n *yaml.Node) {
		if n.Kind == yaml.MappingNode || n.Kind == yaml.SequenceNode {
			n.Style = yaml.FlowStyle
		}
		for _, c := range n.Content {
			flow(c)
		}
	}
	flow(&n)
	b, err := yaml.Marshal(&n)
	line := strings.TrimSuffix(string(b), "\n")
	if err != nil || strings.ContainsAny(line, "\n\r") {
		return "", errors.New("the route cannot be written on one line; add it to routes.yaml by hand")
	}
	return line, nil
}

func standardLoops(req routeChangeRequest, before, after *config.Routes, o *routeChangeOut) (string, *routeRefusal) {
	var material strings.Builder
	var refusals []string
	dir, err := registryDirectory(req.registry)
	var reg registry.File
	if err == nil {
		reg, err = registry.Load(dir)
	}
	if err != nil {
		o.Warnings = append(o.Warnings, "the loop registry could not be read, so the effect on loops is not shown")
		o.loopsUnknown = true
		material.WriteString("\x00registry unavailable")
		return material.String(), nil
	}
	for _, entry := range reg.Entries {
		cfg, err := config.Load(entry.ConfigPath)
		if err != nil {
			o.Loops = append(o.Loops, routeChangeLoop{Loop: entry.Loop, Problem: "configuration_unavailable", Before: []string{}, After: []string{}, NewlySkipped: []skippedRoute{}, entry: entry})
			fmt.Fprintf(&material, "\x00%q unavailable", entry.Loop)
			continue
		}
		if !cfg.Loop.FollowsStandard() {
			continue
		}
		st, _ := state.Load(cfg.Loop.StateDir)
		v := routeChangeLoop{Loop: cfg.Loop.Name, Current: st.Target(), NewlySkipped: []skippedRoute{}, entry: entry}
		fbBefore, skippedBefore := before.Resolve(cfg.Loop)
		fbAfter, skippedAfter := after.Resolve(cfg.Loop)
		if pol := cfg.Loop.ModelPolicy; pol != nil {
			if err := modelPolicyRefusalOf("Loop "+cfg.Loop.Name+"'s", pol, policyNewlyOutside(pol, fbBefore, fbAfter)); err != nil {
				refusals = append(refusals, err.Error())
			}
		}
		v.Before, v.After = candidateIDs(fbBefore), candidateIDs(fbAfter)
		wasSkipped := map[string]bool{}
		for _, s := range skippedBefore {
			wasSkipped[s.ID] = true
		}
		for _, s := range skippedAfter {
			if !wasSkipped[s.ID] {
				v.NewlySkipped = append(v.NewlySkipped, skippedRoute{ID: s.ID, Reason: s.Reason})
			}
		}
		v.CurrentLeavesList = v.Current != state.Primary && slices.Contains(v.Before, v.Current) && !slices.Contains(v.After, v.Current)
		v.NoRouteApplies = len(v.After) == 0
		if _, ok := after.ForProfile(cfg.Loop.RouteProfile); !ok {
			v.ProfileMissing = cfg.Loop.RouteProfile
		}
		v.BelowMinHealthy = belowMinHealthy(cfg, fbAfter, after.Redundancy.MinHealthy, v.Current, req.now)
		o.Loops = append(o.Loops, v)
		fmt.Fprintf(&material, "\x00%q %s %q", cfg.Loop.Name, cfg.SourcesDigest(), v.Current)
	}
	if len(refusals) > 0 {
		return material.String(), refuseRoute("model_policy", "%s\n  A loop can also leave the route out with loop.routes_allow.", strings.Join(refusals, "\n"))
	}
	return material.String(), nil
}

func candidateIDs(fb *config.Fallbacks) []string {
	ids := []string{}
	if fb != nil {
		for _, c := range fb.Candidates {
			if !c.Disabled {
				ids = append(ids, c.ID)
			}
		}
	}
	return ids
}

func belowMinHealthy(cfg *config.Config, fb *config.Fallbacks, min int, current string, now time.Time, cleared ...string) bool {
	if min <= 0 {
		return false
	}
	if fb == nil {
		return true
	}
	reg, err := health.Load(cfg.Loop.StateDir)
	if err != nil {
		return false
	}
	for _, id := range cleared {
		delete(reg.Candidates, id)
	}
	group := cfg.Loop.Group
	if c, ok := fb.Find(current); ok {
		group = c.Group
	}
	s := health.Evaluate(fb, reg, now, current, group)
	return s.Distinct < s.Min
}

func routeLike(like, dir string, effortStated bool) (config.Route, *routeRefusal) {
	name, id, ok := strings.Cut(like, ":")
	if !ok || name == "" || id == "" {
		return config.Route{}, refuseRoute("usage", "--like takes LOOP:ID, a registered loop and one of its routes")
	}
	cfg, ref := registeredLoop(name, dir)
	if ref != nil {
		return config.Route{}, ref
	}
	fb := currentRoutes(cfg)
	c, found := fb.Find(id)
	if !found {
		return config.Route{}, refuseRoute("unknown_route", "Loop %s has no route with the id %q.", name, bbLabel(id, 40))
	}
	if c.BB != nil && !c.BB.NewThread && (cfg.Loop.BB == nil || c.BB.Thread != cfg.Loop.BB.Thread) {
		return config.Route{}, refuseRoute("like_unavailable", "Route %s of loop %s names another conversation, which a standard route cannot; describe the route with flags instead.", id, name)
	}
	rt, ok := config.RouteOf(cfg.Loop, c)
	if !ok || (rt.Provider != "claude-code" && rt.Provider != "codex") {
		return config.Route{}, refuseRoute("like_unavailable", "Route %s of loop %s cannot be described as a standard route; describe it with flags instead.", id, name)
	}
	if c.Codex != nil && rt.Effort == "" && !effortStated && !cfg.Loop.FollowsStandard() && !c.EffortReadable() {
		return config.Route{}, refuseRoute("effort_unreadable", "Route %s of loop %s has codex.extra_args that Looptender cannot read an effort from, so the copy could run at another effort than that route. State the effort with --effort LEVEL, or pass --effort \"\" to set none.", id, name)
	}
	rt.Disabled = false
	return rt, nil
}

func overrideRoute(base *config.Route, flags config.Route, set map[string]bool) {
	for name, apply := range map[string]func(){
		"id":                func() { base.ID = flags.ID },
		"provider":          func() { base.Provider = flags.Provider },
		"model":             func() { base.Model = flags.Model },
		"effort":            func() { base.Effort = flags.Effort },
		"group":             func() { base.Group = flags.Group },
		"account":           func() { base.Account = flags.Account },
		"billing":           func() { base.Billing = flags.Billing },
		"enter":             func() { base.Enter = flags.Enter },
		"permission-mode":   func() { base.PermissionMode = flags.PermissionMode },
		"account-dir":       func() { base.AccountDir = flags.AccountDir },
		"probe-model":       func() { base.Probe.Model = flags.Probe.Model },
		"probe-account-dir": func() { base.Probe.AccountDir = flags.Probe.AccountDir },
	} {
		if set[name] {
			apply()
		}
	}
}

func registeredLoop(name, dir string) (*config.Config, *routeRefusal) {
	d, err := registryDirectory(dir)
	if err == nil {
		var f registry.File
		if f, err = registry.Load(d); err == nil {
			return findRegisteredLoop(f, name)
		}
	}
	return nil, refuseRoute("registry_unavailable", "The loop registry cannot be read.")
}

func findRegisteredLoop(f registry.File, name string) (*config.Config, *routeRefusal) {
	for _, entry := range f.Entries {
		if entry.Loop == name {
			cfg, err := config.Load(entry.ConfigPath)
			if err != nil {
				return nil, refuseRoute("configuration_unavailable", "Loop %s's configuration cannot be loaded; inspect it with looptender validate.", name)
			}
			return cfg, nil
		}
	}
	return nil, refuseRoute("unknown_loop", "No registered loop is named %q.", bbLabel(name, 40))
}

type stagedRoutes struct{ tmp, target string }

func stageRoutesFile(path string, raw []byte) (*stagedRoutes, error) {
	target := path
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		if target, err = filepath.EvalSymlinks(path); err != nil {
			return nil, errors.New("the symbolic link to it cannot be followed")
		}
	} else if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, errors.New("its directory cannot be created")
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".routes-*")
	if err != nil {
		return nil, errors.New("a temporary file cannot be created beside it")
	}
	name := tmp.Name()
	if err = tmp.Chmod(0o600); err == nil {
		if _, err = tmp.Write(raw); err == nil {
			err = tmp.Sync()
		}
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(name)
		return nil, errors.New("the new contents cannot be written")
	}
	return &stagedRoutes{tmp: name, target: target}, nil
}

func (s *stagedRoutes) commit() error {
	if err := snapshot.Replace(s.tmp, s.target); err != nil {
		return errors.New("the new contents cannot be put in place")
	}
	s.tmp = ""
	if d, err := os.Open(filepath.Dir(s.target)); err == nil {
		_ = d.Sync()
		d.Close()
	}
	return nil
}

func (s *stagedRoutes) discard() {
	if s.tmp != "" {
		os.Remove(s.tmp)
	}
}

const routesHistoryName = "routes-history.jsonl"

const routesHistoryLimit = 16 << 20

type routeHistoryRecord struct {
	At     time.Time `json:"at"`
	Op     string    `json:"op"`
	Route  string    `json:"route"`
	To     int       `json:"to,omitempty"`
	Before []string  `json:"before"`
	After  []string  `json:"after"`
	By     string    `json:"by"`
	Source string    `json:"source"`
}

func openRouteHistory(dir string) (*os.File, error) {
	path := filepath.Join(dir, routesHistoryName)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err != nil {
		return nil, errors.New("it cannot be inspected")
	}
	if !config.PrivateFile(info) {
		return nil, errors.New("it must be a regular file owned by this user and readable by no one else (chmod 600)")
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0)
	if err != nil {
		return nil, errors.New("it cannot be opened")
	}
	return f, nil
}

var (
	historyRoutePattern = regexp.MustCompile(`"route"\s*:\s*"([a-z0-9][a-z0-9-]*)"`)
	historyListPattern  = regexp.MustCompile(`"(?:before|after)"\s*:\s*\[([^\]]*)`)
	historyQuoted       = regexp.MustCompile(`"([a-z0-9][a-z0-9-]*)"`)
)

const historyRecovery = "move routes-history.jsonl aside; add then refuses only ids still in the list or in a loop's records"

func routeHistoryIDs(dir string) (map[string]bool, string, error) {
	ids := map[string]bool{}
	f, err := openRouteHistory(dir)
	if errors.Is(err, os.ErrNotExist) {
		return ids, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, routesHistoryLimit+1))
	if err != nil {
		return nil, "", errors.New("it could not be read")
	}
	if len(raw) > routesHistoryLimit {
		return nil, "", errors.New("it is larger than 16 MiB; " + historyRecovery)
	}
	warning := ""
	lines := bytes.Split(raw, []byte("\n"))
	for i, line := range lines {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var rec routeHistoryRecord
		dec := json.NewDecoder(bytes.NewReader(line))
		err := dec.Decode(&rec)
		if err == nil && len(bytes.TrimSpace(line[dec.InputOffset():])) != 0 {
			return nil, "", fmt.Errorf("line %d is not a history record; %s", i+1, historyRecovery)
		}
		if err != nil {
			if bytes.HasPrefix(bytes.TrimSpace(line), []byte("{")) && errors.Is(err, io.ErrUnexpectedEOF) {
				for _, m := range historyRoutePattern.FindAllSubmatch(line, -1) {
					ids[string(m[1])] = true
				}
				for _, list := range historyListPattern.FindAllSubmatch(line, -1) {
					for _, m := range historyQuoted.FindAllSubmatch(list[1], -1) {
						ids[string(m[1])] = true
					}
				}
				warning = routesHistoryName + " holds a record cut short by a write that did not finish; it was skipped"
				continue
			}
			return nil, "", fmt.Errorf("line %d is not a history record; %s", i+1, historyRecovery)
		}
		if rec.Route != "" {
			ids[rec.Route] = true
		}
		for _, id := range append(rec.Before, rec.After...) {
			ids[id] = true
		}
	}
	return ids, warning, nil
}

func appendRouteHistory(dir string, rec routeHistoryRecord) error {
	line, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	f, err := openRouteHistory(dir)
	if errors.Is(err, os.ErrNotExist) {
		f, err = os.OpenFile(filepath.Join(dir, routesHistoryName), os.O_RDWR|os.O_APPEND|os.O_CREATE|os.O_EXCL, 0o600)
	}
	if err != nil {
		return errors.New("it cannot be opened")
	}
	f.Close()
	if err := snapshot.AppendLineSync(filepath.Join(dir, routesHistoryName), line, 0o600); err != nil {
		return errors.New("it could not be written")
	}
	return nil
}

func ownRouteChange(req routeChangeRequest, apply bool) (routeChangeOut, int) {
	cfg, ref := registeredLoop(req.loop, req.registry)
	if ref != nil {
		return routeChangeRefused(req, ref), exitUsage
	}
	switch {
	case cfg.Loop.FollowsStandard():
		return routeChangeRefused(req, refuseRoute("follows_standard", "Loop %s follows the standard route list; change that list (leave out --loop) or give the loop its own list.", req.loop)), exitUsage
	case cfg.FallbackSet == nil:
		return routeChangeRefused(req, refuseRoute("no_list", "Loop %s has no other routes. Add one with: looptender fallbacks add", req.loop)), exitUsage
	}
	if info, err := os.Lstat(cfg.Loop.Fallbacks); err != nil || !info.Mode().IsRegular() {
		return routeChangeRefused(req, refuseRoute("edit_by_hand", "Loop %s's fallbacks file is a symbolic link or not a regular file.", req.loop)), exitUsage
	}
	if ref := ownListAuthority(cfg.Loop.StateDir, req.caller); ref != nil {
		return routeChangeRefused(req, ref), exitUsage
	}
	if code, err := fallbackAddAllowed(cfg); err != nil {
		return routeChangeRefused(req, allowedRefusal(err)), code
	}
	p, out, ref := planOwnChange(req, cfg)
	if ref != nil {
		if apply && req.expect != "" {
			return routeReviewAgain(newRouteChangeOut(req)), exitSkipped
		}
		return routeChangeRefused(req, ref), exitUsage
	}
	if apply && req.expect != "" && req.expect != out.Expect {
		return routeReviewAgain(out), exitSkipped
	}
	if !apply || out.Outcome == "unchanged" {
		return out, exitOK
	}
	reviewed := req.expect
	if reviewed == "" {
		reviewed = out.Expect
	}
	errReview := errors.New("review again")
	inner := p.recheck
	p.recheck = func() error {
		if inner != nil {
			if err := inner(); err != nil {
				return err
			}
		}
		fresh, err := config.Load(cfg.Path())
		if err != nil {
			return errReview
		}
		if _, now, ref := planOwnChange(req, fresh); ref != nil || now.Expect != reviewed {
			return errReview
		}
		return nil
	}
	if code, err := writeFallbackEdit(p); err != nil {
		if errors.Is(err, errReview) {
			return routeReviewAgain(out), exitSkipped
		}
		return routeChangeRefused(req, refuseRoute("write_failed", "%v", err)), code
	}
	if p.historyFailed {
		out.Warnings = append(out.Warnings, "the change was saved, but could not be recorded in the loop's history (looptender timeline)")
	}
	out.Outcome = "changed"
	return out, exitOK
}

func ownListAuthority(stateDir, caller string) *routeRefusal {
	if caller == "" {
		return nil
	}
	if f, err := control.Load(stateDir); err == nil && f.Ownership == nil {
		return refuseRoute("agent_identity", "This loop has no recorded owner, so only a person can change its list. Run this outside a BB thread, or make this thread the owner first: looptender start or looptender enable, run from it, records it as the loop's owner.")
	}
	return nil
}

func recordRouteChange(stateDir, op, id, caller string) error {
	key := "unavailable"
	if id != "" {
		key = incident.TargetKey(id)
	}
	return incident.Append(stateDir, incident.Record{Kind: "route_change", CheckStartedAt: time.Now().UTC(), Build: version,
		RouteChange: &incident.RouteChange{Operation: op, TargetKey: key, Caller: ownListCaller(caller)}})
}

func ownListCaller(caller string) string {
	if caller == "" {
		return "terminal"
	}
	return "owner_thread"
}

func planOwnChange(req routeChangeRequest, cfg *config.Config) (*fallbackEdit, routeChangeOut, *routeRefusal) {
	out := newRouteChangeOut(req)
	out.Outcome = "preview"
	var p *fallbackEdit
	var err error
	switch req.op {
	case "move":
		p, err = planFallbackMove(cfg, req.id, req.to)
	case "remove":
		p, err = planFallbackRemove(cfg, req.id)
		if err == nil && p.cleanupOnly {
			err = fmt.Errorf("No fallback has the id %q; to clear what it left behind, use looptender fallbacks remove", bbLabel(req.id, 40))
		}
	case "off", "on":
		p, err = planFallbackToggle(cfg, req.id, req.op == "off")
	case "ladder":
		p, err = planFallbackLadder(cfg, req.order, req.disabled, req.switchAt)
	default:
		err = fmt.Errorf("unknown change %q", req.op)
	}
	if err != nil {
		return nil, out, refuseRoute("not_possible", "%v", err)
	}
	if p.unchanged != "" {
		out.Outcome, out.Reason = "unchanged", p.unchanged
	}
	out.From, out.To = p.from, p.to
	for _, c := range cfg.FallbackSet.Candidates {
		out.Before = append(out.Before, c.ID)
	}
	l := cfg.Loop
	for _, c := range p.order {
		out.After = append(out.After, c.ID)
		out.Routes = append(out.Routes, standardRouteRow{ID: c.ID, Provider: c.Provider, Model: c.Model(), Effort: c.Agent.Effort(), Group: c.Group, Enter: routeEnter(l, c), ProbeModel: c.Probe.Model, Disabled: c.Disabled})
	}
	if out.Outcome == "unchanged" {
		out.Before = append([]string{}, out.After...)
	}
	after := &config.Fallbacks{Version: 1, Redundancy: cfg.FallbackSet.Redundancy, Probe: cfg.FallbackSet.Probe, Candidates: p.order}
	if out.Outcome != "unchanged" {
		if err := modelPolicyRefusal(l.ModelPolicy, policyNewlyOutside(l.ModelPolicy, cfg.FallbackSet, after)); err != nil {
			return nil, out, refuseRoute("model_policy", "%v", err)
		}
	}
	v := routeChangeLoop{Loop: l.Name, Current: p.active, Before: candidateIDs(cfg.FallbackSet), After: candidateIDs(after), NewlySkipped: []skippedRoute{}}
	v.NoRouteApplies = len(v.After) == 0
	v.BelowMinHealthy = belowMinHealthy(cfg, after, after.Redundancy.MinHealthy, v.Current, req.now)
	out.Loops = append(out.Loops, v)
	raw, err := snapshot.ReadRegular(l.Fallbacks, config.MaxFileBytes)
	if err != nil {
		return nil, out, refuseRoute("unreadable", "Loop %s's fallbacks file cannot be read.", req.loop)
	}
	h := sha256.New()
	fmt.Fprintf(h, "route_change/1\x00own\x00%s\x00%s\x00%s\x00%d\x00%x\x00%s\x00%q", req.loop, req.op, req.id, req.to, sha256.Sum256(raw), cfg.SourcesDigest(), p.active)
	if req.op == "ladder" {
		b, _ := json.Marshal(struct {
			Order    []string           `json:"order"`
			Disabled []string           `json:"disabled"`
			SwitchAt map[string]float64 `json:"switchAt,omitempty"`
		}{req.order, req.disabled, req.switchAt})
		h.Write(b)
	}
	out.Expect = fmt.Sprintf("%x", h.Sum(nil))
	return p, out, nil
}

func planFallbackToggle(cfg *config.Config, id string, off bool) (*fallbackEdit, error) {
	p, err := newFallbackEdit("fallback_toggle", cfg)
	if err != nil {
		return nil, err
	}
	at, err := fallbackEditFind(cfg, id)
	if err != nil {
		return nil, err
	}
	word := map[bool]string{true: "off", false: "on"}[off]
	p.subject, p.from = id, at+1
	if p.order[at].Disabled == off {
		p.unchanged = fmt.Sprintf("Fallback %s is already %s.", id, word)
		return p, nil
	}
	if off && p.active == id {
		return nil, fmt.Errorf("The loop is running on %q right now. Move it first with: looptender retarget primary", id)
	}
	raw, err := snapshot.ReadRegular(cfg.Loop.Fallbacks, config.MaxFileBytes)
	if err != nil {
		return nil, errors.New("The fallbacks file is unreadable.")
	}
	byHand := "The fallbacks file's candidates list cannot be edited line by line;\n  edit it by hand."
	f, err := listSpans(raw, "candidates", byHand, "The fallbacks file is not valid YAML.")
	if err != nil {
		return nil, err
	}
	if len(f.spans) != len(p.order) {
		return nil, errors.New("The fallbacks file changed while it was being read; run the command again.")
	}
	lines, ok := f.setDisabled(at, off)
	if !ok {
		return nil, errors.New(byHand)
	}
	p.fallbacksYAML = []byte(strings.Join(lines, ""))
	p.order = append([]config.Candidate{}, p.order...)
	p.order[at].Disabled = off
	parsed, err := config.ParseFallbacks(p.fallbacksYAML)
	before, _ := config.ParseFallbacks(raw)
	if err != nil || before == nil || len(parsed.Candidates) != len(before.Candidates) ||
		!reflect.DeepEqual(parsed.Redundancy, before.Redundancy) || !reflect.DeepEqual(parsed.Probe, before.Probe) {
		return nil, errors.New(byHand)
	}
	for i, c := range parsed.Candidates {
		want := before.Candidates[i]
		if i == at {
			want.Disabled = off
		}
		if !reflect.DeepEqual(c, want) {
			return nil, errors.New(byHand)
		}
	}
	if off {
		p.recheck = func() error {
			st, err := state.Load(cfg.Loop.StateDir)
			if err != nil {
				return errors.New("the loop's saved state is unreadable, so its current target is unknown; nothing written")
			}
			if st.Target() == id {
				return errors.New("the loop moved to this fallback since the preview; nothing written")
			}
			return nil
		}
	}
	p.confirm, p.done = fmt.Sprintf("Switch this fallback %s?", word), fmt.Sprintf("Switched fallback %s %s.", id, word)
	return p, nil
}

func routeChangeDone(o routeChangeOut) string {
	list := "the standard route list"
	if o.List == "own" {
		list = "loop " + o.Loop + "'s own list"
	}
	switch o.Op {
	case "add":
		return fmt.Sprintf("Added route %s to %s at place %d.", o.Route, list, o.To)
	case "move":
		return fmt.Sprintf("Moved route %s to place %d of %d in %s.", o.Route, o.To, len(o.After), list)
	case "remove":
		return fmt.Sprintf("Removed route %s from %s. Its id is not used again.", o.Route, list)
	case "ladder":
		return fmt.Sprintf("Updated %s.", list)
	}
	return fmt.Sprintf("Switched route %s %s in %s.", o.Route, o.Op, list)
}

func normalizeSwitchAtForSave(v float64) (float64, bool) {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
		return 0, false
	}
	if v == 0 || v == 1 {
		return 0, true
	}
	return v, true
}

func applyBatchYAMLEdit(raw []byte, key, byHand, invalid string, beforeOrder []string, beforeDis map[string]bool, beforeSwitchAt map[string]float64, targetOrder []string, targetDis map[string]bool, targetSwitchAt map[string]float64) ([]byte, error) {
	curRaw := append([]byte{}, raw...)
	curOrder := append([]string{}, beforeOrder...)
	curDis := make(map[string]bool, len(beforeDis))
	for k, v := range beforeDis {
		curDis[k] = v
	}
	curSwitchAt := make(map[string]float64, len(beforeSwitchAt))
	for k, v := range beforeSwitchAt {
		curSwitchAt[k] = v
	}
	keepSet := make(map[string]bool, len(targetOrder))
	for _, id := range targetOrder {
		keepSet[id] = true
		if curDis[id] != targetDis[id] {
			f, err := listSpans(curRaw, key, byHand, invalid)
			if err != nil {
				return nil, err
			}
			if len(f.spans) != len(curOrder) {
				return nil, errors.New(byHand)
			}
			at := slices.Index(curOrder, id)
			if at < 0 {
				return nil, errors.New(byHand)
			}
			lines, ok := f.setDisabled(at, targetDis[id])
			if !ok {
				return nil, errors.New(byHand)
			}
			curRaw = []byte(strings.Join(lines, ""))
			curDis[id] = targetDis[id]
		}
		if curSwitchAt[id] != targetSwitchAt[id] {
			f, err := listSpans(curRaw, key, byHand, invalid)
			if err != nil {
				return nil, err
			}
			if len(f.spans) != len(curOrder) {
				return nil, errors.New(byHand)
			}
			at := slices.Index(curOrder, id)
			if at < 0 {
				return nil, errors.New(byHand)
			}
			lines, ok := f.setSwitchAt(at, targetSwitchAt[id])
			if !ok {
				return nil, errors.New(byHand)
			}
			curRaw = []byte(strings.Join(lines, ""))
			curSwitchAt[id] = targetSwitchAt[id]
		}
	}
	for idx := len(curOrder) - 1; idx >= 0; idx-- {
		if keepSet[curOrder[idx]] {
			continue
		}
		f, err := listSpans(curRaw, key, byHand, invalid)
		if err != nil {
			return nil, err
		}
		if len(f.spans) != len(curOrder) {
			return nil, errors.New(byHand)
		}
		lines, _ := cutPasteEntry(f.lines, f.spans, idx, 0)
		curRaw = []byte(strings.Join(lines, ""))
		curOrder = append(curOrder[:idx], curOrder[idx+1:]...)
	}
	for pos, id := range targetOrder {
		at := slices.Index(curOrder, id)
		if at < 0 {
			return nil, errors.New(byHand)
		}
		if at == pos {
			continue
		}
		f, err := listSpans(curRaw, key, byHand, invalid)
		if err != nil {
			return nil, err
		}
		if len(f.spans) != len(curOrder) {
			return nil, errors.New(byHand)
		}
		lines, _ := cutPasteEntry(f.lines, f.spans, at, pos+1)
		curRaw = []byte(strings.Join(lines, ""))
		moved := curOrder[at]
		curOrder = append(curOrder[:at], curOrder[at+1:]...)
		curOrder = append(curOrder[:pos], append([]string{moved}, curOrder[pos:]...)...)
	}
	return curRaw, nil
}

func planFallbackLadder(cfg *config.Config, order, disabled []string, switchAt map[string]float64) (*fallbackEdit, error) {
	p, err := newFallbackEdit("fallback_ladder", cfg)
	if err != nil {
		return nil, err
	}
	if len(order) == 0 || order[0] != state.Primary {
		return nil, errors.New("In a loop's custom order, primary stays at rank 1 and cannot be moved or removed.")
	}
	if slices.Contains(disabled, state.Primary) {
		return nil, errors.New("The loop's primary route cannot be disabled.")
	}
	candOrder := order[1:]
	if len(candOrder) == 0 {
		return nil, errors.New("A loop's own route list must keep at least one route below primary; use Reset to Standard instead.")
	}
	byID := make(map[string]config.Candidate, len(p.order))
	beforeOrder := make([]string, 0, len(p.order))
	beforeDis := make(map[string]bool, len(p.order))
	beforeSwitchAt := make(map[string]float64, len(p.order))
	for _, c := range p.order {
		byID[c.ID] = c
		beforeOrder = append(beforeOrder, c.ID)
		beforeDis[c.ID] = c.Disabled
		beforeSwitchAt[c.ID] = c.SwitchAt
	}
	seen := make(map[string]bool, len(candOrder))
	for _, id := range candOrder {
		if id == "" || id == state.Primary || seen[id] {
			return nil, errors.New("The route order contains an empty or duplicate route ID.")
		}
		if _, ok := byID[id]; !ok {
			return nil, fmt.Errorf("No backup route has the id %q.", bbLabel(id, 40))
		}
		seen[id] = true
	}
	disMap := make(map[string]bool, len(disabled))
	for _, id := range disabled {
		if id == "" || disMap[id] {
			return nil, errors.New("The disabled list contains an empty or duplicate route ID.")
		}
		if !seen[id] {
			return nil, errors.New("Every disabled route must also appear in the route order.")
		}
		disMap[id] = true
	}
	targetSwitchAt := make(map[string]float64, len(candOrder))
	if switchAt != nil {
		curPrimary, _ := normalizeSwitchAtForSave(cfg.Loop.SwitchAt)
		for id, v := range switchAt {
			nv, ok := normalizeSwitchAtForSave(v)
			if !ok {
				return nil, errors.New("switch_at must be a finite number between 0 and 1.")
			}
			if id == state.Primary {
				if nv != curPrimary {
					return nil, errors.New("The loop's primary switch_at is configured in looptender.yaml and cannot be changed via fallbacks ladder edits.")
				}
				continue
			}
			if !seen[id] {
				return nil, errors.New("Every switch_at route must appear in the route order.")
			}
		}
		for _, id := range candOrder {
			if v, ok := switchAt[id]; ok {
				nv, _ := normalizeSwitchAtForSave(v)
				targetSwitchAt[id] = nv
			} else {
				targetSwitchAt[id] = 0
			}
		}
	} else {
		for _, id := range candOrder {
			targetSwitchAt[id] = byID[id].SwitchAt
		}
	}
	if p.active != "" && p.active != state.Primary {
		if !seen[p.active] || disMap[p.active] {
			return nil, fmt.Errorf("The loop is running on %q right now. Keep it enabled until it moves back to primary.", p.active)
		}
	}
	var removed []string
	unchanged := len(candOrder) == len(p.order)
	want := make([]config.Candidate, 0, len(candOrder))
	for i, id := range candOrder {
		c := byID[id]
		c.Disabled = disMap[id]
		c.SwitchAt = targetSwitchAt[id]
		want = append(want, c)
		if unchanged && (p.order[i].ID != c.ID || p.order[i].Disabled != c.Disabled || p.order[i].SwitchAt != c.SwitchAt) {
			unchanged = false
		}
	}
	for _, c := range p.order {
		if !seen[c.ID] {
			removed = append(removed, c.ID)
			unchanged = false
		}
	}
	if unchanged {
		p.unchanged = "The loop's route ladder matches the saved configuration."
		return p, nil
	}
	raw, err := snapshot.ReadRegular(cfg.Loop.Fallbacks, config.MaxFileBytes)
	if err != nil {
		return nil, errors.New("The fallbacks file is unreadable.")
	}
	byHand := "The fallbacks file's candidates list cannot be edited line by line;\n  edit it by hand."
	edited, err := applyBatchYAMLEdit(raw, "candidates", byHand, "The fallbacks file is not valid YAML.", beforeOrder, beforeDis, beforeSwitchAt, candOrder, disMap, targetSwitchAt)
	if err != nil {
		return nil, err
	}
	parsed, err := config.ParseFallbacks(edited)
	before, _ := config.ParseFallbacks(raw)
	if err != nil || before == nil || len(parsed.Candidates) != len(want) ||
		!reflect.DeepEqual(parsed.Redundancy, before.Redundancy) || !reflect.DeepEqual(parsed.Probe, before.Probe) {
		return nil, errors.New(byHand)
	}
	for i, c := range parsed.Candidates {
		exp := byID[want[i].ID]
		exp.Disabled = want[i].Disabled
		exp.SwitchAt = want[i].SwitchAt
		if !reflect.DeepEqual(c, exp) {
			return nil, errors.New(byHand)
		}
	}
	p.fallbacksYAML = edited
	p.order = want
	p.removed = removed
	removedSet := make(map[string]bool, len(removed))
	for _, id := range removed {
		removedSet[id] = true
	}
	p.recheck = func() error {
		st, err := state.Load(cfg.Loop.StateDir)
		if err != nil {
			return errors.New("the loop's saved state is unreadable, so its current target is unknown; nothing written")
		}
		curTarget := st.Target()
		if curTarget != "" && curTarget != state.Primary && (removedSet[curTarget] || disMap[curTarget]) {
			return fmt.Errorf("the loop moved to %q since the preview; nothing written", curTarget)
		}
		return nil
	}
	p.confirm, p.done = "Save updated route ladder?", "Updated loop route ladder."
	return p, nil
}

func printRouteChange(e env, o routeChangeOut) {
	w := e.stdout
	switch o.Outcome {
	case "refused", "review_again":
		e.errf("routes %s: refused, nothing written.\n  %s", o.Op, o.Refusal.Text)
		return
	case "unchanged":
		fmt.Fprintf(w, "%s Nothing was changed.\n", o.Reason)
		return
	case "changed":
		fmt.Fprintln(w, routeChangeDone(o))
		return
	}
	list := "Standard route list"
	if o.List == "own" {
		list = "Loop " + o.Loop + "'s own list"
	}
	switch o.Op {
	case "add":
		fmt.Fprintf(w, "%s: add route %s at place %d.\n", list, o.Route, o.To)
	case "move":
		fmt.Fprintf(w, "%s: move route %s from place %d to %d.\n", list, o.Route, o.From, o.To)
	case "remove":
		fmt.Fprintf(w, "%s: remove route %s (place %d). Its id will not be used again.\n", list, o.Route, o.From)
	default:
		fmt.Fprintf(w, "%s: switch route %s %s.\n", list, o.Route, o.Op)
	}
	fmt.Fprintf(w, "  before: %s\n  after:  %s\n", idList(o.Before), idList(o.After))
	if o.List == config.RoutesStandard {
		if len(o.Loops) == 0 {
			fmt.Fprintln(w, "No registered loop follows the standard list.")
		} else {
			fmt.Fprintln(w, "Loops that follow it:")
		}
	}
	for _, l := range o.Loops {
		if l.Problem != "" {
			fmt.Fprintf(w, "  %s: configuration unavailable; the effect is not shown.\n", l.Loop)
			continue
		}
		fmt.Fprintf(w, "  %s (on %s): hands off to %s -> %s\n", l.Loop, l.Current, idList(l.Before), idList(l.After))
		for _, s := range l.NewlySkipped {
			fmt.Fprintf(w, "    not used here: %s (%s)\n", s.ID, s.Reason)
		}
		if l.CurrentLeavesList {
			fmt.Fprintf(w, "    note: the loop is on %s, which leaves its routes; it stays there until the ordinary rules move it\n", l.Current)
		}
		if l.ProfileMissing != "" {
			fmt.Fprintf(w, "    note: %s; this change does not affect that\n", config.ProfileMissingText(l.ProfileMissing))
		} else if l.NoRouteApplies {
			fmt.Fprintln(w, "    note: no route is left to hand off to")
		} else if l.BelowMinHealthy {
			fmt.Fprintln(w, "    note: fewer healthy routes than redundancy.min_healthy by the last checks; handoffs would be refused until more are healthy")
		}
	}
	for _, warning := range o.Warnings {
		fmt.Fprintf(w, "note: %s\n", warning)
	}
}

func idList(ids []string) string {
	if len(ids) == 0 {
		return "(none)"
	}
	return strings.Join(ids, ", ")
}
