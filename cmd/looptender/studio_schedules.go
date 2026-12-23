package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/schedule"
)

const (
	studioSchedulesPath          = "api/v2/schedules"
	studioSchedulesPrefix        = "api/v2/schedules/"
	studioSchedulesMaxItems      = 200
	studioScheduleMaxPerDay      = 96
	studioScheduleMaxConcurrent  = 1
	studioScheduleMinSpacingMins = 15
	studioScheduleNextRunsCount  = 3
	studioScheduleActionEnable   = "enable"
	studioScheduleActionDisable  = "disable"
)

var (
	errStudioSchedulesUnread = errors.New("schedules were not read")
	studioScheduleIDPattern  = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	studioScheduleRevPattern = regexp.MustCompile(`^r[0-9a-f]{16}$`)
)

type studioScheduleCaps struct {
	MaxConcurrent     int  `json:"maxConcurrent"`
	MinSpacingMinutes int  `json:"minSpacingMinutes"`
	MaxPerDay         int  `json:"maxPerDay"`
	RunningOnDevice   bool `json:"runningOnDevice"`
}

type studioScheduleTrigger struct {
	Kind     string     `json:"kind"`
	Cron     string     `json:"cron,omitempty"`
	Timezone string     `json:"timezone,omitempty"`
	Every    string     `json:"every,omitempty"`
	Anchor   *time.Time `json:"anchor,omitempty"`
	Summary  string     `json:"summary"`
}

type studioScheduleTarget struct {
	Route        string `json:"route,omitempty"`
	Provider     string `json:"provider,omitempty"`
	ProviderName string `json:"providerName,omitempty"`
	Model        string `json:"model,omitempty"`
	Effort       string `json:"effort,omitempty"`
	Workdir      string `json:"workdir,omitempty"`
	PromptFile   string `json:"promptFile,omitempty"`
	Loop         string `json:"loop,omitempty"`
}

type studioScheduleRun struct {
	ID                string     `json:"id,omitempty"`
	Kind              string     `json:"kind"`
	State             string     `json:"state"`
	Reason            string     `json:"reason,omitempty"`
	Slot              *time.Time `json:"slot,omitempty"`
	RecordedAt        time.Time  `json:"recordedAt"`
	StartedAt         *time.Time `json:"startedAt,omitempty"`
	EndedAt           *time.Time `json:"endedAt,omitempty"`
	ExitCode          *int       `json:"exitCode,omitempty"`
	ErrorClass        string     `json:"errorClass,omitempty"`
	ReconciledOutcome string     `json:"reconciledOutcome,omitempty"`
}

type studioScheduleHold struct {
	State        string     `json:"state"`
	Reason       string     `json:"reason,omitempty"`
	OccurrenceID string     `json:"occurrenceId,omitempty"`
	RecordedAt   *time.Time `json:"recordedAt,omitempty"`
	Action       string     `json:"action,omitempty"`
}

type studioScheduleItemCaps struct {
	RunsLast24h int  `json:"runsLast24h"`
	MaxPerDay   int  `json:"maxPerDay"`
	AtDailyCap  bool `json:"atDailyCap"`
}

type studioScheduleItem struct {
	ID              string                 `json:"id"`
	Name            string                 `json:"name"`
	Enabled         bool                   `json:"enabled"`
	State           string                 `json:"state"`
	Revision        string                 `json:"revision"`
	CurrentRevision string                 `json:"currentRevision,omitempty"`
	EnabledRevision string                 `json:"enabledRevision,omitempty"`
	RevisionChanged bool                   `json:"revisionChanged,omitempty"`
	EnabledAt       *time.Time             `json:"enabledAt,omitempty"`
	CreatedAt       time.Time              `json:"createdAt"`
	Missed          string                 `json:"missed"`
	Timeout         string                 `json:"timeout"`
	Trigger         studioScheduleTrigger  `json:"trigger"`
	NextRunAt       *time.Time             `json:"nextRunAt,omitempty"`
	NextRunBasis    string                 `json:"nextRunBasis"`
	NextRuns        []time.Time            `json:"nextRuns,omitempty"`
	LastRun         *studioScheduleRun     `json:"lastRun,omitempty"`
	Active          *studioScheduleRun     `json:"active,omitempty"`
	Hold            *studioScheduleHold    `json:"hold,omitempty"`
	Caps            studioScheduleItemCaps `json:"caps"`
	Target          studioScheduleTarget   `json:"target"`
	DefinitionError string                 `json:"definitionError,omitempty"`
	Can             []string               `json:"can"`
}

