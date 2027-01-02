package incident

import (
	"crypto/sha256"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
)

var questionIDPattern = regexp.MustCompile(`^q_[0-9a-f]{32}$`)

type Record struct {
	Kind                 string         `json:"kind"`
	Runtime              *RuntimeEvent  `json:"runtime,omitempty"`
	LimitWaitReport      string         `json:"limitWaitReport"`
	NewThread            bool           `json:"newThread,omitempty"`
	RouteListChanged     bool           `json:"routeListChanged,omitempty"`
	RouteChange          *RouteChange   `json:"routeChange,omitempty"`
	TurnRetry            string         `json:"turnRetry"`
	Refusal              string         `json:"refusal,omitempty"`
	ModelFallback        bool           `json:"modelFallback,omitempty"`
	Lanes                LaneWork       `json:"lanes"`
	Returned             *Return        `json:"returned,omitempty"`
	Tier                 string         `json:"tier"`
	Collapsed            *Collapsed     `json:"collapsed"`
	TargetKeyAfter       string         `json:"targetKeyAfter"`
	Probes               Probes         `json:"probes"`
	ControlChange        *ControlChange `json:"controlChange"`
	Decisions            Decisions      `json:"decisions"`
	CountersAvailable    bool           `json:"countersAvailable"`
	Cause                string         `json:"cause"`
	Sequence             uint64         `json:"sequence"`
	CheckStartedAt       time.Time      `json:"checkStartedAt"`
	Build                string         `json:"build"`
	Adapter              string         `json:"adapter"`
	TargetKey            string         `json:"targetKey"`
	Observation          Observation    `json:"observation"`
	ControlBefore        *Controls      `json:"controlBefore"`
	ControlAfter         *Controls      `json:"controlAfter"`
	Action               string         `json:"action"`
	Outcome              string         `json:"outcome"`
	DryRun               bool           `json:"dryRun"`
	Nudges               int            `json:"nudges"`
	Reprompts            int            `json:"reprompts"`
	LastActiveRecoveryAt *time.Time     `json:"lastActiveRecoveryAt"`
	ContextBytes         int            `json:"contextBytes,omitempty"`
}

type RuntimeEvent struct {
	Reason string `json:"reason"`
	Signal string `json:"signal"`
}

type ControlChange struct {
	Operation          string    `json:"operation"`
	SaveObservedAt     time.Time `json:"saveObservedAt"`
	OwnerPresentBefore bool      `json:"ownerPresentBefore"`
	OwnerPresentAfter  bool      `json:"ownerPresentAfter"`
	OwnershipChanged   bool      `json:"ownershipChanged"`
	Caller             string    `json:"caller"`
	NewEpisode         bool      `json:"newEpisode"`
	QuestionID         string    `json:"questionId,omitempty"`
}

type RouteChange struct {
	Operation string `json:"operation"`
	TargetKey string `json:"targetKey"`
	Caller    string `json:"caller"`
}

const (
	TierKey       = "key"
	TierCondition = "condition"
	TierActivity  = "activity"
	TierRoutine   = "routine"
)

const (
	ReturnRemoved         = "removed"
	ReturnDisabled        = "disabled"
	ReturnNoCreatedThread = "no_created_thread"
)

type Return struct {
	FromKey string `json:"fromKey"`
	Reason  string `json:"reason"`
}

type LaneWork struct {
	Retried  int `json:"retried"`
	GivenUp  int `json:"givenUp"`
	Deferred int `json:"deferred"`
}

type Collapsed struct {
	Count           uint64    `json:"count"`
	FirstAt         time.Time `json:"firstAt"`
	LastAt          time.Time `json:"lastAt"`
	PassedProbes    int       `json:"passedProbes"`
	FailedProbes    int       `json:"failedProbes"`
	ProbeTargetKeys []string  `json:"probeTargetKeys"`
}

func foldedProbeTargets(keys []string, results []ProbeResult) []string {
	out := append([]string{}, keys...)
	for _, p := range results {
		if len(out) >= MaxProbes {
			break
		}
		seen := !keyPattern.MatchString(p.TargetKey)
		for _, k := range out {
			seen = seen || k == p.TargetKey
		}
		if !seen {
			out = append(out, p.TargetKey)
		}
	}
	return out
}

