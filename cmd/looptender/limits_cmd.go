package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

var limitsClock = time.Now

const limitsOldReading = 30 * time.Minute

var limitsKindText = map[string]string{limitsKindSame: "same conversation", limitsKindNew: "new conversation", limitsKindOther: "another existing conversation", limitsKindHeadless: "a session of its own", limitsKindCommand: "command"}

const studioLimitsPlanPath = "api/v2/limits/plan"

const limitsUsage = `usage: looptender limits plan [--loop NAME] [--json] [--private]

Show what each coordinator does when a limit hits: what it runs now, its
fallbacks step by step, whether each step is ready, and what needs fixing. It only reads saved records: it checks nothing with a
provider, sends nothing and changes nothing.

  --loop NAME      everything about this loop, even when it is off, complete or archived
  --json           the same record as JSON
  --private        add project names, step IDs, account handles and hold notes
  --directory DIR  another private loop registry

Change the fallbacks: looptender limits set --help
`

func limitsCommand(e env, args []string) int {
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
		fmt.Fprint(e.stdout, limitsUsage)
		return exitOK
	}
	if len(args) > 0 && args[0] == "set" {
		return limitsSetCommand(e, args[1:], os.Stdin)
	}
	if len(args) == 0 || args[0] != "plan" {
		fmt.Fprint(e.stderr, limitsUsage)
		return exitUsage
	}
	fs := flag.NewFlagSet("limits plan", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	loop := fs.String("loop", "", "")
	asJSON := fs.Bool("json", false, "")
	private := fs.Bool("private", false, "")
	dir := fs.String("directory", "", "")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(e.stdout, limitsUsage)
			return exitOK
		}
		fmt.Fprint(e.stderr, limitsUsage)
		return exitUsage
	}
	p, err := buildLimitsPlan(e.ctx, limitsPlanOptions{directory: *dir, accountsDir: usageWatchAccountsDir, loop: *loop, identifiers: *private, now: limitsClock().UTC()})
	if err != nil {
		e.errf("limits plan: the loop registry cannot be read")
		return exitFailed
	}
	if *loop != "" && len(p.Loops) == 0 {
		e.errf("limits plan: no registered loop has that name (looptender registry list)")
		return exitUsage
	}
	if *asJSON {
		enc := json.NewEncoder(e.stdout)
		enc.SetIndent("", "  ")
		if enc.Encode(p) != nil {
			return exitFailed
		}
		return exitOK
	}
	printLimitsPlan(e.stdout, p, *loop != "")
	return exitOK
}

func (s *studioAPI) serveLimitsPlan(w http.ResponseWriter, r *http.Request, local bool) {
	if r.Method != http.MethodGet {
		http.Error(w, "refused", http.StatusMethodNotAllowed)
		return
	}
	p, err := s.limitsPlan(r, local && r.URL.Query().Get("identifiers") == "1")
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(p)
}

func (s *studioAPI) limitsPlan(r *http.Request, identifiers bool) (limitsPlan, error) {
	return buildLimitsPlan(r.Context(), limitsPlanOptions{directory: s.reader.directory, accountsDir: s.reader.accountsDir, routerDir: s.reader.routerDir, identifiers: identifiers, now: s.reader.clock(), staleAfter: s.reader.staleAfter})
}

func printLimitsPlan(w io.Writer, p limitsPlan, full bool) {
	fmt.Fprintln(w, "When a limit hits: what each coordinator does")
	fmt.Fprintln(w, p.Summary)
	if p.Problem != "" {
		fmt.Fprintln(w, p.Problem)
	}
	for _, l := range p.Loops {
		if full {
			printLimitsLoop(w, l, p.ReadAt)
		} else {
			printLimitsShort(w, l, p.ReadAt)
		}
	}
	if !full && len(p.Loops) > 0 {
		fmt.Fprintln(w, "\nOnly a usage limit the provider reports moves a coordinator. A refusal, a policy block or an account restriction never does.")
		fmt.Fprintln(w, "Everything about one of them: looptender limits plan --loop NAME")
	}
	var left []string
	for _, x := range []struct {
		n    int
		word string
	}{{p.NotShown.Off, "off"}, {p.NotShown.Completed, "completed"}, {p.NotShown.Archived, "archived"}} {
		if x.n > 0 {
			left = append(left, fmt.Sprintf("%d %s", x.n, x.word))
		}
	}
	if len(left) > 0 {
		fmt.Fprintf(w, "\nNot listed: %s. Name one with --loop to see it.\n", strings.Join(left, ", "))
	}
	if len(p.Loops) > 0 {
		fmt.Fprintf(w, "\n%s\n", p.Basis)
	}
}

