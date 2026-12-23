package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/schedule"
)

const (
	scheduleUsage    = "usage: schedule add|list|show|enable|disable|run-now|history|reconcile|tick|daemon [flags]"
	scheduleAddUsage = "usage: schedule add --name NAME (--route ROUTE --prompt-file PATH --workdir DIR | --command cortex-audit-turns --slug SLUG [--max-cost-usd 0.50]) (--cron EXPR --timezone ZONE | --every DURATION [--anchor RFC3339]) [--missed coalesce|skip] [--timeout 30m] [--json]"
)

var (
	scheduleNow      = func() time.Time { return time.Now().UTC() }
	scheduleRoutes   = schedule.RouteLookup(scheduleCheckedRoute)
	scheduleExecutor = func(dir string) schedule.Executor {
		return schedule.ProcessExecutor{Dir: filepath.Join(dir, "run")}
	}
	scheduleDaemonEvery = time.Minute
)

const schedulePersonOnly = "a command schedule is created, enabled, run and reconciled by a person; BB threads and supervised sessions are refused. Run it from your own terminal"

func init() { schedule.Projects = scheduleCortexProject }

func scheduleCortexProject(slug string) (schedule.Project, error) {
	proj, err := resolveRegisteredCortexProject("", false, slug, true)
	if err != nil {
		return schedule.Project{}, err
	}
	dir, err := filepath.EvalSymlinks(proj.MemoryDir)
	if err != nil {
		return schedule.Project{}, fmt.Errorf("the memory directory of Cortex project %s does not exist yet", slug)
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return schedule.Project{}, fmt.Errorf("the memory directory of Cortex project %s is not a directory", slug)
	}
	return schedule.Project{Slug: proj.Slug, MemoryDir: dir}, nil
}

func scheduleRefuseAgent(e env, sub string) bool {
	if cortexAgentSession() {
		e.errf("schedule %s: %s.", sub, schedulePersonOnly)
		return true
	}
	return false
}

func scheduleCommandGuard(e env, st schedule.Store, sub, id string) (bool, int) {
	f, err := st.Load()
	if err != nil {
		e.errf("schedule %s: %v", sub, err)
		return false, exitFailed
	}
	if s, ok := f.Find(id); ok && s.IsCommand() && scheduleRefuseAgent(e, sub) {
		return false, exitFailed
	}
	return true, exitOK
}

func scheduleCommand(e env, args []string) int {
	if len(args) == 0 {
		e.errf(scheduleUsage)
		return exitUsage
	}
	dir, err := schedule.Dir()
	if err != nil {
		e.errf("schedule: %v", err)
		return exitFailed
	}
	st := schedule.Store{Dir: dir}
	sub, rest := args[0], args[1:]
	switch sub {
	case "add":
		return scheduleAdd(e, st, rest)
	case "list":
		return scheduleList(e, st, rest)
	case "show":
		return scheduleShow(e, st, rest)
	case "enable", "disable":
		return scheduleToggle(e, st, sub, rest)
	case "run-now":
		return scheduleRunNow(e, st, rest)
	case "history":
		return scheduleHistory(e, st, rest)
	case "reconcile":
		return scheduleReconcile(e, st, rest)
	case "tick":
		return scheduleTick(e, st, rest)
	case "daemon":
		return scheduleDaemon(e, st, rest)
	}
	e.errf(scheduleUsage)
	return exitUsage
}

func scheduleFlags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet("schedule "+name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func parseWithID(e env, fs *flag.FlagSet, args []string) (string, bool) {
	var id string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		id, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		e.errf("schedule: %v", err)
		return "", false
	}
	if id == "" && fs.NArg() > 0 {
		id = fs.Arg(0)
	} else if fs.NArg() > 0 {
		e.errf("schedule: unexpected argument %q", fs.Arg(0))
		return "", false
	}
	if id == "" {
		e.errf("schedule: name the schedule ID")
		return "", false
	}
	return id, true
}

func printJSON(e env, v any) int {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		e.errf("schedule: %v", err)
		return exitFailed
	}
	fmt.Fprintln(e.stdout, string(raw))
	return exitOK
}

