package main

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/schedule"
)

const (
	studioScheduleAddPrefix  = studioSchedulesPrefix + "add/"
	studioScheduleAddOptions = studioScheduleAddPrefix + "options"
	studioScheduleAddPrepare = studioScheduleAddPrefix + "prepare"
	studioScheduleAddConfirm = studioScheduleAddPrefix + "confirm"
	studioScheduleAddAction  = "add_schedule"
	studioScheduleAddTTL     = 10 * time.Minute
	studioScheduleAddMaxBody = 6*schedule.MaxPromptBytes + 16<<10
	studioScheduleDaemon     = "looptender schedule daemon"

	studioScheduleAddRefusal = "Only a person's local Studio session can add a schedule."
	studioScheduleNotAdded   = " No schedule was added."
)

const (
	scheduleAddNameInvalid       = "name_invalid"
	scheduleAddRouteUnavailable  = "route_unavailable"
	scheduleAddRoutesUnreadable  = "routes_unreadable"
	scheduleAddNoRoute           = "no_usable_route"
	scheduleAddWorkdirInvalid    = "workdir_invalid"
	scheduleAddPromptInvalid     = "prompt_invalid"
	scheduleAddTriggerInvalid    = "trigger_invalid"
	scheduleAddTimezoneInvalid   = "timezone_invalid"
	scheduleAddMissedInvalid     = "missed_invalid"
	scheduleAddTimeoutInvalid    = "timeout_invalid"
	scheduleAddTooMany           = "too_many_schedules"
	scheduleAddStoreUnavailable  = "store_unavailable"
	scheduleAddReviewUnavailable = "review_unavailable"
	scheduleAddReviewGone        = "review_gone"
	scheduleAddChanged           = "definition_changed"
	scheduleAddPromptNotSaved    = "prompt_not_saved"
	scheduleAddNotSaved          = "schedule_not_saved"
	scheduleAddUncertain         = "save_uncertain"
	scheduleAddAlready           = "already_added"
	scheduleAddSaved             = "added"
)

var studioScheduleFieldCodes = map[string]string{
	schedule.FieldName:     scheduleAddNameInvalid,
	schedule.FieldRoute:    scheduleAddRouteUnavailable,
	schedule.FieldWorkdir:  scheduleAddWorkdirInvalid,
	schedule.FieldPrompt:   scheduleAddPromptInvalid,
	schedule.FieldTrigger:  scheduleAddTriggerInvalid,
	schedule.FieldTimezone: scheduleAddTimezoneInvalid,
	schedule.FieldMissed:   scheduleAddMissedInvalid,
	schedule.FieldTimeout:  scheduleAddTimeoutInvalid,
}

type studioScheduleAddRoute struct {
	ID           string `json:"id"`
	Provider     string `json:"provider"`
	ProviderName string `json:"providerName"`
	Model        string `json:"model,omitempty"`
	Effort       string `json:"effort,omitempty"`
	Account      string `json:"account,omitempty"`
}

type studioScheduleAddUnavailable struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

type studioScheduleAddFolder struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

type studioScheduleAddLimits struct {
	NameLength        int      `json:"nameLength"`
	PromptBytes       int      `json:"promptBytes"`
	MinTimeout        string   `json:"minTimeout"`
	MaxTimeout        string   `json:"maxTimeout"`
	DefaultTimeout    string   `json:"defaultTimeout"`
	Missed            []string `json:"missed"`
	DefaultMissed     string   `json:"defaultMissed"`
	MinSpacingMinutes int      `json:"minSpacingMinutes"`
	MaxPerDay         int      `json:"maxPerDay"`
	MaxConcurrent     int      `json:"maxConcurrent"`
	MaxSchedules      int      `json:"maxSchedules"`
}

type studioScheduleExecutor struct {
	State    string     `json:"state"`
	LastPass *time.Time `json:"lastPass,omitempty"`
	Text     string     `json:"text"`
	Command  string     `json:"command"`
}

type studioScheduleAddProblem struct {
	Code string `json:"code"`
	Text string `json:"text"`
}