type studioSchedules struct {
	SchemaVersion int                  `json:"schemaVersion"`
	ReadAt        time.Time            `json:"readAt"`
	Identifiers   bool                 `json:"identifiers"`
	Executor      string               `json:"executor"`
	LastPass      *time.Time           `json:"lastPass,omitempty"`
	Caps          studioScheduleCaps   `json:"caps"`
	Schedules     []studioScheduleItem `json:"schedules"`
	Omitted       int                  `json:"omitted"`
}

type studioScheduleSource struct {
	dir    func() (string, error)
	routes schedule.RouteLookup
	home   func() (string, error)
	now    func() time.Time
}

type panelStudioScheduleReview struct {
	id              string
	name            string
	action          string
	revision        string
	enabledRevision string
}

type studioScheduleActionRequest struct {
	Action   string `json:"action"`
	ID       string `json:"id"`
	Revision string `json:"revision,omitempty"`
}

func newStudioScheduleSource() *studioScheduleSource {
	return &studioScheduleSource{
		dir:    schedule.Dir,
		routes: scheduleCheckedRoute,
		home:   os.UserHomeDir,
		now:    func() time.Time { return time.Now().UTC() },
	}
}

func studioScheduleTriggerSummary(tr schedule.Trigger) string {
	if tr.Kind == schedule.KindEvery {
		return "every " + tr.Every
	}
	if tr.Timezone != "" {
		return tr.Cron + " (" + tr.Timezone + ")"
	}
	return tr.Cron
}

func studioScheduleRunFrom(o schedule.Occurrence, identifiers bool) *studioScheduleRun {
	r := &studioScheduleRun{
		Kind:              o.Kind,
		State:             o.State,
		Reason:            o.Reason,
		RecordedAt:        o.Recorded.UTC(),
		ExitCode:          o.ExitCode,
		ErrorClass:        o.Class,
		ReconciledOutcome: o.ReconciledOutcome,
	}
	if identifiers {
		r.ID = o.ID
	}
	if !o.Slot.IsZero() {
		t := o.Slot.UTC()
		r.Slot = &t
	}
	if !o.Started.IsZero() {
		t := o.Started.UTC()
		r.StartedAt = &t
	}
	if !o.Ended.IsZero() {
		t := o.Ended.UTC()
		r.EndedAt = &t
	}
	return r
}

func studioScheduleRunsInLast24h(f *schedule.File, id string, now time.Time) int {
	cutoff := now.Add(-24 * time.Hour)
	n := 0
	for _, o := range f.Occurrences {
		if o.Schedule != id {
			continue
		}
		switch o.State {
		case schedule.StateAdmitted, schedule.StateRunning, schedule.StateSucceeded, schedule.StateFailed, schedule.StateHeld, schedule.StateUnknown, schedule.StateReconciled:
			ts := o.Started
			if ts.IsZero() {
				ts = o.Recorded
			}
			if !ts.Before(cutoff) && !ts.After(now) {
				n++
			}
		}
	}
	return n
}

func (src *studioScheduleSource) read(identifiers bool) ([]byte, error) {
	doc, err := src.build(identifiers)
	if err != nil {
		return nil, err
	}
	return json.Marshal(doc)
}

func (src *studioScheduleSource) build(identifiers bool) (studioSchedules, error) {
	dirFn := src.dir
	if dirFn == nil {
		dirFn = schedule.Dir
	}
	dir, err := dirFn()
	if err != nil {
		return studioSchedules{}, err
	}
	f, err := (schedule.Store{Dir: dir}).Load()
	if err != nil {
		return studioSchedules{}, err
	}
	nowFn := src.now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	now := nowFn().UTC()
	routesFn := src.routes
	if routesFn == nil {
		routesFn = scheduleCheckedRoute
	}
	var home string
	if identifiers && src.home != nil {
		home, _ = src.home()
	}
	runningOnDevice := false
	for _, o := range f.Occurrences {
		if o.State == schedule.StateAdmitted || o.State == schedule.StateRunning {
			runningOnDevice = true
			break
		}
	}
	out := studioSchedules{
		SchemaVersion: studioSchemaVersion,
		ReadAt:        now,
		Identifiers:   identifiers,
		Executor:      executorState(f, now),
		Caps: studioScheduleCaps{
			MaxConcurrent:     studioScheduleMaxConcurrent,
			MinSpacingMinutes: studioScheduleMinSpacingMins,
			MaxPerDay:         studioScheduleMaxPerDay,
			RunningOnDevice:   runningOnDevice,
		},
		Schedules: []studioScheduleItem{},
	}
	if !f.LastPass.IsZero() {
		lp := f.LastPass.UTC()
		out.LastPass = &lp
	}
	for _, s := range f.Schedules {
		if len(out.Schedules) >= studioSchedulesMaxItems {
			out.Omitted++
			continue
		}
		out.Schedules = append(out.Schedules, buildStudioScheduleItem(f, s, now, routesFn, home, identifiers))
	}
	return out, nil
}

