// Package state owns the machine-written records in a loop's state
// directory: state.json for what the last tick knew and runs.jsonl for an
// append-only event log.
package state

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/prbacklog"
	"github.com/looptender/looptender/internal/snapshot"
)

// FileName of the state record.
const FileName = "state.json"

// LogName of the event log.
const LogName = "runs.jsonl"

// Primary is the active-target id of the loop's own agent.
const Primary = "primary"

// File is what one tick leaves for the next.
type File struct {
	// MovedAt and MovedControlAt mark the hold transfer apply leaves when it
	// finishes: when the move finished, and the control record's updatedAt
	// right after, so a later control change (a resume, a hold, a pause) shows
	// the hold is no longer the move's. They only word the hold; nothing reads
	// them to decide anything. They live here, not in control.json, because
	// older builds decode control.json strictly before a pause and would
	// refuse one with a field they do not know. A state reset clears them.
	MovedAt        *time.Time `json:"movedAt,omitempty"`
	MovedControlAt *time.Time `json:"movedControlAt,omitempty"`
	// PRBacklog is optional diagnostic evidence and notice bookkeeping, never authority.
	PRBacklog      *prbacklog.Cache `json:"prBacklog,omitempty"`
	LastPromptSend *PromptSend      `json:"lastPromptSend,omitempty"`
	// GoalCopy is the latest full goal copy sent; see GoalCopy.
	GoalCopy   *GoalCopy   `json:"goalCopy,omitempty"`
	StallRetry *StallRetry `json:"stallRetry,omitempty"`
	// SilentRetry records when the active target was first observed with an
	// expired retry notice, so its continued silence can be bounded.
	SilentRetry *SilentRetry `json:"silentRetry,omitempty"`
	// QueuedError records when the errored target was first observed with
	// messages queued that it had not dispatched, so that wait can be bounded.
	QueuedError *QueuedError `json:"queuedError,omitempty"`
	// HandoffDeferrals counts consecutive checks in which a due handoff could
	// not be confirmed within the check's time budget. ExactCut counts, per
	// fallback, consecutive exact probes stopped early by that budget.
	// FailedChecks counts consecutive recorded checks whose outcome was failed,
	// and FailedSince is when that run began.
	// NetworkDownSince is when a connectivity check first failed in the
	// current run of failures; zero once a check did not find it down.
	// RecentCheckGaps are the times between the last few checks, newest last.
	// The longest of them is the loop's usual interval, which tells a gap in
	// which no check ran from a scheduler that is simply slow.
	RecentCheckGaps []time.Duration `json:"recentCheckGapsNs,omitempty"`
	// StartedBy is the scheduler identity the last check was started with,
	// when one was supplied with tick --routine. ScheduleGaps are the
	// overdue rule's own record of the last few gaps between checks, not
	// capped as RecentCheckGaps are. CheckGapPending is a gap a dry run saw,
	// for the next real check to report. A reported gap needs no record: the
	// check that reports it saves its own time first, which ends the gap.
	// CheckFinishedAt is when the last check finished: CheckedAt is when it
	// began.
	CheckFinishedAt time.Time       `json:"checkFinishedAt,omitempty"`
	StartedBy       *Routine        `json:"startedBy,omitempty"`
	ScheduleGaps    []time.Duration `json:"scheduleGapsNs,omitempty"`
	// ScheduleWindowID names the operating window ScheduleGaps were
	// recorded under; empty for none.
	ScheduleWindowID string `json:"scheduleWindow,omitempty"`
	CheckGapPending  *Gap   `json:"checkGapPending,omitempty"`
	// ActiveSince is the earliest moment the stall clock may count from: when
	// the target was seen active again after an error or an outage, or the
	// last Git change moved forward by time in which no check ran. Zero means
	// the clock counts from the last Git change.
	ActiveSince      time.Time `json:"activeSince,omitempty"`
	NetworkDownSince time.Time `json:"networkDownSince,omitempty"`
	// NetworkVerifiedAt is when the provider was last tested directly during
	// that outage, NetworkVerifications how many times, and NetworkReportedAt
	// when the outage was last reported.
	// NetworkDistrusted says the check is no longer believed, because the
	// provider answered a probe while the check was failing. It stays set
	// until the check itself passes or the session is seen active or idle.
	NetworkVerifiedAt    time.Time `json:"networkVerifiedAt,omitempty"`
	NetworkVerifications int       `json:"networkVerifications,omitempty"`
	NetworkReportedAt    time.Time `json:"networkReportedAt,omitempty"`
	NetworkDistrusted    bool      `json:"networkDistrusted,omitempty"`
	// StartRefused records that the adapter refused to start a turn before
	// anything could reach the agent, since when, and its fixed reason. It
	// is cleared by the next send the adapter accepts or fails in any other
	// way. Nothing is counted while it stands.
	StartRefused     *StartRefused  `json:"startRefused,omitempty"`
	FailedChecks     int            `json:"failedChecks,omitempty"`
	FailedSince      time.Time      `json:"failedSince,omitempty"`
	HandoffDeferrals int            `json:"handoffDeferrals,omitempty"`
	ExactCut         map[string]int `json:"exactCut,omitempty"`
	Fingerprint      string         `json:"fingerprint,omitempty"`
	LastProgressAt   time.Time      `json:"lastProgressAt,omitempty"`
	// ProgressChangedAt is when a check last saw the repositories' fingerprint
	// change, or, with ProgressBaseline, when one first recorded it (no change
	// is known before then). Unlike LastProgressAt it is never moved forward
	// by the no-progress timeout's credits for sleep or an outage. The panel's
	// no-progress flag counts from it.
	ProgressChangedAt time.Time `json:"progressChangedAt,omitzero"`
	ProgressBaseline  bool      `json:"progressBaseline,omitempty"`
	// LastSendAttemptAt is the latest send attempt to the agent, made or
	// not: failed and unsupported sends count, as does a held-back nudge, so
	// the spacing and per-episode rules see every attempt. The JSON name is
	// the original lastWakeAt. LastSentAt excludes held-back nudges.
	LastSendAttemptAt time.Time `json:"lastWakeAt,omitempty"`
	CheckedAt         time.Time `json:"checkedAt,omitempty"`
	LastState         string    `json:"lastState,omitempty"`
	LastCheck         *Check    `json:"lastCheck,omitempty"`
	Reprompts         int       `json:"reprompts,omitempty"`
	Nudges            int       `json:"nudges,omitempty"` // since progress or the most recent turn end
	// HeldNudges is how many of Nudges were held back, not sent, because the
	// turn looked hung, and LastHeldNudgeAt when the latest was. A held-back
	// nudge sets LastSendAttemptAt as a sent one does, to keep the stall
	// rule's spacing; LastSentAt is the latest attempt that was not a
	// held-back nudge (a failed or unsupported send still counts).
	HeldNudges        int       `json:"heldNudges,omitempty"`
	LastHeldNudgeAt   time.Time `json:"lastHeldNudgeAt,omitempty"`
	LastSentAt        time.Time `json:"lastSentAt,omitempty"`
	LastRepromptAt    time.Time `json:"lastRepromptAt,omitempty"`
	StopRequestedSent bool      `json:"stopSent,omitempty"`
	// BBPath is the absolute path of the bb executable the latest check
	// started, as the system resolved the configured command. A stop or a
	// lane count run with a shorter PATH (the panel, the menu) uses it when
	// the configured command is a bare name it cannot find.
	BBPath string `json:"bbPath,omitempty"`
	// Context is the latest context-size reading of the active target's
	// conversation, with a bounded history. Diagnostic only: no decision,
	// send, allowance or hold reads it. It is cleared with the other
	// observations of a thread when the target changes.
	Context *ContextRecord `json:"context,omitempty"`
	// TurnUsage is the token counts the active target's agent reported for
	// its finished turns: the latest and per-UTC-day sums. Diagnostic only:
	// no decision, send, allowance or hold reads it. It is cleared with the
	// other observations of a target when the target changes.
	TurnUsage *TurnUsageRecord `json:"turnUsage,omitempty"`
	// LaneStop is the latest stop that covered the lanes: what it found and
	// did, by count. It is about the request in control.json's stopLanesAt.
	LaneStop *LaneStop `json:"laneStop,omitempty"`

	ActiveTarget string `json:"activeTarget,omitempty"` // "" or "primary" means the loop's own agent
	// ReapplyRoute: the loop was moved to ActiveTarget without its model and
	// effort being set on the thread (its route left the configuration). The
	// next check that acts sets them.
	ReapplyRoute bool `json:"reapplyRoute,omitempty"`
	// TargetSetBy says what put the loop on ActiveTarget: handoff,
	// new_thread, switch_back, retarget, timing or configuration. Empty in
	// state written before it existed. Usage-aware timing never moves a loop
	// off a route a handoff chose, and switch-back never returns from a route
	// timing chose.
	TargetSetBy string `json:"targetSetBy,omitempty"`
	// Timing is usage-aware timing's record: its last move, a move recorded
	// before it was made, and a person's retarget it waits on.
	Timing        *TimingRecord `json:"timing,omitempty"`
	LastHandoffAt time.Time     `json:"lastHandoffAt,omitempty"`
	Handoffs      int           `json:"handoffs,omitempty"`
	Degraded      bool          `json:"degraded,omitempty"`
	// RoutesUnreadable is true while a loop that follows the standard route
	// list cannot read it, so that beginning and ending are each reported once.
	RoutesUnreadable        bool                     `json:"routesUnreadable,omitempty"`
	DaemonConfigUnavailable *DaemonConfigUnavailable `json:"daemonConfigUnavailable,omitempty"`
	// RoutesDigest identifies the standard list this loop last read, so a
	// change to it is noted once in the loop's timeline.
	RoutesDigest string `json:"routesDigest,omitempty"`
	// ClaimUnavailable is set while checks run without a session claim
	// because there is no user state directory to keep claims in; its start
	// and end are reported once each.
	ClaimUnavailable bool `json:"claimUnavailable,omitempty"`
	// ClaimReport and StuckClaimReport carry those reports, and the report of
	// another loop's stuck claim, until each is delivered: at most three
	// attempts each.
	ClaimReport      *OnceReport `json:"claimReport,omitempty"`
	StuckClaimReport *OnceReport `json:"stuckClaimReport,omitempty"`
	// PrimaryResetsAt is when the primary's limit was reported to lift at the
	// handoff away from it; switch-back waits for it.
	PrimaryResetsAt   time.Time `json:"primaryResetsAt,omitempty"`
	LastSwitchBackTry time.Time `json:"lastSwitchBackTry,omitempty"`
	// HandoffBriefs counts rejected handoff briefs per fallback within the
	// current error episode. SwitchBackRejected counts rejected switch-back
	// briefs while the loop stays on its current fallback.
	HandoffBriefs      map[string]BriefRecord `json:"handoffBriefs,omitempty"`
	SwitchBackRejected int                    `json:"switchBackRejected,omitempty"`
	// Returns keeps, per route a handoff moved the loop down from, what
	// switch-back needs to return to it: when the loop left, the reset
	// reported then, and its failed return probes. ReturnProbes holds the
	// return probes of the last 24 hours, for the daily cap.
	Returns      map[string]ReturnRecord `json:"returns,omitempty"`
	ReturnProbes []time.Time             `json:"returnProbes,omitempty"`
	// DeclineHeldTarget is the target whose restricted turn the loop was
	// last held for. While that turn is still what the target shows, a check
	// that runs at all means a person resumed the loop, which is their
	// request for one more try. Cleared when a check sees that turn.
	DeclineHeldTarget string    `json:"declineHeldTarget,omitempty"`
	DeclineHeldAt     time.Time `json:"declineHeldAt,omitempty"`
	// Refusals is the gauge of refused turns: how often the model or
	// provider declined a turn, and how often a plain continue cleared it.
	Refusals RefusalGauge `json:"refusals,omitzero"`
	// ChildErrorsAnnounced covers the errored children the session has been
	// told about, by hash, never by ID. A child is dropped once it has stayed
	// out of error for min_wake_interval; the record is bounded.
	ChildErrorsAnnounced []decide.CoveredChild `json:"childErrorsNoticed,omitempty"`
	// ChildErrorsAnnouncedV1 is the record an earlier unreleased build wrote: a
	// plain list of hashes with no recovery time. It is read once, converted,
	// and never written again.
	ChildErrorsAnnouncedV1 []string `json:"childErrorsAnnounced,omitempty"`
	// ChildHashesKeyed is set once the child hashes in ChildErrorsAnnounced,
	// ChildErrorNoticeFor and ChildErrorReport are keyed with the loop's
	// lanes.key (LaneHash). Records written before then hold an unkeyed
	// SHA-256 of each child ID, which names the same child alike in every
	// state directory; they are rewritten under the key as the children are
	// seen again.
	ChildHashesKeyed bool `json:"childHashesKeyed,omitempty"`
	// ChildErrorNoticeFor identifies the pending announcement (the hashes not
	// yet announced) that ChildErrorNoticeAttempts rejected sends belong to.
	ChildErrorNoticeFor      string `json:"childErrorNoticeFor,omitempty"`
	ChildErrorNoticeAttempts int    `json:"childErrorNoticeAttempts,omitempty"`
	// AwaitingReported is set once a pending interaction has been reported,
	// so the person is told once, not on every tick.
	AwaitingReported bool `json:"awaitingReported,omitempty"`
	// LimitWaitReport is set while a long limit wait is in progress, so its
	// single report is not repeated by later checks or after a restart.
	LimitWaitReport *LimitWaitReport `json:"limitWaitReport,omitempty"`
	// LimitResetsAt is the structured reset of the provider limit the last
	// check waited on, when it waited on one with a reset still ahead; zero
	// otherwise. A daemon checks again at it.
	LimitResetsAt time.Time `json:"limitResetsAt,omitempty"`
	// LastTurnRetry is the last recovery made by retrying a failed turn.
	LastTurnRetry *TurnRetry `json:"lastTurnRetry,omitempty"`
	// Lanes is the record of lane recovery (bb.children.retry_errored). It
	// holds hashes of lane IDs, never the IDs.
	Lanes *LaneRecovery `json:"lanes,omitempty"`
	// SendsRecorded is the sequence of the last intended send (sends.json)
	// whose outcome this file records. An intent after it was made by a
	// check that could not save what happened.
	SendsRecorded int64 `json:"sendsRecorded,omitempty"`
	// SendRecordUnreadable says sends.json could not be read at the last
	// check, so its error is reported once. UnconfirmedReprompts counts the
	// re-prompts of this episode that were recorded and then could not be
	// confirmed as sent.
	SendRecordUnreadable bool `json:"sendRecordUnreadable,omitempty"`
	// SkipHandoffOnce: a person resumed a hold for a brief that may have
	// been delivered, to keep the loop where it is. The next check that
	// would hand off or switch back does not, once.
	SkipHandoffOnce bool `json:"skipHandoffOnce,omitempty"`
	// ResumedBriefs are the briefs a person settled with resume. A record
	// for one of them that no check settled yet is taken as settled.
	ResumedBriefs        []Brief `json:"resumedBriefs,omitempty"`
	UnconfirmedReprompts int     `json:"unconfirmedReprompts,omitempty"`
	// ResumeEpisodes counts the error episodes started by an explicit resume
	// of a held loop, and LastResumeEpisodeAt is when the latest one was.
	// Each is a fresh allowance of re-prompts and nudges granted by a person
	// or by the owning agent, so the count is shown in status.
	ResumeEpisodes      int       `json:"resumeEpisodes,omitempty"`
	LastResumeEpisodeAt time.Time `json:"lastResumeEpisodeAt,omitempty"`
	// ErrorTurnSeen is a hash of the turn the latest errored check saw an
	// error end, "" when that check could not name it or no errored check
	// has been seen since the episode ended; ErrorTurnTarget is the target
	// that check observed. TurnRestarted: the current
	// episode has already been started over once because the session worked
	// and failed again between two checks; it is cleared only when the
	// episode ends on recovery evidence. TurnEpisodes counts those restarts
	// and LastTurnEpisodeAt is when the latest was, for status.
	ErrorTurnSeen     string    `json:"errorTurnSeen,omitempty"`
	ErrorTurnTarget   string    `json:"errorTurnTarget,omitempty"`
	TurnRestarted     bool      `json:"turnRestarted,omitempty"`
	TurnEpisodes      int       `json:"turnEpisodes,omitempty"`
	LastTurnEpisodeAt time.Time `json:"lastTurnEpisodeAt,omitzero"`
	// HungTurn watches an active turn through a network outage for signs
	// that it hung. See the supervisor's hungTurn.
	HungTurn *HungTurn `json:"hungTurn,omitempty"`
	// TurnRetryNoOps counts consecutive checks in which the provider answered
	// that a retry was already queued while it reported nothing queued.
	TurnRetryNoOps int `json:"turnRetryNoOps,omitempty"`
	// NewThreads holds the thread created for each candidate with
	// bb.new_thread. NewThreadsCreated counts, for
	// loop.limits.max_new_threads, every creation that produced a thread or
	// whose outcome is unknown; only one proven never to have reached BB is
	// not counted. LastNewThreadAt is when the latest counted one was asked
	// for. NewThreadIntent is a creation whose outcome is not yet recorded.
	NewThreads        map[string]CreatedThread `json:"newThreads,omitempty"`
	NewThreadsCreated int                      `json:"newThreadsCreated,omitempty"`
	LastNewThreadAt   time.Time                `json:"lastNewThreadAt,omitempty"`
	NewThreadIntent   *NewThreadIntent         `json:"newThreadIntent,omitempty"`
	// PendingOwnerMove is loop ownership that is to follow a move the
	// supervisor made, saved here before control.json is changed so a
	// crash in between is completed by the next check.
	PendingOwnerMove *OwnerMove `json:"pendingOwnerMove,omitempty"`
	// ChildMove is the move of the left conversation's direct children to
	// the thread that took over, for a handoff the supervisor made. It is
	// saved before the first child is moved and after each one, and kept
	// once done so status can show it, until the next such handoff.
	ChildMove *ChildMove `json:"childMove,omitempty"`
	// ChildSuccessors records the successor threads created to replace
	// child lanes blocked on another provider, for the coordinator thread
	// they were created under; ChildSuccessorsCreated counts, over the
	// loop's life, every creation not proven refused.
	ChildSuccessors        *ChildSuccessors `json:"childSuccessors,omitempty"`
	ChildSuccessorsCreated int              `json:"childSuccessorsCreated,omitempty"`
	// ChildErrorReport is set while any child of the supervised thread is in
	// error, so its report is not repeated by later checks or after a restart.
	ChildErrorReport *ChildErrorReport `json:"childErrorReport,omitempty"`
	// IdleSpacing is the record of loop.progress.idle_spacing. Nil while the
	// key is off, after a check that saw the session in error, and before the
	// first idle wake.
	IdleSpacing *IdleSpacing `json:"idleSpacing,omitempty"`
	// IdleSpacedDays counts the checks that spaced an idle wake, per UTC day
	// and fixed reason code, newest last and at most IdleSpacedDaysKept days.
	// It is diagnostic history only: no decision reads it.
	IdleSpacedDays []IdleSpacedDay `json:"idleSpacedDays,omitempty"`
	// ContextSent is the record of loop.prompt_context: digests of the
	// supervision context last sent, never its text. Nil while the key is off
	// and before the first send that carried the context.
	ContextSent *ContextSent `json:"contextSent,omitempty"`
}

