package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

const (
	limitsPlanSchemaVersion = 1
	limitsPlanMoves         = 5

	limitsKindSame     = "same_conversation"
	limitsKindNew      = "new_conversation"
	limitsKindOther    = "other_conversation"
	limitsKindHeadless = "headless"
	limitsKindCommand  = "command"

	limitsStateWorking  = "working"
	limitsStateIdle     = "idle"
	limitsStateLimit    = "waiting"
	limitsStateHeld     = "held"
	limitsStatePaused   = "paused"
	limitsStateStopped  = "stopped"
	limitsStateOff      = "off"
	limitsStateDone     = "completed"
	limitsStateUnknown  = "unknown"
	limitsStateWatched  = "watched"
	limitsStateArchived = "archived"

	limitsGapNoFallback    = "no_fallback"
	limitsGapNeverChecked  = "never_checked"
	limitsGapCheckFailed   = "check_failed"
	limitsGapCheckOld      = "check_too_old"
	limitsGapSameLimit     = "same_limit"
	limitsGapHeld          = "held"
	limitsGapCapSpent      = "cap_spent"
	limitsGapMovingOff     = "moving_off"
	limitsGapLanes         = "more_lanes_than_can_move"
	limitsGapOneAccount    = "one_account"
	limitsGapWatched       = "watched"
	limitsGapNotSeen       = "limit_not_seen"
	limitsGapNotUsable     = "not_usable_here"
	limitsGapNotAllowed    = "new_conversation_not_allowed"
	limitsGapAccountHeld   = "account_held"
	limitsGapTooFewReady   = "too_few_ready"
	limitsGapUnconfirmed   = "conversation_unconfirmed"
	limitsGapUnreadable    = "unreadable"
	limitsGapStaysAway     = "does_not_come_back"
	limitsReasonReady      = "ready"
	limitsReasonCurrent    = "in_use_now"
	limitsReasonOff        = "switched_off"
	limitsReasonSpacing    = "too_soon"
	limitsReasonMetered    = "metered_not_checked"
	limitsReasonPassed     = "passed"
	limitsReasonRejected   = "not_taken_last_time"
	limitsGapPayPerUse     = "pay_per_use_blocked"
	limitsGapNotChecking   = "not_checking"
	limitsGapPersonHere    = "person_in_session"
	limitsGapHours         = "outside_hours"
	limitsGapCurrentHeld   = "current_account_held"
	limitsGapRefusal       = "refusal_open"
	limitsGapAllowance     = "allowance_spent"
	limitsWhyResetSoon     = "reset_soon"
	limitsWhySkipOnce      = "skip_once"
	limitsWhySpend         = "spend"
	limitsPlanTime         = 20 * time.Second
	limitsAccountChosenBB  = "chosen by BB"
	limitsUnchangedByMove  = "unchanged"
	limitsPermissionBBSets = "set in BB"
)

var limitsSkippedCodes = []string{limitsReasonCurrent, limitsReasonOff, limitsGapSameLimit, limitsGapNotUsable, limitsGapNotAllowed}

var limitsGapCodes = []string{
	limitsGapUnreadable, limitsGapWatched, limitsGapHeld, limitsGapNotChecking, limitsGapCurrentHeld, limitsGapRefusal, limitsGapAllowance, limitsGapPersonHere, limitsGapHours, limitsGapUnconfirmed, limitsGapNoFallback, limitsGapMovingOff, limitsGapNotSeen, limitsGapCapSpent, limitsGapTooFewReady,
	limitsGapAccountHeld, limitsGapPayPerUse, limitsGapSameLimit, limitsGapNotAllowed, limitsGapNotUsable, limitsGapCheckFailed, limitsGapNeverChecked, limitsGapCheckOld, limitsGapOneAccount, limitsGapLanes, limitsGapStaysAway,
}

const limitsBasisText = "This is what is known now. The check at the limit decides: it tries a step once more before moving to it, and goes on to the next one if that fails."

type limitsPlan struct {
	SchemaVersion int             `json:"schemaVersion"`
	ReadAt        time.Time       `json:"readAt"`
	Identifiers   bool            `json:"identifiers"`
	Default       limitsDefault   `json:"default"`
	Complete      bool            `json:"complete"`
	Problem       string          `json:"problem,omitempty"`
	Summary       string          `json:"summary"`
	Basis         string          `json:"basis"`
	NotShown      limitsNotShown  `json:"notShown"`
	Loops         []limitPlanLoop `json:"loops"`
}

type limitsDefault struct {
	State     string `json:"state"`
	Revision  string `json:"revision,omitempty"`
	Followers int    `json:"followers"`
}

type limitsNotShown struct {
	Archived  int             `json:"archived"`
	Off       int             `json:"off"`
	Completed int             `json:"completed"`
	Loops     []limitsNotRead `json:"loops"`
}

type limitsNotRead struct {
	Key   string `json:"key"`
	Name  string `json:"name"`
	Title string `json:"title"`
	State string `json:"state"`
}

type limitPlanLoop struct {
	Key          string             `json:"key"`
	Name         string             `json:"name"`
	Title        string             `json:"title"`
	Project      string             `json:"project,omitempty"`
	State        string             `json:"state"`
	StateText    string             `json:"stateText"`
	StateSince   *time.Time         `json:"stateSince,omitempty"`
	Note         string             `json:"note,omitempty"`
	CheckedAt    *time.Time         `json:"checkedAt,omitempty"`
	Summary      string             `json:"summary"`
	Outcome      string             `json:"outcome"`
	Switching    bool               `json:"subscriptionSwitching,omitempty"`
	Role         string             `json:"role,omitempty"`
	RunsIn       limitPlanPlace     `json:"runsIn"`
	List         string             `json:"list"`
	ListName     string             `json:"listName,omitempty"`
	Gaps         []limitPlanGap     `json:"gaps"`
	Now          *limitPlanNow      `json:"now,omitempty"`
	Steps        []limitPlanStep    `json:"steps"`
	Skipped      []limitPlanSkipped `json:"skipped"`
	Triggers     limitPlanTriggers  `json:"triggers"`
	Return       *limitPlanReturn   `json:"return,omitempty"`
	Caps         *limitPlanCaps     `json:"caps,omitempty"`
	Lanes        *limitPlanLaneWork `json:"lanes,omitempty"`
	HistoryState string             `json:"historyState"`
	History      []limitPlanEvent   `json:"history"`
}

type limitPlanRoute struct {
	RunsIn         limitPlanPlace   `json:"runsIn"`
	Provider       string           `json:"provider,omitempty"`
	ProviderName   string           `json:"providerName,omitempty"`
	Model          string           `json:"model,omitempty"`
	ModelName      string           `json:"modelName,omitempty"`
	Effort         string           `json:"effort,omitempty"`
	EffortText     string           `json:"effortText,omitempty"`
	AccountLabel   string           `json:"accountLabel"`
	AccountBy      string           `json:"accountBy"`
	AccountHandle  string           `json:"accountHandle,omitempty"`
	Permission     string           `json:"permission,omitempty"`
	PermissionText string           `json:"permissionText,omitempty"`
	Limits         []limitPlanLimit `json:"limits"`
}

type limitPlanPlace struct {
	Code string `json:"code"`
	Text string `json:"text"`
	said string
}

type limitPlanNow struct {
	limitPlanRoute
	FirstRoute bool               `json:"firstRoute"`
	Can        limitPlanAbilities `json:"can"`
	RouteID    string             `json:"routeId,omitempty"`
}

