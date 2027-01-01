package state

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/prbacklog"
	"github.com/looptender/looptender/internal/snapshot"
)

const FileName = "state.json"

const LogName = "runs.jsonl"

const Primary = "primary"

type File struct {
	MovedAt              *time.Time       `json:"movedAt,omitempty"`
	MovedControlAt       *time.Time       `json:"movedControlAt,omitempty"`
	PRBacklog            *prbacklog.Cache `json:"prBacklog,omitempty"`
	LastPromptSend       *PromptSend      `json:"lastPromptSend,omitempty"`
	GoalCopy             *GoalCopy        `json:"goalCopy,omitempty"`
	StallRetry           *StallRetry      `json:"stallRetry,omitempty"`
	SilentRetry          *SilentRetry     `json:"silentRetry,omitempty"`
	QueuedError          *QueuedError     `json:"queuedError,omitempty"`
	RecentCheckGaps      []time.Duration  `json:"recentCheckGapsNs,omitempty"`
	CheckFinishedAt      time.Time        `json:"checkFinishedAt,omitempty"`
	StartedBy            *Routine         `json:"startedBy,omitempty"`
	ScheduleGaps         []time.Duration  `json:"scheduleGapsNs,omitempty"`
	ScheduleWindowID     string           `json:"scheduleWindow,omitempty"`
	CheckGapPending      *Gap             `json:"checkGapPending,omitempty"`
	ActiveSince          time.Time        `json:"activeSince,omitempty"`
	NetworkDownSince     time.Time        `json:"networkDownSince,omitempty"`
	NetworkVerifiedAt    time.Time        `json:"networkVerifiedAt,omitempty"`
	NetworkVerifications int              `json:"networkVerifications,omitempty"`
	NetworkReportedAt    time.Time        `json:"networkReportedAt,omitempty"`
	NetworkDistrusted    bool             `json:"networkDistrusted,omitempty"`
	StartRefused         *StartRefused    `json:"startRefused,omitempty"`
	FailedChecks         int              `json:"failedChecks,omitempty"`
	FailedSince          time.Time        `json:"failedSince,omitempty"`
	HandoffDeferrals     int              `json:"handoffDeferrals,omitempty"`
	ExactCut             map[string]int   `json:"exactCut,omitempty"`
	Fingerprint          string           `json:"fingerprint,omitempty"`
	LastProgressAt       time.Time        `json:"lastProgressAt,omitempty"`
	ProgressChangedAt    time.Time        `json:"progressChangedAt,omitzero"`
	ProgressBaseline     bool             `json:"progressBaseline,omitempty"`
	LastSendAttemptAt    time.Time        `json:"lastWakeAt,omitempty"`
	CheckedAt            time.Time        `json:"checkedAt,omitempty"`
	LastState            string           `json:"lastState,omitempty"`
	LastCheck            *Check           `json:"lastCheck,omitempty"`
	Reprompts            int              `json:"reprompts,omitempty"`
	Nudges               int              `json:"nudges,omitempty"`
	QueueDeferrals       int              `json:"queueDeferrals,omitempty"`
	LastQueueDeferral    time.Time        `json:"lastQueueDeferral,omitzero"`
	HeldNudges           int              `json:"heldNudges,omitempty"`
	LastHeldNudgeAt      time.Time        `json:"lastHeldNudgeAt,omitempty"`
	LastSentAt           time.Time        `json:"lastSentAt,omitempty"`
	LastRepromptAt       time.Time        `json:"lastRepromptAt,omitempty"`
	StopRequestedSent    bool             `json:"stopSent,omitempty"`
	BBPath               string           `json:"bbPath,omitempty"`
	Context              *ContextRecord   `json:"context,omitempty"`
	TurnUsage            *TurnUsageRecord `json:"turnUsage,omitempty"`
	LaneStop             *LaneStop        `json:"laneStop,omitempty"`

	ActiveTarget             string                       `json:"activeTarget,omitempty"`
	ReapplyRoute             bool                         `json:"reapplyRoute,omitempty"`
	TargetSetBy              string                       `json:"targetSetBy,omitempty"`
	Timing                   *TimingRecord                `json:"timing,omitempty"`
	LastHandoffAt            time.Time                    `json:"lastHandoffAt,omitempty"`
	Handoffs                 int                          `json:"handoffs,omitempty"`
	Degraded                 bool                         `json:"degraded,omitempty"`
	RoutesUnreadable         bool                         `json:"routesUnreadable,omitempty"`
	DaemonConfigUnavailable  *DaemonConfigUnavailable     `json:"daemonConfigUnavailable,omitempty"`
	RoutesDigest             string                       `json:"routesDigest,omitempty"`
	ClaimUnavailable         bool                         `json:"claimUnavailable,omitempty"`
	ClaimReport              *OnceReport                  `json:"claimReport,omitempty"`
	StuckClaimReport         *OnceReport                  `json:"stuckClaimReport,omitempty"`
	PrimaryResetsAt          time.Time                    `json:"primaryResetsAt,omitempty"`
	LastSwitchBackTry        time.Time                    `json:"lastSwitchBackTry,omitempty"`
	HandoffBriefs            map[string]BriefRecord       `json:"handoffBriefs,omitempty"`
	RetryRelease             *RetryRelease                `json:"retryRelease,omitempty"`
	SwitchBackRejected       int                          `json:"switchBackRejected,omitempty"`
	Returns                  map[string]ReturnRecord      `json:"returns,omitempty"`
	LimitLeaves              map[string]decide.LimitLeave `json:"limitLeaves,omitempty"`
	StepWait                 *decide.StepWait             `json:"stepWait,omitempty"`
	ReturnProbes             []time.Time                  `json:"returnProbes,omitempty"`
	DeclineHeldTarget        string                       `json:"declineHeldTarget,omitempty"`
	DeclineHeldAt            time.Time                    `json:"declineHeldAt,omitempty"`
	Refusals                 RefusalGauge                 `json:"refusals,omitzero"`
	ChildErrorsAnnounced     []decide.CoveredChild        `json:"childErrorsNoticed,omitempty"`
	ChildErrorsAnnouncedV1   []string                     `json:"childErrorsAnnounced,omitempty"`
	ChildHashesKeyed         bool                         `json:"childHashesKeyed,omitempty"`
	ChildErrorNoticeFor      string                       `json:"childErrorNoticeFor,omitempty"`
	ChildErrorNoticeAttempts int                          `json:"childErrorNoticeAttempts,omitempty"`
	AwaitingReported         bool                         `json:"awaitingReported,omitempty"`
	LimitWaitReport          *LimitWaitReport             `json:"limitWaitReport,omitempty"`
	LimitResetsAt            time.Time                    `json:"limitResetsAt,omitempty"`
	LastTurnRetry            *TurnRetry                   `json:"lastTurnRetry,omitempty"`
	Lanes                    *LaneRecovery                `json:"lanes,omitempty"`
	SendsRecorded            int64                        `json:"sendsRecorded,omitempty"`
	SendRecordUnreadable     bool                         `json:"sendRecordUnreadable,omitempty"`
	SkipHandoffOnce          bool                         `json:"skipHandoffOnce,omitempty"`
	ResumedBriefs            []Brief                      `json:"resumedBriefs,omitempty"`
	UnconfirmedReprompts     int                          `json:"unconfirmedReprompts,omitempty"`
	ResumeEpisodes           int                          `json:"resumeEpisodes,omitempty"`
	LastResumeEpisodeAt      time.Time                    `json:"lastResumeEpisodeAt,omitempty"`
	HungTurn                 *HungTurn                    `json:"hungTurn,omitempty"`
	TurnRetryNoOps           int                          `json:"turnRetryNoOps,omitempty"`
	NewThreads               map[string]CreatedThread     `json:"newThreads,omitempty"`
	NewThreadsCreated        int                          `json:"newThreadsCreated,omitempty"`
	LastNewThreadAt          time.Time                    `json:"lastNewThreadAt,omitempty"`
	NewThreadIntent          *NewThreadIntent             `json:"newThreadIntent,omitempty"`
	PendingOwnerMove         *OwnerMove                   `json:"pendingOwnerMove,omitempty"`
	ChildMove                *ChildMove                   `json:"childMove,omitempty"`
	ChildSuccessors          *ChildSuccessors             `json:"childSuccessors,omitempty"`
	ChildSuccessorsCreated   int                          `json:"childSuccessorsCreated,omitempty"`
	ChildErrorReport         *ChildErrorReport            `json:"childErrorReport,omitempty"`
	IdleSpacing              *IdleSpacing                 `json:"idleSpacing,omitempty"`
	IdleSpacedDays           []IdleSpacedDay              `json:"idleSpacedDays,omitempty"`
	ContextSent              *ContextSent                 `json:"contextSent,omitempty"`
}

