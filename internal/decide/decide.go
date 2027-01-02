package decide

import (
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/evidence"
)

type State string

const (
	Active   State = "active"
	Idle     State = "idle"
	Error    State = "error"
	Stopping State = "stopping"
	Pending  State = "pending"
	Unknown  State = "unknown"
)

type ErrorClass string

const (
	ErrNone       ErrorClass = "none"
	ErrRateLimit  ErrorClass = "rate_limit"
	ErrAuth       ErrorClass = "auth"
	ErrRestricted ErrorClass = "restricted"
	ErrRefused    ErrorClass = "refused"
	ErrOverloaded ErrorClass = "overloaded"
	ErrNetwork    ErrorClass = "network"
	ErrUnknown    ErrorClass = "unknown"
)

type Observation struct {
	Evidence            evidence.Detail
	ModelFallback       int64
	ChildOutcome        int64
	Turns               *TurnCounts
	ErrorTurn           string
	ErrorTurnOutput     bool
	State               State
	ErrorClass          ErrorClass
	Unfamiliar          UnfamiliarError
	Turn                *TurnActivity
	TurnUnknown         bool
	TurnCompletedAt     time.Time
	Queued              int
	Background          int
	Gone                bool
	GoneSince           time.Time
	SessionLost         bool
	SignInTo            string
	Retrying            bool
	RetryExpired        bool
	RetryDeclined       bool
	RetryKnown          bool
	RetryUnverified     bool
	ResetsAt            time.Time
	ResetUnknown        bool
	NoResetLimit        bool
	LimitWindow         LimitWindow
	MoveWindows         []string `json:"-"`
	MoveLoginBlocked    bool     `json:"-"`
	LimitModel          string
	IdleUsageLimit      bool
	TurnModel           string
	AwaitingInput       bool
	DeferredInteraction bool
	DirectChildren      *DirectChildren
	ActiveChildren      int
	ChildrenUnverified  bool
	AwaitingChildren    []string
	ErroredChildren     []string
	ActiveChildIDs      []string
	ChildTitles         map[string]string
	Title               string
	HealthyChildren     []string
}

type Control struct {
	Enabled      bool
	Paused       bool
	Stop         bool
	AwaitingUser bool
	Completed    bool
}

type Input struct {
	AssignmentReady   int
	UsageWarning      bool
	HostOverload      bool
	LaneSlots         LaneSlots
	ObservedOnly      bool
	ObservedWake      bool
	ObservedReset     ObservedReset
	ChatClosedFor     time.Duration
	ChatClosedLimit   time.Duration
	Obs               Observation
	Control           Control
	InWindow          bool
	NoProgressReached bool
	LanesTracked      bool
	LaneExtensionsOut bool

	UnreadTreatedUnchanged bool
	SendLimitReached       bool
	SendsNearCap           bool
	IdleUnchanged          bool
	DeadlineReached        bool
	LedgerTokens           int64
	LedgerCostUSD          float64
	MaxTokens              int64
	MaxCostEstimate        float64

	UnchangedFor     time.Duration
	ProgressTracked  bool
	RetrySilentFor   time.Duration
	QueuedErrorFor   time.Duration
	UndeliveredKept  bool
	UnidentifiedKept bool
	SinceWake        time.Duration
	StallAfter       time.Duration
	MinWakeInterval  time.Duration

	Failover Failover

	SwitchBackReady     bool
	ReturnKeepsLanes    bool
	DeclineAcknowledged bool
	AfterDecline        bool
	RefusalStreak       int
	SinceRefusal        time.Duration
	RefusalAskAfter     int

	UnannouncedErroredChildren int
	ChildErrorNoticeAttempts   int
	MaxChildErrorNotices       int

	UnannouncedLanes   int
	LaneNoticeAttempts int
	MaxLaneNotices     int

	Nudges         int
	QueueDeferrals int
	HeldNudges     int
	MaxNudges      int

	Reprompts         int
	MaxReprompts      int
	UnfamiliarTried   bool
	UnfamiliarFor     time.Duration
	SinceLastReprompt time.Duration
	Backoff           time.Duration
	BackoffKept       bool
	NoResetWait       time.Duration
	OnlyRetryQueued   bool

	NetworkDown bool
	HungTurn    bool
	HungStop    HungStop

	HandoffDeferred bool

	IdleSpacing IdleSpacing

	QuotaSwitch     QuotaSwitch
	PersonalReserve PersonalReserve
	HoldAt          QuotaHold

	RepliesPending int

	PersonClaim PersonClaim

	ProviderRestricted            bool
	ProviderRestrictionUnreadable bool
	AccountHeld                   bool
	AccountHoldsUnreadable        bool

	MeteredTurn *SpendGate
	MeteredMove *SpendGate

	SpendAcknowledged  bool
	SignInAcknowledged bool
}

type PersonClaim string

const (
	PersonClaimNone       PersonClaim = ""
	PersonClaimHeld       PersonClaim = "held"
	PersonClaimUnreadable PersonClaim = "unreadable"
	PersonClaimUnsafe     PersonClaim = "unsafe"
	PersonClaimNotInForce PersonClaim = "not_in_force"
)

const PersonInSessionReason = "a person is in this session (looptender claim session); wakes, nudges and replies are withheld until they release it or it expires"

const PersonClaimUnreadableReason = "a person's claim record (claims/session.json in the loop's state directory) could not be read, so nothing is sent to the session; from a terminal, remove it with looptender claim session --release, then resume"

const PersonClaimUnsafeReason = "the claims folder in the loop's state directory is a link or is open to other users, so a person's claim there cannot be trusted and nothing is sent to the session; make it a private folder of yours (chmod 700) or remove it if it is a link, then resume"

const PersonClaimNotInForceReason = "a person's claim on this session is not in force as written (no end, an end more than 12 hours after it was set, or a start in the future), so nothing is sent to the session; from a terminal, release it with looptender claim session --release, then resume"

func PersonClaimDecision(c PersonClaim) (Decision, bool) {
	switch c {
	case PersonClaimHeld:
		return none(PersonInSessionReason), true
	case PersonClaimUnreadable:
		return Decision{Action: AwaitUser, Reason: PersonClaimUnreadableReason}, true
	case PersonClaimUnsafe:
		return Decision{Action: AwaitUser, Reason: PersonClaimUnsafeReason}, true
	case PersonClaimNotInForce:
		return Decision{Action: AwaitUser, Reason: PersonClaimNotInForceReason}, true
	}
	return Decision{}, false
}