type studioScheduleAddOptionsReply struct {
	SchemaVersion     int                            `json:"schemaVersion"`
	Routes            []studioScheduleAddRoute       `json:"routes"`
	UnavailableRoutes []studioScheduleAddUnavailable `json:"unavailableRoutes"`
	Folders           []studioScheduleAddFolder      `json:"folders"`
	Limits            studioScheduleAddLimits        `json:"limits"`
	Executor          *studioScheduleExecutor        `json:"executor,omitempty"`
	Problem           *studioScheduleAddProblem      `json:"problem,omitempty"`
}

type studioScheduleAddTrigger struct {
	Kind     string     `json:"kind"`
	Cron     string     `json:"cron,omitempty"`
	Timezone string     `json:"timezone,omitempty"`
	Every    string     `json:"every,omitempty"`
	Anchor   *time.Time `json:"anchor,omitempty"`
}

type studioScheduleAddPrepareRequest struct {
	Name       string                   `json:"name"`
	Route      string                   `json:"route"`
	Workdir    string                   `json:"workdir"`
	PromptText string                   `json:"promptText,omitempty"`
	PromptFile string                   `json:"promptFile,omitempty"`
	Trigger    studioScheduleAddTrigger `json:"trigger"`
	Missed     string                   `json:"missed,omitempty"`
	Timeout    string                   `json:"timeout,omitempty"`
}

type studioScheduleAddConfirmRequest struct {
	Action string `json:"action"`
	ID     string `json:"id"`
}

type studioScheduleAddPrompt struct {
	Source string `json:"source"`
	Text   string `json:"text,omitempty"`
	File   string `json:"file"`
	Bytes  int    `json:"bytes"`
	SHA256 string `json:"sha256"`
}

type studioScheduleAddCaps struct {
	MaxConcurrent     int `json:"maxConcurrent"`
	MinSpacingMinutes int `json:"minSpacingMinutes"`
	MaxPerDay         int `json:"maxPerDay"`
}

type studioScheduleAddPreview struct {
	Action    string                  `json:"action"`
	ID        string                  `json:"id"`
	Title     string                  `json:"title"`
	Lines     []dockText              `json:"lines"`
	Caveats   []int                   `json:"caveats,omitempty"`
	Confirm   string                  `json:"confirm"`
	Form      string                  `json:"form"`
	ExpiresAt time.Time               `json:"expiresAt"`
	Name      string                  `json:"name"`
	Route     studioScheduleAddRoute  `json:"route"`
	Workdir   string                  `json:"workdir"`
	Prompt    studioScheduleAddPrompt `json:"prompt"`
	Trigger   studioScheduleTrigger   `json:"trigger"`
	NextRuns  []time.Time             `json:"nextRuns"`
	Missed    string                  `json:"missed"`
	Timeout   string                  `json:"timeout"`
	Caps      studioScheduleAddCaps   `json:"caps"`
	Revision  string                  `json:"revision"`
	Enabled   bool                    `json:"enabled"`
	Executor  studioScheduleExecutor  `json:"executor"`
}

type studioScheduleAddResult struct {
	Outcome  string                  `json:"outcome"`
	Code     string                  `json:"code"`
	Text     string                  `json:"text"`
	Field    string                  `json:"field,omitempty"`
	Retry    bool                    `json:"retry,omitempty"`
	ID       string                  `json:"id,omitempty"`
	Revision string                  `json:"revision,omitempty"`
	Executor *studioScheduleExecutor `json:"executor,omitempty"`
}

type studioScheduleAddReply struct {
	SchemaVersion int                       `json:"schemaVersion"`
	Preview       *studioScheduleAddPreview `json:"preview,omitempty"`
	Result        *studioScheduleAddResult  `json:"result,omitempty"`
}

type panelStudioScheduleAddReview struct {
	schedule schedule.Schedule
	text     string
	typed    bool
}

func scheduleAddResult(outcome, code, field, text string) studioScheduleAddReply {
	return studioScheduleAddReply{Result: &studioScheduleAddResult{Outcome: outcome, Code: code, Field: field, Text: text, Retry: outcome == "review_again"}}
}

func scheduleAddRefused(code, field, text string) studioScheduleAddReply {
	return scheduleAddResult("refused", code, field, text+studioScheduleNotAdded)
}