type ContextSent struct {
	Digest string    `json:"digest"`
	At     time.Time `json:"at"`
	Bytes  int       `json:"bytes"`
}

type IdleSpacedDay struct {
	Day    string         `json:"day"`
	Counts map[string]int `json:"counts"`
}

const IdleSpacedDaysKept = 31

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

func (f File) IdleSpacedTotal() int {
	total := 0
	for _, d := range f.IdleSpacedDays {
		for _, c := range d.Counts {
			total += c
		}
	}
	return total
}

type IdleSpacing struct {
	LastWakeAt time.Time `json:"lastWakeAt"`
	Facts      string    `json:"facts"`
	Unchanged  int       `json:"unchanged"`
	WaitUntil  time.Time `json:"waitUntil,omitzero"`
	Wait       string    `json:"wait,omitempty"`
}

const (
	ChildReportRequested     = "requested"
	ChildReportFailed        = "delivery_failed"
	ChildReportNotSubscribed = "not_subscribed"
	ChildReportCapped        = "capped"
)

type ChildErrorReport struct {
	Children   []decide.CoveredChild `json:"children,omitempty"`
	Reports    int                   `json:"reports,omitempty"`
	Outcome    string                `json:"outcome"`
	DetectedAt time.Time             `json:"detectedAt"`
	Errored    int                   `json:"errored"`
	Running    int                   `json:"running"`
	Complete   bool                  `json:"complete"`
}