// ContextSent records the supervision context block last sent with an
// adapter call that returned without error. Digest covers the block's
// content, leaving out the figures that change with every send or with the
// clock (counts used and remaining, time remaining, whether inside the
// window now), and the time of the last saved control change. It holds no
// identifier and no text.
type ContextSent struct {
	Digest string    `json:"digest"`
	At     time.Time `json:"at"`
	Bytes  int       `json:"bytes"`
}

// IdleSpacedDay is one UTC day of IdleSpacedDays. Day is YYYY-MM-DD.
type IdleSpacedDay struct {
	Day    string         `json:"day"`
	Counts map[string]int `json:"counts"`
}

// IdleSpacedDaysKept bounds IdleSpacedDays.
const IdleSpacedDaysKept = 31

// CountIdleSpaced adds one spaced idle wake under a fixed reason code to the
// day of at, dropping the oldest days past the bound. A clock that moved back
// counts into the newest day on record rather than reordering the history.
func (f *File) CountIdleSpaced(code string, at time.Time) {
	day := at.UTC().Format(time.DateOnly)
	n := len(f.IdleSpacedDays)
	if n == 0 || f.IdleSpacedDays[n-1].Day < day {
		f.IdleSpacedDays = append(f.IdleSpacedDays, IdleSpacedDay{Day: day, Counts: map[string]int{}})
		n++
	}
	last := &f.IdleSpacedDays[n-1]
	if last.Counts == nil {
		last.Counts = map[string]int{}
	}
	last.Counts[code]++
	if n > IdleSpacedDaysKept {
		f.IdleSpacedDays = slices.Clone(f.IdleSpacedDays[n-IdleSpacedDaysKept:])
	}
}