func scheduleAddDefinitionRefused(err error) studioScheduleAddReply {
	var at *schedule.FieldError
	if !errors.As(err, &at) {
		return scheduleAddRefused(scheduleAddReviewUnavailable, "", "A review could not be prepared: "+err.Error()+".")
	}
	return scheduleAddRefused(studioScheduleFieldCodes[at.Field], at.Field, "The schedule cannot be added: "+err.Error()+".")
}

func (c *panelChanges) scheduleAddDenied(session string) string {
	switch {
	case c == nil:
		return "refused: this panel is read-only; open Studio from a plain terminal or relaunch LooptenderMenu from Finder"
	case !c.isPersonStudioSession(session):
		return c.studioStrictPersonRefusal(session, studioScheduleAddRefusal)
	case c.controlsOnly:
		return "refused: this Studio session only allows loop controls (pause, stop, resume); restart with looptender panel --allow-changes --studio for schedule changes"
	}
	return ""
}

func writeScheduleAdd(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}

func (c *panelChanges) serveStudioScheduleAddOptions(w http.ResponseWriter, r *http.Request, session string) {
	if why := c.scheduleAddDenied(session); why != "" {
		http.Error(w, why, http.StatusForbidden)
		return
	}
	writeScheduleAdd(w, c.studioScheduleAddOptions())
}