type LaneRecovery struct {
	SeenActive     map[string]time.Time `json:"seenActive,omitempty"`
	Retries        map[string]LaneRetry `json:"retries,omitempty"`
	EpisodeRetries int                  `json:"episodeRetries,omitempty"`
	Reports        int                  `json:"reports,omitempty"`
	Blocked        string               `json:"blocked,omitempty"`
	Deferred       []string             `json:"deferred,omitempty"`
	Last           *LaneCheck           `json:"last,omitempty"`
}

type LaneRetry struct {
	Attempts     int       `json:"attempts,omitempty"`
	LastAt       time.Time `json:"lastAt,omitempty"`
	LookedAt     time.Time `json:"lookedAt,omitempty"`
	NoOps        int       `json:"noOps,omitempty"`
	DayStart     time.Time `json:"dayStart,omitempty"`
	DayRetries   int       `json:"dayRetries,omitempty"`
	Outcome      string    `json:"outcome,omitempty"`
	GivenUp      bool      `json:"givenUp,omitempty"`
	Reported     bool      `json:"reported,omitempty"`
	HealthySince time.Time `json:"healthySince,omitempty"`
}

type LaneCheck struct {
	At         time.Time      `json:"at"`
	Retried    int            `json:"retried,omitempty"`
	Deferred   int            `json:"deferred,omitempty"`
	GivenUp    int            `json:"givenUp,omitempty"`
	NotRetried map[string]int `json:"notRetried,omitempty"`
	Waiting    string         `json:"waiting,omitempty"`
}