type IdleSpacing struct {
	First, Max    time.Duration
	Unchanged     int
	SinceIdleWake time.Duration
	HoldAfter     int
	Verified      bool
}

type TurnCounts struct {
	Requests         int64
	Starts           int64
	CompletedNotices int64
}

type IdleTurns struct {
	Now, AfterWake string
	ReadAfterWake  bool
	Known          bool
}

const (
	IdleTurnsUnknown = "unknown"
	IdleTurnsUnread  = "unread"
)

func IdleTurnFact(c *TurnCounts, last string, recorded bool) IdleTurns {
	switch {
	case c != nil:
		r, s := c.Requests-c.CompletedNotices, c.Starts-c.CompletedNotices
		return IdleTurns{Now: turnCount(r, s), AfterWake: turnCount(r+1, s+1), Known: true}
	case recorded:
		return IdleTurns{Now: IdleLastTurn(last, true), ReadAfterWake: true, Known: true}
	}
	return IdleTurns{Now: IdleTurnsUnknown, AfterWake: IdleTurnsUnknown}
}

func IdleLastTurn(id string, read bool) string {
	switch {
	case !read:
		return IdleTurnsUnread
	case id == "":
		return "last:none"
	}
	return "last:" + id
}

func IdleTurnAfterWake(id string, read bool) string {
	if id == "" {
		return IdleTurnsUnread
	}
	return IdleLastTurn(id, read)
}

func turnCount(r, s int64) string {
	return strconv.FormatInt(r, 10) + "/" + strconv.FormatInt(s, 10)
}

type IdleWait string

const IdleUnchanged IdleWait = "idle_unchanged"

const IdleSpacedReason = "idle; no commit or tracked-file change seen since the last idle wake (files Git does not track yet are not counted), so the next one is spaced"

const EarlierIdleSpacedReason = "idle; previous idle wakes changed nothing looptender can see; next idle wake spaced"

func IdleSpacingWait(first, max time.Duration, n int) time.Duration {
	if n <= 0 || max <= 0 || first <= 0 {
		return 0
	}
	w := min(first, max)
	for i := 1; i < n && w < max; i++ {
		w = min(mulSat(w, 2), max)
	}
	return w
}

func idleSpaced(in Input) bool {
	s := in.IdleSpacing
	wait := IdleSpacingWait(s.First, s.Max, s.Unchanged)
	return wait > 0 && s.SinceIdleWake >= 0 && s.SinceIdleWake < wait && !childErrorNoticeDue(in)
}

const IdleHoldReason = " idle wake(s) in a row with no commit or tracked-file change seen (files Git does not track yet are not counted; loop.progress.idle_spacing.hold_after); " +
	"inspect the work, then resume: the session is woken again and the count starts over"

const EarlierIdleHoldReason = " idle wake(s) in a row changed nothing looptender watches (loop.progress.idle_spacing.hold_after); " +
	"inspect the work, then resume: the session is woken again and the count starts over"

func idleHold(in Input) bool {
	s := in.IdleSpacing
	return s.HoldAfter > 0 && s.Verified && s.Max > 0 && s.First > 0 && s.Unchanged >= s.HoldAfter && !childErrorNoticeDue(in)
}

type IdleReplay struct {
	LastWakeAt time.Time
	Unchanged  int
}

func ReplayIdleSpacing(r IdleReplay, first, max time.Duration, unchanged bool, now time.Time) (IdleReplay, bool) {
	if !unchanged || r.LastWakeAt.IsZero() {
		return IdleReplay{LastWakeAt: now}, false
	}
	n := r.Unchanged + 1
	if idleSpaced(Input{IdleSpacing: IdleSpacing{First: first, Max: max, Unchanged: n, SinceIdleWake: now.Sub(r.LastWakeAt)}}) {
		return r, true
	}
	return IdleReplay{LastWakeAt: now, Unchanged: n}, false
}

type Failover struct {
	Eligible          bool
	Available         bool
	StepLater         bool
	StepWaiting       bool
	StepTryDue        bool
	ResetIn           time.Duration
	WaitIfResetWithin time.Duration
	WaitedOut         bool
}

type Action string

const (
	None       Action = "none"
	Wake       Action = "wake"
	Nudge      Action = "nudge"
	Reprompt   Action = "reprompt"
	AwaitUser  Action = "await_user"
	Stop       Action = "stop"
	Handoff    Action = "handoff"
	SwitchBack Action = "switch_back"
)

type LimitWait string

const (
	WaitResetSoon          LimitWait = "limit_wait"
	WaitNoFallback         LimitWait = "limit_no_fallback"
	WaitFailoverDisabled   LimitWait = "limit_failover_disabled"
	WaitRefusalUnrecovered LimitWait = "limit_refusal_unrecovered"
)

type TurnActivity struct {
	ID             string
	LastActivityAt time.Time
	ToolsRunning   bool
}

type Decision struct {
	Action              Action
	Reason              string
	LimitWait           LimitWait
	StepWait            bool
	ChildErrorWake      bool
	LaneSettledWake     bool
	UsageWarningWake    bool
	HostOverloadWake    bool
	AssignmentWake      bool
	LaneSlotsWake       bool
	DeferredInteraction bool
	EpisodeSpent        bool
	StallHold           bool
	QueueDeferred       bool
	HeldNudge           bool
	StopHungTurn        bool
	IdleWake            bool
	LimitResetWake      bool
	IdleWait            IdleWait
	IdleHold            bool
	SendReserveWithheld bool
	QuotaSwitch         bool
	ReserveSwitch       bool
	ReplyWake           bool
	SpendHold           bool
	BudgetLimitHold     bool
	ProviderRestricted  bool
	ChatClosed          bool
	ChatClosedHold      bool
}

const SendLimitReason = "loop send limit reached; resume from Needs you in Looptender Studio to renew the allowance, or raise loop.limits.max_sends"

const TokenLimitReason = "loop token limit reached (counting all token classes including cache tokens); raise loop.limits.max_tokens or reset the loop before resuming"

const CostLimitReason = "loop cost estimate limit reached (based on runner-reported cost estimates); raise loop.limits.max_cost_estimate or reset the loop before resuming"

const SendReserveReason = "idle; the send allowance is nearly spent and no commit or tracked-file change was seen after the previous idle wake (files Git does not track yet are not counted), so this idle wake is withheld to keep the last sends for useful wakes"