func sameControls(a, b *Controls) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func targetMoved(r Record) bool {
	return r.TargetKeyAfter != "unavailable" && r.TargetKeyAfter != r.TargetKey
}

func attempted(r Record) bool {
	if r.Action == "handoff" || r.Action == "switch_back" {
		return true
	}
	for _, p := range r.Probes.Results {
		if p.Tier != "scheduled" {
			return true
		}
	}
	for _, e := range r.Decisions.Evaluations {
		if e.Stage == "handoff_failed" || e.Stage == "switch_back_failed" {
			return true
		}
	}
	return false
}

func repeatable(r Record) bool {
	if r.Kind != "tick" || !sameControls(r.ControlBefore, r.ControlAfter) || targetMoved(r) || r.Returned != nil {
		return false
	}
	dry := r.DryRun || r.Outcome == "dry_run"
	if dry {
		return true
	}
	return r.Action == "none" && !attempted(r) && r.LimitWaitReport == "none" && r.Lanes == (LaneWork{}) && !r.NewThread && !r.RouteListChanged && r.Refusal == "" && !r.ModelFallback && r.Cause != TimingRepair
}

func returned(r Record) bool {
	return r.Kind == "tick" && r.Returned != nil
}

func limitWaitCause(cause string) bool {
	return cause == "limit_wait" || cause == "limit_no_fallback" || cause == "limit_failover_disabled" || cause == "limit_refusal_unrecovered"
}

func failedProbes(r Record) int {
	n := 0
	for _, p := range r.Probes.Results {
		if !p.OK {
			n++
		}
	}
	return n
}

func tierOf(r Record) string {
	switch r.Kind {
	case "retarget", "route_change":
		return TierKey
	case "probe":
		if failedProbes(r) > 0 {
			return TierCondition
		}
		return TierActivity
	case "control":
		c := r.ControlChange
		if !sameControls(r.ControlBefore, r.ControlAfter) || (c != nil && (c.OwnershipChanged || c.Operation == "daemon_takeover" || c.Operation == "transfer_begin" || c.Operation == "transfer_finish" || c.Operation == "supersede" ||
			c.Operation == "bb_plugin_form_transfer_begin" || c.Operation == "bb_plugin_form_transfer_finish" || c.Operation == "bb_plugin_transfer_begin" || c.Operation == "bb_plugin_transfer_finish" ||
			c.Operation == "session_reset_by_thread" || c.Operation == "session_reset_by_terminal" || c.Operation == "succession_override")) {
			return TierKey
		}
		return TierActivity
	case "tick":
		if returned(r) {
			return TierKey
		}
		dry := r.DryRun || r.Outcome == "dry_run"
		if dry {
			return TierRoutine
		}
		if !sameControls(r.ControlBefore, r.ControlAfter) || targetMoved(r) || r.Action == "await_user" {
			return TierKey
		}
		if (r.Action == "handoff" || r.Action == "switch_back") && r.TargetKeyAfter == "unavailable" && r.Outcome == "succeeded" {
			return TierKey
		}
		if attempted(r) || failedProbes(r) > 0 || limitWaitCause(r.Cause) || r.LimitWaitReport != "none" || r.Lanes != (LaneWork{}) || r.Cause == TimingRepair {
			return TierCondition
		}
		if repeatable(r) && r.Outcome != "failed" {
			return TierRoutine
		}
	}
	return TierActivity
}

func sameBase(a, b Record) bool {
	if !repeatable(a) || !repeatable(b) {
		return false
	}
	for _, r := range []*Record{&a, &b} {
		r.Sequence, r.CheckStartedAt, r.Collapsed, r.LastActiveRecoveryAt, r.Tier = 0, time.Time{}, nil, nil, ""
		r.Decisions, r.Probes = Decisions{}, Probes{}
	}
	return reflect.DeepEqual(a, b)
}

type probeStatus map[string]string