// IdleSpacedTotal is the number of spaced idle wakes on record.
func (f File) IdleSpacedTotal() int {
	total := 0
	for _, d := range f.IdleSpacedDays {
		for _, c := range d.Counts {
			total += c
		}
	}
	return total
}

// IdleSpacing records the last idle wake for the idle spacing rule. Facts is
// a digest of the structured facts the rule watches, taken at that wake; it
// holds no identifier or text. Unchanged counts consecutive idle wakes, up to
// and including that one, sent with no change to those facts since the one
// before. WaitUntil and Wait are set by a check that spaced the next idle
// wake: when it is due and the fixed code of why it waits.
type IdleSpacing struct {
	LastWakeAt time.Time `json:"lastWakeAt"`
	Facts      string    `json:"facts"`
	Unchanged  int       `json:"unchanged"`
	WaitUntil  time.Time `json:"waitUntil,omitzero"`
	Wait       string    `json:"wait,omitempty"`
}

// ChildErrorReport outcomes; the first three mean what the limit-wait ones do.
const (
	ChildReportRequested     = "requested"
	ChildReportFailed        = "delivery_failed"
	ChildReportNotSubscribed = "not_subscribed"
	ChildReportCapped        = "capped" // newly errored children were seen after the episode's last report
)

// ChildErrorReport describes the owner reports for one episode of errored
// children: from the first child seen in error until every covered child has
// been out of error long enough to be forgotten. Children holds hashes, never
// child IDs, and is bounded.
type ChildErrorReport struct {
	Children   []decide.CoveredChild `json:"children,omitempty"`
	Reports    int                   `json:"reports,omitempty"` // report attempts in this episode
	Outcome    string                `json:"outcome"`
	DetectedAt time.Time             `json:"detectedAt"`
	// What the detecting check saw. Complete is false when the child listing
	// was incomplete, so the counts are lower bounds.
	Errored  int  `json:"errored"`
	Running  int  `json:"running"`
	Complete bool `json:"complete"`
}

// LaneRecovery is what the supervisor remembers about the lanes of the
// current target, for bb.children.retry_errored. Every key is a hash of a
// lane ID keyed with the loop's lanes.key (LaneHash); no ID, title or text
// is stored.
type LaneRecovery struct {
	// SeenActive is when each lane was last seen working. A lane absent from
	// it is never retried.
	SeenActive map[string]time.Time `json:"seenActive,omitempty"`
	// Retries holds the lanes that were retried or looked at and not yet forgotten.
	Retries map[string]LaneRetry `json:"retries,omitempty"`
	// EpisodeRetries counts retries in the current episode: since the last
	// check at which no lane was still being recovered (retried and not
	// given up). A given-up lane does not keep an episode open.
	EpisodeRetries int `json:"episodeRetries,omitempty"`
	// Reports counts child_recovery reports in the same episode.
	Reports int `json:"reports,omitempty"`
	// Blocked says why no lane can be retried at all for now: the provider
	// has no turn retry ("unsupported") or the sends left are kept for the
	// supervised session ("send_allowance"). While it is set no lane is
	// withheld from the notice to the session.
	Blocked string `json:"blocked,omitempty"`
	// Deferred lists lanes the last check did not reach for lack of time;
	// the next check takes them first.
	Deferred []string `json:"deferred,omitempty"`
	// Last summarizes the latest check that did lane work, for status.
	Last *LaneCheck `json:"last,omitempty"`
}