type limitPlanLimit struct {
	Scope       string     `json:"scope"`
	Label       string     `json:"label"`
	UsedPercent *int       `json:"usedPercent,omitempty"`
	ResetsAt    *time.Time `json:"resetsAt,omitempty"`
	ReadAt      *time.Time `json:"readAt,omitempty"`
	Reached     bool       `json:"reached,omitempty"`
	Next        bool       `json:"next,omitempty"`
}

type limitPlanSkipped struct {
	limitPlanRoute
	RouteID string `json:"routeId,omitempty"`
	Code    string `json:"code"`
	Text    string `json:"text"`
}

type limitPlanStep struct {
	Rank int    `json:"rank"`
	Kind string `json:"kind"`
	limitPlanRoute
	RouteID string             `json:"id,omitempty"`
	After   string             `json:"after"`
	Lanes   limitPlanStepLanes `json:"lanes"`
	Check   limitPlanCheck     `json:"check"`
	Ready   bool               `json:"ready"`
	Reason  limitPlanLine      `json:"reason"`
	Next    bool               `json:"next"`
	Note    string             `json:"note,omitempty"`
	blocked string
}

type limitPlanStepLanes struct {
	Rows       []providerLaneRow `json:"rows,omitempty"`
	Notice     string            `json:"notice,omitempty"`
	What       string            `json:"what"`
	Follow     bool              `json:"follow"`
	Model      string            `json:"model,omitempty"`
	Effort     string            `json:"effort,omitempty"`
	Permission string            `json:"permission,omitempty"`
	AtOnce     *int              `json:"atOnce,omitempty"`
	OverLife   *int              `json:"total,omitempty"`
	Used       *int              `json:"used,omitempty"`
	Text       string            `json:"text"`
	OwnModel   bool              `json:"ownModel"`
}

type limitPlanCheck struct {
	Result  string     `json:"result"`
	At      *time.Time `json:"at,omitempty"`
	Problem string     `json:"problem,omitempty"`
	NextAt  *time.Time `json:"nextAt,omitempty"`
	Text    string     `json:"text"`
}

type limitPlanTriggers struct {
	Moves []limitPlanLine `json:"moves"`
	Stays []limitPlanLine `json:"stays"`
}

type limitPlanLine struct {
	Code string `json:"code"`
	Text string `json:"text"`
}

type limitPlanReturn struct {
	By    string     `json:"by"`
	After *time.Time `json:"after,omitempty"`
	Text  string     `json:"text"`
}

type limitPlanCaps struct {
	NewConversations limitPlanCount `json:"newConversations"`
	SpacingMinutes   int            `json:"spacingMinutes"`
	LastAt           *time.Time     `json:"lastAt,omitempty"`
	Text             string         `json:"text"`
}

type limitPlanCount struct {
	Used int `json:"used"`
	Max  int `json:"max"`
}

type limitPlanLaneWork struct {
	Working *int   `json:"working,omitempty"`
	Text    string `json:"text"`
}

type limitPlanEvent struct {
	At       time.Time  `json:"at"`
	Kind     string     `json:"kind"`
	From     string     `json:"from,omitempty"`
	To       string     `json:"to,omitempty"`
	ResetsAt *time.Time `json:"resetsAt,omitempty"`
	Text     string     `json:"text"`
}

type limitPlanGap struct {
	Code   string          `json:"code"`
	Step   int             `json:"step,omitempty"`
	Text   string          `json:"text"`
	Action limitPlanAction `json:"action"`
}

type limitPlanAction struct {
	Code    string `json:"code"`
	Label   string `json:"label"`
	Command string `json:"command,omitempty"`
}

type limitsPlanOptions struct {
	directory   string
	accountsDir string
	routerDir   string
	loop        string
	identifiers bool
	now         time.Time
	staleAfter  time.Duration
}

type limitsPlanWorld struct {
	opts         limitsPlanOptions
	catalog      *accounts.File
	logins       map[string]accounts.LoginEntry
	holds        accounts.AccountHoldsFile
	holdsErr     error
	restrictions accounts.ProviderRestrictionsFile
	restrictErr  error
	validated    map[string]*config.Config
	entries      []registry.Entry
	switching    *studioSwitching
}

type limitPlanFacts struct {
	entry   registry.Entry
	cfg     *config.Config
	ctl     control.File
	st      state.File
	reg     *health.Registry
	fb      *config.Fallbacks
	at      *atLimitFacts
	next    decide.AtLimit
	outlook supervise.LimitOutlook
	checks  state.Schedule
	reset   *time.Time
	target  string
	cur     config.Candidate
	here    config.Agent
	working *int
	raw     []byte
}

func buildLimitsPlan(ctx context.Context, o limitsPlanOptions) (limitsPlan, error) {
	if o.staleAfter <= 0 {
		o.staleAfter = defaultStaleAfter
	}
	ctx, cancel := context.WithTimeout(ctx, limitsPlanTime)
	defer cancel()
	out := limitsPlan{SchemaVersion: limitsPlanSchemaVersion, ReadAt: o.now, Identifiers: o.identifiers, Complete: true, Basis: limitsBasisText, NotShown: limitsNotShown{Loops: []limitsNotRead{}}, Loops: []limitPlanLoop{}}
	dir, err := registryDirectory(o.directory)
	if err != nil {
		return out, err
	}
	f, err := registry.Load(dir)
	if err != nil {
		return out, err
	}
	w := newLimitsPlanWorld(o, f.Entries)
	out.Default = limitsDefaultList(o.identifiers)
	for _, entry := range f.Entries {
		if ctx.Err() != nil {
			out.Complete, out.Problem = false, "Reading stopped before every coordinator was read."
			break
		}
		hidden := w.hidden(entry)
		if hidden == "" && limitsFollowsDefault(w.validated[entry.ID]) {
			out.Default.Followers++
		}
		if o.loop != "" && entry.Loop != o.loop {
			continue
		}
		if o.loop == "" && hidden != "" {
			out.NotShown.add(w.notRead(entry, hidden))
			continue
		}
		loop := w.loop(ctx, entry)
		if loop.State == limitsStateUnknown && loop.Now == nil {
			out.Complete = false
		}
		out.Loops = append(out.Loops, loop)
	}
	slices.SortStableFunc(out.Loops, func(a, b limitPlanLoop) int {
		return cmp.Compare(limitsRoleRank(a.Role), limitsRoleRank(b.Role))
	})
	out.Summary = limitsPlanSummary(out.Loops)
	return out, nil
}

func limitsRoleRank(role string) int {
	if role == "other" {
		return 1
	}
	return 0
}

func newLimitsPlanWorld(o limitsPlanOptions, entries []registry.Entry) *limitsPlanWorld {
	w := &limitsPlanWorld{opts: o, entries: entries, validated: map[string]*config.Config{}}
	w.catalog = routeAccountCatalog(o.accountsDir)
	if dir, err := accountsDirectory(o.accountsDir); err == nil {
		if w.catalog != nil {
			w.logins, _ = accounts.LoadLogins(dir)
		}
		w.holds, w.holdsErr = accounts.LoadAccountHolds(dir)
		w.restrictions, w.restrictErr = accounts.LoadProviderRestrictions(dir)
	}
	w.switching = routerSwitchingRecorded(o.routerDir, o.accountsDir)
	for _, e := range entries {
		cfg, _ := clientConfig(e)
		w.validated[e.ID] = cfg
	}
	return w
}