type TurnRetry struct {
	CheckAt time.Time `json:"checkAt"`
	Target  string    `json:"target"`
	Outcome string    `json:"outcome"`
	Attempt int       `json:"attempt,omitempty"`
}

const (
	LimitWaitRequested     = "requested"
	LimitWaitFailed        = "delivery_failed"
	LimitWaitNotSubscribed = "not_subscribed"
)

type LimitWaitReport struct {
	Target        string    `json:"target"`
	ResetsAt      time.Time `json:"resetsAt"`
	DetectedAt    time.Time `json:"detectedAt"`
	Since         time.Time `json:"since,omitzero"`
	Outcome       string    `json:"outcome"`
	Reason        string    `json:"reason,omitempty"`
	ReportSection string    `json:"reportSection,omitempty"`
	Reports       int       `json:"reports,omitempty"`
}

type CreatedThread struct {
	Thread    string    `json:"thread"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"createdAt"`
	From      string    `json:"from"`
	Continues string    `json:"continues,omitempty"`
}

type OwnerMove struct {
	From           string    `json:"from"`
	FromGeneration uint64    `json:"fromGeneration"`
	To             string    `json:"to"`
	Reason         string    `json:"reason"`
	At             time.Time `json:"at"`
}

type ChildMove struct {
	From        string         `json:"from"`
	To          string         `json:"to"`
	Transfer    string         `json:"transfer,omitempty"`
	Left        bool           `json:"left,omitempty"`
	Candidate   string         `json:"candidate"`
	At          time.Time      `json:"at"`
	Listed      bool           `json:"listed,omitempty"`
	Remaining   []string       `json:"remaining,omitempty"`
	Attempts    map[string]int `json:"attempts,omitempty"`
	MovedIDs    []string       `json:"movedIds,omitempty"`
	Moved       int            `json:"moved,omitempty"`
	Failed      int            `json:"failed,omitempty"`
	Skipped     int            `json:"skipped,omitempty"`
	WorkingLeft int            `json:"workingLeft,omitempty"`
	Done        bool           `json:"done,omitempty"`
}

type ChildSuccessors struct {
	Coordinator     string                    `json:"coordinator"`
	Provider        string                    `json:"provider"`
	Created         int                       `json:"created,omitempty"`
	Replaced        map[string]ChildSuccessor `json:"replaced,omitempty"`
	Intent          *ChildSuccessorIntent     `json:"intent,omitempty"`
	SkippedRun      int                       `json:"skippedRun,omitempty"`
	SkippedLife     int                       `json:"skippedLife,omitempty"`
	Done            bool                      `json:"done,omitempty"`
	InspectFailures map[string]int            `json:"inspectFailures,omitempty"`
	RetryReleased   map[string]bool           `json:"retryReleased,omitempty"`
}

const MaxSuccessorInspectFailures = 3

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

type ChildSuccessor struct {
	Thread string    `json:"thread"`
	Title  string    `json:"title"`
	At     time.Time `json:"at"`
}

type ChildSuccessorIntent struct {
	Child       string    `json:"child"`
	Title       string    `json:"title"`
	Project     string    `json:"project"`
	Environment string    `json:"environment"`
	RequestedAt time.Time `json:"requestedAt"`
	Asked       bool      `json:"asked,omitempty"`
	NotStarted  bool      `json:"notStarted,omitempty"`
}

func (f File) Replaced(child string) bool {
	if f.ChildSuccessors == nil {
		return false
	}
	_, ok := f.ChildSuccessors.Replaced[child]
	return ok
}

const (
	MaxMovedChildren     = 50
	MaxChildMoveAttempts = 3
)