// LaneRetry is one lane's record.
type LaneRetry struct {
	Attempts int       `json:"attempts,omitempty"`
	LastAt   time.Time `json:"lastAt,omitempty"`
	// LookedAt is when the lane was last inspected and left alone. It spaces
	// inspections the way LastAt spaces retries.
	LookedAt time.Time `json:"lookedAt,omitempty"`
	// NoOps counts consecutive retries the provider answered without doing
	// anything. Three and the lane is given up.
	NoOps int `json:"noOps,omitempty"`
	// DayStart and DayRetries count the lane's retries in a 24-hour window
	// that outlasts a recovery, so a lane that fails again an hour after
	// each retry is bounded.
	DayStart   time.Time `json:"dayStart,omitempty"`
	DayRetries int       `json:"dayRetries,omitempty"`
	// Outcome is the provider's answer to the last retry, or the reason the
	// lane was last not retried.
	Outcome string `json:"outcome,omitempty"`
	GivenUp bool   `json:"givenUp,omitempty"`
	// Reported: a child_recovery report has covered this lane's give-up or
	// its failure class.
	Reported bool `json:"reported,omitempty"`
	// HealthySince is when the lane was first seen out of error since its
	// last failure. The record is dropped once that has lasted
	// progress.min_wake_interval.
	HealthySince time.Time `json:"healthySince,omitempty"`
}

// LaneCheck is the lane work of one check. Counts only.
type LaneCheck struct {
	At       time.Time `json:"at"`
	Retried  int       `json:"retried,omitempty"`
	Deferred int       `json:"deferred,omitempty"`
	GivenUp  int       `json:"givenUp,omitempty"`
	// NotRetried counts lanes looked at and left alone, by reason.
	NotRetried map[string]int `json:"notRetried,omitempty"`
	// Waiting is "network" when the connectivity check failed.
	Waiting string `json:"waiting,omitempty"`
}

// TurnRetry records the last time a failed turn was retried by reference
// instead of being prompted again. Outcome is the provider's structured
// result, or "refused" when it refused or could not be read. It is saved with
// the completed check and proves neither delivery nor that the turn ran.
type TurnRetry struct {
	CheckAt time.Time `json:"checkAt"`
	Target  string    `json:"target"`
	Outcome string    `json:"outcome"`
	Attempt int       `json:"attempt,omitempty"`
}

// LimitWaitReport outcomes.
const (
	LimitWaitRequested     = "requested"       // saved before sending; the send was started or returned without error, receipt unverified
	LimitWaitFailed        = "delivery_failed" // the one attempt failed and is not retried
	LimitWaitNotSubscribed = "not_subscribed"  // report.events does not include limit_wait
)

// LimitWaitReport describes the one report attempt for a wait on a provider
// limit whose reset is further away than errors.report_wait_after. Target is
// the configured alias, as elsewhere in this private file.
type LimitWaitReport struct {
	Target     string    `json:"target"`
	ResetsAt   time.Time `json:"resetsAt"`
	DetectedAt time.Time `json:"detectedAt"`
	Outcome    string    `json:"outcome"`
	// Reason is why no handoff was possible: limit_failover_disabled,
	// limit_no_fallback or limit_refusal_unrecovered. Empty in a record
	// saved by an earlier build.
	Reason string `json:"reason,omitempty"`
	// ReportSection is "none" when the loop had no report section when the
	// wait was recorded, "present" when it had one, and empty in a record
	// saved by an earlier build.
	ReportSection string `json:"reportSection,omitempty"`
	// Reports counts report attempts in this wait, including this one.
	Reports int `json:"reports,omitempty"`
}

// CreatedThread is the BB thread created for a handoff to a candidate with
// bb.new_thread. It is that candidate's thread until a later handoff to the
// same candidate creates another.
type CreatedThread struct {
	Thread    string    `json:"thread"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"createdAt"`
	// From is the target alias the loop left; Continues is that target's BB
	// thread, when it has one.
	From      string `json:"from"`
	Continues string `json:"continues,omitempty"`
}

// OwnerMove is ownership following a move the supervisor made: from the
// thread it left, at the generation read before the move, to the thread it
// moved to. It is applied only while control.json still shows From at
// FromGeneration.
type OwnerMove struct {
	From           string    `json:"from"`
	FromGeneration uint64    `json:"fromGeneration"`
	To             string    `json:"to"`
	Reason         string    `json:"reason"`
	At             time.Time `json:"at"`
}

// ChildMove records moving the direct children of From to To. Remaining
// lists the children still to move; Listed says From's children were listed
// (Remaining is then authoritative). Moved, Failed and Skipped count
// children moved and confirmed, given up on after MaxChildMoveAttempts, and
// left because they were archived or beyond MaxMovedChildren.
type ChildMove struct {
	From string `json:"from"`
	To   string `json:"to"`
	// Transfer is the transfer apply identity (move_…) for a move made
	// by transfer apply; Candidate is then empty. A move with neither does
	// not belong to anything and is never run.
	Transfer string `json:"transfer,omitempty"`
	// Left records that transfer apply was told to leave the children
	// where they are: nothing is moved for that transfer.
	Left      bool           `json:"left,omitempty"`
	Candidate string         `json:"candidate"`
	At        time.Time      `json:"at"`
	Listed    bool           `json:"listed,omitempty"`
	Remaining []string       `json:"remaining,omitempty"`
	Attempts  map[string]int `json:"attempts,omitempty"`
	// MovedIDs are the children confirmed moved: the only ones a
	// handoff's successor threads may replace.
	MovedIDs []string `json:"movedIds,omitempty"`
	Moved    int      `json:"moved,omitempty"`
	Failed   int      `json:"failed,omitempty"`
	Skipped  int      `json:"skipped,omitempty"`
	Done     bool     `json:"done,omitempty"`
}

// ChildSuccessors is the replacement of blocked child lanes under one
// coordinator thread. Replaced maps an old child to its successor; Intent is
// a creation whose outcome is not yet recorded. Created counts this
// coordinator's creations, for the per-run cap.
type ChildSuccessors struct {
	Coordinator string                    `json:"coordinator"`
	Provider    string                    `json:"provider"`
	Created     int                       `json:"created,omitempty"`
	Replaced    map[string]ChildSuccessor `json:"replaced,omitempty"`
	Intent      *ChildSuccessorIntent     `json:"intent,omitempty"`
	// SkippedRun and SkippedLife count, from the last run, the blocked
	// lanes left without a successor at the per-handoff and lifetime caps.
	SkippedRun  int `json:"skippedRun,omitempty"`
	SkippedLife int `json:"skippedLife,omitempty"`
	// Done records that a handoff's run made its one complete pass under
	// this coordinator; it is not run again.
	Done bool `json:"done,omitempty"`
	// InspectFailures counts, per child, passes in which it could not be
	// inspected; at MaxSuccessorInspectFailures it is skipped for good.
	InspectFailures map[string]int `json:"inspectFailures,omitempty"`
}

// MaxSuccessorInspectFailures bounds the passes a child that cannot be
// inspected keeps a successor run open.
const MaxSuccessorInspectFailures = 3

// Uninspectable counts the children skipped for good because they could
// never be inspected.
func (c *ChildSuccessors) Uninspectable() int {
	if c == nil {
		return 0
	}
	n := 0
	for _, v := range c.InspectFailures {
		if v >= MaxSuccessorInspectFailures {
			n++
		}
	}
	return n
}

// ChildSuccessor is the thread created to continue one blocked child.
type ChildSuccessor struct {
	Thread string    `json:"thread"`
	Title  string    `json:"title"`
	At     time.Time `json:"at"`
}

// ChildSuccessorIntent is saved, and counted, before a successor is created,
// so a crash or an unclear answer is settled by looking for its title.
type ChildSuccessorIntent struct {
	Child       string    `json:"child"`
	Title       string    `json:"title"`
	Project     string    `json:"project"`
	Environment string    `json:"environment"`
	RequestedAt time.Time `json:"requestedAt"`
	// Asked is saved just before bb is asked to create the thread. An
	// intent without it was never asked; NotStarted records that the bb
	// CLI could not be started. Either, with no thread under the title,
	// proves nothing was created.
	Asked      bool `json:"asked,omitempty"`
	NotStarted bool `json:"notStarted,omitempty"`
}

// Replaced reports whether a child lane has a successor on record.
func (f File) Replaced(child string) bool {
	if f.ChildSuccessors == nil {
		return false
	}
	_, ok := f.ChildSuccessors.Replaced[child]
	return ok
}

// MaxMovedChildren bounds the children moved for one handoff, and
// MaxChildMoveAttempts the attempts for one child.
const (
	MaxMovedChildren     = 50
	MaxChildMoveAttempts = 3
)

// NewThreadIntent is saved before a thread is created and cleared once the
// outcome is known, so a crash or a restart in between can find the thread by
// its title and never create a second one for the same handoff.
type NewThreadIntent struct {
	Candidate   string    `json:"candidate"`
	Title       string    `json:"title"`
	Project     string    `json:"project"`
	Environment string    `json:"environment"`
	From        string    `json:"from"`
	Continues   string    `json:"continues,omitempty"`
	Reason      string    `json:"reason,omitempty"`
	RequestedAt time.Time `json:"requestedAt"`
	// NotStarted records that the bb CLI could not be started for the spawn,
	// so the hold can say so. The outcome is still treated as unknown.
	NotStarted bool `json:"notStarted,omitempty"`
}