func limitsPlanSummary(loops []limitPlanLoop) string {
	if len(loops) == 0 {
		return "No coordinator is being supervised on this device."
	}
	ready, attention := 0, 0
	for _, l := range loops {
		if l.Outcome == string(decide.AtLimitNext) {
			ready++
		}
		if len(l.Gaps) > 0 {
			attention++
		}
	}
	return fmt.Sprintf("%s; %d would carry on at a limit now, and %d %s something to fix or know.",
		dockPlural(len(loops), "coordinator", "coordinators"), ready, attention, map[bool]string{true: "has", false: "have"}[attention == 1])
}

func limitsUnreadableLoop(entry registry.Entry, text string) limitPlanLoop {
	return limitPlanLoop{Key: dockKey(entry.ID), Name: entry.Loop, Title: entry.Loop, RunsIn: limitPlanPlace{Code: "unknown", Text: "Unknown"}, State: limitsStateUnknown, StateText: text, Outcome: "unknown", List: "unknown",
		Summary: "What happens at a limit is unknown, because this loop's records cannot be read.",
		Steps:   []limitPlanStep{}, Skipped: []limitPlanSkipped{}, Triggers: limitPlanTriggers{Moves: []limitPlanLine{}, Stays: []limitPlanLine{}}, HistoryState: "unknown", History: []limitPlanEvent{},
		Gaps: []limitPlanGap{{Code: limitsGapUnreadable, Text: text, Action: limitPlanAction{Code: "inspect", Label: "Find out what is wrong with its files.", Command: "looptender registry list --private"}}}}
}

func (n *limitsNotShown) add(l limitsNotRead) {
	switch l.State {
	case limitsStateArchived:
		n.Archived++
	case limitsStateDone:
		n.Completed++
	default:
		n.Off++
	}
	n.Loops = append(n.Loops, l)
}

func (w *limitsPlanWorld) notRead(entry registry.Entry, state string) limitsNotRead {
	out := limitsNotRead{Key: dockKey(entry.ID), Name: entry.Loop, Title: entry.Loop, State: state}
	if cfg := w.validated[entry.ID]; cfg != nil {
		out.Title = namingForConfig(cfg).DisplayName
	}
	return out
}

func (w *limitsPlanWorld) hidden(entry registry.Entry) string {
	if c, err := control.Load(entry.StateDir); err == nil {
		if archived, _ := loopArchive(entry.StateDir, c); archived != nil {
			return limitsStateArchived
		}
	}
	cfg := w.validated[entry.ID]
	if cfg == nil {
		return ""
	}
	ctl, issue := clientControl(entry, cfg)
	switch {
	case issue != "":
		return ""
	case ctl.SupersededBy != "":
		return limitsStateArchived
	case ctl.Stop, ctl.AwaitingUser && !ctl.Completed:
		return ""
	case ctl.Completed:
		return limitsStateDone
	case !ctl.Enabled:
		return limitsStateOff
	}
	return ""
}

func limitsFollowsDefault(cfg *config.Config) bool {
	if cfg == nil {
		return false
	}
	list, _ := limitsListOf(cfg, false)
	return list == limitsListDefault
}

func (w *limitsPlanWorld) loop(ctx context.Context, entry registry.Entry) limitPlanLoop {
	if c, err := control.Load(entry.StateDir); err == nil {
		if archived, _ := loopArchive(entry.StateDir, c); archived != nil {
			return limitsUnreadableLoop(entry, "This loop is archived.")
		}
	}
	cfg := w.validated[entry.ID]
	if cfg == nil {
		return limitsUnreadableLoop(entry, "This loop's configuration cannot be read.")
	}
	ctl, issue := clientControl(entry, cfg)
	if issue != "" {
		return limitsUnreadableLoop(entry, "This loop's control record cannot be read, or it is being moved.")
	}
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil {
		return limitsUnreadableLoop(entry, "This loop's saved state cannot be read.")
	}
	reg, err := health.Load(cfg.Loop.StateDir)
	if err != nil {
		return limitsUnreadableLoop(entry, "This loop's saved checks cannot be read.")
	}
	x := limitPlanFacts{entry: entry, cfg: cfg, ctl: ctl, st: st, reg: reg, fb: effectiveRoutes(cfg, st)}
	if x.at = atLimitFactsOf(cfg, reg, clientControlsOf(ctl), w.opts.now); x.at == nil {
		return limitsUnreadableLoop(entry, "This loop's saved state cannot be read.")
	}
	if err := w.look(ctx, &x); err != nil {
		return limitsUnreadableLoop(entry, "This loop's working hours cannot be read.")
	}
	x.working = w.workingLanes(entry)
	if x.raw, err = fallbackAddReadFile(cfg.Path()); err != nil {
		return limitsUnreadableLoop(entry, "This loop's configuration cannot be read.")
	}
	return w.describe(x)
}

func (w *limitsPlanWorld) accountHeld(a config.Agent) string {
	provider := accounts.CanonicalProvider(a.Provider)
	if w.restrictErr != nil || w.holdsErr != nil {
		return "Holds on accounts cannot be read, so no step is used until that is fixed."
	}
	if _, ok := accounts.ProviderRestrictionFor(w.restrictions, provider); ok && provider != "" {
		return "The provider restricted this device's use of it, so this step waits for a person. This is not a limit."
	}
	if _, ok := w.holds.Holds[a.Account]; ok && a.Account != "" {
		return "Its account is on hold for a person. This is not a limit."
	}
	return ""
}

func (w *limitsPlanWorld) workingLanes(entry registry.Entry) *int {
	runs, _, _ := readRegisteredRunsWith(entry, w.entries, true, runsMaxLimit, 0, w.opts.staleAfter, w.validated)
	c := dockChildWork(runs, runs.Binding == recordAvailable)
	if c.Availability != "current" && c.Availability != "held" {
		return nil
	}
	n := c.Working + runs.Blocker.OmittedChildren
	return &n
}

func (w *limitsPlanWorld) describe(x limitPlanFacts) limitPlanLoop {
	naming := namingForConfig(x.cfg)
	out := limitPlanLoop{Key: dockKey(x.entry.ID), Name: x.entry.Loop, Title: naming.DisplayName, Outcome: string(x.next.Kind), Steps: []limitPlanStep{}, Gaps: []limitPlanGap{}}
	if w.opts.identifiers {
		out.Project = naming.Project
	}
	if !x.st.CheckedAt.IsZero() {
		at := x.st.CheckedAt
		out.CheckedAt = &at
	}
	out.List, out.ListName = limitsListOf(x.cfg, w.opts.identifiers)
	out.State, out.StateText, out.StateSince = w.stateOf(x)
	if w.opts.identifiers && x.ctl.Note != "" && out.StateSince != nil {
		out.Note, _ = dockMaskNote(x.ctl.Note)
	}
	current := &limitPlanNow{limitPlanRoute: w.route(x, x.cur, x.here, true), FirstRoute: x.target == state.Primary, Can: limitsAbilitiesOf(x.cur.Agent)}
	if w.opts.identifiers {
		current.RouteID = x.target
	}
	out.Now, out.RunsIn, out.Role = current, current.RunsIn, limitsRole(x.entry.StateDir)
	out.Steps, out.Skipped = w.steps(x)
	out.Switching = x.next.Router
	out.Triggers = limitsTriggers(x)
	out.Return = limitsReturn(x)
	out.Caps = limitsCaps(x, out.Steps)
	if !config.ObservedOnly(x.cfg.Loop.Adapter) && (x.working != nil || out.Now.Can.Lanes != limitsAbilityNo) {
		out.Lanes = limitsLaneWork(x.working)
	}
	out.HistoryState, out.History = w.history(x)
	out.Gaps = limitsGaps(x, out, w.opts.now)
	out.Summary = limitsLoopSummary(x, out, w.opts.now)
	return out
}