type NewThreadIntent struct {
	Candidate   string    `json:"candidate"`
	Title       string    `json:"title"`
	Project     string    `json:"project"`
	Environment string    `json:"environment"`
	From        string    `json:"from"`
	Continues   string    `json:"continues,omitempty"`
	Reason      string    `json:"reason,omitempty"`
	RequestedAt time.Time `json:"requestedAt"`
	NotStarted  bool      `json:"notStarted,omitempty"`
}

func (f File) CreatedThreadFor(candidate string) string {
	return f.NewThreads[candidate].Thread
}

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

type OnceReport struct {
	Key          string `json:"key"`
	Attempts     int    `json:"attempts"`
	Sent         bool   `json:"sent"`
	RetryStopped bool   `json:"retryStopped,omitempty"`
}

const MaxOnceAttempts = 3

type RetryRelease struct {
	Retry  string    `json:"retry"`
	Failed int       `json:"failed"`
	LastAt time.Time `json:"lastAt"`
}

type BriefRecord struct {
	Failed int       `json:"failed"`
	LastAt time.Time `json:"lastAt"`
}

func (f *File) ClearChildErrors() {
	f.ChildErrorsAnnounced, f.ChildErrorsAnnouncedV1, f.ChildErrorNoticeFor, f.ChildErrorNoticeAttempts = nil, nil, "", 0
	f.ChildErrorReport = nil
	f.Lanes = nil
	f.Context = nil
	f.TurnUsage = nil
}

type ContextRecord struct {
	Version         int              `json:"version"`
	Target          string           `json:"target"`
	Latest          ContextReading   `json:"latest"`
	Days            []ContextDay     `json:"days,omitempty"`
	Recent          []ContextReading `json:"recent,omitempty"`
	TurnEndsTracked bool             `json:"turnEndsTracked,omitempty"`
	TurnEndSeenAt   time.Time        `json:"turnEndSeenAt,omitzero"`
	HandoffProposed *ContextHandoff  `json:"handoffProposed,omitempty"`
}

type ContextHandoff struct {
	Threshold  int64     `json:"threshold"`
	UsedTokens int64     `json:"usedTokens"`
	At         time.Time `json:"at"`
}

type ContextReading struct {
	UsedTokens   int64     `json:"usedTokens"`
	WindowTokens int64     `json:"windowTokens"`
	Estimated    bool      `json:"estimated"`
	At           time.Time `json:"at"`
	Provider     string    `json:"provider,omitempty"`
}

type ContextDay struct {
	Day          string `json:"day"`
	Lowest       int64  `json:"lowest"`
	Highest      int64  `json:"highest"`
	Last         int64  `json:"last"`
	WindowTokens int64  `json:"windowTokens"`
	Count        int    `json:"count"`
	Estimated    bool   `json:"estimated"`
}

const (
	ContextVersion    = 1
	ContextDaysKept   = 31
	ContextRecentKept = 8
)

func (f *File) NoteTurnEnd(target string, at time.Time) {
	if f.Context != nil && f.Context.Target == target {
		f.Context.TurnEndSeenAt = at
	}
}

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

type TurnUsageRecord struct {
	Version int              `json:"version"`
	Target  string           `json:"target"`
	Latest  TurnUsageReading `json:"latest"`
	Days    []TurnUsageDay   `json:"days,omitempty"`
}

type TurnUsageReading struct {
	Turn            string    `json:"turn"`
	At              time.Time `json:"at"`
	Input           *int64    `json:"inputTokens,omitempty"`
	CachedInput     *int64    `json:"cachedInputTokens,omitempty"`
	CacheWriteInput *int64    `json:"cacheWriteInputTokens,omitempty"`
	Output          *int64    `json:"outputTokens,omitempty"`
	ReasoningOutput *int64    `json:"reasoningOutputTokens,omitempty"`
}