// CreatedThreadFor returns the thread created for a candidate, or "".
func (f File) CreatedThreadFor(candidate string) string {
	return f.NewThreads[candidate].Thread
}

// CandidateAgent returns the candidate's agent as it can be used right now.
// A candidate that starts a new thread at handoff has no thread in its
// configuration: its thread is the one created for it, and ok is false until
// there is one. Every other candidate is returned unchanged.
func (f File) CandidateAgent(c config.Candidate) (a config.Agent, ok bool) {
	a = c.Agent
	if a.Adapter != "bb" || a.BB == nil || !a.BB.NewThread {
		return a, true
	}
	thread := f.CreatedThreadFor(c.ID)
	if thread == "" {
		return a, false
	}
	target := *a.BB
	target.Thread = thread
	a.BB = &target
	return a, true
}

// OnceReport is a report keepgoing sends once per episode: Key names the
// episode, and a failed delivery is tried again, at most MaxOnceAttempts
// times in all, unless the reporter forbids retry after an uncertain delivery.
type OnceReport struct {
	Key          string `json:"key"`
	Attempts     int    `json:"attempts"`
	Sent         bool   `json:"sent"`
	RetryStopped bool   `json:"retryStopped,omitempty"`
}

// MaxOnceAttempts bounds the deliveries of one OnceReport.
const MaxOnceAttempts = 3

// BriefRecord is one target's rejected takeover briefs.
type BriefRecord struct {
	Failed int       `json:"failed"`
	LastAt time.Time `json:"lastAt"`
}

// ClearChildErrors forgets what was announced about errored children. They
// belong to one thread, so it is called whenever the loop's target changes.
func (f *File) ClearChildErrors() {
	f.ChildErrorsAnnounced, f.ChildErrorsAnnouncedV1, f.ChildErrorNoticeFor, f.ChildErrorNoticeAttempts = nil, nil, "", 0
	f.ChildErrorReport = nil
	// The lanes belong to the conversation that was left, and so does its
	// context reading.
	f.Lanes = nil
	f.Context = nil
	f.TurnUsage = nil
}

// ContextRecord is the context-size readings of one target's conversation,
// as its provider reported them: the latest, one summary per UTC day and the
// last few readings. It is bounded: at most ContextDaysKept days and
// ContextRecentKept readings, oldest dropped first. Diagnostic only.
type ContextRecord struct {
	// Version is the record's layout, ContextVersion.
	Version int              `json:"version"`
	Target  string           `json:"target"`
	Latest  ContextReading   `json:"latest"`
	Days    []ContextDay     `json:"days,omitempty"`   // oldest first
	Recent  []ContextReading `json:"recent,omitempty"` // oldest first
	// TurnEndsTracked says the build that wrote the latest reading also
	// keeps TurnEndSeenAt. TurnEndSeenAt is the last check that saw this
	// target's turn end, the check of a turn-end reading included; zero
	// when none has since the record began. Together with lastSentAt they
	// show whether a turn has run since the latest reading.
	TurnEndsTracked bool      `json:"turnEndsTracked,omitempty"`
	TurnEndSeenAt   time.Time `json:"turnEndSeenAt,omitzero"`
	// HandoffProposed is the handoff proposal already made for this
	// conversation: the propose_handoff_at_tokens threshold and the reading
	// that first reached it. Nil when none is outstanding. It is cleared
	// when a reading falls to the re-arm level, and goes with the record
	// when the target changes. Diagnostic only, like the readings.
	HandoffProposed *ContextHandoff `json:"handoffProposed,omitempty"`
}

// ContextHandoff is one handoff proposal: the threshold it was made for and
// the reading that crossed it.
type ContextHandoff struct {
	Threshold  int64     `json:"threshold"`
	UsedTokens int64     `json:"usedTokens"`
	At         time.Time `json:"at"`
}

// ContextReading is one reading. Estimated says the provider marked the
// figures as an estimate. At is when the check read it.
type ContextReading struct {
	UsedTokens   int64     `json:"usedTokens"`
	WindowTokens int64     `json:"windowTokens"`
	Estimated    bool      `json:"estimated"`
	At           time.Time `json:"at"`
}

// ContextDay summarizes the readings of one UTC day: the lowest, highest and
// last used tokens, the last window, how many readings, and whether any of
// them was marked as an estimate.
type ContextDay struct {
	Day          string `json:"day"` // 2006-01-02, UTC
	Lowest       int64  `json:"lowest"`
	Highest      int64  `json:"highest"`
	Last         int64  `json:"last"`
	WindowTokens int64  `json:"windowTokens"`
	Count        int    `json:"count"`
	Estimated    bool   `json:"estimated"`
}

// Bounds and layout of ContextRecord.
const (
	ContextVersion    = 1
	ContextDaysKept   = 31
	ContextRecentKept = 8
)

// NoteTurnEnd records that a check saw target's turn end, on the context
// record of that target. With no record there is no reading it could make
// out of date.
func (f *File) NoteTurnEnd(target string, at time.Time) {
	if f.Context != nil && f.Context.Target == target {
		f.Context.TurnEndSeenAt = at
	}
}

// NoteContext adds a reading of target's conversation. A record of another
// target is replaced, not merged: readings belong to one conversation.
func (f *File) NoteContext(target string, r ContextReading) {
	if f.Context == nil || f.Context.Target != target {
		f.Context = &ContextRecord{Target: target}
	}
	c := f.Context
	c.Version, c.Latest, c.TurnEndsTracked = ContextVersion, r, true
	c.Recent = append(c.Recent, r)
	if n := len(c.Recent) - ContextRecentKept; n > 0 {
		c.Recent = append([]ContextReading(nil), c.Recent[n:]...)
	}
	day := r.At.UTC().Format("2006-01-02")
	i := sort.Search(len(c.Days), func(i int) bool { return c.Days[i].Day >= day })
	if i == len(c.Days) || c.Days[i].Day != day {
		c.Days = append(c.Days, ContextDay{})
		copy(c.Days[i+1:], c.Days[i:])
		c.Days[i] = ContextDay{Day: day, Lowest: r.UsedTokens, Highest: r.UsedTokens}
	}
	d := &c.Days[i]
	d.Lowest, d.Highest = min(d.Lowest, r.UsedTokens), max(d.Highest, r.UsedTokens)
	d.Last, d.WindowTokens, d.Count = r.UsedTokens, r.WindowTokens, d.Count+1
	d.Estimated = d.Estimated || r.Estimated
	if n := len(c.Days) - ContextDaysKept; n > 0 {
		c.Days = append([]ContextDay(nil), c.Days[n:]...)
	}
}

// TurnUsageRecord is the token counts one target's agent reported for its
// finished turns: the latest turn and one sum per UTC day of the checks that
// recorded them. It is bounded: at most TurnUsageDaysKept days, oldest
// dropped first. Each turn is counted once, by its identity. Diagnostic only.
type TurnUsageRecord struct {
	// Version is the record's layout, TurnUsageVersion.
	Version int              `json:"version"`
	Target  string           `json:"target"`
	Latest  TurnUsageReading `json:"latest"`
	Days    []TurnUsageDay   `json:"days,omitempty"` // oldest first
}

// TurnUsageReading is one turn's counts. Turn is the runner's opaque identity
// of the turn; At is when a check recorded it. A nil count was not reported.
type TurnUsageReading struct {
	Turn            string    `json:"turn"`
	At              time.Time `json:"at"`
	Input           *int64    `json:"inputTokens,omitempty"`
	CachedInput     *int64    `json:"cachedInputTokens,omitempty"`
	CacheWriteInput *int64    `json:"cacheWriteInputTokens,omitempty"`
	Output          *int64    `json:"outputTokens,omitempty"`
	ReasoningOutput *int64    `json:"reasoningOutputTokens,omitempty"`
}

// TurnUsageDay sums the turns recorded on one UTC day. Turns is how many;
// each count says how many of those turns reported it, so a count some
// turns left out is never read as their total.
type TurnUsageDay struct {
	Day             string       `json:"day"` // 2006-01-02, UTC
	Turns           int          `json:"turns"`
	Input           TurnUsageSum `json:"inputTokens"`
	CachedInput     TurnUsageSum `json:"cachedInputTokens"`
	CacheWriteInput TurnUsageSum `json:"cacheWriteInputTokens"`
	Output          TurnUsageSum `json:"outputTokens"`
	ReasoningOutput TurnUsageSum `json:"reasoningOutputTokens"`
}