const limitsListDefault = "default"

func limitsDefaultList(identifiers bool) limitsDefault {
	path, err := config.StandardRoutesPath()
	if err != nil {
		return limitsDefault{State: "unreadable"}
	}
	raw, err := config.ReadRoutesFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return limitsDefault{State: "missing"}
	}
	if err == nil {
		_, err = config.ParseRoutes(raw)
	}
	if err != nil {
		return limitsDefault{State: "unreadable"}
	}
	out := limitsDefault{State: "ok"}
	if identifiers {
		out.Revision = fmt.Sprintf("%x", sha256.Sum256(raw))
	}
	return out
}

func limitsListOf(cfg *config.Config, identifiers bool) (string, string) {
	switch {
	case config.ObservedOnly(cfg.Loop.Adapter):
		return "not_possible", ""
	case cfg.Loop.FollowsStandard() && cfg.Loop.RouteProfile != "":
		if identifiers {
			return "profile", cfg.Loop.RouteProfile
		}
		return "profile", ""
	case cfg.Loop.FollowsStandard():
		return limitsListDefault, ""
	case cfg.FallbackSet != nil:
		return "own", ""
	}
	return "none", ""
}

func (w *limitsPlanWorld) stateOf(x limitPlanFacts) (string, string, *time.Time) {
	c := x.ctl
	held := func(state, text string) (string, string, *time.Time) {
		if c.UpdatedAt.IsZero() {
			return state, text, nil
		}
		at := c.UpdatedAt
		return state, text, &at
	}
	switch {
	case c.SupersededBy != "":
		return held(limitsStateOff, "Another loop continues this work, so this one sends nothing and does not move.")
	case c.Stop:
		return held(limitsStateStopped, "Stopped: it sends nothing and does not move at a limit until a person resumes it.")
	case c.Completed:
		return held(limitsStateDone, "Marked complete: it sends nothing and does not move at a limit.")
	case !c.Enabled:
		return held(limitsStateOff, "Supervision is off: it sends nothing and does not move at a limit.")
	case config.ObservedOnly(x.cfg.Loop.Adapter):
		return limitsStateWatched, limitsWatchedText, nil
	case c.AwaitingUser:
		return held(limitsStateHeld, "Held for a person: it does not move at a limit until a person resumes it.")
	case c.Paused:
		return held(limitsStatePaused, "Paused: it does not move at a limit until a person resumes it.")
	}
	now := w.opts.now
	if until := limitsWaitUntil(x, now); until != nil {
		return limitsStateLimit, "Waiting for a usage limit that resets in " + dockSpan(until.Sub(now)) + ".", nil
	}
	switch {
	case x.st.CheckedAt.IsZero():
		return limitsStateUnknown, "On, but no check is recorded yet.", nil
	case now.Sub(x.st.CheckedAt) > w.opts.staleAfter:
		return limitsStateUnknown, "On, but its last check was " + dockAgo(now, x.st.CheckedAt) + ", so what it is doing now is unknown.", nil
	}
	seen := x.st.LastState
	if x.st.LastCheck != nil && x.st.LastCheck.ObservedState != "" {
		seen = x.st.LastCheck.ObservedState
	}
	switch decide.State(seen) {
	case decide.Active:
		return limitsStateWorking, "Working at its last check, " + dockAgo(now, x.st.CheckedAt) + ".", nil
	case decide.Idle:
		if x.working != nil && *x.working > 0 {
			return limitsStateWorking, "Its lanes were working at its last check, " + dockAgo(now, x.st.CheckedAt) + ".", nil
		}
		return limitsStateIdle, "Idle at its last check, " + dockAgo(now, x.st.CheckedAt) + ".", nil
	}
	return limitsStateUnknown, "What it was doing at its last check is not known.", nil
}

func limitsWaitUntil(x limitPlanFacts, now time.Time) *time.Time {
	if r := x.st.LimitWaitReport; r != nil && r.Target == x.target && r.ResetsAt.After(now) {
		at := r.ResetsAt
		return &at
	}
	if latest, _, err := state.LoadUsageLimits(x.cfg.Loop.StateDir); err == nil && latest != nil && latest.Target == x.target && latest.ResetsAt.After(now) {
		at := latest.ResetsAt
		return &at
	}
	return nil
}

func (w *limitsPlanWorld) route(x limitPlanFacts, c config.Candidate, own config.Agent, current bool) limitPlanRoute {
	if c.Sessionpipe != nil {
		if provider, _, ok := strings.Cut(c.Sessionpipe.Session, ":"); ok {
			c.Provider = provider
		}
	}
	r := limitPlanRoute{RunsIn: limitsPlaceOf(c.Agent), Provider: c.Provider, ProviderName: studioProviderName(c.Provider), Model: clip(c.Model(), dockMaxText), ModelName: limitsModelName(clip(c.Model(), dockMaxText)), Effort: dockEffort(c.Agent)}
	r.EffortText = r.Effort
	if r.Effort == "" && c.Process == nil && c.Sessionpipe == nil {
		r.EffortText = "its default effort"
	}
	card := ""
	r.AccountLabel, r.AccountBy, card = w.account(x, c.Agent, current)
	if w.opts.identifiers && card != "" && w.catalog != nil {
		r.AccountHandle = w.catalog.Handle(card)
	}
	r.Permission, r.PermissionText = limitsPermission(c.Agent, own, current)
	r.Limits = w.limits(x, c, card, current)
	return r
}

func (w *limitsPlanWorld) account(x limitPlanFacts, a config.Agent, current bool) (label, basis, card string) {
	if a.Account != "" {
		checked := accounts.CheckRoute(w.catalog, a)
		if checked.Label != "" {
			return studioAccountLabel(clip(checked.Label, 120), a.Provider), "stated", a.Account
		}
		return "a saved account whose name cannot be read", "stated", ""
	}
	same := x.here.BB != nil && a.BB != nil && a.BB.Thread != "" && a.BB.Thread == x.here.BB.Thread
	if observedProvider(a) && (current || same) {
		rec, err := state.LoadRouteAccount(x.cfg.Loop.StateDir)
		if o := observeRouteAccount(a.Provider, rec, err, w.catalog, w.logins, w.opts.now); o.known() {
			return studioAccountLabel(o.Label, a.Provider), "observed", o.Card
		}
	}
	if a.BB != nil {
		return limitsAccountChosenBB, "bb", ""
	}
	switch selection, _ := accounts.RouteSelection(a); selection {
	case "explicit_directory":
		return "a separate sign-in with no saved name", "unnamed", ""
	case "inherited":
		return "the program's own sign-in", "own_sign_in", ""
	}
	return "unknown", "unknown", ""
}