func scheduleRefuse(e env, sub string, err error, next, unchanged string) int {
	refused, ok := schedule.RefusedRoute(err)
	if !ok {
		e.errf("schedule %s: %v", sub, err)
		return exitFailed
	}
	text := refused.Text
	switch refused.Reason {
	case schedule.ReasonRouteBillingUnreadable:
	case schedule.ReasonRouteListUnreadable:
		text += " Run looptender routes list to see why."
	default:
		text += " " + next
	}
	e.errf("schedule %s: route %q cannot be used. %s %s", sub, refused.Route, text, unchanged)
	return exitFailed
}

const (
	scheduleFixRoute  = "Run looptender routes list to see the route as it is now."
	scheduleUnchanged = "Nothing was changed."
)

func scheduleAdd(e env, st schedule.Store, args []string) int {
	fs := scheduleFlags("add")
	var d schedule.Draft
	var anchor string
	var asJSON bool
	fs.StringVar(&d.Name, "name", "", "")
	fs.StringVar(&d.Route, "route", "", "")
	fs.StringVar(&d.PromptFile, "prompt-file", "", "")
	fs.StringVar(&d.Workdir, "workdir", "", "")
	fs.StringVar(&d.Command, "command", "", "")
	fs.StringVar(&d.Slug, "slug", "", "")
	fs.Float64Var(&d.MaxCostUSD, "max-cost-usd", schedule.CommandDefaultMaxCost, "")
	fs.StringVar(&d.Trigger.Cron, "cron", "", "")
	fs.StringVar(&d.Trigger.Timezone, "timezone", "", "")
	fs.StringVar(&d.Trigger.Every, "every", "", "")
	fs.StringVar(&anchor, "anchor", "", "")
	fs.StringVar(&d.Missed, "missed", "", "")
	fs.StringVar(&d.Timeout, "timeout", "", "")
	fs.BoolVar(&asJSON, "json", false, "")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		e.errf("%s", scheduleAddUsage)
		return exitUsage
	}
	costSet := false
	fs.Visit(func(f *flag.Flag) { costSet = costSet || f.Name == "max-cost-usd" })
	switch {
	case d.Trigger.Cron != "" && d.Trigger.Every == "":
		d.Trigger.Kind = schedule.KindCron
	case d.Trigger.Every != "" && d.Trigger.Cron == "":
		d.Trigger.Kind = schedule.KindEvery
	default:
		e.errf("schedule add: give exactly one of --cron or --every")
		return exitUsage
	}
	if anchor != "" {
		t, err := time.Parse(time.RFC3339, anchor)
		if err != nil {
			e.errf("schedule add: --anchor is an RFC 3339 time")
			return exitUsage
		}
		d.Trigger.Anchor = t.UTC()
	}
	switch {
	case d.Command != "":
		if d.Route != "" || d.PromptFile != "" || d.Workdir != "" {
			e.errf("schedule add: --command takes no --route, --prompt-file or --workdir")
			return exitUsage
		}
		if d.Slug == "" {
			e.errf("schedule add: --command needs --slug, the Cortex project to sweep")
			return exitUsage
		}
		if err := schedule.CheckMaxCost(d.MaxCostUSD); err != nil {
			e.errf("schedule add: %v", err)
			return exitUsage
		}
		if scheduleRefuseAgent(e, "add") {
			return exitFailed
		}
	case d.Slug != "" || costSet:
		e.errf("schedule add: --slug and --max-cost-usd belong to --command")
		return exitUsage
	default:
		d.MaxCostUSD = 0
		if d.Route == "" || d.PromptFile == "" || d.Workdir == "" {
			e.errf("schedule add: --route, --prompt-file and --workdir are required")
			return exitUsage
		}
	}
	now := scheduleNow()
	s, err := schedule.New(d, now, scheduleRoutes)
	if err != nil {
		return scheduleRefuse(e, "add", err, "To choose another, run looptender routes list.", strings.TrimSpace(studioScheduleNotAdded))
	}
	if err := st.Add(s); err != nil {
		e.errf("schedule add: %v", err)
		return exitFailed
	}
	fires, _ := s.Trigger.NextFires(now, 3)
	if asJSON {
		return printJSON(e, struct {
			Schedule  schedule.Schedule `json:"schedule"`
			NextFires []time.Time       `json:"next_fires"`
		}{s, fires})
	}
	fmt.Fprintf(e.stdout, "Added %s (%s), disabled, at revision %s.\n", s.ID, s.Name, s.Revision)
	if s.IsCommand() {
		fmt.Fprintf(e.stdout, "Command: looptender %s. No agent session is started.\n", strings.Join(s.CommandLine(), " "))
	} else {
		fmt.Fprintf(e.stdout, "Route: %s. Working directory: %s.\n", s.Route, s.Workdir)
	}
	printFires(e, s, fires)
	fmt.Fprintf(e.stdout, "Nothing runs until you enable it: looptender schedule enable %s --revision %s\n", s.ID, s.Revision)
	return exitOK
}