func buildStudioScheduleItem(f *schedule.File, s schedule.Schedule, now time.Time, routes schedule.RouteLookup, home string, identifiers bool) studioScheduleItem {
	tr := studioScheduleTrigger{
		Kind:     s.Trigger.Kind,
		Cron:     s.Trigger.Cron,
		Timezone: s.Trigger.Timezone,
		Every:    s.Trigger.Every,
		Summary:  studioScheduleTriggerSummary(s.Trigger),
	}
	if !s.Trigger.Anchor.IsZero() {
		a := s.Trigger.Anchor.UTC()
		tr.Anchor = &a
	}
	runs24h := studioScheduleRunsInLast24h(f, s.ID, now)
	item := studioScheduleItem{
		ID:              s.ID,
		Name:            s.Name,
		Enabled:         s.Enabled(),
		Revision:        s.Revision,
		EnabledRevision: s.EnabledRevision,
		CreatedAt:       s.CreatedAt.UTC(),
		Missed:          s.Missed,
		Timeout:         s.Timeout,
		Trigger:         tr,
		Caps: studioScheduleItemCaps{
			RunsLast24h: runs24h,
			MaxPerDay:   studioScheduleMaxPerDay,
			AtDailyCap:  runs24h >= studioScheduleMaxPerDay,
		},
		Can: []string{},
	}
	if !s.EnabledAt.IsZero() {
		ea := s.EnabledAt.UTC()
		item.EnabledAt = &ea
	}
	if identifiers {
		item.Target.Route = s.Route
		item.Target.Workdir = studioHomePath(s.Workdir, home)
		item.Target.PromptFile = studioHomePath(s.PromptFile, home)
	}
	res, err := s.Resolve(routes)
	_, routeRefused := schedule.RefusedRoute(err)
	switch {
	case err == nil:
	case identifiers || routeRefused:
		item.DefinitionError = err.Error()
	default:
		item.DefinitionError = "schedule definition could not be resolved"
	}
	if res.Revision != "" {
		item.CurrentRevision = res.Revision
		item.Target.Provider = res.Route.Provider
		item.Target.ProviderName = studioProviderName(res.Route.Provider)
		item.Target.Model = res.Route.Model
		item.Target.Effort = res.Route.Effort
	}
	if item.Enabled && item.CurrentRevision != s.EnabledRevision && (item.CurrentRevision != "" || !routeRefused) {
		item.RevisionChanged = true
	}
	if h := f.History(s.ID); len(h) > 0 {
		item.LastRun = studioScheduleRunFrom(h[0], identifiers)
	}
	if h, ok := f.Hold(s.ID); ok {
		rec := h.Recorded.UTC()
		hold := &studioScheduleHold{
			State:      h.State,
			Reason:     h.Reason,
			RecordedAt: &rec,
			Action:     "Reconcile this held occurrence locally with looptender schedule reconcile.",
		}
		if identifiers {
			hold.OccurrenceID = h.ID
			hold.Action = fmt.Sprintf("looptender schedule reconcile %s --occurrence %s --outcome succeeded|failed|abandoned", s.ID, h.ID)
		}
		item.Hold = hold
	}
	if a, ok := f.ActiveFor(s.ID); ok {
		item.Active = studioScheduleRunFrom(a, identifiers)
	}
	switch {
	case !s.Enabled():
		item.NextRunBasis = "disabled"
	case item.Hold != nil:
		item.NextRunBasis = "held"
	case routeRefused:
		item.NextRunBasis = "unavailable"
	case item.RevisionChanged:
		item.NextRunBasis = "revision_changed"
	default:
		after := now
		if s.EvaluatedThrough.After(after) {
			after = s.EvaluatedThrough
		}
		if fires, err := s.Trigger.NextFires(after, studioScheduleNextRunsCount); err == nil && len(fires) > 0 {
			next := fires[0].UTC()
			item.NextRunAt = &next
			item.NextRunBasis = s.Trigger.Kind
			item.NextRuns = make([]time.Time, len(fires))
			for i, t := range fires {
				item.NextRuns[i] = t.UTC()
			}
		} else {
			item.NextRunBasis = "unavailable"
		}
	}
	switch {
	case item.Hold != nil:
		item.State = "held"
	case item.RevisionChanged:
		item.State = "revision_changed"
	case item.Active != nil && (item.Active.State == schedule.StateRunning || item.Active.State == schedule.StateAdmitted):
		item.State = "running"
	case item.Enabled:
		item.State = "enabled"
	default:
		item.State = "disabled"
	}
	if item.Enabled {
		item.Can = append(item.Can, studioScheduleActionDisable)
		if item.RevisionChanged && item.DefinitionError == "" && !s.IsCommand() {
			item.Can = append(item.Can, studioScheduleActionEnable)
		}
	} else if item.DefinitionError == "" && !s.IsCommand() {
		item.Can = append(item.Can, studioScheduleActionEnable)
	}
	return item
}