func limitsPermission(a, own config.Agent, current bool) (string, string) {
	switch {
	case config.ObservedOnly(a.Adapter):
		return "", "set in that app"
	case a.BB != nil && a.BB.NewThread:
		mode := a.BB.NewThreadPermission()
		return mode, mode
	case a.BB != nil && !current && own.BB != nil && a.BB.Thread == own.BB.Thread:
		return "", limitsUnchangedByMove
	case a.BB != nil:
		return "", limitsPermissionBBSets
	case a.Claude != nil && a.Claude.PermissionMode != "":
		return a.Claude.PermissionMode, a.Claude.PermissionMode
	case a.Codex != nil && a.Codex.Sandbox != "":
		return a.Codex.Sandbox, a.Codex.Sandbox
	case a.Antigravity != nil && a.Antigravity.Mode != "":
		return a.Antigravity.Mode, a.Antigravity.ModeDescription()
	}
	return "", "the program's own default"
}

func (w *limitsPlanWorld) limits(x limitPlanFacts, c config.Candidate, card string, current bool) []limitPlanLimit {
	out := []limitPlanLimit{}
	var u *probe.Usage
	if e := x.reg.Candidates[c.ID]; e != nil && e.Usage.For(probe.UsageIdentity(c)) {
		u = e.Usage
	}
	if card != "" {
		if q, ok := tickAccountQuota(card); ok && (u == nil || q.At.After(u.At)) {
			u = &q
		}
	}
	reached := ""
	if current {
		if latest, _, err := state.LoadUsageLimits(x.cfg.Loop.StateDir); err == nil && latest != nil && latest.Target == c.ID && latest.ResetsAt.After(w.opts.now) {
			reset, at := latest.ResetsAt, latest.ObservedAt
			row := limitPlanLimit{Reached: true, ResetsAt: &reset, ReadAt: &at, Next: true}
			row.Scope, row.Label = limitsWindowLabel(c.Provider, latest.Window)
			out, reached = append(out, row), row.Label
		}
	}
	if u == nil || u.At.IsZero() {
		return out
	}
	most := -1
	for _, v := range u.Windows {
		if v.ResetsAt != nil && !v.ResetsAt.After(w.opts.now) {
			continue
		}
		window := decide.LimitWindow{Key: v.Key}
		if m := accounts.ClaudeWindowModel(v.Key); m != "" && !accounts.ClaudeModelMatches(m, c.Model()) {
			continue
		}
		at, used := u.At, min(100, max(0, usagePercent(v.Used)))
		row := limitPlanLimit{UsedPercent: &used, ReadAt: &at}
		row.Scope, row.Label = limitsWindowLabel(c.Provider, window)
		if dockSaneReset(w.opts.now, v.ResetsAt) {
			reset := *v.ResetsAt
			row.ResetsAt = &reset
		}
		if row.Label == reached {
			out[0].UsedPercent = row.UsedPercent
			continue
		}
		out = append(out, row)
		if reached == "" && (most < 0 || used > *out[most].UsedPercent) {
			most = len(out) - 1
		}
	}
	if most >= 0 {
		out[most].Next = true
	}
	return out
}

func limitsWindowLabel(provider string, w decide.LimitWindow) (scope, label string) {
	name := observedProviderName(studioCanonicalProvider(provider))
	switch w.Kind() {
	case "five_hour":
		return "account", name + " 5-hour"
	case "weekly":
		return "account", name + " weekly"
	case "weekly_model":
		return "model", dockCapital(strings.ReplaceAll(w.Model(), "_", " ")) + " weekly"
	}
	if model := accounts.ClaudeWindowModel(w.Key); model != "" {
		return "model", model + " week"
	}
	if w.Label != "" {
		return "unknown", w.Label
	}
	if w.Key != "" {
		return "unknown", name + " " + dockWindowName(w.Key)
	}
	return "unknown", name + " usage limit"
}

type limitPlanRow struct {
	candidate config.Candidate
	skipped   string
}

func limitsRows(x limitPlanFacts) []limitPlanRow {
	rows := []limitPlanRow{}
	if x.cfg.Loop.FollowsStandard() {
		skipped := map[string]string{}
		for _, s := range x.cfg.RouteList.Skipped {
			skipped[s.ID] = s.Reason
		}
		if list := limitsStandardRoutes(x.cfg); list != nil && len(skipped) > 0 {
			seen := map[string]bool{}
			for _, rt := range list {
				if c, ok := x.fb.Find(rt.ID); ok {
					rows, seen[rt.ID] = append(rows, limitPlanRow{candidate: c}), true
				} else if why := skipped[rt.ID]; why != "" {
					rows, seen[rt.ID] = append(rows, limitPlanRow{candidate: limitsListedCandidate(x.cfg.Loop, rt), skipped: why}), true
				}
			}
			if x.fb != nil {
				for _, c := range x.fb.Candidates {
					if !seen[c.ID] {
						rows = append(rows, limitPlanRow{candidate: c})
					}
				}
			}
			return rows
		}
	}
	if x.fb != nil {
		for _, c := range x.fb.Candidates {
			rows = append(rows, limitPlanRow{candidate: c})
		}
	}
	for _, s := range x.cfg.RouteList.Skipped {
		if s.Candidate != nil {
			rows = append(rows, limitPlanRow{candidate: *s.Candidate, skipped: s.Reason})
		}
	}
	return rows
}

func limitsStandardRoutes(cfg *config.Config) []config.Route {
	path, err := config.StandardRoutesPath()
	if err != nil {
		return nil
	}
	r, err := config.LoadRoutes(path)
	if err != nil {
		return nil
	}
	if cfg.Loop.RouteProfile != "" {
		picked, _, ok := r.Profile(cfg.Loop.RouteProfile)
		if !ok {
			return nil
		}
		return picked
	}
	return r.Routes
}

func limitsListedCandidate(l config.Loop, rt config.Route) config.Candidate {
	c := config.Candidate{ID: rt.ID, Disabled: rt.Disabled, Agent: config.Agent{Provider: rt.Provider, Group: rt.Group, Account: rt.Account, Billing: rt.Billing}}
	switch {
	case rt.Enter == config.EnterNewConversation:
		c.Adapter, c.BB = "bb", &config.BB{NewThread: true, Model: rt.Model, Reasoning: rt.Effort, PermissionMode: rt.PermissionMode}
	case rt.Enter == config.EnterSameConversation:
		thread := ""
		if l.BB != nil && rt.Provider == l.Provider {
			thread = l.BB.Thread
		}
		c.Adapter, c.BB = "bb", &config.BB{Thread: thread, Model: rt.Model, Reasoning: rt.Effort}
	case rt.Provider == "codex":
		c.Adapter, c.Codex = "codex", &config.Codex{Model: rt.Model, Env: limitsAccountEnv("CODEX_HOME", rt.AccountDir)}
	default:
		c.Adapter, c.Claude = "claude", &config.Claude{Model: rt.Model, Effort: rt.Effort, Env: limitsAccountEnv("CLAUDE_CONFIG_DIR", rt.AccountDir)}
	}
	return c
}

func limitsAccountEnv(name, dir string) map[string]string {
	if dir == "" {
		return nil
	}
	return map[string]string{name: dir}
}

func limitsKind(a, own config.Agent) string {
	switch {
	case a.BB != nil && a.BB.NewThread:
		return limitsKindNew
	case a.BB != nil && (a.BB.Thread == "" || own.BB != nil && a.BB.Thread == own.BB.Thread):
		return limitsKindSame
	case a.BB != nil:
		return limitsKindOther
	case a.Adapter == "process":
		return limitsKindCommand
	}
	return limitsKindHeadless
}