func printFires(e env, s schedule.Schedule, fires []time.Time) {
	loc := s.Trigger.Location()
	for _, f := range fires {
		fmt.Fprintf(e.stdout, "  would fire %s (%s %s)\n", f.UTC().Format(time.RFC3339), f.In(loc).Format("2006-01-02 15:04"), loc)
	}
}

type scheduleView struct {
	schedule.Schedule
	Enabled         bool                 `json:"enabled"`
	CurrentRevision string               `json:"current_revision,omitempty"`
	Resolved        *schedule.Resolved   `json:"resolved,omitempty"`
	DefinitionError string               `json:"definition_error,omitempty"`
	NextFire        *time.Time           `json:"next_fire,omitempty"`
	NextFireBasis   string               `json:"next_fire_basis"`
	Last            *schedule.Occurrence `json:"last,omitempty"`
	Hold            *schedule.Occurrence `json:"hold,omitempty"`
	Active          *schedule.Occurrence `json:"active,omitempty"`
	Action          string               `json:"action,omitempty"`
}

type scheduleListOut struct {
	Version  int            `json:"version"`
	LastPass *time.Time     `json:"last_pass,omitempty"`
	Executor string         `json:"executor"`
	Items    []scheduleView `json:"schedules"`
}

func viewOf(f *schedule.File, s schedule.Schedule, now time.Time) scheduleView {
	v := scheduleView{Schedule: s, Enabled: s.Enabled()}
	res, err := s.Resolve(scheduleRoutes)
	if err != nil {
		v.DefinitionError = err.Error()
	}
	if res.Revision != "" {
		v.CurrentRevision, v.Resolved = res.Revision, &res
	}
	refused, routeRefused := schedule.RefusedRoute(err)
	if h := f.History(s.ID); len(h) > 0 {
		v.Last = &h[0]
	}
	if h, ok := f.Hold(s.ID); ok {
		v.Hold = &h
		v.Action = fmt.Sprintf("looptender schedule reconcile %s --occurrence %s --outcome succeeded|failed|abandoned", s.ID, h.ID)
	}
	if a, ok := f.ActiveFor(s.ID); ok {
		v.Active = &a
	}
	switch {
	case !s.Enabled():
		v.NextFireBasis = "disabled"
	case v.Hold != nil:
		v.NextFireBasis = "held"
	case routeRefused:
		v.NextFireBasis = refused.Reason
		fix := fmt.Sprintf("Correct route %s in the standard route list (looptender routes list), or run", s.Route)
		switch refused.Reason {
		case schedule.ReasonRouteOff:
			fix = "To use it again, run looptender routes on " + s.Route + ", or run"
		case schedule.ReasonRouteBillingUnreadable:
			fix = "To stop the schedule instead, run"
		}
		v.Action = fmt.Sprintf("%s %s looptender schedule disable %s", refused.Text, fix, s.ID)
	case v.CurrentRevision != s.EnabledRevision:
		v.NextFireBasis = "revision_changed"
		v.Action = fmt.Sprintf("review with looptender schedule show %s, then enable the current revision", s.ID)
	default:
		after := now
		if s.EvaluatedThrough.After(after) {
			after = s.EvaluatedThrough
		}
		if fires, err := s.Trigger.NextFires(after, 1); err == nil && len(fires) == 1 {
			v.NextFire, v.NextFireBasis = &fires[0], s.Trigger.Kind
		} else {
			v.NextFireBasis = "unavailable"
		}
	}
	return v
}