// TurnUsageSum is the total of one count over the turns that reported it.
type TurnUsageSum struct {
	Tokens int64 `json:"tokens"`
	Turns  int   `json:"turns"`
}

func (s *TurnUsageSum) add(n *int64) {
	if n != nil {
		s.Tokens += *n
		s.Turns++
	}
}

// Bounds and layout of TurnUsageRecord.
const (
	TurnUsageVersion  = 1
	TurnUsageDaysKept = 31
)

// NoteTurnUsage adds a finished turn of target. A turn already recorded as
// the latest is not counted again, and a record of another target is
// replaced, not merged. It reports whether the record changed.
func (f *File) NoteTurnUsage(target string, r TurnUsageReading) bool {
	if r.Turn == "" {
		return false
	}
	if f.TurnUsage == nil || f.TurnUsage.Target != target {
		f.TurnUsage = &TurnUsageRecord{Target: target}
	}
	u := f.TurnUsage
	if u.Latest.Turn == r.Turn {
		return false
	}
	u.Version, u.Latest = TurnUsageVersion, r
	day := r.At.UTC().Format("2006-01-02")
	i := sort.Search(len(u.Days), func(i int) bool { return u.Days[i].Day >= day })
	if i == len(u.Days) || u.Days[i].Day != day {
		u.Days = append(u.Days, TurnUsageDay{})
		copy(u.Days[i+1:], u.Days[i:])
		u.Days[i] = TurnUsageDay{Day: day}
	}
	d := &u.Days[i]
	d.Turns++
	d.Input.add(r.Input)
	d.CachedInput.add(r.CachedInput)
	d.CacheWriteInput.add(r.CacheWriteInput)
	d.Output.add(r.Output)
	d.ReasoningOutput.add(r.ReasoningOutput)
	if n := len(u.Days) - TurnUsageDaysKept; n > 0 {
		u.Days = append([]TurnUsageDay(nil), u.Days[n:]...)
	}
	return true
}

// ReturnRecord is one route's switch-back record.
type ReturnRecord struct {
	LeftAt   time.Time `json:"leftAt,omitempty"`
	ResetsAt time.Time `json:"resetsAt,omitempty"`
	Failed   int       `json:"failed,omitempty"`
	LastTry  time.Time `json:"lastTry,omitempty"`
	// Rejected counts switch-back briefs this route did not accept, and
	// Declined is set when the provider refused or restricted its return
	// probe. Either can stop returns to this route alone; a person's
	// resume or the next time the loop leaves the route clears them.
	Rejected int  `json:"rejected,omitempty"`
	Declined bool `json:"declined,omitempty"`
}

// NoteLeftRoute records that a handoff moved the loop off id at at, with the
// reset its provider reported (zero when none). Earlier failures of id no
// longer count.
func (f *File) NoteLeftRoute(id string, at, resetsAt time.Time) {
	if f.Returns == nil {
		f.Returns = map[string]ReturnRecord{}
	}
	f.Returns[id] = ReturnRecord{LeftAt: at, ResetsAt: resetsAt}
}

// NoteReturnProbe counts a return probe of id at at against the daily cap
// and, when it failed, against id's backoff.
func (f *File) NoteReturnProbe(id string, at time.Time, ok bool) {
	f.ReturnProbes = append(f.returnProbesSince(at.Add(-24*time.Hour)), at)
	if f.Returns == nil {
		f.Returns = map[string]ReturnRecord{}
	}
	r := f.Returns[id]
	r.LastTry = at
	if !ok {
		r.Failed++
	}
	f.Returns[id] = r
}

// SpaceReturn spaces the next return to id from at, as one failed probe
// would, without counting a probe against the daily cap.
func (f *File) SpaceReturn(id string, at time.Time) {
	if f.Returns == nil {
		f.Returns = map[string]ReturnRecord{}
	}
	r := f.Returns[id]
	r.LastTry, r.Failed = at, max(r.Failed, 1)
	f.Returns[id] = r
}

// NoteReturnRejected counts a switch-back brief id did not accept, or,
// with declined, records that the provider refused or restricted its probe.
func (f *File) NoteReturnRejected(id string, declined bool) {
	if f.Returns == nil {
		f.Returns = map[string]ReturnRecord{}
	}
	r := f.Returns[id]
	if declined {
		r.Declined = true
	} else {
		r.Rejected++
	}
	f.Returns[id] = r
}

// ReturnProbesInDay counts return probes in the 24 hours before at.
func (f *File) ReturnProbesInDay(at time.Time) int {
	return len(f.returnProbesSince(at.Add(-24 * time.Hour)))
}

func (f *File) returnProbesSince(from time.Time) []time.Time {
	var kept []time.Time
	for _, p := range f.ReturnProbes {
		if p.After(from) {
			kept = append(kept, p)
		}
	}
	return kept
}

// ClearBriefs starts a new episode for handoff and switch-back briefs.
func (f *File) ClearBriefs() {
	f.HandoffBriefs, f.SwitchBackRejected = nil, 0
	f.ClearDeferrals()
}

// RetryRepaired is what every explicit resume does, held or not: a fallback
// or a primary that was repaired gets fresh takeover briefs, and a
// child-error notice that was given up is tried again.
func (f *File) RetryRepaired() {
	f.ChildErrorNoticeAttempts = 0
	f.ClearBriefs()
	for id, r := range f.Returns {
		r.Rejected, r.Declined = 0, false
		f.Returns[id] = r
	}
}

// NewEpisode starts a new error episode because a person resumed a loop that
// a check had held for a spent per-episode allowance. On top of RetryRepaired it clears what is counted per episode or per
// stalled turn: re-prompts and their backoff, nudges and the silent-retry
// clock. It counts itself, so status can show how often it has happened.
// It never touches a loop-wide limit: sends used, the deadline, the
// no-progress ledger and the new-thread cap live elsewhere and stay spent.
// Nor does it touch TurnRetryNoOps, which counts a provider that keeps
// answering a turn retry with nothing to do, whoever resumed.
func (f *File) NewEpisode(at time.Time) {
	f.Reprompts, f.LastRepromptAt, f.Nudges = 0, time.Time{}, 0
	f.SilentRetry, f.QueuedError = nil, nil
	f.RetryRepaired()
	f.ResumeEpisodes++
	f.LastResumeEpisodeAt = at
}

// ClearDeferrals forgets handoffs put off for lack of time.
func (f *File) ClearDeferrals() {
	f.HandoffDeferrals, f.ExactCut = 0, nil
}

// SilentRetry is target-scoped and cleared as soon as the target is not both
// active and carrying an expired retry notice.
type SilentRetry struct {
	Target string    `json:"target"`
	Since  time.Time `json:"since"`
}

// QueuedError is target-scoped and cleared as soon as the target is not both
// in error and holding queued messages.
type QueuedError struct {
	Target string    `json:"target"`
	Since  time.Time `json:"since"`
}

// StallRetry is a target-scoped grace period for ordinary stall nudges only.
// It never replaces Git evidence or refunds loop-wide allowances.
type StallRetry struct {
	Target    string    `json:"target"`
	Waiting   bool      `json:"waiting"`
	ResumedAt time.Time `json:"resumedAt,omitempty"`
}

// Check records a completed tick's decision and outcome, not a live session
// status. It contains no prompts, provider output, or raw error text.
type Check struct {
	At             time.Time `json:"at"`
	Version        string    `json:"version,omitempty"`
	Target         string    `json:"target"`
	ObservedTarget string    `json:"observedTarget,omitempty"`
	ObservedState  string    `json:"observedState"`
	AwaitingInput  bool      `json:"awaitingInput,omitempty"`
	// RetrySignal is "expired" when the check saw a stale provider retry
	// notice and stopped honoring it, "declined" when the provider's retry
	// service had declined to retry the failure; empty otherwise.
	RetrySignal string `json:"retrySignal,omitempty"`
	// ErroredChildren is how many direct child threads were in error.
	// ErroredChildrenPartial: child discovery was incomplete, so the count is
	// a lower bound. ChildErrorNoticeStopped: the notice was given up after
	// repeated rejected sends.
	ErroredChildren         int    `json:"erroredChildren,omitempty"`
	ErroredChildrenPartial  bool   `json:"erroredChildrenPartial,omitempty"`
	ChildErrorNoticeStopped bool   `json:"childErrorNoticeStopped,omitempty"`
	Action                  string `json:"action"`
	Reason                  string `json:"reason"`
	Outcome                 string `json:"outcome"` // succeeded, failed, or dry_run
	DryRun                  bool   `json:"dryRun,omitempty"`
	// ConfigUnavailable is set on a stop carried out from the last
	// configuration a daemon read, because a file it was read from could no
	// longer be read.
	ConfigUnavailable *ConfigUnavailable `json:"configUnavailable,omitempty"`
}