func (w *limitsPlanWorld) steps(x limitPlanFacts) ([]limitPlanStep, []limitPlanSkipped) {
	out, skipped := []limitPlanStep{}, []limitPlanSkipped{}
	own, before := x.here, x.here
	for _, row := range limitsRows(x) {
		c := row.candidate
		s := limitPlanStep{Rank: len(out) + 1, Kind: limitsKind(c.Agent, own), limitPlanRoute: w.route(x, c, own, c.ID == x.target)}
		if w.opts.identifiers {
			s.RouteID = c.ID
		}
		if s.Kind == limitsKindHeadless && c.Lanes == config.LanesNewProvider {
			s.Lanes = providerLaneReview(x.cfg.Loop, c, s.AccountLabel)
		} else {
			s.Lanes = limitsStepLanes(x.cfg.Loop, c, s.Kind, x.cur.Provider, x.cfg.Loop.Limits.MaxChildSuccessors, x.st.ChildSuccessorsCreated)
		}
		s.Check = w.check(x, c, row.skipped)
		s.blocked = x.outlook.Skipped[c.ID].Reason
		s.Reason = w.readiness(x, row, s)
		if row.skipped != "" || slices.Contains(limitsSkippedCodes, s.Reason.Code) {
			skipped = append(skipped, limitPlanSkipped{limitPlanRoute: s.limitPlanRoute, RouteID: s.RouteID, Code: s.Reason.Code, Text: s.Reason.Text})
			continue
		}
		s.Ready = slices.Contains([]string{limitsReasonReady, limitsReasonMetered}, s.Reason.Code)
		s.Next = x.next.Kind == decide.AtLimitNext && x.next.Route.ID == c.ID
		s.After = limitsAfter(before, c.Agent)
		if s.Kind == limitsKindSame {
			s.Note = "The same conversation stays on the same account, so this helps only when the limit is one model's and not the whole account's."
		} else if s.Kind == limitsKindHeadless {
			s.Note = "It works in a session of its own, starting from a brief. It does not carry on the same conversation."
		}
		before = c.Agent
		out = append(out, s)
	}
	return out, skipped
}

func limitsAfter(before, a config.Agent) string {
	switch {
	case studioCanonicalProvider(before.Provider) != studioCanonicalProvider(a.Provider):
		return "provider"
	case before.BB != nil && a.BB != nil && before.BB.Thread != "" && before.BB.Thread == a.BB.Thread:
		return "model"
	case before.Account != "" && before.Account == a.Account:
		return "model"
	case before.BB != nil && a.BB != nil && before.Account == "" && a.Account == "":
		return "model"
	case before.BB == nil && a.BB == nil && before.Account == "" && a.Account == "" && limitsSameSignIn(before, a):
		return "model"
	}
	return "account"
}

func limitsSameSignIn(a, b config.Agent) bool {
	sa, da := accounts.RouteSelection(a)
	sb, db := accounts.RouteSelection(b)
	return sa == sb && da == db
}

func (w *limitsPlanWorld) check(x limitPlanFacts, c config.Candidate, skipped string) limitPlanCheck {
	out := limitPlanCheck{Result: "never", Text: "Never checked."}
	now := w.opts.now
	e := x.reg.Candidates[c.ID]
	if e != nil && e.Last != nil {
		at := e.Last.At
		out.At = &at
		if e.Last.OK {
			out.Result, out.Text = "passed", "Passed "+dockAgo(now, at)+"."
		} else {
			out.Result, out.Problem = "failed", limitsProblem(e.Last.ErrorClass)
			out.Text = "Failed " + dockAgo(now, at) + ": " + out.Problem + "."
		}
	}
	if x.fb == nil || skipped != "" || c.Disabled || x.fb.Probe.Disabled || c.ID == x.target || !clientControlsOf(x.ctl).running() {
		return out
	}
	if !x.outlook.Checked[c.ID] {
		return out
	}
	due := now
	if e != nil {
		if e.Last != nil && e.Last.OK {
			due = e.Last.At.Add(x.fb.Probe.Every.Duration)
		}
		if next := e.LastSched.Add(x.fb.Probe.Every.Duration); !e.LastSched.IsZero() && next.After(due) {
			due = next
		}
		if today := now.UTC().Format(time.DateOnly); e.ProbeDay == today && e.ProbesToday >= x.fb.Probe.DailyCap {
			if tomorrow := now.UTC().Truncate(24 * time.Hour).Add(24 * time.Hour); tomorrow.After(due) {
				due = tomorrow
			}
		}
	}
	if due.Before(now) {
		due = now
	}
	out.NextAt = &due
	return out
}

func (c *clientControls) running() bool {
	return c != nil && c.Enabled && !c.Paused && !c.Stop && !c.AwaitingUser && !c.Completed
}

func limitsProblem(class string) string {
	switch class {
	case "rate_limit":
		return "it was at its own usage limit"
	case "auth":
		return "sign-in failed"
	case "network":
		return "it could not be reached"
	case "overloaded":
		return "the provider was overloaded"
	case "restricted", "refused":
		return "the provider refused it"
	}
	return "the check did not pass"
}