const EarlierSendReserveReason = "idle; the send allowance is nearly spent and the previous idle wake changed nothing looptender can see, so this idle wake is withheld to keep the last sends for useful wakes"

func WithheldForReserve(reason string) bool {
	return reason == SendReserveReason || reason == EarlierSendReserveReason
}

const SessionLostReason = "the saved session cannot be used, so looptender cannot tell which conversation to continue and will not start a new one by itself; run looptender session reset to start a new conversation on purpose, then resume"

const AuthErrorReason = "auth error"

func SignInReason(provider string) string {
	return "sign in to " + provider + "; only a person starts a sign-in, and nothing is sent until the loop is resumed"
}

const DeferredInteractionReason = "agent interaction was cancelled and needs a person; nothing was approved"

func limitWait(kind LimitWait, reason string) Decision {
	return Decision{Action: None, Reason: reason, LimitWait: kind}
}

func none(reason string) Decision { return Decision{Action: None, Reason: reason} }

const (
	HungTurnReason      = "turn silent since before an outage or the computer sleeping; it may be hung; keepgoing has not stopped it"
	HungTurnNudgeReason = "nudge held back, not sent: the turn has been silent since before an outage or the computer sleeping and may be hung"
	HungTurnHoldReason  = "the turn has been silent since before an outage or the computer sleeping; it may be hung; keepgoing has not stopped it. Run `keepgoing stop`, then `keepgoing resume`, or retry the turn in BB"
	HeldNudgesClause    = " held back, not sent, because the turn looked hung"

	HungTurnStopReason        = "nudge held back, not sent: the turn has been silent since before an outage or the computer sleeping and may be hung; keepgoing stops it once (progress.stop_hung_turn) so the ordinary rules can recover it"
	HungTurnStoppedReason     = "turn silent since before an outage or the computer sleeping; it may be hung; keepgoing stopped it once and it still runs; it is not stopped again"
	HungTurnStoppedHoldReason = "the turn has been silent since before an outage or the computer sleeping; it may be hung; keepgoing stopped it once and it still runs, and does not stop it again. Run `keepgoing stop`, then `keepgoing resume`, or retry the turn in BB"
)

type HungStop int

const (
	HungStopOff HungStop = iota
	HungStopDue
	HungStopMade
)

const ObservedStopReason = "stop requested; an observed session is never stopped by looptender, only no longer checked"

const ObservedReasonSuffix = "; observed only: looptender never sends to, wakes or stops this session"

const (
	ObservedDeclinedReason     = "the model or provider declined the observed session's last turn; not a limit, so it is not woken and waits for a person"
	ObservedDeclineResumedNote = "its last turn was declined by the model or provider and a person resumed the loop"
)

func observedDeclined(in Input) (Decision, bool) {
	o := in.Obs
	if o.State != Error || !Declined(o.ErrorClass) {
		return Decision{}, false
	}
	if in.DeclineAcknowledged {
		return Decision{}, false
	}
	if o.ErrorClass == ErrRestricted {
		return Decision{Action: AwaitUser, Reason: RestrictedReason}, true
	}
	return Decision{Action: AwaitUser, Reason: ObservedDeclinedReason}, true
}

func observedLimit(in Input, suffix string) (Decision, bool) {
	o := in.Obs
	if o.State != Error || o.ErrorClass != ErrRateLimit || in.Failover.ResetIn <= 0 {
		return Decision{}, false
	}
	return limitWait(WaitNoFallback, "at a usage limit that resets in "+in.Failover.ResetIn.Round(time.Minute).String()+suffix), true
}

func observedOnly(in Input) Decision {
	if wait, limited := observedLimit(in, ObservedReasonSuffix); limited {
		return wait
	}
	return none(observedReason(in.Obs))
}

func observedReason(o Observation) string {
	var s string
	switch {
	case o.AwaitingInput:
		s = "waiting on a person"
	case o.State == Error && Declined(o.ErrorClass):
		s = ObservedDeclineResumedNote
	case o.State == Error && o.ErrorClass == ErrRateLimit:
		s = "at a usage limit with no reported reset time"
	case o.State == Error:
		s = "its last turn ended in error"
	case o.State == Active:
		s = "working"
	case o.State == Idle && o.Background > 0:
		s = "between turns, with background work running"
	case o.State == Idle && o.ActiveChildren > 0:
		s = "between turns, with child work running"
	case o.State == Idle && o.ChildrenUnverified:
		s = "between turns, with child work unverified"
	case o.State == Idle:
		s = "between turns"
	default:
		s = "status unknown"
	}
	return s + ObservedReasonSuffix
}

const NetworkDownReason = "network down; waiting for connectivity"

const TargetGoneReason = "target gone (archived, deleted, or not found)"
const ChatClosedReason = "chat closed; carries on when it is opened again"
const ChatClosedHoldReason = "the observed chat has stayed closed longer than sessionpipe.closed_hold_after; open it again in its own program, or set sessionpipe.session to the session that replaced it, then resume"

const HandoffDeferredReason = "handoff deferred: no fallback could be confirmed in this check; the next check retries"

func Decide(in Input) Decision {
	d := gateSpend(in, decideUngated(in))
	if d.Action == Nudge && in.Obs.Queued > 0 {
		return Decision{Action: None, Reason: QueueDeferredReason, QueueDeferred: true}
	}
	return d
}

func decideUngated(in Input) Decision {
	d := decideTarget(in)
	if in.ObservedOnly && d.Reason == TargetGoneReason {
		if declined, held := observedDeclined(in); held {
			return declined
		}
		if in.ObservedWake {
			if hold := standingHold(in); hold.Action == AwaitUser {
				return hold
			}
		}
		if in.ChatClosedLimit > 0 && in.ChatClosedFor >= in.ChatClosedLimit {
			return Decision{Action: AwaitUser, Reason: ChatClosedHoldReason, ChatClosedHold: true}
		}
		return Decision{Action: None, Reason: ChatClosedReason, ChatClosed: true}
	}
	return d
}

func decideTarget(in Input) Decision {
	if in.ObservedOnly && in.ObservedWake {
		return observedWake(in)
	}
	return decideRules(in)
}

const ObservedWakeSuffix = "; observed with wake only: looptender wakes this session when it is idle and never nudges, re-prompts, stops or moves it"