// ConfigUnavailable says a check ran from the last configuration read, at
// LastReadAt, because a file it was read from could no longer be read.
type ConfigUnavailable struct {
	LastReadAt time.Time `json:"lastReadAt"`
}

// Target returns the active target id, defaulting to primary.
func (f File) Target() string {
	if f.ActiveTarget == "" {
		return Primary
	}
	return f.ActiveTarget
}

// Load reads state.json; a missing file is an empty record.
func Load(stateDir string) (File, error) {
	var f File
	// Status readers poll this file while a daemon replaces it. Open it so a
	// reader never makes the writer's replacement fail (Windows).
	r, err := snapshot.OpenRecord(filepath.Join(stateDir, FileName))
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	b, err := io.ReadAll(r)
	r.Close()
	if err != nil {
		return f, err
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return File{}, fmt.Errorf("%s: %w", FileName, err)
	}
	if f.LastPromptSend != nil && !f.LastPromptSend.Valid() {
		f.LastPromptSend = nil
	}
	if f.GoalCopy != nil && !f.GoalCopy.Valid() {
		f.GoalCopy = nil
	}
	return f, nil
}

// Save writes state.json atomically with owner-only permissions.
func Save(stateDir string, f File) error {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	path := filepath.Join(stateDir, FileName)
	tmp, err := os.CreateTemp(stateDir, "."+FileName+"-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := snapshot.Write(tmp, append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	// This record is what stops a stop or prompt being repeated. Sync it
	// before publishing, as the send ledger does. Not a power-loss guarantee.
	if err := snapshot.Sync(tmp); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return snapshot.Replace(name, path)
}

// Event is one line of runs.jsonl.
type Event struct {
	At     time.Time `json:"at"`
	Loop   string    `json:"loop"`
	Event  string    `json:"event"`
	Action string    `json:"action,omitempty"`
	Reason string    `json:"reason,omitempty"`
	State  string    `json:"state,omitempty"`
	Target string    `json:"target,omitempty"`
	Error  string    `json:"error,omitempty"`
	// Outcome of a tick: succeeded, failed or dry_run.
	Outcome string         `json:"outcome,omitempty"`
	Extra   map[string]any `json:"extra,omitempty"`
}

// Append adds an event to runs.jsonl.
func Append(stateDir string, e Event) error {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	// Whole lines only: a failed or short write is cut back, so a full disk
	// never leaves a torn line for the next event to join. An event written
	// without the appenders' lock (another appender held it too long) says
	// so: had its write failed, it could not have been cut back.
	return snapshot.AppendLineNoting(filepath.Join(stateDir, LogName), func(locked bool) []byte {
		if locked {
			return append(b, '\n')
		}
		noted := e
		noted.Extra = map[string]any{"appendLock": "not_obtained"}
		for k, v := range e.Extra {
			noted.Extra[k] = v
		}
		if nb, err := json.Marshal(noted); err == nil {
			return append(nb, '\n')
		}
		return append(b, '\n')
	}, 0o600)
}

// Brief names a brief to another conversation: Action is handoff or
// switch_back, Target the route it went to.
type Brief struct {
	Action string `json:"action"`
	Target string `json:"target"`
}

// HungTurn is the watch kept on one active turn after an outage. Turn names
// the turn; OutageAt is when the silence must have begun by (the outage, or
// after a gap the computer's waking); Since is when every sign of a hung
// turn first held, zero while they do not; HeldNudges counts the nudges held
// back for it (each also counted in Nudges, as a sent one is); Reported
// says its report was sent.
type HungTurn struct {
	Turn       string    `json:"turn"`
	OutageAt   time.Time `json:"outageAt"`
	Since      time.Time `json:"since,omitempty"`
	HeldNudges int       `json:"heldNudges,omitempty"`
	Reported   bool      `json:"reported,omitempty"`
}

// LaneStop is what a stop covering the lanes did, by count. No thread is
// named in it.
type LaneStop struct {
	// For is the request it carries out (control.json's stopLanesAt).
	For time.Time `json:"for"`
	At  time.Time `json:"at"`
	// Outcome: done (every thread inside the bounds was looked at),
	// incomplete (the check ran out of time; the next one goes on), or
	// not_applicable (the adapter has no lanes).
	Outcome string `json:"outcome"`
	// Parent is what is known of the supervised conversation itself:
	// stopped (by this request's checks), stop_failed, stopped_earlier (by
	// an earlier check for this stop), not_running, or not_observed.
	Parent      string `json:"parent"`
	Stopped     int    `json:"stopped"`
	AlreadyIdle int    `json:"alreadyIdle"`
	// OtherLoop counts lanes another loop supervises, left to that loop.
	OtherLoop int `json:"otherLoop"`
	// Failed counts lanes not stopped, by error class.
	Failed map[string]int `json:"failed,omitempty"`
	// NotChecked counts threads past the bounds. NotCheckedAtLeast: some
	// were never listed, so the count is a lower bound.
	NotChecked        int  `json:"notChecked"`
	NotCheckedAtLeast bool `json:"notCheckedAtLeast,omitempty"`
	// RetriesCancelled counts provider retries cancelled in lanes in error;
	// QueuedNotCancelled counts lanes whose queued retry could not be.
	RetriesCancelled   int `json:"retriesCancelled,omitempty"`
	QueuedNotCancelled int `json:"queuedNotCancelled,omitempty"`
	// ListingsUnread counts listings that could not be read in any of
	// LaneStopListingTries checks; what is below them was not checked.
	ListingsUnread int `json:"listingsUnread,omitempty"`
	// NotStarted counts lanes that had not started (pending) or were idle
	// with messages queued, and were left alone: QueuedKept messages are
	// still queued in them, and BB may run them. Dequeued counts such lanes
	// whose messages were deleted because the request asked for it
	// (--drop-queued); QueuedDeleted counts those messages, whose text was
	// not kept.
	NotStarted    int `json:"notStarted,omitempty"`
	QueuedKept    int `json:"queuedKept,omitempty"`
	Dequeued      int `json:"dequeued,omitempty"`
	QueuedDeleted int `json:"queuedDeleted,omitempty"`
	// IncompleteBecause, with Outcome incomplete: "time" (the check's time
	// ran out) or "listing" (a listing could not be read).
	IncompleteBecause string `json:"incompleteBecause,omitempty"`
	Reported          bool   `json:"reported,omitempty"`
	// Carried between the checks of one request, under the loop's keyed
	// lane hashes: the lanes stopped and those whose stop failed (by class),
	// so a pass that goes on counts them once and never retries a failed
	// stop; and how many checks found a listing they could not read.
	StoppedLanes  []string          `json:"stoppedLanes,omitempty"`
	DequeuedLanes []string          `json:"dequeuedLanes,omitempty"`
	FailedLanes   map[string]string `json:"failedLanes,omitempty"`
	ListingTries  int               `json:"listingTries,omitempty"`
}

// Counts is l without its bookkeeping (the lane hashes and the listing
// tries), for what a person or a client is shown.
func (l LaneStop) Counts() LaneStop {
	l.StoppedLanes, l.DequeuedLanes, l.FailedLanes, l.ListingTries = nil, nil, nil, 0
	return l
}

// LaneStopListingTries is how many checks try a listing that cannot be read
// before the stop reports what is below it as not checked.
const LaneStopListingTries = 3

// LaneKeyName is the private key that names lanes in sends.json.
const LaneKeyName = "lanes.key"

// LaneKey returns the loop's lane key, making it the first time. Lanes are
// recorded under a hash keyed with it, never by ID, so the same lane has a
// different name in every loop. It is written before it is first used.
func LaneKey(dir string) ([]byte, error) {
	if key, err := ReadLaneKey(dir); !errors.Is(err, os.ErrNotExist) {
		return key, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := saveAllowance(dir, LaneKeyName, []byte(hex.EncodeToString(key))); err != nil {
		return nil, err
	}
	return key, nil
}

// ReadLaneKey returns the loop's lane key without making one: an error
// matching os.ErrNotExist when the loop has none yet.
func ReadLaneKey(dir string) ([]byte, error) {
	b, err := snapshot.ReadRecord(filepath.Join(dir, LaneKeyName))
	if err != nil {
		return nil, err
	}
	if key, err := hex.DecodeString(strings.TrimSpace(string(b))); err == nil && len(key) == 32 {
		return key, nil
	}
	return nil, fmt.Errorf("%s is not a lane key", LaneKeyName)
}

// LaneHash names a lane with the loop's key.
func LaneHash(key []byte, id string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id))
	return hex.EncodeToString(mac.Sum(nil)[:12])
}