func executorState(f *schedule.File, now time.Time) string {
	if f.LastPass.IsZero() {
		return "never_ran"
	}
	if now.Sub(f.LastPass) > 3*scheduleDaemonEvery {
		return "not_running"
	}
	return "recent"
}

func scheduleList(e env, st schedule.Store, args []string) int {
	fs := scheduleFlags("list")
	asJSON := fs.Bool("json", false, "")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		e.errf("usage: schedule list [--json]")
		return exitUsage
	}
	f, err := st.Load()
	if err != nil {
		e.errf("schedule list: %v", err)
		return exitFailed
	}
	now := scheduleNow()
	out := scheduleListOut{Version: schedule.FileVersion, Executor: executorState(f, now), Items: []scheduleView{}}
	if !f.LastPass.IsZero() {
		out.LastPass = &f.LastPass
	}
	for _, s := range f.Schedules {
		out.Items = append(out.Items, viewOf(f, s, now))
	}
	if *asJSON {
		return printJSON(e, out)
	}
	if len(out.Items) == 0 {
		fmt.Fprintln(e.stdout, "No owned schedules.")
		return exitOK
	}
	switch out.Executor {
	case "never_ran":
		fmt.Fprintln(e.stdout, "Executor: has never run (looptender schedule daemon, or schedule tick from any scheduler).")
	case "not_running":
		fmt.Fprintf(e.stdout, "Executor: last pass %s ago; none is running.\n", now.Sub(f.LastPass).Round(time.Minute))
	}
	for _, v := range out.Items {
		state := "disabled"
		if v.Enabled {
			state = "enabled"
		}
		next := v.NextFireBasis
		if !v.Enabled {
			next = "-"
		} else if v.NextFire != nil {
			next = "next " + v.NextFire.UTC().Format(time.RFC3339)
		}
		last := "no runs yet"
		if v.Last != nil {
			last = "last " + v.Last.ID + " " + v.Last.State
		}
		fmt.Fprintf(e.stdout, "%s  %s  %s  %s  %s\n", v.ID, v.Name, state, next, last)
		if v.Action != "" {
			fmt.Fprintf(e.stdout, "  needs: %s\n", v.Action)
		}
	}
	return exitOK
}

func scheduleShow(e env, st schedule.Store, args []string) int {
	fs := scheduleFlags("show")
	asJSON := fs.Bool("json", false, "")
	id, ok := parseWithID(e, fs, args)
	if !ok {
		return exitUsage
	}
	f, err := st.Load()
	if err != nil {
		e.errf("schedule show: %v", err)
		return exitFailed
	}
	s, found := f.Find(id)
	if !found {
		e.errf("schedule show: no schedule %s", id)
		return exitFailed
	}
	now := scheduleNow()
	v := viewOf(f, *s, now)
	if *asJSON {
		return printJSON(e, v)
	}
	tr := s.Trigger
	when := tr.Cron + " in " + tr.Timezone
	if tr.Kind == schedule.KindEvery {
		when = "every " + tr.Every + " from " + tr.Anchor.Format(time.RFC3339)
	}
	fmt.Fprintf(e.stdout, "%s  %s\n", s.ID, s.Name)
	if s.IsCommand() {
		fmt.Fprintf(e.stdout, "Command: looptender %s\nRuns no agent session; writes proposals only.\nWhen: %s\nMissed runs: %s\nTimeout: %s\n", strings.Join(s.CommandLine(), " "), when, s.Missed, s.Timeout)
	} else {
		fmt.Fprintf(e.stdout, "Route: %s\nPrompt file: %s\nWorking directory: %s\nWhen: %s\nMissed runs: %s\nTimeout: %s\n", s.Route, s.PromptFile, s.Workdir, when, s.Missed, s.Timeout)
	}
	switch {
	case v.Resolved == nil:
		fmt.Fprintf(e.stdout, "Current revision: unavailable (%s)\n", v.DefinitionError)
	case s.IsCommand():
		fmt.Fprintf(e.stdout, "Memory directory: %s\n", v.Resolved.Project.MemoryDir)
		fmt.Fprintf(e.stdout, "Current revision: %s (covers all of the above)\n", v.CurrentRevision)
	default:
		r := v.Resolved
		account := r.Route.AccountDir
		if account == "" {
			account = "the provider's default"
		}
		effort := r.Route.Effort
		if effort == "" {
			effort = "default"
		}
		fmt.Fprintf(e.stdout, "Runs: %s, model %s, effort %s, account directory %s\n", r.Route.Provider, r.Route.Model, effort, account)
		fmt.Fprintf(e.stdout, "Prompt: %d bytes, SHA-256 %s\n", r.PromptBytes, r.PromptSHA256)
		fmt.Fprintf(e.stdout, "Current revision: %s (covers all of the above)\n", v.CurrentRevision)
		if v.DefinitionError != "" {
			fmt.Fprintf(e.stdout, "Route refused: %s No run starts on it.\n", v.DefinitionError)
		}
	}
	if s.Enabled() {
		fmt.Fprintf(e.stdout, "Enabled at revision %s since %s\n", s.EnabledRevision, s.EnabledAt.Format(time.RFC3339))
	} else {
		fmt.Fprintln(e.stdout, "Disabled")
	}
	fires, _ := tr.NextFires(now, 3)
	printFires(e, *s, fires)
	if v.Hold != nil {
		fmt.Fprintf(e.stdout, "Held by %s (%s, %s)\n", v.Hold.ID, v.Hold.State, v.Hold.Reason)
	}
	if v.Action != "" {
		fmt.Fprintf(e.stdout, "Needs: %s\n", v.Action)
	}
	return exitOK
}