func (s probeStatus) apply(r Record) {
	for _, p := range r.Probes.Results {
		if p.OK {
			s[p.TargetKey] = ""
		} else {
			s[p.TargetKey] = p.ErrorClass
		}
	}
}

func (s probeStatus) repeats(r Record) bool {
	for _, p := range r.Probes.Results {
		class, known := s[p.TargetKey]
		if !known || (p.OK && class != "") || (!p.OK && class != p.ErrorClass) {
			return false
		}
	}
	return true
}

func foldsLatest(records []Record, next Record) bool {
	n := len(records)
	if n < 2 || !sameBase(records[n-1], next) {
		return false
	}
	start := n - 1
	for start > 0 && sameBase(records[start-1], next) {
		start--
	}
	if start == n-1 {
		return false
	}
	status := probeStatus{}
	for _, r := range records[start : n-1] {
		status.apply(r)
	}
	if !status.repeats(records[n-1]) {
		return false
	}
	status.apply(records[n-1])
	return status.repeats(next)
}

const MaxProbes = 8

type Probes struct {
	Availability string        `json:"availability"`
	Results      []ProbeResult `json:"results"`
	Dropped      int           `json:"dropped"`
}

type ProbeResult struct {
	TargetKey  string `json:"targetKey"`
	Tier       string `json:"tier"`
	OK         bool   `json:"ok"`
	ErrorClass string `json:"errorClass"`
}

func (p *Probes) Add(alias, tier string, ok bool, errorClass string) {
	if ok {
		errorClass = "none"
	}
	p.Availability = "captured"
	p.Results = append(p.Results, ProbeResult{TargetKey: TargetKey(alias), Tier: tier, OK: ok, ErrorClass: errorClass})
	*p = cleanProbes(*p)
}

func cleanProbes(p Probes) Probes {
	if p.Availability != "captured" {
		return Probes{Availability: "unavailable", Results: []ProbeResult{}}
	}
	p.Dropped = max(0, p.Dropped)
	if n := len(p.Results) - MaxProbes; n > 0 {
		p.Dropped += n
		p.Results = p.Results[n:]
	}
	results := make([]ProbeResult, len(p.Results))
	copy(results, p.Results)
	p.Results = results
	for i := range p.Results {
		r := &p.Results[i]
		if !keyPattern.MatchString(r.TargetKey) {
			r.TargetKey = "unavailable"
		}
		r.Tier = oneOf(r.Tier, "unavailable", "scheduled", "exact", "manual")
		r.ErrorClass = oneOf(r.ErrorClass, "unavailable", "none", "rate_limit", "auth", "restricted", "refused", "overloaded", "network", "unknown")
	}
	return p
}

type Controls struct {
	Enabled      bool `json:"enabled"`
	Paused       bool `json:"paused"`
	Stop         bool `json:"stop"`
	AwaitingUser bool `json:"awaitingUser"`
	Completed    bool `json:"completed"`
}

func Gate(c decide.Control) *Controls {
	return &Controls{c.Enabled, c.Paused, c.Stop, c.AwaitingUser, c.Completed}
}

type Observation struct {
	Source             string `json:"source"`
	Category           string `json:"category"`
	HTTPStatus         *int   `json:"httpStatus"`
	ExitCode           *int   `json:"exitCode"`
	Availability       string `json:"availability"`
	State              string `json:"state"`
	ErrorClass         string `json:"errorClass"`
	Retry              string `json:"retry"`
	SourceTime         string `json:"sourceTime"`
	ProviderCode       string `json:"providerCode"`
	Queued             int    `json:"queued"`
	Background         int    `json:"background"`
	AwaitingInput      bool   `json:"awaitingInput"`
	ActiveChildren     int    `json:"activeChildren"`
	AwaitingChildren   int    `json:"awaitingChildren"`
	ChildrenUnverified bool   `json:"childrenUnverified"`
	ErroredChildren    int    `json:"erroredChildren,omitempty"`
	Gone               bool   `json:"gone"`
}