func (w *limitsPlanWorld) readiness(x limitPlanFacts, row limitPlanRow, s limitPlanStep) limitPlanLine {
	c, now := row.candidate, w.opts.now
	switch {
	case c.Disabled || row.skipped == config.RouteSkipOff:
		return limitPlanLine{limitsReasonOff, "Switched off by a person."}
	case row.skipped == config.RouteSkipSameGroup:
		return limitPlanLine{limitsGapSameLimit, "It is marked as sharing a usage limit with what this coordinator runs first, so it cannot help."}
	case row.skipped == config.RouteSkipOwnModel, row.skipped == config.RouteSkipOwnAgent:
		return limitPlanLine{limitsReasonCurrent, "This coordinator already runs it."}
	case row.skipped == config.RouteSkipNewConversation:
		return limitPlanLine{limitsGapNotAllowed, "It starts a new conversation, and this coordinator is not allowed to start one."}
	case strings.HasPrefix(row.skipped, "metered"):
		text, _ := limitsPayPerUse(row.skipped)
		return limitPlanLine{limitsGapPayPerUse, text}
	case strings.HasPrefix(row.skipped, config.BillingMismatch):
		return limitPlanLine{limitsGapNotUsable, "What the step says about how its account is paid does not match that account."}
	case row.skipped != "":
		return limitPlanLine{limitsGapNotUsable, "This coordinator cannot use it: " + row.skipped + "."}
	case c.ID == x.target:
		return limitPlanLine{limitsReasonCurrent, "This is what it runs now."}
	case x.cur.Group != "" && c.Group == x.cur.Group:
		return limitPlanLine{limitsGapSameLimit, "It is marked as sharing a usage limit with what it runs now, so it cannot help."}
	}
	if why := w.accountHeld(c.Agent); why != "" {
		return limitPlanLine{limitsGapAccountHeld, why}
	}
	skip, skips := x.outlook.Skipped[c.ID]
	if skips && (skip.Block == supervise.RouteBlockUnapproved || skip.Block == supervise.RouteBlockMetered) {
		text, _ := limitsPayPerUse(skip.Reason)
		return limitPlanLine{limitsGapPayPerUse, text}
	}
	ttl := x.fb.Probe.TTL.Duration
	if !x.reg.Available(c, now, ttl) {
		switch s.Check.Result {
		case "never":
			return limitPlanLine{limitsGapNeverChecked, "It has never been checked, and only a step that passed a check is used."}
		case "failed":
			return limitPlanLine{limitsGapCheckFailed, "Its last check failed " + dockAgo(now, *s.Check.At) + ": " + s.Check.Problem + "."}
		}
		return limitPlanLine{limitsGapCheckOld, "Its last check passed " + dockAgo(now, *s.Check.At) + ", and a check counts for " + dockDuration(ttl) + "."}
	}
	switch {
	case skips && skip.Block == supervise.RouteBlockBrief:
		return limitPlanLine{limitsReasonRejected, "It did not take over when it was last tried, so it is left out for now."}
	case skips && skip.Block == supervise.RouteBlockResting:
		return limitPlanLine{limitsReasonSpacing, "It reached a limit a short time ago, so it is left out until it can be tried again."}
	case skips && skip.Block == supervise.RouteBlockNewThread && x.st.NewThreadIntent != nil:
		return limitPlanLine{limitsGapUnconfirmed, "An earlier new conversation has not been confirmed."}
	case skips && skip.Block == supervise.RouteBlockNewThread && skip.Reason == string(decide.NewThreadTooSoon):
		last := x.st.LastNewThreadAt
		return limitPlanLine{limitsReasonSpacing, "The last new conversation was started " + dockAgo(now, last) + "; the next can start in " + dockSpan(config.MinNewThreadInterval-now.Sub(last)) + "."}
	case skips && skip.Block == supervise.RouteBlockNewThread:
		return limitPlanLine{limitsGapCapSpent, "This coordinator has used all its new conversations."}
	case x.next.Kind != decide.AtLimitNext && s.Check.At == nil:
		return limitPlanLine{limitsReasonPassed, "Paid by use, so it is not checked on a schedule. Nothing moves to it now."}
	case x.next.Kind != decide.AtLimitNext:
		return limitPlanLine{limitsReasonPassed, "Its last check passed " + dockAgo(now, *s.Check.At) + ", but nothing moves to it now."}
	case x.st.ExactCut[c.ID] > 0 && x.next.Route.ID != c.ID:
		return limitPlanLine{limitsReasonReady, "Ready, but its last check was cut short, so a step whose check was not is tried first."}
	case !x.reg.Healthy(c.ID, now, ttl):
		return limitPlanLine{limitsReasonMetered, "Ready. It is paid by use, so it is not checked on a schedule."}
	}
	return limitPlanLine{limitsReasonReady, "Ready; checked " + dockAgo(now, *s.Check.At) + "."}
}

func lanesMoveOff(l config.Loop, c config.Candidate) string {
	switch {
	case !slices.Contains(l.Errors.FailoverOn, string(decide.ErrRateLimit)):
		return "moving at a usage limit is off for this coordinator"
	case l.BB == nil || l.BB.Model == "":
		return "which model this coordinator runs first is not recorded"
	case l.Provider == "" || c.Provider != l.Provider:
		return "this coordinator's provider is not recorded or is another one"
	}
	return ""
}

func limitsStepLanes(l config.Loop, c config.Candidate, kind, now string, life, used int) limitPlanStepLanes {
	off := ""
	if kind == limitsKindSame && c.BB.MovesLanes() {
		off = lanesMoveOff(l, c)
	}
	switch {
	case kind == limitsKindHeadless && !c.Disabled && c.Lanes == config.LanesSame:
		return limitPlanStepLanes{What: "stay", Text: nativeStepReview(l.Errors.FailoverOn)}
	case off != "":
		return limitPlanStepLanes{What: "stay", Text: "Lanes stay where they are. This step is set to move them too, but " + off + "."}
	case kind == limitsKindSame && c.BB.MovesLanes():
		then := " Once that limit has passed, it goes back to the model and effort it had."
		if !c.BB.LanesComeBack() {
			then = " It stays on this model after the limit has passed."
		}
		return limitPlanStepLanes{What: "stay", Text: "Lanes stay in their own conversations. One that stops at a limit on a model above this step changes to this model, keeps its permission and is told to continue." + then}
	case kind == limitsKindSame:
		return limitPlanStepLanes{What: "stay", Text: "Lanes stay where they are, each on its own model and permission."}
	case kind != limitsKindNew:
		return limitPlanStepLanes{What: "stay", Text: "Lanes are not moved; one that reaches a limit holds for a person."}
	case !c.BB.ChildrenFollow():
		return limitPlanStepLanes{What: "stay", Text: "Lanes stay with the earlier conversation."}
	case c.Provider == now || !c.BB.ReplacesChildren():
		return limitPlanStepLanes{What: "follow", Follow: true, Text: "Lanes are moved under the new conversation and keep their own model and permission."}
	}
	model, effort := c.BB.SuccessorModel()
	permission := c.BB.SuccessorPermission()
	atOnce := config.ChildSuccessorsPerRun
	r := limitPlanStepLanes{What: "replaced", Model: clip(model, dockMaxText), Effort: clip(effort, 40), Permission: permission, AtOnce: &atOnce, OverLife: &life, Used: &used,
		Follow: true, OwnModel: c.BB.ChildModel != ""}
	r.Text = fmt.Sprintf("Lanes stopped by the limit continue in new lanes on %s, with this permission at most: %s, and never more than the lane had. Up to %d for each move, and %d over the loop's life (%d used).",
		limitsWords(studioProviderName(c.Provider), firstNonEmptyText(limitsModelName(r.Model), r.Model), r.Effort), limitsPermissionSaid[permission], atOnce, life, used)
	return r
}

func limitsWords(parts ...string) string { return strings.Join(nonEmptyStrings(parts...), " ") }

func limitsTriggers(x limitPlanFacts) limitPlanTriggers {
	out := limitPlanTriggers{Moves: []limitPlanLine{}, Stays: []limitPlanLine{}}
	if config.ObservedOnly(x.cfg.Loop.Adapter) {
		out.Stays = append(out.Stays, limitPlanLine{limitsGapWatched, limitsWatchedText})
		return out
	}
	e := x.cfg.Loop.Errors
	moves := slices.Contains(e.FailoverOn, string(decide.ErrRateLimit))
	if moves {
		out.Moves = append(out.Moves, limitPlanLine{"usage_limit", "The provider reports that a usage limit is reached."})
	} else {
		out.Stays = append(out.Stays, limitPlanLine{limitsGapMovingOff, "A usage limit: moving on is switched off, so it waits for the reset."})
	}
	switch x.next.Early {
	case decide.AtLimitEarlySwitchAt:
		out.Moves = append(out.Moves, limitPlanLine{"early_use", "Before the limit, once a fresh reading shows " + strconv.Itoa(x.next.EarlyAt) + "% used."})
	case decide.AtLimitEarlyReserve:
		out.Moves = append(out.Moves, limitPlanLine{"early_reserve", "Before the limit, once a fresh reading shows " + strconv.Itoa(x.next.EarlyAt) + "% used, to keep the share you reserved for yourself."})
	}
	for _, class := range e.FailoverOn {
		if class != string(decide.ErrRateLimit) {
			out.Moves = append(out.Moves, limitPlanLine{"error_" + class, "Not a limit, but also set to move it: " + dockHandoffClasses([]string{class}) + "."})
		}
	}
	if moves && e.WaitIfResetWithin.Duration > 0 {
		out.Stays = append(out.Stays, limitPlanLine{"reset_soon", "A limit that resets within " + dockDuration(e.WaitIfResetWithin.Duration) + ": it waits for that reset."})
	}
	place := limitsPlaceOf(x.cur.Agent).said
	switch can := limitsAbilitiesOf(x.cur.Agent); {
	case can.SeesLimit == limitsAbilityNo:
		out.Stays = append(out.Stays, limitPlanLine{limitsGapNotSeen, place + " does not tell Looptender that a limit was reached, so it cannot move for one."})
	case can.SaysReset == limitsAbilityNo:
		out.Stays = append(out.Stays, limitPlanLine{"reset_unknown", place + " does not say when a limit resets. With no step ready it is asked to go on again. Then it tries again later if a step is only at a limit itself, and otherwise holds for a person."})
	default:
		out.Stays = append(out.Stays, limitPlanLine{"reset_unknown", "A limit that comes with no reset time, when no step is ready: it is asked to go on again. Then it tries again later if a step is only at a limit itself, and otherwise holds for a person."})
	}
	if x.cur.BB != nil {
		out.Stays = append(out.Stays, limitPlanLine{"provider_retry", "A turn that BB or the provider is still retrying: it waits for that retry when no reset time is known or a message is queued. When the reset time is known, it does not wait for the retry. A retry BB queued for later, with nothing else queued, is cancelled just before the move."})
	}
	if x.next.Router {
		out.Stays = append(out.Stays, limitPlanLine{"subscription_switching", limitsSwitchingText})
	}
	return limitPlanTriggers{Moves: out.Moves, Stays: append(out.Stays,
		limitPlanLine{"refusal", "A refusal, a policy block or an account restriction: that is not a limit, and it never moves anything."},
		limitPlanLine{"unknown_error", "An error Looptender cannot classify: it never moves anything by itself. When trying again does not help, the loop asks a person, who may say that this one error was a limit."})}
}