func observedWake(in Input) Decision {
	if in.Control.Stop {
		return none(ObservedStopReason)
	}
	ordinary := in
	ordinary.ObservedOnly, ordinary.ObservedWake = false, false
	ordinary.RepliesPending = 0
	ordinary.UnannouncedLanes = 0
	ordinary.IdleSpacing.HoldAfter = 0
	if d, gated := gate(ordinary); gated {
		return d
	}
	if d, held := observedDeclined(in); held {
		return d
	}
	resetDue := observedResetDue(in)
	if resetDue {
		ordinary.Obs.State, ordinary.Obs.ErrorClass, ordinary.Obs.ResetUnknown = Idle, ErrNone, false
		ordinary.HostOverload = false
	}
	d := decideRules(ordinary)
	if d.Action == AwaitUser {
		return d
	}
	if wait, limited := observedLimit(in, ObservedWakeSuffix); limited {
		return wait
	}
	switch {
	case d.Action == None:
		return d
	case OrdinaryIdleWake(d):
		if resetDue && in.SinceWake < in.MinWakeInterval {
			return none(LimitResetSpacingReason)
		}
		if resetDue {
			d.Reason, d.LimitResetWake = LimitResetWakeReason, true
		}
		return d
	}
	s := observedReason(in.Obs)
	if observedLimitEnded(in) {
		s = observedLimitEndedReason(in.ObservedReset)
	}
	return none(strings.TrimSuffix(s, ObservedReasonSuffix) + ObservedWakeSuffix)
}

type ObservedReset string

const (
	ObservedResetNone       ObservedReset = ""
	ObservedResetDue        ObservedReset = "due"
	ObservedResetUsed       ObservedReset = "used"
	ObservedResetUnreadable ObservedReset = "unreadable"
)

const LimitResetWakeReason = "its usage limit has reset; one wake for that limit"
const LimitResetSpacingReason = "its usage limit has reset; the one wake for that limit waits for loop.progress.min_wake_interval after the last send"

func observedLimitEnded(in Input) bool {
	return in.Obs.State == Error && in.Obs.ErrorClass == ErrRateLimit && !in.Obs.IdleUsageLimit && in.Failover.ResetIn <= 0
}

func observedResetDue(in Input) bool {
	return in.ObservedReset == ObservedResetDue && observedLimitEnded(in)
}

func observedLimitEndedReason(reset ObservedReset) string {
	switch reset {
	case ObservedResetUnreadable:
		return "the previous wake record cannot be read, so no wake is sent for this limit; continue the chat yourself"
	case ObservedResetUsed:
		return "its usage limit has reset and the one wake for that limit is used; continue the chat yourself"
	case ObservedResetDue:
		return "its usage limit has reset"
	}
	return "at a usage limit with no reported reset time, so no wake is sent for it; continue the chat yourself"
}

func LimitResetWake(d Decision) bool {
	return d.Action == Wake && d.LimitResetWake && d.Reason == LimitResetWakeReason
}

const IdleWakeReason = "idle"
const QueueDeferredReason = "nudge skipped because input is queued"
const QueueDeferredClause = " skipped because input was queued"

func OrdinaryIdleWake(d Decision) bool {
	if d.Action != Wake || !d.IdleWake || d.Reason != IdleWakeReason {
		return false
	}
	v := reflect.ValueOf(d)
	for i := 0; i < v.NumField(); i++ {
		f := v.Type().Field(i)
		if f.Name != "IdleWake" && strings.HasSuffix(f.Name, "Wake") && f.Type.Kind() == reflect.Bool && v.Field(i).Bool() {
			return false
		}
	}
	return true
}

func gate(in Input) (Decision, bool) {
	c := in.Control
	o := in.Obs
	if c.Stop && in.ObservedOnly {
		return none(ObservedStopReason), true
	}
	if c.Stop {
		if o.State == Active || o.State == Pending {
			return Decision{Action: Stop, Reason: "stop requested"}, true
		}
		return none("stop requested; session not running"), true
	}
	if !c.Enabled {
		return none("disabled"), true
	}
	if c.Paused {
		return none("paused"), true
	}
	if c.AwaitingUser {
		return none("awaiting user"), true
	}
	if c.Completed {
		return none("completed"), true
	}
	if in.DeadlineReached {
		return Decision{Action: AwaitUser, Reason: "loop deadline reached; revise loop.limits.deadline before resuming"}, true
	}
	if d, ok := PersonClaimDecision(in.PersonClaim); ok {
		return d, true
	}
	if in.SendLimitReached {
		return Decision{Action: AwaitUser, Reason: SendLimitReason}, true
	}
	if in.NoProgressReached {
		d := noProgressDecision(in)
		if in.UnreadTreatedUnchanged {
			d.Reason += UnreadTreatedUnchangedNote
		}
		return d, true
	}
	if o.Gone {
		return Decision{Action: AwaitUser, Reason: TargetGoneReason}, true
	}
	if o.SessionLost {
		return Decision{Action: AwaitUser, Reason: SessionLostReason}, true
	}
	return Decision{}, false
}

func standingHold(in Input) Decision {
	o := in.Obs
	if o.State == Idle || o.State == Error {
		if in.MaxTokens > 0 && in.LedgerTokens >= in.MaxTokens {
			return Decision{Action: AwaitUser, Reason: TokenLimitReason, BudgetLimitHold: true}
		}
		if in.MaxCostEstimate > 0 && in.LedgerCostUSD >= in.MaxCostEstimate {
			return Decision{Action: AwaitUser, Reason: CostLimitReason, BudgetLimitHold: true}
		}
	}
	if in.ProviderRestrictionUnreadable {
		return Decision{Action: AwaitUser, Reason: ProviderRestrictionUnreadableReason, ProviderRestricted: true}
	}
	if in.ProviderRestricted {
		return Decision{Action: AwaitUser, Reason: ProviderRestrictedReason, ProviderRestricted: true}
	}
	if in.AccountHoldsUnreadable {
		return Decision{Action: AwaitUser, Reason: AccountHoldsUnreadableReason}
	}
	if in.AccountHeld {
		return Decision{Action: AwaitUser, Reason: AccountHeldReason}
	}
	return Decision{}
}