func Observed(o decide.Observation, adapter string, failed bool) Observation {
	if failed {
		return Observation{Availability: "unavailable"}
	}
	d := evidence.Clean(o.Evidence)
	r := Observation{Source: d.Source, Category: d.Category, ProviderCode: d.Code, HTTPStatus: d.HTTPStatus, ExitCode: d.ExitCode, Availability: "observed", State: string(o.State), ErrorClass: string(o.ErrorClass),
		Retry: "unavailable", Queued: o.Queued, Background: o.Background, AwaitingInput: o.AwaitingInput,
		ActiveChildren: o.ActiveChildren, AwaitingChildren: len(o.AwaitingChildren), ChildrenUnverified: o.ChildrenUnverified, ErroredChildren: min(len(o.ErroredChildren), 200), Gone: o.Gone}
	if adapter == "bb" && len(o.AwaitingChildren) > 0 {
		r.ErrorClass = "unavailable"
	}
	if adapter == "bb" && len(o.AwaitingChildren) == 0 {
		switch {
		case o.RetryUnverified:
			r.Retry = "unverified"
			r.ErrorClass = "unavailable"
		case o.Retrying:
			r.Retry = "retrying"
		case o.RetryDeclined:
			r.Retry = "declined"
		case o.RetryExpired:
			r.Retry = "expired"
		case o.RetryKnown:
			r.Retry = "not_retrying"
		}
	}
	return r
}

func TargetKey(alias string) string {
	if alias == "" {
		return "unavailable"
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(alias)))
}

func ResolveTargetKey(aliasOrKey string) string {
	if keyPattern.MatchString(aliasOrKey) {
		return aliasOrKey
	}
	return TargetKey(aliasOrKey)
}

var buildPattern = regexp.MustCompile(`^(dev|v?[0-9]+\.[0-9]+\.[0-9]+(?:-dev\.[a-f0-9]{7,40}|-rc\.[0-9]+)?|(?:smoke-)?[a-f0-9]{7,40}(?:-dirty)?)$`)
var keyPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

func oneOf(value, fallback string, allowed ...string) string {
	for _, v := range allowed {
		if value == v {
			return value
		}
	}
	return fallback
}