func limitsReturn(x limitPlanFacts) *limitPlanReturn {
	if config.ObservedOnly(x.cfg.Loop.Adapter) {
		return nil
	}
	away := x.target != state.Primary
	out := &limitPlanReturn{By: "person"}
	if away && x.st.PrimaryResetsAt.After(time.Time{}) {
		at := x.st.PrimaryResetsAt
		out.After = &at
	}
	if x.cfg.Loop.SwitchBack.Enabled {
		out.By = "automatic"
		out.Text = "It goes back to what it ran first by itself, at the end of a turn, once that limit has reset and a check passes. When that is another conversation, it may first wait until no lane is working."
	} else {
		out.Text = "It stays where it moved until a person moves it back."
	}
	return out
}

func limitsCaps(x limitPlanFacts, steps []limitPlanStep) *limitPlanCaps {
	if !slices.ContainsFunc(steps, func(s limitPlanStep) bool { return s.Kind == limitsKindNew }) {
		return nil
	}
	out := &limitPlanCaps{NewConversations: limitPlanCount{x.st.NewThreadsCreated, x.cfg.Loop.Limits.MaxNewThreads}, SpacingMinutes: int(config.MinNewThreadInterval / time.Minute)}
	if !x.st.LastNewThreadAt.IsZero() {
		at := x.st.LastNewThreadAt
		out.LastAt = &at
	}
	out.Text = fmt.Sprintf("%d of %d new conversations used over the loop's life, started at least %s apart.", out.NewConversations.Used, out.NewConversations.Max, dockDuration(config.MinNewThreadInterval))
	return out
}

func limitsLaneWork(n *int) *limitPlanLaneWork {
	if n == nil {
		return &limitPlanLaneWork{Text: "How many lanes are working is unknown."}
	}
	return &limitPlanLaneWork{Working: n, Text: dockPlural(*n, "lane was", "lanes were") + " working at the last check."}
}

func (w *limitsPlanWorld) history(x limitPlanFacts) (string, []limitPlanEvent) {
	out := []limitPlanEvent{}
	names := map[string]string{}
	add := func(c config.Candidate) {
		names[limitsTargetKey(c.ID)] = limitsWords(studioProviderName(c.Provider), firstNonEmptyText(limitsModelName(c.Model()), clip(c.Model(), dockMaxText)), dockEffort(c.Agent))
	}
	add(x.cfg.Loop.PrimaryCandidate())
	if x.fb != nil {
		for _, c := range x.fb.Candidates {
			add(c)
		}
	}
	name := func(key string) string {
		if n := names[key]; n != "" {
			return n
		}
		return "a step no longer in its fallbacks"
	}
	tl := readTimeline(x.cfg.Loop.StateDir, w.opts.now, w.opts.staleAfter, limitsPlanMoves, timelineFilter{Kinds: []string{"handoff", "switch_back", "return", "timing_move", "retarget"}})
	for _, s := range tl.Sources {
		if s.Availability == "unavailable" {
			return "unknown", out
		}
	}
	for i := len(tl.Events) - 1; i >= 0; i-- {
		r := tl.Events[i].Incident
		if r == nil {
			continue
		}
		m := limitPlanEvent{At: tl.Events[i].At, Kind: "move", From: name(r.TargetKey), To: name(r.TargetKeyAfter)}
		if r.Returned != nil && r.TargetKeyAfter == r.TargetKey {
			m.From = name(r.Returned.FromKey)
		}
		m.Text = "From " + m.From + " to " + m.To + ", because " + limitsMoveWhy(*r) + "."
		out = append(out, m)
	}
	waits := readTimeline(x.cfg.Loop.StateDir, w.opts.now, w.opts.staleAfter, 1, timelineFilter{Kinds: []string{"limit_wait"}})
	if n := len(waits.Events); n > 0 && waits.Events[n-1].Incident != nil {
		wait := limitPlanEvent{At: waits.Events[n-1].At, Kind: "wait", Text: "Waited for a limit to reset, because " + limitsWaitWhy(waits.Events[n-1].Incident.Cause) + "."}
		if r := x.st.LimitWaitReport; r != nil && !r.DetectedAt.After(wait.At) && r.ResetsAt.After(wait.At) {
			at := r.ResetsAt
			wait.ResetsAt = &at
		}
		out = append(out, wait)
		slices.SortStableFunc(out, func(a, b limitPlanEvent) int { return b.At.Compare(a.At) })
	}
	return "known", out
}

var limitsPassedOverWhy = map[string]string{
	limitsGapNeverChecked: "never checked",
	limitsGapCheckFailed:  "its last check failed",
	limitsGapCheckOld:     "its last check is too old",
	limitsGapAccountHeld:  "its account is on hold",
	limitsGapCapSpent:     "no new conversations are left",
	limitsReasonSpacing:   "too soon after the last new conversation",
	limitsGapPayPerUse:    "paid by use, and held back",
	limitsReasonRejected:  "it did not take over last time",
}

func limitsPassedOver(steps []limitPlanStep, next int) string {
	var out []string
	for _, s := range steps {
		switch {
		case s.Rank >= next:
		case s.Ready:
			out = append(out, fmt.Sprintf("step %d is tried later (its last check was cut short)", s.Rank))
		default:
			out = append(out, fmt.Sprintf("step %d is skipped (%s)", s.Rank, firstNonEmptyText(limitsPassedOverWhy[s.Reason.Code], "not ready")))
		}
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, ", ") + ", and "
}

func limitsLimitOwner(r limitPlanRoute) string {
	if studioCanonicalProvider(r.Provider) == "claude-code" {
		return observedProviderName("claude-code")
	}
	return firstNonEmptyText(r.ProviderName, "usage")
}