func printLimitsTitle(w io.Writer, l limitPlanLoop) {
	title := l.Title
	if l.Title != l.Name {
		title += " (loop " + l.Name + ")"
	}
	if l.Project != "" {
		title += ", project " + l.Project
	}
	fmt.Fprintf(w, "\n%s\n  %s\n", title, l.Summary)
}

func limitsListWords(l limitPlanLoop) string {
	return map[string]string{"own": "its own", "default": "the default ones", "profile": "a named set"}[l.List]
}

func printLimitsShort(w io.Writer, l limitPlanLoop, now time.Time) {
	printLimitsTitle(w, l)
	if l.Now == nil || l.List == "not_possible" {
		printLimitsFix(w, l)
		return
	}
	text := l.Now.words() + " · " + l.Now.RunsIn.Text
	for _, u := range l.Now.Limits {
		if u.Next {
			text += " · " + limitsLimitText(u, now)
		}
	}
	if len(l.Now.Limits) == 0 {
		text += " · usage unknown"
	}
	fmt.Fprintf(w, "  Now: %s\n", text)
	if len(l.Steps) > 0 {
		fmt.Fprintf(w, "  Fallbacks (%s):\n", limitsListWords(l))
	}
	for _, s := range l.Steps {
		fmt.Fprintf(w, "    %d. %s · %s · %s: %s\n", s.Rank, s.words(), s.RunsIn.Text, limitsKindText[s.Kind], limitsLowerFirst(s.Reason.Text))
	}
	printLimitsFix(w, l)
}

func printLimitsFix(w io.Writer, l limitPlanLoop) {
	if len(l.Gaps) == 0 {
		return
	}
	g, said := l.Gaps[0], l.Gaps[0].Text+" "
	switch {
	case g.Step > 0:
		said = fmt.Sprintf("Step %d: ", g.Step)
	case slices.Contains([]string{limitsGapHeld, limitsGapWatched, limitsGapUnreadable}, g.Code), g.Code == limitsGapNoFallback && l.List == "none":
		said = ""
	}
	fmt.Fprintf(w, "  To fix: %s%s\n", said, limitsActionText(g.Action))
	if n := len(l.Gaps) - 1; n > 0 {
		fmt.Fprintf(w, "  And %s to fix or know.\n", dockPlural(n, "more thing", "more things"))
	}
}

func printLimitsGaps(w io.Writer, l limitPlanLoop) {
	for _, g := range l.Gaps {
		fmt.Fprintf(w, "  To fix: %s %s\n", g.Text, limitsActionText(g.Action))
	}
}

func limitsActionText(a limitPlanAction) string {
	if a.Command == "" {
		return a.Label
	}
	return a.Label + " Run: " + a.Command
}