func clean(r Record) Record {
	r.Kind = oneOf(r.Kind, "unavailable", "tick", "control", "retarget", "probe", "route_change", "daemon_start", "daemon_stop", "check_refused")
	if r.Kind == "daemon_start" || r.Kind == "daemon_stop" || r.Kind == "check_refused" {
		event := RuntimeEvent{Reason: "unavailable", Signal: "unavailable"}
		if r.Runtime != nil {
			event.Reason = oneOf(r.Runtime.Reason, "unavailable", "started", "clean_exit", "cancelled", "signal", "error_exit", "lock_held", "lock_unavailable", "ownership_unverified", "sources_unverified", "safety_guard")
			event.Signal = oneOf(r.Runtime.Signal, "unavailable", "SIGINT", "SIGTERM", "SIGHUP")
		}
		r = Record{Kind: r.Kind, Runtime: &event, Sequence: r.Sequence, CheckStartedAt: r.CheckStartedAt, Build: r.Build, DryRun: r.DryRun, Action: "none", Cause: "other", Outcome: r.Outcome}
	} else {
		r.Runtime = nil
	}
	if r.Kind == "route_change" && r.RouteChange != nil {
		c := *r.RouteChange
		c.Operation = oneOf(c.Operation, "unavailable", "move", "remove", "off", "on", "add", "handoff_on", "handoff_off", "follow_standard", "own")
		c.Caller = oneOf(c.Caller, "unavailable", "owner_thread", "terminal")
		if !keyPattern.MatchString(c.TargetKey) {
			c.TargetKey = "unavailable"
		}
		r = Record{Kind: r.Kind, Sequence: r.Sequence, CheckStartedAt: r.CheckStartedAt, Build: r.Build, RouteChange: &c,
			Action: "none", Cause: "other", Outcome: "list_saved"}
	} else {
		r.RouteChange = nil
	}
	if r.Kind == "retarget" {
		r = Record{Kind: r.Kind, Sequence: r.Sequence, CheckStartedAt: r.CheckStartedAt, Build: r.Build,
			TargetKey: r.TargetKey, TargetKeyAfter: r.TargetKeyAfter, Action: "none", Cause: "other", Outcome: "target_saved"}
	}
	if r.Kind == "probe" {
		r = Record{Kind: r.Kind, Sequence: r.Sequence, CheckStartedAt: r.CheckStartedAt, Build: r.Build,
			Probes: r.Probes, Action: "none", Cause: "other", Outcome: oneOf(r.Outcome, "unavailable", "probes_saved")}
	}
	if r.Kind == "control" {
		r = Record{Kind: r.Kind, Sequence: r.Sequence, CheckStartedAt: r.CheckStartedAt, Build: r.Build,
			ControlBefore: r.ControlBefore, ControlAfter: r.ControlAfter, ControlChange: r.ControlChange,
			Action: "none", Cause: "other", Outcome: "control_saved"}
		if r.ControlChange != nil {
			c := *r.ControlChange
			c.Operation = oneOf(c.Operation, "unavailable", "enable", "disable", "pause", "resume", "stop", "complete", "await-user", "start", "daemon_takeover", "transfer_begin", "transfer_finish", "supersede",
				"panel_pause", "panel_stop", "panel_resume",
				"telegram_pause", "telegram_stop", "telegram_resume",
				"studio_remote_pause", "studio_remote_stop", "studio_remote_resume",
				"bb_plugin_form_transfer_begin", "bb_plugin_form_transfer_finish", "bb_plugin_transfer_begin", "bb_plugin_transfer_finish",
				"question_raised", "question_answered", "question_withdrawn",
				"panel_replace_build", "panel_undo_replace_build", "session_reset_by_thread", "session_reset_by_terminal",
				"session_clear_unconfirmed_by_thread", "session_clear_unconfirmed_by_terminal",
				"supervisor_handoff",
				"wait", "wait_cleared", "wait_expired", "await-user_withdrawn", "await-user_requested", "complete_requested", "bb_plugin_await-user_requested", "bb_plugin_complete_requested", "bb_plugin_tool_await-user_requested", "bb_plugin_tool_complete_requested", "self_resume", "completion_renewal", "resume_await_user",
				"succession_override", "open_pause", "open_hand_back")
			c.Caller = oneOf(c.Caller, "unavailable", "owner_thread", "other_thread", "terminal", "client")
			c.NewEpisode = c.NewEpisode && (c.Operation == "resume" || c.Operation == "panel_resume" || c.Operation == "studio_remote_resume" || c.Operation == "resume_await_user")
			if !questionIDPattern.MatchString(c.QuestionID) {
				c.QuestionID = ""
			}
			r.ControlChange = &c
		}
	} else {
		r.ControlChange = nil
	}

	if !buildPattern.MatchString(r.Build) {
		r.Build = "unavailable"
	}
	r.Adapter = oneOf(r.Adapter, "unavailable", "bb", "process", "claude", "codex", "cursor", "antigravity", "acp", "sessionpipe", "custom")
	if !keyPattern.MatchString(r.TargetKey) {
		r.TargetKey = "unavailable"
	}
	if !keyPattern.MatchString(r.TargetKeyAfter) {
		r.TargetKeyAfter = "unavailable"
	}
	r.Probes = cleanProbes(r.Probes)
	r.Cause = cleanCause(r.Cause)
	r.Action = cleanAction(r.Action)
	r.Decisions = cleanDecisions(r.Decisions)
	r.Outcome = oneOf(r.Outcome, "unavailable", "succeeded", "failed", "dry_run", "control_saved", "target_saved", "probes_saved", "list_saved")
	r.LimitWaitReport = oneOf(r.LimitWaitReport, "none", "requested", "delivery_failed", "not_subscribed")
	r.TurnRetry = oneOf(r.TurnRetry, "none", "retried", "queued", "nothing_to_retry", "not_in_error", "already_queued", "queue_unconfirmed", "refused", "unsupported")
	r.Lanes = LaneWork{Retried: max(0, r.Lanes.Retried), GivenUp: max(0, r.Lanes.GivenUp), Deferred: max(0, r.Lanes.Deferred)}
	r.Refusal = oneOf(r.Refusal, "", "refused", "recovered")
	r.ContextBytes = max(0, r.ContextBytes)
	if r.Kind != "tick" {
		r.LimitWaitReport, r.TurnRetry, r.Lanes, r.RouteListChanged, r.Refusal, r.ModelFallback, r.Returned = "none", "none", LaneWork{}, false, "", false, nil
		r.ContextBytes = 0
	}
	if r.Returned != nil {
		ret := Return{FromKey: r.Returned.FromKey, Reason: oneOf(r.Returned.Reason, "unavailable", ReturnRemoved, ReturnDisabled, ReturnNoCreatedThread)}
		if !keyPattern.MatchString(ret.FromKey) {
			ret.FromKey = "unavailable"
		}
		r.Returned = &ret
	}
	o := &r.Observation
	o.Availability = oneOf(o.Availability, "not_observed", "observed", "unavailable", "not_observed")
	if o.Availability != "observed" {
		*o = Observation{Availability: o.Availability}
	}
	o.State = oneOf(o.State, "unavailable", "active", "idle", "error", "stopping", "pending", "unknown")
	o.ErrorClass = oneOf(o.ErrorClass, "unavailable", "none", "rate_limit", "auth", "restricted", "refused", "overloaded", "network", "unknown")
	o.Retry = oneOf(o.Retry, "unavailable", "retrying", "not_retrying", "unverified", "expired", "declined")
	o.SourceTime = "unavailable"
	d := evidence.Clean(evidence.Detail{Source: o.Source, Category: o.Category, Code: o.ProviderCode, HTTPStatus: o.HTTPStatus, ExitCode: o.ExitCode})
	o.Source, o.Category, o.ProviderCode, o.HTTPStatus, o.ExitCode = d.Source, d.Category, d.Code, d.HTTPStatus, d.ExitCode
	o.Queued = max(0, o.Queued)
	o.Background = max(0, o.Background)
	o.ActiveChildren = max(0, o.ActiveChildren)
	o.AwaitingChildren = max(0, o.AwaitingChildren)
	o.ErroredChildren = min(max(0, o.ErroredChildren), 200)
	if !r.CountersAvailable {
		r.Nudges = 0
		r.Reprompts = 0
	}
	r.Nudges = max(0, r.Nudges)
	r.Reprompts = max(0, r.Reprompts)
	if r.Kind != "tick" {
		r.Collapsed = nil
	}
	if r.Collapsed != nil {
		c := *r.Collapsed
		c.ProbeTargetKeys = append([]string{}, c.ProbeTargetKeys...)
		r.Collapsed = &c
	}
	r.Tier = tierOf(r)
	return r
}