func (s *studioAPI) serveSchedules(w http.ResponseWriter, r *http.Request, allowIdentifiers bool) bool {
	identifiers := allowIdentifiers && r.URL.Query().Get("identifiers") == "1"
	body, err := s.schedulesBody(r.Context(), identifiers)
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return true
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(body)
	return true
}

func (s *studioAPI) schedulesBody(ctx context.Context, identifiers bool) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.schedules == nil {
		return nil, errStudioSchedulesUnread
	}
	return s.schedules.read(identifiers)
}

func decodeStudioScheduleRequest(body io.Reader, prepare bool) (studioScheduleActionRequest, bool) {
	raw, err := io.ReadAll(body)
	if err != nil {
		return studioScheduleActionRequest{}, false
	}
	var req studioScheduleActionRequest
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF {
		return studioScheduleActionRequest{}, false
	}
	if req.Action != studioScheduleActionEnable && req.Action != studioScheduleActionDisable {
		return studioScheduleActionRequest{}, false
	}
	if !studioScheduleIDPattern.MatchString(req.ID) {
		return studioScheduleActionRequest{}, false
	}
	if req.Revision != "" {
		if !prepare || req.Action != studioScheduleActionEnable || !studioScheduleRevPattern.MatchString(req.Revision) {
			return studioScheduleActionRequest{}, false
		}
	}
	return req, true
}

func (c *panelChanges) scheduleStore() (schedule.Store, error) {
	dirFn := c.scheduleDir
	if dirFn == nil {
		dirFn = schedule.Dir
	}
	dir, err := dirFn()
	if err != nil {
		return schedule.Store{}, err
	}
	return schedule.Store{Dir: dir}, nil
}

func (c *panelChanges) scheduleRouteLookup() schedule.RouteLookup {
	if c.scheduleRoutes != nil {
		return c.scheduleRoutes
	}
	return scheduleRoutes
}