func decideRules(in Input) Decision {
	if d, gated := gate(in); gated {
		return d
	}
	o := in.Obs
	if in.ObservedOnly {
		if d, held := observedDeclined(in); held {
			return d
		}
		return observedOnly(in)
	}
	if hold := standingHold(in); hold.Action == AwaitUser {
		return hold
	}
	if len(o.AwaitingChildren) > 0 {
		return Decision{Action: AwaitUser, Reason: "children waiting on a person (pending interaction): " + strings.Join(o.AwaitingChildren, ", ")}
	}
	if o.DeferredInteraction {
		return Decision{Action: AwaitUser, Reason: DeferredInteractionReason, DeferredInteraction: true}
	}
	if o.AwaitingInput {
		return none("waiting on a person (pending interaction)")
	}
	if o.State != Error || o.IdleUsageLimit {
		idle := o.State == Idle || o.IdleUsageLimit
		if o.ActiveChildren > 0 {
			asIdle := in
			if o.IdleUsageLimit {
				asIdle.Obs.State = Idle
			}
			asIdle.NetworkDown = false
			if d, wake := childrenWake(asIdle); wake {
				if !o.IdleUsageLimit {
					if in.NetworkDown {
						return none(NetworkDownReason)
					}
					return d
				}
			} else if !returnsWithLanesWorking(in) && (in.AssignmentReady <= 0 || !idle || o.ChildrenUnverified) {
				online := in
				online.NetworkDown = false
				if in.AssignmentReady <= 0 && laneSlotsWake(online) {
					if in.NetworkDown {
						return none(NetworkDownReason)
					}
					return Decision{Action: Wake, Reason: LaneSlotsWakeReason, LaneSlotsWake: true}
				}
				return none("child work running")
			}
		}
		if o.ChildrenUnverified {
			return none("child status unverified")
		}
	}
	if !in.InWindow {
		return none("outside window")
	}
	if o.RetryUnverified {
		return none("provider retry state unverified")
	}
	if o.Retrying && !limitOutranksRetry(in) {
		return none("provider is retrying the turn")
	}
	switch o.State {
	case Stopping, Pending:
		return none("session " + string(o.State))
	case Unknown:
		return none("status unknown")
	case Error:
		return decideError(in)
	case Idle:
		if o.Background > 0 {
			return none("background work running")
		}
		if o.Queued > 0 {
			return none("messages already queued")
		}
		if in.NetworkDown {
			return none(NetworkDownReason)
		}
		if hostOverloadWake(in) && !(o.ActiveChildren == 0 && idleHold(in)) {
			return Decision{Action: Wake, Reason: HostOverloadWakeReason, HostOverloadWake: true}
		}
		if in.SwitchBackReady && o.ActiveChildren == 0 || returnsWithLanesWorking(in) {
			return Decision{Action: SwitchBack, Reason: "a more preferred route may be available"}
		}
		if qs, ok := decideQuotaSwitch(in); ok {
			return qs
		}
		if rs, ok := decideReserveSwitch(in); ok {
			return rs
		}
		if qh, ok := decideQuotaHold(in); ok {
			return qh
		}
		if o.ActiveChildren == 0 && laneSettledWake(in) {
			return Decision{Action: Wake, Reason: LaneSettledWakeReason, LaneSettledWake: true}
		}
		if idleSpaced(in) && !replyWaiting(in) {
			return Decision{Action: None, Reason: IdleSpacedReason, IdleWait: IdleUnchanged}
		}
		if o.ActiveChildren == 0 && idleHold(in) {
			return Decision{Action: AwaitUser, Reason: itoa(in.IdleSpacing.Unchanged) + IdleHoldReason, IdleHold: true}
		}
		if o.ActiveChildren > 0 {
			if in.SinceWake < in.MinWakeInterval {
				return none("assignment wake spacing")
			}
			return Decision{Action: Wake, Reason: AssignmentWakeReason, IdleWake: true, AssignmentWake: true}
		}
		if in.SendsNearCap && in.IdleUnchanged && !childErrorNoticeDue(in) {
			return Decision{Action: None, Reason: SendReserveReason, SendReserveWithheld: true}
		}
		if replyWaiting(in) {
			return Decision{Action: Wake, Reason: ReplyWakeReason, ReplyWake: true}
		}
		return Decision{Action: Wake, Reason: IdleWakeReason, IdleWake: true}
	case Active:
		if in.HungTurn && o.Queued == 0 {
			return heldBack(decideActive(in), in.HungStop)
		}
		return decideActive(in)
	}
	return none("unrecognised state")
}

func heldBack(d Decision, stop HungStop) Decision {
	switch {
	case d.Action == Nudge && stop == HungStopDue:
		return Decision{Action: None, Reason: HungTurnStopReason, HeldNudge: true, StopHungTurn: true}
	case d.Action == Nudge:
		return Decision{Action: None, Reason: HungTurnNudgeReason, HeldNudge: true}
	case d.StallHold && stop == HungStopMade:
		d.Reason += "; " + HungTurnStoppedHoldReason
		return d
	case d.StallHold:
		d.Reason += "; " + HungTurnHoldReason
		return d
	case d.Action == None && d.Reason == "active" && stop == HungStopMade:
		return none(HungTurnStoppedReason)
	case d.Action == None && d.Reason == "active":
		return none(HungTurnReason)
	}
	return d
}

func decideActive(in Input) Decision {
	o := in.Obs
	if o.RetryExpired && !in.ProgressTracked && in.RetrySilentFor >= SilentRetryPatience(in.StallAfter, in.MinWakeInterval, in.MaxNudges) {
		if in.NetworkDown {
			return none(NetworkDownReason)
		}
		return Decision{Action: AwaitUser, EpisodeSpent: true, Reason: "provider retry went silent on an active session for " + in.RetrySilentFor.Truncate(time.Minute).String() + "; no Git progress tracking to nudge by"}
	}
	if in.UnchangedFor >= in.StallAfter && in.SinceWake >= in.MinWakeInterval {
		if in.NetworkDown {
			return none(NetworkDownReason)
		}
		if in.MaxNudges > 0 && in.Nudges >= in.MaxNudges {
			reason := "no progress after " + itoa(in.Nudges) + " nudges"
			if in.QueueDeferrals > 0 {
				reason = "no progress after " + itoa(in.Nudges) + " nudge intervals (" + itoa(min(in.QueueDeferrals, in.Nudges)) + QueueDeferredClause + ")"
			}
			if in.HeldNudges > 0 {
				reason += " (" + itoa(min(in.HeldNudges, in.Nudges)) + HeldNudgesClause + ")"
			}
			return Decision{Action: AwaitUser, EpisodeSpent: true, StallHold: true, Reason: reason}
		}
		return Decision{Action: Nudge, Reason: "no progress for " + in.UnchangedFor.Truncate(time.Minute).String()}
	}
	return none("active")
}