func Cause(reason string) string {
	switch reason {
	case "disabled", "paused", "completed", "idle", "active":
		return reason
	case "awaiting user":
		return "awaiting_user"
	case "provider is retrying the turn":
		return "retrying"
	case "provider retry state unverified":
		return "retry_unverified"
	case "child work running":
		return "child_busy"
	case decide.ChildErrorWakeReason:
		return "child_error"
	case "child status unverified":
		return "child_unverified"
	case "waiting on a person (pending interaction)":
		return "input"
	case decide.RestrictedReason:
		return "restricted"
	case decide.RefusedContinueReason:
		return "refused_continue"
	case decide.RefusalWaitReason:
		return "refused_wait"
	case decide.RefusalAskReason:
		return "refusal_ask"
	case decide.DeclineAcknowledgedReason:
		return "decline_acknowledged"
	case decide.UnknownResetHoldReason:
		return "limit_reset_unknown"
	case decide.LimitResetWakeReason:
		return "limit_reset_wake"
	case decide.QueueDeferredReason:
		return QueueDeferredCause
	case decide.HungTurnNudgeReason, decide.HungTurnStopReason:
		return "nudge_held"
	case decide.HungTurnReason, decide.HungTurnStoppedReason:
		return "hung_wait"
	case decide.IdleSpacedReason, decide.EarlierIdleSpacedReason:
		return string(decide.IdleUnchanged)
	}
	if strings.HasSuffix(reason, decide.IdleHoldReason) || strings.HasSuffix(reason, decide.EarlierIdleHoldReason) {
		return IdleHoldCause
	}
	if strings.HasPrefix(reason, "no progress after ") && strings.Contains(reason, decide.QueueDeferredClause+")") {
		return QueueStallCause
	}
	if strings.HasPrefix(reason, "no progress after ") && strings.Contains(reason, decide.HeldNudgesClause+")") {
		return "stall_limit_held"
	}
	for _, c := range []struct{ prefix, code string }{
		{"nothing was sent: ", StartRefusedCause}, {"loop deadline reached;", "deadline"}, {"loop send limit reached;", "send_limit"},
		{"no Git progress within ", "git_limit"}, {"no progress after ", "stall_limit"},
		{"no progress for ", "stall"}, {"children waiting on a person ", "child_input"},
		{decide.PersonInSessionReason, PersonInSessionCause}, {decide.PersonClaimUnreadableReason, PersonClaimUnreadableCause},
		{decide.PersonClaimUnsafeReason, PersonClaimUnsafeCause}, {decide.PersonClaimNotInForceReason, PersonClaimNotInForceCause},
		{"provider retry went silent ", "retry_silent"}, {"handoff deferred:", "handoff_deferred"}, {"network down;", "network_down"}, {"stop requested", "stop"}, {"stop already requested", "stop"},
	} {
		if strings.HasPrefix(reason, c.prefix) {
			return c.code
		}
	}
	return "other"
}