type TurnUsageDay struct {
	Day             string       `json:"day"`
	Turns           int          `json:"turns"`
	Input           TurnUsageSum `json:"inputTokens"`
	CachedInput     TurnUsageSum `json:"cachedInputTokens"`
	CacheWriteInput TurnUsageSum `json:"cacheWriteInputTokens"`
	Output          TurnUsageSum `json:"outputTokens"`
	ReasoningOutput TurnUsageSum `json:"reasoningOutputTokens"`
}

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

const (
	TurnUsageVersion  = 1
	TurnUsageDaysKept = 31
)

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

type ReturnRecord struct {
	LeftAt   time.Time `json:"leftAt,omitempty"`
	ResetsAt time.Time `json:"resetsAt,omitempty"`
	Failed   int       `json:"failed,omitempty"`
	LastTry  time.Time `json:"lastTry,omitempty"`
	Rejected int       `json:"rejected,omitempty"`
	Declined bool      `json:"declined,omitempty"`
}

func (f *File) NoteLeftRoute(id string, at, resetsAt time.Time) {
	if f.Returns == nil {
		f.Returns = map[string]ReturnRecord{}
	}
	f.Returns[id] = ReturnRecord{LeftAt: at, ResetsAt: resetsAt}
}

func (f *File) NoteLimitLeave(id, route string, at, resetsAt time.Time) {
	kept := map[string]decide.LimitLeave{id: f.LimitLeaves[id].Again(at, resetsAt, route)}
	for other, l := range f.LimitLeaves {
		if other != id && at.Sub(l.At) < decide.LimitLeaveMemory {
			kept[other] = l
		}
	}
	f.LimitLeaves = kept
}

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

func (f *File) SpaceReturn(id string, at time.Time) {
	if f.Returns == nil {
		f.Returns = map[string]ReturnRecord{}
	}
	r := f.Returns[id]
	r.LastTry, r.Failed = at, max(r.Failed, 1)
	f.Returns[id] = r
}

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

func (f *File) ClearBriefs() {
	f.HandoffBriefs, f.SwitchBackRejected = nil, 0
	f.ClearDeferrals()
}

func (f *File) RetryRepaired() {
	f.ChildErrorNoticeAttempts = 0
	f.LimitLeaves, f.StepWait = nil, nil
	f.ClearBriefs()
	for id, r := range f.Returns {
		r.Rejected, r.Declined = 0, false
		f.Returns[id] = r
	}
}

func (f *File) ResetNudges() {
	f.Nudges, f.HeldNudges, f.QueueDeferrals = 0, 0, 0
	f.LastQueueDeferral = time.Time{}
}

func (f *File) NewEpisode(at time.Time) {
	f.ResetNudges()
	f.Reprompts, f.LastRepromptAt = 0, time.Time{}
	f.SilentRetry, f.QueuedError = nil, nil
	f.RetryRepaired()
	f.ResumeEpisodes++
	f.LastResumeEpisodeAt = at
}

func (f *File) ClearDeferrals() {
	f.HandoffDeferrals, f.ExactCut = 0, nil
}

type SilentRetry struct {
	Target string    `json:"target"`
	Since  time.Time `json:"since"`
}

type QueuedError struct {
	Target string    `json:"target"`
	Since  time.Time `json:"since"`
}

type StallRetry struct {
	Target    string    `json:"target"`
	Waiting   bool      `json:"waiting"`
	ResumedAt time.Time `json:"resumedAt,omitempty"`
}

type Check struct {
	At                      time.Time          `json:"at"`
	Version                 string             `json:"version,omitempty"`
	Target                  string             `json:"target"`
	ObservedTarget          string             `json:"observedTarget,omitempty"`
	ObservedState           string             `json:"observedState"`
	AwaitingInput           bool               `json:"awaitingInput,omitempty"`
	RetrySignal             string             `json:"retrySignal,omitempty"`
	ErroredChildren         int                `json:"erroredChildren,omitempty"`
	ErroredChildrenPartial  bool               `json:"erroredChildrenPartial,omitempty"`
	ChildErrorNoticeStopped bool               `json:"childErrorNoticeStopped,omitempty"`
	Action                  string             `json:"action"`
	Reason                  string             `json:"reason"`
	Outcome                 string             `json:"outcome"`
	DryRun                  bool               `json:"dryRun,omitempty"`
	ConfigUnavailable       *ConfigUnavailable `json:"configUnavailable,omitempty"`
}