func (c *panelChanges) serveStudioScheduleAdd(w http.ResponseWriter, r *http.Request, rest, session string) {
	if why := c.scheduleAddDenied(session); why != "" {
		http.Error(w, why, http.StatusForbidden)
		return
	}
	var reply studioScheduleAddReply
	if rest == studioScheduleAddPrepare {
		value, want := r.Header.Get(panelFormHeader), c.prepareValue(session)
		if len(value) != len(want) || subtle.ConstantTimeCompare([]byte(value), []byte(want)) != 1 {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		var req studioScheduleAddPrepareRequest
		if !decodeStrictJSON(http.MaxBytesReader(w, r.Body, studioScheduleAddMaxBody), &req) {
			http.Error(w, "refused", http.StatusBadRequest)
			return
		}
		reply = c.prepareStudioScheduleAdd(session, req)
	} else {
		var req studioScheduleAddConfirmRequest
		if !decodeStrictJSON(http.MaxBytesReader(w, r.Body, panelMaxBody), &req) || req.Action != studioScheduleAddAction || !studioScheduleIDPattern.MatchString(req.ID) {
			http.Error(w, "refused", http.StatusBadRequest)
			return
		}
		reply = c.confirmStudioScheduleAdd(session, req.ID, r.Header.Get(panelFormHeader))
	}
	reply.SchemaVersion = studioSchemaVersion
	writeScheduleAdd(w, reply)
}

func loadScheduleRoutes() (*config.Routes, error) {
	path, err := config.StandardRoutesPath()
	if err != nil {
		return nil, err
	}
	list, err := config.LoadRoutes(path)
	if errors.Is(err, os.ErrNotExist) {
		return &config.Routes{}, nil
	}
	return list, err
}

func scheduleRouteProblem(rt config.Route) *schedule.RouteRefusal {
	refuse := func(reason, text string) *schedule.RouteRefusal {
		return &schedule.RouteRefusal{Route: rt.ID, Reason: reason, Text: text}
	}
	check, checked := config.CheckRouteBilling(rt)
	switch {
	case !schedule.SupportsProvider(rt.Provider):
		return refuse(schedule.ReasonRouteProvider, studioProviderName(rt.Provider)+" cannot run an owned schedule; use a Claude Code or Codex route.")
	case rt.Disabled:
		return refuse(schedule.ReasonRouteOff, "This route is switched off in the standard route list.")
	case billing.Of(rt.Billing) == billing.Metered:
		return refuse(schedule.ReasonRouteMetered, "This route is metered. Owned schedules have no spending limit, so none can use it.")
	case rt.Provider == "claude-code" && rt.AccountDir == "":
		return scheduleDefaultLoginProblem(rt)
	case checked && check.Unreadable:
		return refuse(schedule.ReasonRouteBillingUnreadable, "This route's account settings cannot be read, so Looptender cannot tell whether the route is paid. Correct settings.json in the route's account folder, or its permissions.")
	case checked && check.Refused():
		return refuse(schedule.ReasonRouteBillingMismatch, "This route's declared billing does not match its account folder.")
	}
	return nil
}

func scheduleDefaultLoginProblem(rt config.Route) *schedule.RouteRefusal {
	refuse := func(reason, text string) *schedule.RouteRefusal {
		return &schedule.RouteRefusal{Route: rt.ID, Reason: reason, Text: "This route names no account folder, so it uses the default Claude Code login. " + text}
	}
	dir, fromVariable, err := schedule.DefaultClaudeFolder()
	if err != nil {
		return refuse(schedule.ReasonRouteBillingUnreadable, "Looptender cannot tell which folder that is, or whether the route is paid. Set CLAUDE_CONFIG_DIR to an absolute path, or unset it to use ~/.claude.")
	}
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	file := "settings.json in ~/.claude"
	if fromVariable {
		file = "settings.json in the folder CLAUDE_CONFIG_DIR names"
	}
	check, _ := config.CheckAccountBilling(config.Agent{Billing: rt.Billing, Claude: &config.Claude{Env: map[string]string{"CLAUDE_CONFIG_DIR": dir}}})
	switch {
	case check.Unreadable:
		return refuse(schedule.ReasonRouteBillingUnreadable, "Looptender cannot read "+file+", so it cannot tell whether the route is paid. Correct the file or its permissions.")
	case check.Refused():
		return refuse(schedule.ReasonRouteBillingMismatch, "The route's declared billing does not match "+file+". Remove the API key, key helper or custom endpoint there, or use a route with its own subscription account folder.")
	}
	return nil
}

func scheduleAddRouteOf(rt config.Route) studioScheduleAddRoute {
	return studioScheduleAddRoute{ID: rt.ID, Provider: rt.Provider, ProviderName: studioProviderName(rt.Provider), Model: rt.Model, Effort: rt.Effort, Account: rt.Account}
}

func scheduleRunRecorded(f *schedule.File) bool {
	return slices.ContainsFunc(f.Occurrences, func(o schedule.Occurrence) bool {
		return o.State == schedule.StateAdmitted || o.State == schedule.StateRunning
	})
}

func scheduleEnabledFires(f *schedule.File, now time.Time) (fires, executorProblem string) {
	executor := scheduleExecutorOf(f, now)
	switch {
	case executor.State == "recent":
		return "Fires from now on; earlier slots are not run.", ""
	case scheduleRunRecorded(f):
		return "Fires only while a schedule executor runs; slots from before it was enabled are not run.", executor.Text
	default:
		return "Will not fire until a schedule executor runs; slots from before it was enabled are not run.", executor.Text
	}
}

func scheduleExecutorOf(f *schedule.File, now time.Time) studioScheduleExecutor {
	e := studioScheduleExecutor{State: executorState(f, now), Command: studioScheduleDaemon}
	if !f.LastPass.IsZero() {
		at := f.LastPass.UTC()
		e.LastPass = &at
	}
	switch {
	case e.State == "recent":
		e.Text = "A schedule executor made a pass in the last few minutes. That does not show that one keeps running."
	case scheduleRunRecorded(f):
		e.Text = "The schedule executor has not reported lately, and a run is recorded as going; an executor reports nothing until its run ends. If none is running, no schedule runs until you start one: " + studioScheduleDaemon + "."
	case e.State == "never_ran":
		e.Text = "No schedule executor has ever run on this device, so no schedule runs, even when enabled. Start one in your own terminal and keep it running: " + studioScheduleDaemon + "."
	default:
		e.Text = "No schedule executor is running on this device, so no schedule runs, even when enabled. Start one in your own terminal and keep it running: " + studioScheduleDaemon + "."
	}
	return e
}

func scheduleAddFolders() []studioScheduleAddFolder {
	out := []studioScheduleAddFolder{}
	base, err := cortexProjectsRoot()
	if err != nil {
		return out
	}
	reg, err := loadCortexRegistry(base)
	if err != nil {
		return out
	}
	for path := range reg.Projects {
		if st, err := os.Stat(path); err == nil && st.IsDir() {
			out = append(out, studioScheduleAddFolder{Path: path, Name: filepath.Base(path)})
		}
	}
	slices.SortFunc(out, func(a, b studioScheduleAddFolder) int {
		if a.Path < b.Path {
			return -1
		}
		return 1
	})
	return out
}

func (c *panelChanges) loadSchedules() (schedule.Store, *schedule.File, error) {
	st, err := c.scheduleStore()
	if err != nil {
		return st, nil, err
	}
	f, err := st.Load()
	return st, f, err
}

func (c *panelChanges) studioScheduleAddOptions() studioScheduleAddOptionsReply {
	out := studioScheduleAddOptionsReply{
		SchemaVersion:     studioSchemaVersion,
		Routes:            []studioScheduleAddRoute{},
		UnavailableRoutes: []studioScheduleAddUnavailable{},
		Folders:           scheduleAddFolders(),
		Limits: studioScheduleAddLimits{
			NameLength:        schedule.MaxNameLength,
			PromptBytes:       schedule.MaxPromptBytes,
			MinTimeout:        schedule.MinTimeout.String(),
			MaxTimeout:        schedule.MaxTimeout.String(),
			DefaultTimeout:    schedule.DefaultTimeout.String(),
			Missed:            []string{schedule.MissedCoalesce, schedule.MissedSkip},
			DefaultMissed:     schedule.MissedCoalesce,
			MinSpacingMinutes: studioScheduleMinSpacingMins,
			MaxPerDay:         studioScheduleMaxPerDay,
			MaxConcurrent:     studioScheduleMaxConcurrent,
			MaxSchedules:      studioSchedulesMaxItems,
		},
	}
	routes, err := loadScheduleRoutes()
	switch {
	case err != nil:
		out.Problem = &studioScheduleAddProblem{Code: scheduleAddRoutesUnreadable, Text: "The standard route list cannot be read, so no schedule can be added."}
	default:
		for _, rt := range routes.Routes {
			if refused := scheduleRouteProblem(rt); refused != nil {
				out.UnavailableRoutes = append(out.UnavailableRoutes, studioScheduleAddUnavailable{ID: rt.ID, Reason: refused.Text})
			} else {
				out.Routes = append(out.Routes, scheduleAddRouteOf(rt))
			}
		}
		if len(out.Routes) == 0 {
			out.Problem = &studioScheduleAddProblem{Code: scheduleAddNoRoute, Text: "The standard route list has no Claude Code or Codex route a schedule can use. Add one on Routes first."}
		}
	}
	_, f, err := c.loadSchedules()
	if err != nil {
		out.Problem = &studioScheduleAddProblem{Code: scheduleAddStoreUnavailable, Text: "The schedules on this device cannot be read, so none can be added."}
		return out
	}
	executor := scheduleExecutorOf(f, c.now().UTC())
	out.Executor = &executor
	if len(f.Schedules) >= studioSchedulesMaxItems {
		out.Problem = &studioScheduleAddProblem{Code: scheduleAddTooMany, Text: scheduleAddTooManyText()}
	}
	return out
}

func scheduleAddTooManyText() string {
	return fmt.Sprintf("This device already has %d schedules, the most Studio shows.", studioSchedulesMaxItems)
}

func scheduleUsableRoute(id string) (config.Route, *schedule.RouteRefusal) {
	routes, err := loadScheduleRoutes()
	if err != nil {
		return config.Route{}, &schedule.RouteRefusal{Route: id, Reason: schedule.ReasonRouteListUnreadable, Text: "The standard route list cannot be read."}
	}
	rt, ok := routes.Find(id)
	if !ok {
		return config.Route{}, &schedule.RouteRefusal{Route: id, Reason: schedule.ReasonRouteNotListed, Text: "This route is not in the standard route list."}
	}
	return rt, scheduleRouteProblem(rt)
}

func scheduleCheckedRoute(id string) (schedule.Route, error) {
	rt, refused := scheduleUsableRoute(id)
	if refused != nil {
		return scheduleRouteOf(rt), refused
	}
	return scheduleRouteOf(rt), nil
}

func scheduleRouteOf(rt config.Route) schedule.Route {
	return schedule.Route{ID: rt.ID, Provider: rt.Provider, Model: rt.Model, Effort: rt.Effort, AccountDir: rt.AccountDir}
}

func scheduleAddRouteNamed(id string) (config.Route, *studioScheduleAddReply) {
	rt, refused := scheduleUsableRoute(id)
	if refused != nil {
		code := scheduleAddRouteUnavailable
		if refused.Reason == schedule.ReasonRouteListUnreadable {
			code = scheduleAddRoutesUnreadable
		}
		reply := scheduleAddRefused(code, schedule.FieldRoute, refused.Text)
		return config.Route{}, &reply
	}
	return rt, nil
}

func scheduleLookupOf(rt config.Route) schedule.RouteLookup {
	return func(id string) (schedule.Route, error) {
		if id != rt.ID {
			return schedule.Route{}, fmt.Errorf("route %q is not in the standard route list", id)
		}
		return scheduleRouteOf(rt), nil
	}
}

func scheduleAddDraft(req studioScheduleAddPrepareRequest) (schedule.Draft, *studioScheduleAddReply) {
	d := schedule.Draft{
		Name: req.Name, Route: req.Route, PromptFile: req.PromptFile, Workdir: req.Workdir, Missed: req.Missed, Timeout: req.Timeout,
		Trigger: schedule.Trigger{Kind: req.Trigger.Kind, Cron: req.Trigger.Cron, Timezone: req.Trigger.Timezone, Every: req.Trigger.Every},
	}
	if req.Trigger.Anchor != nil {
		d.Trigger.Anchor = req.Trigger.Anchor.UTC()
	}
	refuse := func(code, field, text string) (schedule.Draft, *studioScheduleAddReply) {
		reply := scheduleAddRefused(code, field, text)
		return d, &reply
	}
	if (req.PromptText == "") == (req.PromptFile == "") {
		return refuse(scheduleAddPromptInvalid, schedule.FieldPrompt, "Type the prompt or name a prompt file, one of the two.")
	}
	if req.Trigger.Kind == schedule.KindCron && req.Trigger.Timezone == "" {
		return refuse(scheduleAddTimezoneInvalid, schedule.FieldTimezone, "Choose a time zone, an Area/City name such as Europe/Berlin, or UTC.")
	}
	return d, nil
}

func (c *panelChanges) prepareStudioScheduleAdd(session string, req studioScheduleAddPrepareRequest) studioScheduleAddReply {
	d, refused := scheduleAddDraft(req)
	if refused != nil {
		return *refused
	}
	rt, refused := scheduleAddRouteNamed(req.Route)
	if refused != nil {
		return *refused
	}
	st, f, err := c.loadSchedules()
	if err != nil {
		return scheduleAddRefused(scheduleAddStoreUnavailable, "", "The schedules on this device cannot be read.")
	}
	if len(f.Schedules) >= studioSchedulesMaxItems {
		return scheduleAddRefused(scheduleAddTooMany, "", scheduleAddTooManyText())
	}
	now := c.now().UTC()
	typed := req.PromptText != ""
	var s schedule.Schedule
	var res schedule.Resolved
	if typed {
		s, res, err = st.NewTyped(d, req.PromptText, now, scheduleLookupOf(rt))
	} else {
		s, res, err = schedule.NewResolved(d, now, scheduleLookupOf(rt))
	}
	if err != nil {
		return scheduleAddDefinitionRefused(err)
	}
	fires, err := s.Trigger.NextFires(now, studioScheduleNextRunsCount)
	if err != nil {
		return scheduleAddRefused(scheduleAddTriggerInvalid, schedule.FieldTrigger, "The next runs cannot be worked out.")
	}
	value, err := panelRandom(32)
	if err != nil {
		return scheduleAddRefused(scheduleAddReviewUnavailable, "", "A review could not be prepared.")
	}
	expires := now.Add(studioScheduleAddTTL)
	c.keep(value, panelForm{session: session, key: s.ID, action: studioScheduleAddAction, expires: expires, studioScheduleAdd: &panelStudioScheduleAddReview{schedule: s, text: req.PromptText, typed: typed}})
	prompt := studioScheduleAddPrompt{Source: "file", File: s.PromptFile, Bytes: res.PromptBytes, SHA256: res.PromptSHA256}
	if typed {
		prompt.Source, prompt.Text = "typed", req.PromptText
	}
	executor := scheduleExecutorOf(f, now)
	sameName := slices.ContainsFunc(f.Schedules, func(o schedule.Schedule) bool { return o.Name == s.Name })
	lines := scheduleAddLines(s, rt, prompt, fires, executor, sameName)
	return studioScheduleAddReply{Preview: &studioScheduleAddPreview{
		Action: studioScheduleAddAction, ID: s.ID, Title: fmt.Sprintf("Add schedule %q?", s.Name), Lines: lines, Caveats: caveatPositions(lines),
		Confirm: "Add disabled schedule", Form: value, ExpiresAt: expires, Name: s.Name, Route: scheduleAddRouteOf(rt), Workdir: s.Workdir, Prompt: prompt,
		Trigger: scheduleAddTriggerOf(s.Trigger), NextRuns: fires, Missed: s.Missed, Timeout: s.Timeout,
		Caps:     studioScheduleAddCaps{MaxConcurrent: studioScheduleMaxConcurrent, MinSpacingMinutes: studioScheduleMinSpacingMins, MaxPerDay: studioScheduleMaxPerDay},
		Revision: s.Revision, Executor: executor,
	}}
}

func scheduleAddTriggerOf(t schedule.Trigger) studioScheduleTrigger {
	out := studioScheduleTrigger{Kind: t.Kind, Cron: t.Cron, Timezone: t.Timezone, Every: t.Every, Summary: studioScheduleTriggerSummary(t)}
	if !t.Anchor.IsZero() {
		at := t.Anchor.UTC()
		out.Anchor = &at
	}
	return out
}

func scheduleAddLines(s schedule.Schedule, rt config.Route, prompt studioScheduleAddPrompt, fires []time.Time, executor studioScheduleExecutor, sameName bool) []dockText {
	model := rt.Model
	if rt.Effort != "" {
		model += ", effort " + rt.Effort
	}
	login := "the provider's default login"
	if rt.AccountDir != "" {
		login = "the route's own account"
	}
	missed := "Missed runs: the latest missed slot runs once, late; earlier ones are only recorded."
	if s.Missed == schedule.MissedSkip {
		missed = fmt.Sprintf("Missed runs: a slot more than %d minutes late does not run; it is only recorded.", int(schedule.OnTime/time.Minute))
	}
	zone := s.Trigger.Location()
	next := "If it were enabled now, the next runs would be:"
	for i, at := range fires {
		if i > 0 {
			next += ","
		}
		next += " " + at.In(zone).Format("Mon 2006-01-02 15:04")
	}
	lines := []dockText{
		txt("Saves this schedule disabled. Nothing runs until you enable it in a separate review."),
		txt(fmt.Sprintf("Each run starts one new headless %s session on route %s (%s), with %s.", studioProviderName(rt.Provider), rt.ID, model, login)),
		txt("Folder: " + s.Workdir + ". Looptender adds no permission; the session has what that login's own settings and the folder give it."),
		txt("When: " + studioScheduleTriggerSummary(s.Trigger) + "."),
		txt(next + " (" + zone.String() + ")."),
		txt(missed),
		txt(fmt.Sprintf("Limits: a run ends after %s; one run at a time on this device, at least %d minutes apart, at most %d a day.", s.Timeout, studioScheduleMinSpacingMins, studioScheduleMaxPerDay)),
	}
	if prompt.Source == "typed" {
		lines = append(lines, txt(fmt.Sprintf("Prompt: the text you typed (%d bytes), kept in a private file of Looptender's own: %s.", prompt.Bytes, prompt.File)))
	} else {
		lines = append(lines, txt(fmt.Sprintf("Prompt: %d bytes read from %s (SHA-256 %s). Looptender does not copy it; a later change to it stops the schedule until you review it again.", prompt.Bytes, prompt.File, prompt.SHA256[:12])))
	}
	lines = append(lines, txt("Revision: "+s.Revision+"."))
	if sameName {
		lines = append(lines, caveat("Another schedule already has this name."))
	}
	if executor.State != "recent" {
		lines = append(lines, caveat(executor.Text))
	}
	return lines
}

func scheduleAddDone(s schedule.Schedule, code string, executor studioScheduleExecutor) studioScheduleAddReply {
	state := "It is disabled; review and enable it on Schedules."
	if s.Enabled() {
		state = "It has been enabled since."
	}
	text := fmt.Sprintf("Added schedule %q. %s", s.Name, state)
	if code == scheduleAddAlready {
		text = fmt.Sprintf("Schedule %q is already saved; nothing was added again. %s", s.Name, state)
	}
	if executor.State != "recent" {
		text += " " + executor.Text
	}
	return studioScheduleAddReply{Result: &studioScheduleAddResult{Outcome: "done", Code: code, Text: text, ID: s.ID, Revision: s.Revision, Executor: &executor}}
}

func scheduleAddUnclear(id, text string) studioScheduleAddReply {
	reply := scheduleAddResult("uncertain", scheduleAddUncertain, "", text)
	reply.Result.ID = id
	return reply
}

func (c *panelChanges) confirmStudioScheduleAdd(session, id, value string) studioScheduleAddReply {
	c.scheduleAdding.Lock()
	defer c.scheduleAdding.Unlock()
	form, ok := c.take(value)
	valid := ok && form.session == session && form.key == id && form.action == studioScheduleAddAction && form.studioScheduleAdd != nil && c.now().Before(form.expires)
	st, f, err := c.loadSchedules()
	if err != nil {
		if valid {
			return scheduleAddRefused(scheduleAddStoreUnavailable, "", "The schedules on this device cannot be read.")
		}
		return scheduleAddUnclear(id, "This review is no longer valid, and the schedules on this device cannot be read, so it is not known whether "+id+" was saved. Look for it on Schedules before adding it again.")
	}
	if saved, found := f.Find(id); found {
		return scheduleAddDone(*saved, scheduleAddAlready, scheduleExecutorOf(f, c.now().UTC()))
	}
	if !valid {
		return scheduleAddResult("review_again", scheduleAddReviewGone, "", "This review expired, was already used, or does not match this schedule. Review it again; no schedule was added.")
	}
	if len(f.Schedules) >= studioSchedulesMaxItems {
		return scheduleAddRefused(scheduleAddTooMany, "", scheduleAddTooManyText())
	}
	review := form.studioScheduleAdd
	s := review.schedule
	changed := scheduleAddResult("review_again", scheduleAddChanged, "", "The route, the folder or the prompt changed since this review. Review it again; no schedule was added.")
	rt, refused := scheduleAddRouteNamed(s.Route)
	if refused != nil {
		return changed
	}
	lookup := scheduleLookupOf(rt)
	var res schedule.Resolved
	if review.typed {
		res, err = s.ResolveTyped(review.text, lookup)
	} else {
		res, err = s.Resolve(lookup)
	}
	if err != nil || res.Revision != s.Revision {
		return changed
	}
	if review.typed {
		if err := st.WritePrompt(s.ID, review.text); err != nil {
			return scheduleAddResult("failed", scheduleAddPromptNotSaved, schedule.FieldPrompt, "The prompt could not be written to its private file, so no schedule was added.")
		}
		if rev, err := s.CurrentRevision(lookup); err != nil || rev != s.Revision {
			_ = st.RemovePrompt(s.ID)
			return changed
		}
	}
	s.CreatedAt = c.now().UTC()
	save := c.scheduleSave
	if save == nil {
		save = schedule.Store.Add
	}
	saveErr := save(st, s)
	after, readErr := st.Load()
	if readErr != nil {
		return scheduleAddUnclear(s.ID, fmt.Sprintf("It is not known whether schedule %q (%s) was saved: the schedules on this device cannot be read back. Look for it on Schedules before adding it again. It is not enabled.", s.Name, s.ID))
	}
	_, found := after.Find(s.ID)
	switch {
	case saveErr != nil && found:
		return scheduleAddUnclear(s.ID, fmt.Sprintf("Schedule %q (%s) is in the list, but saving it reported an error, so it may not last. Check it on Schedules before adding it again. It is not enabled.", s.Name, s.ID))
	case !found:
		text := "The schedule could not be saved, so none was added."
		if review.typed {
			if err := st.RemovePrompt(s.ID); err != nil {
				text += " The prompt's private file could not be removed: " + s.PromptFile + "."
			}
		}
		return scheduleAddResult("failed", scheduleAddNotSaved, "", text)
	}
	return scheduleAddDone(s, scheduleAddSaved, scheduleExecutorOf(after, c.now().UTC()))
}