const StartRefusedCause = "start_refused"
const ChatClosedCause = "chat_closed"
const ChatClosedHoldCause = "chat_closed_hold"
const IdleHoldCause = "idle_unchanged_hold"
const QueueDeferredCause = "nudge_queued_input"
const QueueStallCause = "stall_limit_queued_input"

const (
	PersonInSessionCause       = "person_in_session"
	PersonClaimUnreadableCause = "person_claim_unreadable"
	PersonClaimUnsafeCause     = "person_claim_unsafe"
	PersonClaimNotInForceCause = "person_claim_not_in_force"
)

func DecisionCause(d decide.Decision) string {
	if d.LimitWait != "" {
		return cleanCause(string(d.LimitWait))
	}
	if d.IdleWait != "" {
		return cleanCause(string(d.IdleWait))
	}
	if d.IdleHold {
		return IdleHoldCause
	}
	return Cause(d.Reason)
}

func cleanCause(value string) string {
	return oneOf(value, "unavailable", "disabled", "paused", "awaiting_user", "completed", "retrying", "retry_unverified", "retry_silent", "handoff_deferred", "network_down", "deadline", "send_limit", "git_limit", "stall_limit", "stall_limit_held", "nudge_held", "hung_wait", "stall", "idle", "active", "child_input", "child_busy", "child_error", "child_unverified", "input", "stop", StartRefusedCause, "limit_wait", "limit_no_fallback", "limit_failover_disabled", "limit_refusal_unrecovered", "restricted", "refused_continue", "refused_wait", "refusal_ask", "decline_acknowledged", "limit_reset_unknown", "limit_reset_wake", "idle_unchanged", IdleHoldCause, ChatClosedCause, ChatClosedHoldCause, QueueDeferredCause, QueueStallCause, PersonInSessionCause, PersonClaimUnreadableCause, PersonClaimUnsafeCause, PersonClaimNotInForceCause,
		TimingStepUp, TimingStepDown, TimingReturn, TimingRepair,
		"near_reset_unused", "projected_over_down_at", "projected_into_reserve", "reset_passed", "runs_out_since_step_up", "into_reserve_since_step_up", "left_configuration", "unsettled_step", "route_left_configuration", "other")
}
func cleanAction(value string) string {
	return oneOf(value, "unavailable", "none", "wake", "nudge", "reprompt", "await_user", "stop", "handoff", "switch_back",
		TimingStepUp, TimingStepDown, TimingReturn, TimingRepair)
}