// What put a loop on its current route, as TargetSetBy records it.
const (
	SetByHandoff       = "handoff"
	SetByNewThread     = "new_thread"
	SetBySwitchBack    = "switch_back"
	SetByRetarget      = "retarget"
	SetByTiming        = "timing"
	SetByConfiguration = "configuration"
)

// TimingRecord is usage-aware timing's state.
type TimingRecord struct {
	// LastMove is the last step timing made. It is kept after a handoff, so
	// timing does not step up twice for one window instance.
	LastMove *TimingMove `json:"lastMove,omitempty"`
	// LastUp is the last step up, kept apart from LastMove so a step back in
	// between does not allow a second step up for one window instance.
	LastUp *TimingMove `json:"lastUp,omitempty"`
	// Pending is a step recorded before the thread was changed and not yet
	// settled. The next check makes the thread match ActiveTarget again.
	Pending *TimingMove `json:"pending,omitempty"`
	// Retarget is a person's retarget timing waits on, until ResetsAt.
	Retarget *TimingRetarget `json:"retarget,omitempty"`
	// Failures counts failed activations of FailedTo (FailedAction up, down
	// or back) for the window instance resetting at FailedResetsAt. Only a
	// step up is capped: Capped is set once its failures reach the cap. A
	// return or a step down is tried at every turn boundary; FailReported is
	// set once its first failure was reported.
	Failures       int       `json:"failures,omitempty"`
	FailedTo       string    `json:"failedTo,omitempty"`
	FailedAction   string    `json:"failedAction,omitempty"`
	FailedWindow   string    `json:"failedWindow,omitempty"`
	FailedResetsAt time.Time `json:"failedResetsAt,omitempty"`
	Capped         bool      `json:"capped,omitempty"`
	FailReported   bool      `json:"failReported,omitempty"`
	// GaveUp is the step up timing stopped trying, kept until its window
	// instance resets, whatever moves are made in between.
	GaveUp *TimingMove `json:"gaveUp,omitempty"`
}

// TimingMove is one step: from and to route IDs, up, down or back, the
// rule and reason that decided it, and the window instance it was for.
type TimingMove struct {
	At       time.Time `json:"at"`
	From     string    `json:"from"`
	To       string    `json:"to"`
	Action   string    `json:"action"`
	Rule     string    `json:"rule"`
	Reason   string    `json:"reason"`
	Window   string    `json:"window,omitempty"`
	ResetsAt time.Time `json:"resetsAt,omitempty"`
	Text     string    `json:"text,omitempty"`
}

// TimingRetarget is a person's retarget: when, and the reset of the named
// window current then, if known.
type TimingRetarget struct {
	At       time.Time  `json:"at"`
	ResetsAt *time.Time `json:"resetsAt,omitempty"`
}

// StartRefused is a standing refusal to start turns. Reason is one of the
// adapter's fixed texts, never agent output.
type StartRefused struct {
	Since  time.Time `json:"since"`
	Reason string    `json:"reason"`
}

// RefusalGauge counts refused turns of a loop's session. Counts and times
// only: no text, no thread or turn identity.
type RefusalGauge struct {
	// Total and Recovered count every refused turn, and every one after which
	// a continue was followed by a turn that ended without a refusal.
	Total     int `json:"total,omitempty"`
	Recovered int `json:"recovered,omitempty"`
	// Streak counts consecutive refused turns, the current one included;
	// LongestStreak is the longest there has been. LastAt is when the latest
	// refused turn was first seen.
	Streak        int       `json:"streak,omitempty"`
	StreakSince   time.Time `json:"streakSince,omitzero"`
	LongestStreak int       `json:"longestStreak,omitempty"`
	LastAt        time.Time `json:"lastAt,omitzero"`
	// Seen: the refused turn the session shows now has been counted.
	// Continued: a continue was sent for the latest refusal, and its outcome
	// has not been seen yet.
	Seen      bool `json:"seen,omitempty"`
	Continued bool `json:"continued,omitempty"`
	// Asked: the streak raised a question for a person. A check that runs
	// afterwards means the hold has ended, and the streak starts over.
	Asked bool `json:"asked,omitempty"`
	// Recent and RecentRecovered are the times of refusals and recoveries in
	// the last day, for the 24-hour figures.
	Recent          []time.Time `json:"recent,omitempty"`
	RecentRecovered []time.Time `json:"recentRecovered,omitempty"`
	// FallbackSeq and FallbackTarget are the latest model fallback after a
	// refusal the target's log showed, so each is noted in the timeline once.
	FallbackSeq    int64  `json:"fallbackSeq,omitempty"`
	FallbackTarget string `json:"fallbackTarget,omitempty"`
	// Target is the target the streak belongs to: a move to another target
	// ends it without counting a recovery.
	Target string `json:"target,omitempty"`
	// TurnKey is a hash of the latest counted refused turn's name, where the
	// adapter names its turns, so a turn is counted once however many checks
	// see it. Adapters that do not name turns use Seen.
	TurnKey string `json:"turnKey,omitempty"`
	// LastContinueAt is when a continue for the latest refusal was last
	// attempted, whatever it returned. The spacing runs from it too, so a
	// failed continue is not repeated on every check.
	LastContinueAt time.Time `json:"lastContinueAt,omitzero"`
}

// RefusalWindow is how far back the recent figures reach, and maxRecent how
// many times each list keeps.
const (
	RefusalWindow = 24 * time.Hour
	maxRecent     = 500
)

func keepRecent(times []time.Time, now time.Time) []time.Time {
	out := times[:0:0]
	for _, t := range times {
		if now.Sub(t) < RefusalWindow && !t.After(now.Add(time.Minute)) {
			out = append(out, t)
		}
	}
	if len(out) > maxRecent {
		out = out[len(out)-maxRecent:]
	}
	return out
}

// Refused counts a newly seen refused turn and returns the streak.
func (g *RefusalGauge) Refused(now time.Time) int {
	g.Total++
	g.Streak++
	if g.Streak == 1 {
		g.StreakSince = now
	}
	g.LongestStreak = max(g.LongestStreak, g.Streak)
	g.LastAt, g.Seen, g.Continued = now, true, false
	g.Recent = keepRecent(append(slices.Clone(g.Recent), now), now)
	g.RecentRecovered = keepRecent(g.RecentRecovered, now)
	return g.Streak
}

// Ended ends a streak because a turn ended without a refusal. It returns
// true when that turn followed a continue for a refusal: a recovery.
func (g *RefusalGauge) Ended(now time.Time, finished bool) bool {
	recovered := finished && g.Continued
	if recovered {
		g.Recovered++
		g.RecentRecovered = keepRecent(append(slices.Clone(g.RecentRecovered), now), now)
	}
	g.Streak, g.StreakSince, g.Seen, g.Continued = 0, time.Time{}, false, false
	return recovered
}

// Since is how long ago the latest refusal was first seen or a continue for
// it was last attempted, whichever is later.
func (g RefusalGauge) Since(now time.Time) time.Duration {
	ref := g.LastAt
	if g.LastContinueAt.After(ref) {
		ref = g.LastContinueAt
	}
	return now.Sub(ref)
}

// InLastDay returns the refusals and recoveries of the last 24 hours.
func (g RefusalGauge) InLastDay(now time.Time) (refused, recovered int) {
	return len(keepRecent(g.Recent, now)), len(keepRecent(g.RecentRecovered, now))
}

// DaemonConfigUnavailable is one episode in which a running daemon lost a
// configuration source. ReportAttempted is saved before a single delivery.
// Only a successful reload clears it; no configuration contents are kept.
type DaemonConfigUnavailable struct {
	Since           time.Time `json:"since"`
	ReportAttempted bool      `json:"reportAttempted"`
}