type ConfigUnavailable struct {
	LastReadAt time.Time `json:"lastReadAt"`
}

func (f File) Target() string {
	if f.ActiveTarget == "" {
		return Primary
	}
	return f.ActiveTarget
}

const maxRecordBytes = 64 << 20

func Load(stateDir string) (File, error) {
	var f File
	path := filepath.Join(stateDir, FileName)
	r, err := snapshot.OpenRecord(path)
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	b, err := snapshot.ReadWithin(r, path, maxRecordBytes)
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
	if err := snapshot.Sync(tmp); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return snapshot.Replace(name, path)
}

type Event struct {
	At            time.Time        `json:"at"`
	Loop          string           `json:"loop"`
	Event         string           `json:"event"`
	Action        string           `json:"action,omitempty"`
	Reason        string           `json:"reason,omitempty"`
	State         string           `json:"state,omitempty"`
	Target        string           `json:"target,omitempty"`
	Error         string           `json:"error,omitempty"`
	ErrorEvidence *evidence.Detail `json:"errorEvidence,omitempty"`
	Outcome       string           `json:"outcome,omitempty"`
	LanesWorking  *int             `json:"lanesWorking,omitempty"`
	LanesVerified *bool            `json:"lanesVerified,omitempty"`
	LanesLine     bool             `json:"lanesLine,omitempty"`
	Extra         map[string]any   `json:"extra,omitempty"`
}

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

type Brief struct {
	Action string `json:"action"`
	Target string `json:"target"`
}

type HungTurn struct {
	Turn       string    `json:"turn"`
	OutageAt   time.Time `json:"outageAt"`
	Since      time.Time `json:"since,omitempty"`
	HeldNudges int       `json:"heldNudges,omitempty"`
	Reported   bool      `json:"reported,omitempty"`
}

type LaneStop struct {
	For                time.Time         `json:"for"`
	At                 time.Time         `json:"at"`
	Outcome            string            `json:"outcome"`
	Parent             string            `json:"parent"`
	Stopped            int               `json:"stopped"`
	AlreadyIdle        int               `json:"alreadyIdle"`
	OtherLoop          int               `json:"otherLoop"`
	Failed             map[string]int    `json:"failed,omitempty"`
	NotChecked         int               `json:"notChecked"`
	NotCheckedAtLeast  bool              `json:"notCheckedAtLeast,omitempty"`
	RetriesCancelled   int               `json:"retriesCancelled,omitempty"`
	QueuedNotCancelled int               `json:"queuedNotCancelled,omitempty"`
	UndeliveredKept    int               `json:"undeliveredKept,omitempty"`
	SupersededKept     int               `json:"supersededKept,omitempty"`
	OtherQueuedKept    int               `json:"otherQueuedKept,omitempty"`
	ListingsUnread     int               `json:"listingsUnread,omitempty"`
	NotStarted         int               `json:"notStarted,omitempty"`
	QueuedKept         int               `json:"queuedKept,omitempty"`
	Dequeued           int               `json:"dequeued,omitempty"`
	QueuedDeleted      int               `json:"queuedDeleted,omitempty"`
	IncompleteBecause  string            `json:"incompleteBecause,omitempty"`
	Reported           bool              `json:"reported,omitempty"`
	StoppedLanes       []string          `json:"stoppedLanes,omitempty"`
	DequeuedLanes      []string          `json:"dequeuedLanes,omitempty"`
	FailedLanes        map[string]string `json:"failedLanes,omitempty"`
	ListingTries       int               `json:"listingTries,omitempty"`
}