func printLimitsLoop(w io.Writer, l limitPlanLoop, now time.Time) {
	printLimitsTitle(w, l)
	printLimitsGaps(w, l)
	if l.Now == nil {
		return
	}
	if l.Outcome != string(decide.AtLimitHeld) && l.Outcome != string(decide.AtLimitStopped) && l.State != limitsStateWatched {
		fmt.Fprintf(w, "  State: %s\n", l.StateText)
	}
	if l.Note != "" {
		fmt.Fprintf(w, "  Hold note: %s\n", l.Note)
	}
	fmt.Fprintf(w, "  On now: %s\n", limitsRouteText(l.Now.limitPlanRoute, now))
	if l.List == "not_possible" {
		fmt.Fprintln(w, "  Fallbacks: not possible for a session Looptender only watches.")
	} else if len(l.Steps) == 0 {
		fmt.Fprintln(w, "  Fallbacks: none can take over.")
	} else {
		fmt.Fprintf(w, "  Fallbacks (%s; the first ready step takes over):\n", limitsListWords(l))
		for _, s := range l.Steps {
			mark := "not ready"
			if s.Ready {
				mark = "ready"
			}
			if s.Next {
				mark = "ready, next to take over"
			}
			fmt.Fprintf(w, "    %d. %s; %s [%s]\n", s.Rank, limitsRouteText(s.limitPlanRoute, now), limitsKindText[s.Kind], mark)
			fmt.Fprintf(w, "       %s%s\n", s.Reason.Text, limitsNextDue(s.Check, now))
			if !slices.Contains([]string{limitsReasonReady, limitsGapNeverChecked, limitsGapCheckFailed, limitsGapCheckOld}, s.Reason.Code) {
				fmt.Fprintf(w, "       Last check: %s\n", s.Check.Text)
			}
			if s.Note != "" {
				fmt.Fprintf(w, "       %s\n", s.Note)
			}
			for _, line := range s.Lanes.lines() {
				fmt.Fprintf(w, "       %s\n", line)
			}
		}
	}
	if len(l.Skipped) > 0 {
		fmt.Fprintln(w, "  Fallbacks not used:")
		for _, k := range l.Skipped {
			fmt.Fprintf(w, "    - %s: %s\n", k.words(), k.Text)
		}
	}
	printLimitsLines(w, "  It moves on:", l.Triggers.Moves)
	printLimitsLines(w, "  It does not move on:", l.Triggers.Stays)
	if l.Return != nil && len(l.Steps) > 0 {
		text := l.Return.Text
		if l.Return.After != nil {
			text += " The first limit resets " + limitsWhen(now, *l.Return.After) + "."
		}
		fmt.Fprintf(w, "  Going back: %s\n", text)
	}
	if l.Caps != nil {
		fmt.Fprintf(w, "  New conversations: %s\n", l.Caps.Text)
	}
	if l.Lanes != nil {
		fmt.Fprintf(w, "  Lanes: %s\n", l.Lanes.Text)
	}
	switch {
	case l.HistoryState != "known":
		fmt.Fprintln(w, "  History: unknown, it cannot be read.")
	case len(l.History) == 0:
		fmt.Fprintln(w, "  History: no move and no wait for a limit is recorded.")
	default:
		fmt.Fprintln(w, "  History, newest first:")
		for _, m := range l.History {
			fmt.Fprintf(w, "    - %s: %s\n", dockAgo(now, m.At), m.Text)
		}
	}
}

func printLimitsLines(w io.Writer, head string, lines []limitPlanLine) {
	if len(lines) == 0 {
		return
	}
	fmt.Fprintln(w, head)
	for _, x := range lines {
		fmt.Fprintf(w, "    - %s\n", x.Text)
	}
}

func limitsNextDue(c limitPlanCheck, now time.Time) string {
	switch {
	case c.NextAt == nil:
		return ""
	case !c.NextAt.After(now):
		return " The next check is due now."
	}
	return " The next check is due in " + dockSpan(c.NextAt.Sub(now)) + "."
}

func limitsWhen(now, at time.Time) string {
	if !at.After(now) {
		return dockAgo(now, at)
	}
	return "in " + dockSpan(at.Sub(now))
}

func limitsRouteText(r limitPlanRoute, now time.Time) string {
	parts := []string{firstNonEmptyText(r.words(), "a step with no name"), "runs in: " + r.RunsIn.Text}
	if r.Effort == "" && r.EffortText != "" {
		parts = append(parts, r.EffortText)
	}
	switch r.AccountLabel {
	case limitsAccountChosenBB:
		parts = append(parts, "account chosen by BB")
	case "unknown":
		parts = append(parts, "account unknown")
	default:
		parts = append(parts, "account: "+r.AccountLabel)
	}
	parts = append(parts, "permission: "+r.PermissionText)
	if len(r.Limits) == 0 {
		return strings.Join(append(parts, "usage unknown"), "; ")
	}
	for _, u := range r.Limits {
		text := limitsLimitText(u, now)
		if u.Next && len(r.Limits) > 1 {
			text += ", closest to stopping it"
		}
		if u.ReadAt != nil && now.Sub(*u.ReadAt) <= limitsOldReading {
			text += " (read " + dockAgo(now, *u.ReadAt) + ")"
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, "; ")
}

func limitsLimitText(u limitPlanLimit, now time.Time) string {
	text := u.Label + ": "
	switch {
	case u.Reached:
		text += "reached"
	case u.UsedPercent != nil:
		text += fmt.Sprintf("%d%% used", *u.UsedPercent)
	default:
		text += "usage unknown"
	}
	if u.ReadAt != nil && now.Sub(*u.ReadAt) > limitsOldReading {
		text += " when read " + dockAgo(now, *u.ReadAt)
	}
	if u.ResetsAt != nil {
		text += ", resets " + limitsWhen(now, *u.ResetsAt)
	}
	return text
}