func limitOutranksRetry(in Input) bool {
	o, f := in.Obs, in.Failover
	return o.State == Error && o.ErrorClass == ErrRateLimit && (o.Queued == 0 || in.OnlyRetryQueued && QueuedRetryInTheWay(in)) && f.ResetIn > 0
}

const (
	QueuedErrorHoldReason  = "messages queued after error were not dispatched"
	UndeliveredHoldAdvice  = "one of them was never delivered: send or delete it in BB, or move the loop from Studio"
	UnidentifiedHoldAdvice = "looptender cannot tell what one of them waits for: look at it in BB, then send or delete it, or move the loop from Studio"
)

func queuedErrorHoldReason(in Input) string {
	reason := QueuedErrorHoldReason + " for " + in.QueuedErrorFor.Truncate(time.Minute).String()
	if in.UndeliveredKept {
		reason += "; " + UndeliveredHoldAdvice
	} else if in.UnidentifiedKept {
		reason += "; " + UnidentifiedHoldAdvice
	}
	return reason
}

func SilentRetryPatience(stallAfter, minWakeInterval time.Duration, maxNudges int) time.Duration {
	return addSat(stallAfter, mulSat(minWakeInterval, max(maxNudges, 1)))
}

func StallHoldAt(in Input, now time.Time) time.Time {
	if in.MaxNudges <= 0 || in.MaxNudges-in.Nudges > 10000 || in.MinWakeInterval > 365*24*time.Hour || in.StallAfter > 365*24*time.Hour {
		return time.Time{}
	}
	at := now
	if reach := now.Add(in.StallAfter - min(in.UnchangedFor, in.StallAfter)); reach.After(at) {
		at = reach
	}
	if in.SinceWake < in.MinWakeInterval {
		at = maxTime(at, now.Add(in.MinWakeInterval-in.SinceWake))
	}
	for n := in.Nudges; n < in.MaxNudges; n++ {
		at = at.Add(in.MinWakeInterval)
	}
	if at.After(now.AddDate(1, 0, 0)) {
		return time.Time{}
	}
	return at
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

const maxDuration = time.Duration(1<<63 - 1)

func mulSat(d time.Duration, n int) time.Duration {
	if d <= 0 || n <= 0 {
		return 0
	}
	if d > maxDuration/time.Duration(n) {
		return maxDuration
	}
	return d * time.Duration(n)
}

func addSat(a, b time.Duration) time.Duration {
	if a > maxDuration-b {
		return maxDuration
	}
	return a + b
}

func Declined(c ErrorClass) bool { return c == ErrRestricted || c == ErrRefused }

const (
	RestrictedReason                    = "provider denied permission for this request or account; not a limit, so no handoff"
	ProviderRestrictedReason            = "provider restricted — held for a person"
	ProviderRestrictionUnreadableReason = "provider-restrictions.json could not be read, so nothing is sent to the session; inspect or fix it from a terminal, then resume"
	RefusedContinueReason               = "the model or provider declined this turn; continuing in the same session"
	RefusalWaitReason                   = "the model or provider declined this turn; waiting before continuing"
	RefusalAskReason                    = "refusal streak: how should this loop proceed?"
	SignInAcknowledgedReason            = "a person resumed after a sign-in request, trying the same route once"
	DeclineAcknowledgedReason           = "resumed by a person after a restriction; one re-prompt"
	UnknownResetHoldReason              = "rate limited with no reported reset time and no confirmed fallback; one re-prompt did not clear it, so waiting for a person"
)

func RefusalSpacing(streak int) time.Duration {
	switch {
	case streak <= 1:
		return time.Minute
	case streak == 2:
		return 2 * time.Minute
	case streak == 3:
		return 5 * time.Minute
	}
	return 10 * time.Minute
}

func handoffReason(o Observation) string { return "error: " + string(o.ErrorClass) }

func decideError(in Input) Decision {
	o, f := in.Obs, in.Failover
	if o.Queued > 0 && !(in.OnlyRetryQueued && QueuedRetryInTheWay(in)) {
		if in.QueuedErrorFor > 0 && in.QueuedErrorFor >= SilentRetryPatience(in.StallAfter, in.MinWakeInterval, in.MaxNudges) {
			if in.NetworkDown {
				return none(NetworkDownReason)
			}
			return Decision{Action: AwaitUser, EpisodeSpent: true, Reason: queuedErrorHoldReason(in)}
		}
		return none("messages already queued after error")
	}
	if in.NetworkDown {
		return none(NetworkDownReason)
	}
	if o.ErrorClass == ErrRefused {
		if in.RefusalAskAfter > 0 && in.RefusalStreak >= in.RefusalAskAfter {
			return Decision{Action: AwaitUser, Reason: RefusalAskReason}
		}
		if wait := RefusalSpacing(in.RefusalStreak); in.SinceRefusal < wait {
			return none(RefusalWaitReason)
		}
		return Decision{Action: Reprompt, Reason: RefusedContinueReason}
	}
	if o.ErrorClass == ErrSpend && in.SpendAcknowledged {
		return Decision{Action: Reprompt, Reason: SpendAcknowledgedReason}
	}
	if o.ErrorClass == ErrSpend {
		return Decision{Action: AwaitUser, Reason: SpendClassReason, SpendHold: true}
	}
	if o.ErrorClass == ErrRestricted {
		if in.DeclineAcknowledged {
			return Decision{Action: Reprompt, Reason: DeclineAcknowledgedReason}
		}
		return Decision{Action: AwaitUser, Reason: RestrictedReason}
	}
	if o.ErrorClass == ErrAuth && o.SignInTo != "" {
		if in.SignInAcknowledged {
			return Decision{Action: Reprompt, Reason: SignInAcknowledgedReason}
		}
		return Decision{Action: AwaitUser, Reason: SignInReason(o.SignInTo)}
	}
	if in.RefusalStreak > 0 {
		if f.ResetIn > 0 && o.ErrorClass != ErrUnknown && o.ErrorClass != ErrNone && o.ErrorClass != "" {
			return limitWait(WaitRefusalUnrecovered, "limit resets in "+f.ResetIn.Round(time.Minute).String()+"; no handoff while a refusal on this route is unrecovered")
		}
		f.Eligible = false
	}
	if f.Eligible && o.ErrorClass != ErrUnknown && o.ErrorClass != ErrNone && o.ErrorClass != "" {
		if f.ResetIn > 0 && f.ResetIn <= f.WaitIfResetWithin {
			return limitWait(WaitResetSoon, "limit resets in "+f.ResetIn.Round(time.Minute).String()+"; waiting")
		}
		if f.WaitedOut && !StoppedByTurnCap(o) {
			if (in.Reprompts > 0 || in.BackoffKept) && in.SinceLastReprompt < in.Backoff {
				return none("backing off after error")
			}
			return Decision{Action: Reprompt, Reason: LimitPassedReason}
		}
		if f.Available {
			if in.HandoffDeferred {
				return none(HandoffDeferredReason)
			}
			return Decision{Action: Handoff, Reason: handoffReason(o)}
		}
		if f.ResetIn > 0 {
			return limitWait(WaitNoFallback, "limit resets in "+f.ResetIn.Round(time.Minute).String()+"; no confirmed fallback")
		}
	}
	if o.ErrorClass == ErrRateLimit && f.ResetIn > 0 {
		return limitWait(WaitFailoverDisabled, "limit resets in "+f.ResetIn.Round(time.Minute).String()+"; failover disabled; waiting")
	}
	if o.ErrorClass == ErrRateLimit && f.Eligible && f.StepLater && !StoppedByTurnCap(o) && (f.StepWaiting || in.Reprompts >= in.MaxReprompts || o.ResetUnknown && in.Reprompts >= 1) {
		if f.StepTryDue {
			return Decision{Action: Reprompt, Reason: StepTryReason, StepWait: true}
		}
		return Decision{Action: None, Reason: StepLaterReason, LimitWait: WaitNoFallback, StepWait: true}
	}
	if o.ErrorClass == ErrRateLimit && o.ResetUnknown && in.Reprompts >= 1 {
		return Decision{Action: AwaitUser, EpisodeSpent: true, Reason: UnknownResetHoldReason}
	}
	if o.ErrorClass == ErrAuth {
		return Decision{Action: AwaitUser, Reason: AuthErrorReason}
	}
	if RepromptsSpent(in) {
		if StoppedByTurnCap(o) {
			return Decision{Action: AwaitUser, EpisodeSpent: true, Reason: turnCapHoldReason(in)}
		}
		return Decision{Action: AwaitUser, EpisodeSpent: true, Reason: ErrorPersistedReason}
	}
	if o.ErrorClass == ErrRateLimit && in.NoResetWait > 0 {
		return none(NoResetWaitReason)
	}
	if (in.Reprompts > 0 || in.BackoffKept) && in.SinceLastReprompt < in.Backoff || HasItsOwnReprompt(o) && in.UnfamiliarFor < in.Backoff {
		return none("backing off after error")
	}
	if StoppedByTurnCap(o) {
		return Decision{Action: Reprompt, Reason: TurnCapReason}
	}
	return Decision{Action: Reprompt, Reason: "error: " + string(classOrUnknown(o.ErrorClass))}
}

type Counters struct {
	Nudges         int
	Reprompts      int
	LastSendAt     time.Time
	LastRepromptAt time.Time
}

type RetryService struct {
	DecisionKnown  bool
	Declined       bool
	ForCurrentTurn bool
	PendingKnown   bool
	Pending        int
}

func RetryNoticeDead(s RetryService) bool {
	return s.DecisionKnown && s.Declined && s.ForCurrentTurn && s.PendingKnown && s.Pending == 0
}

type Recovery string

const (
	RecoverByPrompt    Recovery = "prompt"
	RecoverByTurnRetry Recovery = "turn_retry"
)

func RecoverBy(d Decision, obs Observation, canRetryTurn bool) Recovery {
	if d.Action != Reprompt || !canRetryTurn || obs.State != Error {
		return RecoverByPrompt
	}
	switch obs.ErrorClass {
	case ErrNetwork, ErrOverloaded, ErrUnknown, ErrNone, "":
		return RecoverByTurnRetry
	}
	return RecoverByPrompt
}

func Attempted(a Action, c Counters, at time.Time) Counters {
	switch a {
	case Wake:
		c.LastSendAt = at
	case Nudge:
		c.LastSendAt = at
		c.Nudges++
	case Reprompt:
		c.LastSendAt = at
		c.Reprompts++
		c.LastRepromptAt = at
	}
	return c
}

const UsageWarningWakeReason = "usage window running out while children run"

func usageWarningWake(in Input) bool {
	o := in.Obs
	return in.UsageWarning &&
		o.State == Idle && in.InWindow && !o.ChildrenUnverified &&
		!o.RetryUnverified && !o.Retrying && o.Queued == 0 && o.Background == 0 &&
		in.SinceWake >= in.MinWakeInterval
}

const ReplyWakeReason = "a person's reply is waiting"

func CarriesReplies(d Decision, o Observation) bool {
	switch d.Action {
	case Wake:
		return true
	case Reprompt:
		if Declined(o.ErrorClass) || o.ErrorClass == ErrRateLimit {
			return false
		}
		switch d.Reason {
		case RefusedContinueReason, RefusalWaitReason, DeclineAcknowledgedReason, RestrictedReason:
			return false
		}
		return true
	}
	return false
}

func replyWaiting(in Input) bool {
	o := in.Obs
	return in.RepliesPending > 0 && !in.ObservedOnly && o.State == Idle && !o.ChildrenUnverified
}

const AssignmentWakeReason = "independent assignments need coordinator"

const HostOverloadWakeReason = "host overloaded"

func hostOverloadWake(in Input) bool {
	o := in.Obs
	return in.HostOverload &&
		o.State == Idle && in.InWindow && !o.ChildrenUnverified &&
		!o.RetryUnverified && !o.Retrying && o.Queued == 0 && o.Background == 0 &&
		!in.NetworkDown &&
		in.SinceWake >= in.MinWakeInterval
}

const ChildErrorWakeReason = "children in error while other children run"

const LaneSettledWakeReason = "a lane finished"

func laneSettledWake(in Input) bool {
	o := in.Obs
	return in.UnannouncedLanes > 0 && in.LaneNoticeAttempts < in.MaxLaneNotices &&
		o.State == Idle && in.InWindow && !o.ChildrenUnverified &&
		!o.RetryUnverified && !o.Retrying && o.Queued == 0 && o.Background == 0 &&
		in.SinceWake >= in.MinWakeInterval
}

func childErrorNoticeDue(in Input) bool {
	return len(in.Obs.ErroredChildren) > 0 && in.UnannouncedErroredChildren > 0 && in.ChildErrorNoticeAttempts < in.MaxChildErrorNotices
}

func childErrorWake(in Input) bool {
	o := in.Obs
	return childErrorNoticeDue(in) &&
		o.State == Idle && in.InWindow && !o.ChildrenUnverified &&
		!o.RetryUnverified && !o.Retrying && o.Queued == 0 && o.Background == 0 &&
		in.SinceWake >= in.MinWakeInterval
}

func ChildErrorNote(in Input, d Decision) int {
	if (d.Action != Wake && d.Action != Reprompt) || !childErrorNoticeDue(in) || in.Obs.ChildrenUnverified {
		return 0
	}
	return len(in.Obs.ErroredChildren)
}

func ChildHashes(ids []string) []string {
	seen := map[string]bool{}
	for _, id := range ids {
		sum := sha256.Sum256([]byte(id))
		seen[hex.EncodeToString(sum[:12])] = true
	}
	hashes := make([]string, 0, len(seen))
	for h := range seen {
		hashes = append(hashes, h)
	}
	sort.Strings(hashes)
	return hashes
}

type ChildReport string

const (
	ChildReportNone          ChildReport = "none"
	ChildReportSend          ChildReport = "requested"
	ChildReportNotSubscribed ChildReport = "not_subscribed"
	ChildReportCapped        ChildReport = "capped"
)

type CoveredChild struct {
	Hash        string    `json:"hash"`
	ErroredAt   time.Time `json:"erroredAt"`
	RecoveredAt time.Time `json:"recoveredAt,omitempty"`
}

func CoveredChildren(errored, healthy []string, covered []CoveredChild, complete bool, now time.Time, forgetAfter time.Duration) (kept []CoveredChild, unreported []string) {
	inError, out := map[string]bool{}, map[string]bool{}
	for _, h := range errored {
		inError[h] = true
	}
	for _, h := range healthy {
		out[h] = true
	}
	known := map[string]bool{}
	kept, unreported = []CoveredChild{}, []string{}
	for _, c := range covered {
		if known[c.Hash] {
			continue
		}
		if inError[c.Hash] && !c.RecoveredAt.IsZero() && now.Sub(c.RecoveredAt) >= forgetAfter {
			continue
		}
		known[c.Hash] = true
		switch {
		case inError[c.Hash]:
			c.ErroredAt, c.RecoveredAt = now, time.Time{}
		case complete || out[c.Hash]:
			if c.RecoveredAt.IsZero() {
				c.RecoveredAt = now
			}
			if now.Sub(c.RecoveredAt) >= forgetAfter {
				continue
			}
		}
		kept = append(kept, c)
	}
	for _, h := range errored {
		if !known[h] {
			known[h] = true
			unreported = append(unreported, h)
		}
	}
	return kept, unreported
}

func CoverChildren(kept []CoveredChild, unreported []string, now time.Time, max int) []CoveredChild {
	out := append([]CoveredChild{}, kept...)
	for _, h := range unreported {
		out = append(out, CoveredChild{Hash: h, ErroredAt: now})
	}
	if len(out) > max {
		sort.SliceStable(out, func(i, j int) bool { return out[i].ErroredAt.After(out[j].ErroredAt) })
		out = out[:max]
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Hash < out[j].Hash })
	return out
}