func (l LaneStop) Counts() LaneStop {
	l.StoppedLanes, l.DequeuedLanes, l.FailedLanes, l.ListingTries = nil, nil, nil, 0
	return l
}

const LaneStopListingTries = 3

const LaneKeyName = "lanes.key"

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

func LaneHash(key []byte, id string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id))
	return hex.EncodeToString(mac.Sum(nil)[:12])
}

const (
	SetByHandoff       = "handoff"
	SetByNewThread     = "new_thread"
	SetBySwitchBack    = "switch_back"
	SetByRetarget      = "retarget"
	SetByTiming        = "timing"
	SetByConfiguration = "configuration"
)

type TimingRecord struct {
	LastMove       *TimingMove     `json:"lastMove,omitempty"`
	LastUp         *TimingMove     `json:"lastUp,omitempty"`
	Pending        *TimingMove     `json:"pending,omitempty"`
	Retarget       *TimingRetarget `json:"retarget,omitempty"`
	Failures       int             `json:"failures,omitempty"`
	FailedTo       string          `json:"failedTo,omitempty"`
	FailedAction   string          `json:"failedAction,omitempty"`
	FailedWindow   string          `json:"failedWindow,omitempty"`
	FailedResetsAt time.Time       `json:"failedResetsAt,omitempty"`
	Capped         bool            `json:"capped,omitempty"`
	FailReported   bool            `json:"failReported,omitempty"`
	GaveUp         *TimingMove     `json:"gaveUp,omitempty"`
}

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

type TimingRetarget struct {
	At       time.Time  `json:"at"`
	ResetsAt *time.Time `json:"resetsAt,omitempty"`
}

type StartRefused struct {
	Since  time.Time `json:"since"`
	Reason string    `json:"reason"`
}

type RefusalGauge struct {
	Total           int         `json:"total,omitempty"`
	Recovered       int         `json:"recovered,omitempty"`
	Streak          int         `json:"streak,omitempty"`
	StreakSince     time.Time   `json:"streakSince,omitzero"`
	LongestStreak   int         `json:"longestStreak,omitempty"`
	LastAt          time.Time   `json:"lastAt,omitzero"`
	Seen            bool        `json:"seen,omitempty"`
	Continued       bool        `json:"continued,omitempty"`
	Asked           bool        `json:"asked,omitempty"`
	Recent          []time.Time `json:"recent,omitempty"`
	RecentRecovered []time.Time `json:"recentRecovered,omitempty"`
	FallbackSeq     int64       `json:"fallbackSeq,omitempty"`
	FallbackTarget  string      `json:"fallbackTarget,omitempty"`
	Target          string      `json:"target,omitempty"`
	TurnKey         string      `json:"turnKey,omitempty"`
	LastContinueAt  time.Time   `json:"lastContinueAt,omitzero"`
}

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

func (g *RefusalGauge) Ended(now time.Time, finished bool) bool {
	recovered := finished && g.Continued
	if recovered {
		g.Recovered++
		g.RecentRecovered = keepRecent(append(slices.Clone(g.RecentRecovered), now), now)
	}
	g.Streak, g.StreakSince, g.Seen, g.Continued = 0, time.Time{}, false, false
	return recovered
}

func (g RefusalGauge) Since(now time.Time) time.Duration {
	ref := g.LastAt
	if g.LastContinueAt.After(ref) {
		ref = g.LastContinueAt
	}
	return now.Sub(ref)
}

func (g RefusalGauge) InLastDay(now time.Time) (refused, recovered int) {
	return len(keepRecent(g.Recent, now)), len(keepRecent(g.RecentRecovered, now))
}

type DaemonConfigUnavailable struct {
	Since           time.Time `json:"since"`
	ReportAttempted bool      `json:"reportAttempted"`
}