func scheduleToggle(e env, st schedule.Store, sub string, args []string) int {
	fs := scheduleFlags(sub)
	revision := fs.String("revision", "", "")
	id, ok := parseWithID(e, fs, args)
	if !ok {
		return exitUsage
	}
	if sub == "disable" {
		if err := st.Disable(id); err != nil {
			e.errf("schedule disable: %v", err)
			return exitFailed
		}
		fmt.Fprintf(e.stdout, "Disabled %s. Future fires are off; a run in progress is not stopped.\n", id)
		return exitOK
	}
	if *revision == "" {
		e.errf("schedule enable: --revision is required; see schedule show %s", id)
		return exitUsage
	}
	if ok, code := scheduleCommandGuard(e, st, "enable", id); !ok {
		return code
	}
	f, err := st.Load()
	if err != nil {
		e.errf("schedule enable: %v", err)
		return exitFailed
	}
	now := scheduleNow()
	if err := st.Enable(id, *revision, now, scheduleRoutes); err != nil {
		return scheduleRefuse(e, "enable", err, scheduleFixRoute, scheduleUnchanged)
	}
	fires, executorProblem := scheduleEnabledFires(f, now)
	fmt.Fprintf(e.stdout, "Enabled %s at revision %s. %s\n", id, *revision, fires)
	if executorProblem != "" {
		fmt.Fprintln(e.stdout, executorProblem)
	}
	return exitOK
}

func scheduleRunNow(e env, st schedule.Store, args []string) int {
	fs := scheduleFlags("run-now")
	revision := fs.String("revision", "", "")
	key := fs.String("key", "", "")
	id, ok := parseWithID(e, fs, args)
	if !ok {
		return exitUsage
	}
	if *revision == "" {
		e.errf("schedule run-now: --revision is required; see schedule show %s", id)
		return exitUsage
	}
	if ok, code := scheduleCommandGuard(e, st, "run-now", id); !ok {
		return code
	}
	occ, err := st.RunNow(id, *revision, *key, scheduleNow(), scheduleRoutes)
	if err != nil {
		return scheduleRefuse(e, "run-now", err, scheduleFixRoute, "No run was requested.")
	}
	fmt.Fprintf(e.stdout, "Requested %s. The executor runs it at its next pass.\n", occ)
	return exitOK
}