func ChildErrorReport(unreported, reports, max int, subscribed bool) ChildReport {
	switch {
	case unreported <= 0:
		return ChildReportNone
	case !subscribed:
		return ChildReportNotSubscribed
	case reports >= max:
		return ChildReportCapped
	}
	return ChildReportSend
}

type NewThreadVerdict string

const (
	NewThreadAllowed NewThreadVerdict = "allowed"
	NewThreadCapped  NewThreadVerdict = "new_thread_cap"
	NewThreadTooSoon NewThreadVerdict = "new_thread_spacing"
)

func NewThreadGate(attempts, max int, sinceLast, minInterval time.Duration, any bool) NewThreadVerdict {
	switch {
	case max <= 0 || attempts >= max:
		return NewThreadCapped
	case any && sinceLast < minInterval:
		return NewThreadTooSoon
	}
	return NewThreadAllowed
}

const NewThreadPersonCountUnknown NewThreadVerdict = "person_count_unreadable"

func PersonNewThreadGate(sinceLast, minInterval time.Duration, any bool, used, max int, countKnown bool) NewThreadVerdict {
	switch {
	case !countKnown:
		return NewThreadPersonCountUnknown
	case used >= max:
		return NewThreadCapped
	case any && sinceLast < minInterval:
		return NewThreadTooSoon
	}
	return NewThreadAllowed
}