func (c *panelChanges) serveStudioSchedules(w http.ResponseWriter, r *http.Request, rest, session string) {
	if rest == studioScheduleAddPrepare || rest == studioScheduleAddConfirm {
		c.serveStudioScheduleAdd(w, r, rest, session)
		return
	}
	step := strings.TrimPrefix(rest, studioSchedulesPrefix)
	if (step != "prepare" && step != "confirm") || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	if !c.isPersonStudioSession(session) {
		http.Error(w, c.studioStrictPersonRefusal(session, "Only a person's local Studio session can enable or disable an owned schedule."), http.StatusForbidden)
		return
	}
	if step == "prepare" {
		value, want := r.Header.Get(panelFormHeader), c.prepareValue(session)
		if len(value) != len(want) || subtle.ConstantTimeCompare([]byte(value), []byte(want)) != 1 {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
	}
	req, ok := decodeStudioScheduleRequest(http.MaxBytesReader(w, r.Body, panelMaxBody), step == "prepare")
	if !ok {
		http.Error(w, "refused", http.StatusBadRequest)
		return
	}
	var reply panelChangeReply
	if step == "prepare" {
		var status int
		reply, status = c.prepareStudioSchedule(session, req)
		if status == http.StatusNotFound {
			http.Error(w, "No such schedule.", http.StatusNotFound)
			return
		}
	} else {
		reply = c.confirmStudioSchedule(session, req, r.Header.Get(panelFormHeader))
	}
	reply.SchemaVersion = studioSchemaVersion
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(reply)
}

func (c *panelChanges) prepareStudioSchedule(session string, req studioScheduleActionRequest) (panelChangeReply, int) {
	st, err := c.scheduleStore()
	if err != nil {
		return studioScheduleRefused("The schedules store could not be opened. Nothing was changed."), http.StatusOK
	}
	f, err := st.Load()
	if err != nil {
		return studioScheduleRefused("The schedules store could not be read. Nothing was changed."), http.StatusOK
	}
	s, ok := f.Find(req.ID)
	if !ok {
		return panelChangeReply{}, http.StatusNotFound
	}
	now := c.now().UTC()
	review := &panelStudioScheduleReview{
		id:              s.ID,
		name:            s.Name,
		action:          req.Action,
		enabledRevision: s.EnabledRevision,
	}
	var title, confirm string
	var lines []dockText
	switch req.Action {
	case studioScheduleActionEnable:
		if s.IsCommand() {
			return studioScheduleRefused(fmt.Sprintf("A command schedule is enabled from your own terminal in this version: looptender schedule show %s, then schedule enable %s --revision REV. Nothing was changed.", s.ID, s.ID)), http.StatusOK
		}
		res, err := s.Resolve(c.scheduleRouteLookup())
		if err != nil {
			return studioScheduleUnresolved(err), http.StatusOK
		}
		if req.Revision != "" && req.Revision != res.Revision {
			return panelChangeReply{Result: &panelResult{
				Outcome: "review_again",
				Text:    fmt.Sprintf("Schedule %s is at revision %s, not %s. Review the current revision again.", s.ID, res.Revision, req.Revision),
				Retry:   true,
			}}, http.StatusOK
		}
		if s.Enabled() && s.EnabledRevision == res.Revision {
			return panelChangeReply{Result: &panelResult{
				Outcome: "unchanged",
				Text:    "This schedule is already enabled at its current revision. Nothing was changed.",
			}}, http.StatusOK
		}
		review.revision = res.Revision
		title = fmt.Sprintf("Enable schedule %q?", s.Name)
		confirm = "Enable schedule"
		effort := res.Route.Effort
		if effort == "" {
			effort = "default"
		}
		lines = append(lines,
			txt(fmt.Sprintf("Schedule %s (%s) — %s.", s.ID, s.Name, studioScheduleTriggerSummary(s.Trigger))),
			txt(fmt.Sprintf("Route %s: %s, model %s, effort %s.", s.Route, studioProviderName(res.Route.Provider), res.Route.Model, effort)),
			txt(fmt.Sprintf("Prompt: %d bytes, SHA-256 %s, revision %s.", res.PromptBytes, res.PromptSHA256[:12], res.Revision)),
		)
		fireText, executorProblem := scheduleEnabledFires(f, now)
		next := "Next scheduled run: "
		if executorProblem != "" {
			next = "Next scheduled slot, which runs only if an executor does: "
		}
		if fires, err := s.Trigger.NextFires(now, 1); err == nil && len(fires) == 1 {
			lines = append(lines, txt(next, tm(fires[0].UTC(), "clock"), "."))
		}
		lines = append(lines, txt(fireText+" The 15-minute spacing and 96-per-day bounds apply."))
		if executorProblem != "" {
			lines = append(lines, caveat(executorProblem))
		}
		if _, held := f.Hold(s.ID); held {
			lines = append(lines, caveat("Note: this schedule currently has a held or unknown occurrence and will skip slots until reconciled locally."))
		}
	case studioScheduleActionDisable:
		if !s.Enabled() {
			return panelChangeReply{Result: &panelResult{
				Outcome: "unchanged",
				Text:    "This schedule is already disabled. Nothing was changed.",
			}}, http.StatusOK
		}
		title = fmt.Sprintf("Disable schedule %q?", s.Name)
		confirm = "Disable schedule"
		lines = append(lines,
			txt(fmt.Sprintf("Schedule %s (%s) — %s.", s.ID, s.Name, studioScheduleTriggerSummary(s.Trigger))),
			txt("Future scheduled runs stop. Any run already in progress is not cancelled."),
		)
	}
	value, err := panelRandom(32)
	if err != nil {
		return studioScheduleRefused("A review could not be created. Nothing was changed."), http.StatusOK
	}
	expires := now.Add(panelHoldFormTTL)
	c.keep(value, panelForm{
		session:        session,
		key:            s.ID,
		action:         req.Action,
		expires:        expires,
		studioSchedule: review,
	})
	return panelChangeReply{Preview: &panelPreview{
		Action:    req.Action,
		Key:       s.ID,
		Title:     title,
		Lines:     lines,
		Confirm:   confirm,
		Form:      value,
		ExpiresAt: expires,
	}}, http.StatusOK
}

func (c *panelChanges) confirmStudioSchedule(session string, req studioScheduleActionRequest, value string) panelChangeReply {
	f, ok := c.take(value)
	if !ok || f.session != session || f.key != req.ID || f.action != req.Action || f.studioSchedule == nil || !c.now().Before(f.expires) {
		return panelChangeReply{Result: &panelResult{
			Outcome: "review_again",
			Text:    "This review expired, was already used, or does not match this schedule action. Review again; nothing was changed.",
			Retry:   true,
		}}
	}
	review := f.studioSchedule
	st, err := c.scheduleStore()
	if err != nil {
		return studioScheduleRefused("The schedules store could not be opened. Nothing was changed.")
	}
	file, err := st.Load()
	if err != nil {
		return studioScheduleRefused("The schedules store could not be read. Nothing was changed.")
	}
	s, ok := file.Find(review.id)
	if !ok {
		return studioScheduleRefused("That schedule no longer exists. Nothing was changed.")
	}
	switch review.action {
	case studioScheduleActionEnable:
		cur, err := s.CurrentRevision(c.scheduleRouteLookup())
		if err != nil {
			return studioScheduleUnresolved(err)
		}
		if cur != review.revision {
			return panelChangeReply{Result: &panelResult{
				Outcome: "review_again",
				Text:    "The schedule definition changed since this review. Review again; nothing was changed.",
				Retry:   true,
			}}
		}
		if err := st.Enable(review.id, review.revision, c.now().UTC(), c.scheduleRouteLookup()); err != nil {
			if strings.Contains(err.Error(), "is at revision") {
				return panelChangeReply{Result: &panelResult{
					Outcome: "review_again",
					Text:    "The schedule definition changed since this review. Review again; nothing was changed.",
					Retry:   true,
				}}
			}
			if _, ok := schedule.RefusedRoute(err); ok {
				return studioScheduleUnresolved(err)
			}
			return studioScheduleRefused("The schedule could not be enabled: " + err.Error())
		}
		text, executorProblem := scheduleEnabledFires(file, c.now().UTC())
		if executorProblem != "" {
			text += " " + executorProblem
		}
		return panelChangeReply{Result: &panelResult{
			Outcome: "done",
			Text:    fmt.Sprintf("Enabled schedule %q at revision %s. %s", review.name, review.revision, text),
		}}
	case studioScheduleActionDisable:
		if s.EnabledRevision != review.enabledRevision {
			return panelChangeReply{Result: &panelResult{
				Outcome: "review_again",
				Text:    "The schedule state changed since this review. Review again; nothing was changed.",
				Retry:   true,
			}}
		}
		if err := st.Disable(review.id); err != nil {
			return studioScheduleRefused("The schedule could not be disabled: " + err.Error())
		}
		return panelChangeReply{Result: &panelResult{
			Outcome: "done",
			Text:    fmt.Sprintf("Disabled schedule %q. Future scheduled runs are off; a run in progress is not stopped.", review.name),
		}}
	default:
		return studioScheduleRefused("Unknown schedule action. Nothing was changed.")
	}
}

func studioScheduleUnresolved(err error) panelChangeReply {
	if refused, ok := schedule.RefusedRoute(err); ok {
		return studioScheduleRefused("The schedule cannot be enabled. " + refused.Text + " Nothing was changed.")
	}
	return studioScheduleRefused("The schedule definition cannot be resolved (" + err.Error() + "). Nothing was changed.")
}

func studioScheduleRefused(text string) panelChangeReply {
	return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: text}}
}