func scheduleHistory(e env, st schedule.Store, args []string) int {
	fs := scheduleFlags("history")
	limit := fs.Int("limit", 20, "")
	asJSON := fs.Bool("json", false, "")
	id, ok := parseWithID(e, fs, args)
	if !ok {
		return exitUsage
	}
	if *limit < 1 || *limit > schedule.HistoryPerSchedule {
		e.errf("schedule history: --limit is 1-%d", schedule.HistoryPerSchedule)
		return exitUsage
	}
	f, err := st.Load()
	if err != nil {
		e.errf("schedule history: %v", err)
		return exitFailed
	}
	if _, found := f.Find(id); !found {
		e.errf("schedule history: no schedule %s", id)
		return exitFailed
	}
	h := f.History(id)
	if len(h) > *limit {
		h = h[:*limit]
	}
	if *asJSON {
		if h == nil {
			h = []schedule.Occurrence{}
		}
		return printJSON(e, h)
	}
	if len(h) == 0 {
		fmt.Fprintln(e.stdout, "No occurrences yet.")
	}
	for _, o := range h {
		line := o.ID + "  " + o.State
		if o.Reason != "" {
			line += " (" + o.Reason + ")"
		}
		if o.Count > 0 {
			line += fmt.Sprintf(" ×%d", o.Count)
		}
		if o.ExitCode != nil {
			line += fmt.Sprintf(" exit %d", *o.ExitCode)
		}
		if o.ReconciledOutcome != "" {
			line += " reconciled as " + o.ReconciledOutcome
		}
		fmt.Fprintln(e.stdout, line)
	}
	return exitOK
}

func scheduleReconcile(e env, st schedule.Store, args []string) int {
	fs := scheduleFlags("reconcile")
	occ := fs.String("occurrence", "", "")
	outcome := fs.String("outcome", "", "")
	id, ok := parseWithID(e, fs, args)
	if !ok || *occ == "" || *outcome == "" {
		e.errf("usage: schedule reconcile ID --occurrence OCC --outcome succeeded|failed|abandoned")
		return exitUsage
	}
	if ok, code := scheduleCommandGuard(e, st, "reconcile", id); !ok {
		return code
	}
	if err := st.Reconcile(id, *occ, *outcome, scheduleNow()); err != nil {
		e.errf("schedule reconcile: %v", err)
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "Recorded %s as %s. The schedule's hold is released; nothing was run.\n", *occ, *outcome)
	return exitOK
}

func schedulePassOptions() schedule.PassOptions {
	return schedule.PassOptions{SkipCommands: cortexAgentSession()}
}

func reportPass(e env, rep schedule.PassReport) {
	for _, id := range rep.Waiting {
		fmt.Fprintf(e.stdout, "%s: a command schedule; this executor runs in a BB thread or supervised session, so it waits for an executor a person started\n", id)
	}
	for _, id := range rep.Unknown {
		fmt.Fprintf(e.stdout, "%s: unknown outcome (the executor was gone); the schedule holds until reconciled\n", id)
	}
	for _, id := range rep.Orphans {
		fmt.Fprintf(e.stdout, "%s: its agent process may still be running; nothing else runs until it ends or the occurrence is reconciled\n", id)
	}
	for _, o := range rep.Ran {
		fmt.Fprintf(e.stdout, "%s: %s", o.ID, o.State)
		if o.Reason != "" {
			fmt.Fprintf(e.stdout, " (%s)", o.Reason)
		}
		fmt.Fprintln(e.stdout)
	}
}

func scheduleTick(e env, st schedule.Store, args []string) int {
	fs := scheduleFlags("tick")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		e.errf("usage: schedule tick")
		return exitUsage
	}
	rep, err := schedule.PassWith(e.ctx, st, scheduleNow, scheduleExecutor(st.Dir), scheduleRoutes, schedulePassOptions())
	if err != nil {
		e.errf("schedule tick: %v", err)
		return exitFailed
	}
	if rep.Busy {
		fmt.Fprintln(e.stdout, "Another schedule executor is running; this pass did nothing.")
		return exitOK
	}
	reportPass(e, rep)
	return exitOK
}

func scheduleDaemon(e env, st schedule.Store, args []string) int {
	fs := scheduleFlags("daemon")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		e.errf("usage: schedule daemon")
		return exitUsage
	}
	exec := scheduleExecutor(st.Dir)
	for {
		rep, err := schedule.PassWith(e.ctx, st, scheduleNow, exec, scheduleRoutes, schedulePassOptions())
		if err != nil {
			e.errf("schedule daemon: %v", err)
		} else {
			reportPass(e, rep)
		}
		select {
		case <-e.ctx.Done():
			return exitOK
		case <-time.After(scheduleDaemonEvery):
		}
	}
}