const NewThreadCapReason = "new thread cap reached: this loop has used its maximum of BB threads for handoffs; raise loop.limits.max_new_threads or retarget before resuming"

type BriefAttempts struct {
	Failed int
	LastAt time.Time
}

type BriefVerdict string

const (
	BriefAllowed    BriefVerdict = "allowed"
	BriefBackingOff BriefVerdict = "backing_off"
	BriefCapped     BriefVerdict = "capped"
)

func BriefGate(a BriefAttempts, now time.Time, max int, backoff time.Duration) BriefVerdict {
	switch {
	case a.Failed >= max:
		return BriefCapped
	case a.Failed > 0 && now.Sub(a.LastAt) < backoff:
		return BriefBackingOff
	}
	return BriefAllowed
}

func BriefRejected(a BriefAttempts, at time.Time) BriefAttempts {
	a.Failed++
	a.LastAt = at
	return a
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for ; n > 0; n /= 10 {
		s = string(rune('0'+n%10)) + s
	}
	return s
}

func classOrUnknown(c ErrorClass) ErrorClass {
	if c == "" || c == ErrNone {
		return ErrUnknown
	}
	return c
}

func returnsWithLanesWorking(in Input) bool {
	o := in.Obs
	return in.SwitchBackReady && in.ReturnKeepsLanes && o.State == Idle && !o.IdleUsageLimit && !o.ChildrenUnverified && o.Queued == 0 && o.Background == 0
}

func childrenWake(in Input) (Decision, bool) {
	switch {
	case childErrorWake(in):
		return Decision{Action: Wake, Reason: ChildErrorWakeReason, ChildErrorWake: true}, true
	case laneSettledWake(in):
		return Decision{Action: Wake, Reason: LaneSettledWakeReason, LaneSettledWake: true}, true
	case usageWarningWake(in):
		return Decision{Action: Wake, Reason: UsageWarningWakeReason, UsageWarningWake: true}, true
	case hostOverloadWake(in):
		return Decision{Action: Wake, Reason: HostOverloadWakeReason, HostOverloadWake: true}, true
	}
	return Decision{}, false
}
