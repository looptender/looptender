package supervise

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/factory"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/displayname"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/handoff"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/hostcheck"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/netretry"
	"github.com/looptender/looptender/internal/prbacklog"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/reply"
	"github.com/looptender/looptender/internal/report"
	rd "github.com/looptender/looptender/internal/rundiscovery"
	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/winbatch"
	"github.com/looptender/looptender/internal/window"
)

type ProbeFunc func(ctx context.Context, c config.Candidate, tier probe.Tier, timeout time.Duration) probe.Result

var ErrLastConfigNotStop = errors.New("only a stop may be carried out from the last configuration read")

type Options struct {
	Version                 string
	Executable              string
	ExecutableImage         *state.ExecutableImage
	StopOnly                bool
	LastConfigReadAt        time.Time
	Deadline                time.Time
	CallerThread            string
	SessionDir              string
	Now                     time.Time
	DryRun                  bool
	BacklogQuery            prbacklog.Query
	UsageRead               UsageReadFunc
	ClaudeLaneUsage         ClaudeLaneReader
	RouteUsage              RouteUsageFunc
	AppVersion              func(ctx context.Context, agent config.Agent) string
	UsageReadsOff           func(accountID string) bool
	AccountQuota            func(accountID string) (probe.Usage, bool)
	AccountReserve          func(accountID string) (int, bool)
	AccountCheck            func(ctx context.Context, account string)
	Fingerprint             func([]string) (string, error)
	ReadProgress            func(repositories []string, plan state.ReadPlan) (state.ProgressRead, error)
	NewAdapter              factory.Func
	BeforeSend              func(target string) error
	AfterSend               func(target string, err error)
	Probe                   ProbeFunc
	Reporter                report.Reporter
	Busy                    func(ctx context.Context, y config.Yield) (bool, error)
	Online                  func(ctx context.Context) bool
	NetworkSeenBack         time.Time
	CheckNetwork            func(ctx context.Context) netretry.Finding
	HostLoad                func() string
	LoadReading             func() hostcheck.Load
	HostSession             func(ctx context.Context) bool
	Clock                   func() time.Time
	Routine                 rd.RoutineRef
	RoutineIgnored          bool
	Daemon                  DaemonInfo
	Threads                 func(cli string) ThreadCreator
	Successors              func(cli, coordinator string) ChildSuccessorMaker
	CommandPrefix           string
	RegistryDir             string
	InboxDir                string
	MessagesDir             string
	ProviderRestrictionsDir string
	Away                    func() bool
	Notes                   []string
	SavedHold               func(*control.File) error
	PeerSavedHold           func(string, *config.Config, *control.File) error
}

type ProbeNote struct {
	ID         string     `json:"id"`
	Tier       probe.Tier `json:"tier"`
	OK         bool       `json:"ok"`
	Skipped    string     `json:"skipped,omitempty"`
	ErrorClass string     `json:"errorClass,omitempty"`
	Detail     string     `json:"detail,omitempty"`
}

type HandoffNote struct {
	From              string   `json:"from"`
	To                string   `json:"to,omitempty"`
	Reason            string   `json:"reason"`
	Tried             []string `json:"tried,omitempty"`
	NewThread         string   `json:"newThread,omitempty"`
	Continues         string   `json:"continues,omitempty"`
	Reconciled        bool     `json:"reconciled,omitempty"`
	WouldCreateThread bool     `json:"wouldCreateThread,omitempty"`
	InPlace           string   `json:"inPlace,omitempty"`
	Skipped           []string `json:"skipped,omitempty"`
	DryRun            bool     `json:"dryRun,omitempty"`
}

type Result struct {
	Timing                  *TimingNote      `json:"timing,omitempty"`
	RetrySignal             string           `json:"retrySignal,omitempty"`
	Routes                  *RouteNote       `json:"routes,omitempty"`
	At                      time.Time        `json:"at"`
	Loop                    string           `json:"loop"`
	Target                  string           `json:"target"`
	Control                 string           `json:"control"`
	State                   string           `json:"state"`
	ErrorClass              string           `json:"errorClass,omitempty"`
	ErrorEvidence           *evidence.Detail `json:"errorEvidence,omitempty"`
	LimitAnswered           bool             `json:"limitAnswered,omitempty"`
	ResetsAt                *time.Time       `json:"resetsAt,omitempty"`
	Action                  string           `json:"action"`
	Reason                  string           `json:"reason"`
	Window                  string           `json:"window"`
	UnchangedFor            string           `json:"unchangedFor,omitempty"`
	Reprompts               int              `json:"reprompts,omitempty"`
	NewEpisode              string           `json:"newEpisode,omitempty"`
	Recovery                string           `json:"recovery,omitempty"`
	ModelStep               string           `json:"modelStep,omitempty"`
	Lanes                   *state.LaneCheck `json:"lanes,omitempty"`
	LaneMoves               *LaneMovesNote   `json:"laneMoves,omitempty"`
	LaneStop                *state.LaneStop  `json:"laneStop,omitempty"`
	ErroredChildren         int              `json:"erroredChildren,omitempty"`
	ErroredChildrenPartial  bool             `json:"erroredChildrenPartial,omitempty"`
	ChildErrorNote          bool             `json:"childErrorNote,omitempty"`
	LanesLimited            int              `json:"lanesLimited,omitempty"`
	LoopMessages            int              `json:"loopMessages,omitempty"`
	LanesLine               bool             `json:"lanesLine,omitempty"`
	ChildErrorNoticeStopped bool             `json:"childErrorNoticeStopped,omitempty"`
	Handoff                 *HandoffNote     `json:"handoff,omitempty"`
	OwnerMovedTo            string           `json:"ownerMovedTo,omitempty"`
	ChildrenMoved           int              `json:"childrenMoved,omitempty"`
	ChildrenPending         int              `json:"childrenPending,omitempty"`
	Successors              *ReplaceResult   `json:"successors,omitempty"`
	Redundancy              *health.Summary  `json:"redundancy,omitempty"`
	Probes                  []ProbeNote      `json:"probes,omitempty"`
	Yielded                 bool             `json:"yielded,omitempty"`
	DryRun                  bool             `json:"dryRun,omitempty"`
	Warnings                []string         `json:"warnings,omitempty"`
	UsageWarned             bool             `json:"usageWarned,omitempty"`
	PeerOverdue             []string         `json:"peerOverdue,omitempty"`
	Outcome                 string           `json:"outcome,omitempty"`
	Network                 string           `json:"network,omitempty"`
	HostSession             string           `json:"hostSession,omitempty"`
	HostOverloadTold        bool             `json:"hostOverloadTold,omitempty"`
	Admission               *AdmissionNote   `json:"admission,omitempty"`
	NetworkDownFor          string           `json:"networkDownFor,omitempty"`
	MissingWorktrees        int              `json:"missingWorktrees,omitempty"`
	UnreadWorktrees         []UnreadNote     `json:"unreadWorktrees,omitempty"`
	ProgressHoldDeferred    bool             `json:"progressHoldDeferred,omitempty"`
	Replies                 []ReplyNote      `json:"replies,omitempty"`
	Recorded                bool             `json:"-"`
}

type progressError struct {
	text  string
	cause error
}

func (e progressError) Error() string { return e.text }
func (e progressError) Unwrap() error { return e.cause }

type tick struct {
	metered           *meteredState
	nativeLanes       nativelane.Summary
	laneSlotsSet      string
	lanes             laneCount
	carried           []reply.Reply
	repliesDueAtStart int
	messages          messageCarry

	admission                decide.Admission
	overloadNotice           bool
	progressUnavailable      *state.ProgressUnavailable
	unreadLoaded             bool
	unreadPrevious           *state.UnreadRecord
	unreadErr                error
	unreadNext               *state.UnreadRecord
	progressExisted          bool
	laneHoldMark             *state.LaneProgress
	usageWarn                *usageWarning
	usageView                *state.UsageWatch
	assignment               *assignmentDelivery
	ctl                      control.File
	contextBytes             int
	refusalMark              string
	fallbackMark             bool
	limitResetsAt            time.Time
	routeOutsideList         bool
	heldNudge                bool
	wakeAtStart              time.Time
	claims                   map[string]*session.Claim
	sessionDir               string
	incidentDecisions        incident.Decisions
	incidentStateLoaded      bool
	incidentAdapter          string
	incidentTarget           string
	incidentReturn           *incident.Return
	returnSaved              bool
	incidentObservation      incident.Observation
	incidentControl          *incident.Controls
	incidentProbes           incident.Probes
	incidentLimitWait        decide.LimitWait
	stepWait                 bool
	idleFactsAfterWake       string
	idleRepeat               *state.IdleRepeatRecord
	idleRepeatAfterWake      string
	idleRepeatUnchanged      bool
	idleNow, idleAfterWake   string
	turnEndedAt              time.Time
	idleTurns                adapter.TurnRecorder
	idleFactParts            []string
	idleReadAfterWake        bool
	incidentLimitWaitReport  string
	incidentTurnRetry        string
	turnRetryAlreadyQueued   bool
	resolvedMove             bool
	afterSave                []func()
	incidentTimingCause      string
	chatClosedCause          string
	chatClosedAction         string
	chatClosedReason         string
	lanesRetried             int
	lanesAtLimit             int
	limitedLanes             []laneAtLimit
	laneCharges              map[string]int64
	lanesMoved               map[string]bool
	laneMoves                *laneMoves
	notices                  *state.LaneNotices
	noticesUnread            bool
	returnHeld               bool
	lanesLimitUntil          time.Time
	lanesLimitWindow         decide.LimitWindow
	laneRecoveryOn           bool
	lanesInRecovery          map[string]bool
	lanesPerEpisode          int
	incidentLanes            incident.LaneWork
	handoffAvailable         bool
	progress                 *state.Progress
	observedTarget           string
	awaitingInput            bool
	awaitingChildren         []string
	incidentRouteListChanged bool
	newThreadCapped          bool
	newThreadUnresolved      bool
	incidentNewThread        bool
	decisionInput            decide.Input
	childNoticeKept          []decide.CoveredChild
	childKey                 []byte
	childKeyRead             bool
	childNoticeNew           []string
	deferredInteraction      bool
	ctx                      context.Context
	cfg                      *config.Config
	loop                     config.Loop
	fb                       *config.Fallbacks
	opts                     Options
	now                      time.Time
	res                      *Result
	st                       state.File
	reg                      *health.Registry
	deadline                 time.Time
	reserve                  time.Duration
	probesDeferred           bool
	switchBackDeferred       bool
	switchBackReserveBlocked bool
	inPlaceHold              string
	inPlaceWaiting           bool
	inPlaceUnsent            decide.UnsentHold
	firstStep                bool
	returnTo                 string
	budgetWarned             bool
	networkChecked           bool
	reserveNetwork           time.Duration
	heldCheck                bool
	networkOffline           bool
	networkGated             bool
	networkInconclusive      bool
	outageJudged             bool
	wakesReleased            bool
	progressCounted          time.Duration
	progressPrevObserved     time.Time
	gitMoved                 bool
	gitProgressAt            time.Time
	laneExtensionsOut        bool
	probeSucceeded           bool
	sessionRecovered         bool
	savedSends               int64
	unsettledBriefs          []control.Brief
	briefHold                []control.Brief
	stopRequested            bool
	stopLanesFor             time.Time
	stopLanesDropQueued      bool
	laneStopsRecorded        map[string]bool
	laneStopReportRecorded   bool
	parentStopped            bool
	laneStop                 *state.LaneStop
	sendsRead                bool
	keepFailureCounters      bool
	stopsMade                []string
	enabled                  bool
	schedule                 state.ScheduleInput
	startClock               time.Time
	gap                      *state.Gap
	stBeforeRecords          state.File
	quietFailure             bool
	noResetWait              time.Duration
	queuedRetry              adapter.ProviderRetryReleaser
	ownRetry                 adapter.OwnRetry
	retryReleased            bool
	retryKept                string
	undeliveredKept          bool
	unidentifiedKept         bool
	stepBeforeHandoff        func() (bool, error)
	agentRead                *agentRead
	quietObs                 *decide.Observation
	personClaimed            bool
	observeSpent             time.Duration
	lateReports              int
	lateProbed               bool
	graphFailed              bool
	graphClosed              bool
	handoffObs               decide.Observation
	waiting                  *graphWaiting
	hostEpisode              *hostEpisode
	hostEpisodeWas           hostEpisode
	move                     *control.MoveRequest
	moveSettled              bool
	moveNotIssued            bool
	moveGrantExpired         bool
	switchRec                *state.ModelSwitch
	switchUnread             bool
	providerRestrictions     accounts.ProviderRestrictionsFile
	providerRestrictionsErr  error
	providerRestrictedName   string
	accountHolds             accounts.AccountHoldsFile
	accountHoldsErr          error
	refusedAccount           string
	observedAgent            config.Agent
	limitAnswered            bool
	answerForAllModels       bool
}

func (t *tick) warn(format string, a ...any) {
	t.res.Warnings = append(t.res.Warnings, fmt.Sprintf(format, a...))
}

func (t *tick) report(typ, text string, data map[string]any) {
	_, _ = t.reportSent(typ, text, data)
}

func (t *tick) reportSent(typ, text string, data map[string]any) (sent, retryStopped bool) {
	if t.opts.DryRun {
		return false, false
	}
	ctx, cancel, ok := t.reportContext(typ, text)
	if !ok {
		return false, false
	}
	defer cancel()
	if err := t.opts.Reporter.Report(ctx, report.Event{Type: typ, Loop: t.loop.Name, Text: text, At: t.now, Data: data}); err != nil {
		t.warn("report %s: %v", typ, err)
		return false, errors.Is(err, report.ErrNoRetry)
	}
	return true, false
}

func (t *tick) reportOnce(slot **state.OnceReport, key, typ, text string, data map[string]any) {
	if t.opts.DryRun {
		return
	}
	if *slot == nil || (*slot).Key != key {
		*slot = &state.OnceReport{Key: key}
	}
	r := *slot
	if r.Sent || r.RetryStopped || r.Attempts >= state.MaxOnceAttempts {
		return
	}
	r.Attempts++
	r.Sent, r.RetryStopped = t.reportSent(typ, text, data)
}

func Tick(ctx context.Context, cfg *config.Config, opts Options) (Result, error) {
	if !opts.LastConfigReadAt.IsZero() && !opts.StopOnly {
		journalErr := incident.Append(cfg.Loop.StateDir, incident.Record{Kind: "check_refused", Runtime: &incident.RuntimeEvent{Reason: "safety_guard"}, CheckStartedAt: time.Now().UTC(), Build: opts.Version, DryRun: opts.DryRun, Outcome: "failed"})
		return Result{Loop: cfg.Loop.Name, Action: string(decide.None), Reason: "refused: only a stop may be carried out from the last configuration read"}, errors.Join(ErrLastConfigNotStop, journalErr)
	}
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	if opts.ReadProgress == nil {
		if fp := opts.Fingerprint; fp != nil {
			opts.ReadProgress = func(repositories []string, _ state.ReadPlan) (state.ProgressRead, error) {
				f, err := fp(repositories)
				return state.ProgressRead{Fingerprint: f}, err
			}
		} else {
			opts.ReadProgress = func(repositories []string, plan state.ReadPlan) (state.ProgressRead, error) {
				return state.ReadProgress(context.Background(), repositories, plan)
			}
		}
	}
	if opts.Fingerprint == nil {
		opts.Fingerprint = state.Fingerprint
	}
	if opts.NewAdapter == nil {
		opts.NewAdapter = factory.New
	}
	if opts.Probe == nil {
		opts.Probe = probe.Run
	}
	if opts.Reporter == nil {
		opts.Reporter = report.Nop{}
	}
	if opts.Busy == nil {
		opts.Busy = runBusy
	}
	if opts.Clock == nil {
		opts.Clock = time.Now
	}
	if opts.CheckNetwork == nil {
		opts.CheckNetwork = networkCheck(cfg, opts.Online)
	}
	if opts.Successors == nil {
		opts.Successors = defaultSuccessors(cfg.Loop.StateDir)
	}
	if opts.Threads == nil {
		opts.Threads = bbThreads
	}
	now := opts.Now.UTC()
	res := Result{At: now, Loop: cfg.Loop.Name, Action: string(decide.None), DryRun: opts.DryRun}
	t := &tick{ctx: ctx, cfg: cfg, loop: cfg.Loop, fb: cfg.FallbackSet, opts: opts, now: now, res: &res}
	t.startClock = opts.Clock()
	t.deadline = t.startClock.Add(tickBudget(cfg.Loop) + checkTail)
	if !opts.Deadline.IsZero() && opts.Deadline.Before(t.deadline) {
		t.deadline = opts.Deadline
	}
	t.reserve = reserveFingerprint + reserveSend + reserveReports
	if opts.CheckNetwork != nil {
		t.reserveNetwork = cfg.Loop.NetworkCheckTimeout()
		if t.reserveNetwork <= 0 {
			t.reserveNetwork = config.DefaultNetworkTimeout
		}
		t.reserve += t.reserveNetwork
	}
	if opts.RoutineIgnored {
		t.warn("routine identity ignored: --routine takes source/routine or source/routine/invocation; this check ran without it")
	}
	for _, note := range opts.Notes {
		t.warn("%s", note)
	}
	t.graphSync()
	err := t.run()
	t.releaseClaims()
	t.graphClose()
	rec, journalErr := t.recordIncident(err != nil)
	if journalErr != nil {
		t.warn("incident history write failed; diagnostic evidence is incomplete")
		err = errors.Join(err, journalErr)
		res.Recorded = false
	}
	if !t.opts.DryRun {
		if rollupErr := state.RecordActivityRollup(t.loop.StateDir, activityCheckFromIncident(rec)); rollupErr != nil {
			t.warn("daily activity rollup could not be recorded: %v", rollupErr)
		}
	}
	return res, err
}

func (t *tick) sessionDirectory() (string, error) {
	if t.sessionDir != "" {
		return t.sessionDir, nil
	}
	dir := t.opts.SessionDir
	if dir == "" {
		d, tightened, err := session.Dir(true)
		if err != nil {
			return "", err
		}
		if tightened {
			t.warn("the session claim directory %s was not private; it is now 0700", d)
		}
		dir = d
	}
	t.sessionDir = dir
	return dir, nil
}

func (t *tick) claim(a config.Agent) error {
	id, ok := session.Of(a)
	if !ok {
		return nil
	}
	if t.claims[id.Key()] != nil {
		return nil
	}
	dir, err := t.sessionDirectory()
	if err != nil {
		return err
	}
	c, err := session.Take(dir, id, session.Holder{Loop: t.loop.Name, PID: os.Getpid(), Since: t.opts.Clock().UTC(), Until: t.deadline.UTC()})
	if err != nil {
		return err
	}
	if t.claims == nil {
		t.claims = map[string]*session.Claim{}
	}
	t.claims[id.Key()] = c
	return nil
}

const ReasonClaimUnsafe = "session claim unsafe; no action taken"

func (t *tick) noteSession(id session.Identity) {
	if !t.opts.DryRun && t.cfg.Path() != "" {
		_ = session.Note(t.sessionDir, id, session.Supervisor{Loop: t.loop.Name, Config: t.cfg.Path(), StateDir: t.loop.StateDir, SeenAt: t.now}, 100*time.Millisecond)
	}
}

func (t *tick) claimActive(a config.Agent) error {
	id, ok := session.Of(a)
	if !ok {
		if observed, yes := session.Observed(a); yes && !t.opts.DryRun {
			if _, err := t.sessionDirectory(); err == nil {
				t.noteSession(observed)
			}
		}
		return nil
	}
	err := t.claim(a)
	var claimed *session.ClaimedError
	var undetermined *session.UndeterminedError
	var unsafe *session.UnsafeError
	switch {
	case errors.As(err, &claimed):
		t.res.State, t.res.Window, t.res.Reason = "not observed", "not checked", "another loop is acting on this session"
		if claimed.Stuck() {
			t.reportStuckClaim(claimed)
			t.res.Reason = "another loop's stuck check holds this session"
			return t.record(err)
		}
		return err
	case errors.As(err, &unsafe):
		t.res.State, t.res.Window, t.res.Reason = "not observed", "not checked", ReasonClaimUnsafe
		return t.record(fmt.Errorf("session claim: %v; no action taken: %s", unsafe, unsafe.Fix()))
	case errors.As(err, &undetermined):
		t.warn("session claim unavailable (%v); this check is not protected against another loop acting on the same session at the same moment", err)
	case err != nil:
		t.res.State, t.res.Window, t.res.Reason = "not observed", "not checked", ReasonClaimUnsafe
		return t.record(fmt.Errorf("session claim: %v; no action taken", err))
	default:
		t.noteSession(id)
	}
	t.noteClaimEpisode(undetermined)
	return nil
}

func (t *tick) noteClaimEpisode(undetermined *session.UndeterminedError) {
	if t.opts.DryRun {
		return
	}
	unavailable := undetermined != nil
	if unavailable != t.st.ClaimUnavailable {
		t.st.ClaimUnavailable = unavailable
		kind := "recovered"
		if unavailable {
			kind = "degraded"
		}
		t.st.ClaimReport = &state.OnceReport{Key: fmt.Sprintf("%s:%s", kind, t.now.UTC().Format(time.RFC3339))}
	}
	if t.st.ClaimReport == nil {
		return
	}
	if strings.HasPrefix(t.st.ClaimReport.Key, "degraded:") {
		t.reportOnce(&t.st.ClaimReport, t.st.ClaimReport.Key, "degraded", fmt.Sprintf("%s: session claims are unavailable (%s); checks are not protected against another loop acting on the same session at the same moment", t.loop.Name, claimReason(undetermined)), map[string]any{"sessionClaim": "unavailable"})
	} else {
		t.reportOnce(&t.st.ClaimReport, t.st.ClaimReport.Key, "recovered", fmt.Sprintf("%s: session claims are available again", t.loop.Name), map[string]any{"sessionClaim": "available"})
	}
}

func claimReason(e *session.UndeterminedError) string {
	if e == nil {
		return "no user state directory"
	}
	return e.Error()
}

func (t *tick) reportStuckClaim(c *session.ClaimedError) {
	t.warn("%v", c)
	key := fmt.Sprintf("%d:%s", c.Holder.PID, c.Holder.Since.UTC().Format(time.RFC3339Nano))
	t.reportOnce(&t.st.StuckClaimReport, key, "error", fmt.Sprintf("%s: %v", t.loop.Name, c), map[string]any{"sessionClaim": "stuck", "holderLoop": c.Holder.Loop, "holderPid": c.Holder.PID})
}

func (t *tick) claimOther(a config.Agent) (*session.ClaimedError, error) {
	err := t.claim(a)
	var claimed *session.ClaimedError
	if errors.As(err, &claimed) {
		return claimed, nil
	}
	return nil, err
}

func (t *tick) releaseClaims() {
	for _, c := range t.claims {
		c.Release()
	}
	t.claims = nil
}

func (t *tick) resolve(target string) (string, config.Agent) {
	id, agent, _ := t.resolveWhy(target)
	return id, agent
}

func (t *tick) resolveWhy(target string) (string, config.Agent, string) {
	if target == state.Primary {
		return target, t.loop.Agent, ""
	}
	c, ok := t.fb.Find(target)
	if !ok || c.Disabled {
		t.warn("active target %q is no longer an enabled fallback; returning to primary", target)
		why := incident.ReturnRemoved
		if ok {
			why = incident.ReturnDisabled
		}
		return state.Primary, t.loop.Agent, why
	}
	if isNewThread(c) {
		a, ok := t.st.CandidateAgent(c)
		if !ok {
			t.warn("active target %q has no created thread on record; returning to primary", target)
			return state.Primary, t.loop.Agent, incident.ReturnNoCreatedThread
		}
		return c.ID, a, ""
	}
	return c.ID, c.Agent, ""
}

func (t *tick) resolveActive() (string, config.Agent) {
	saved := t.st.Target()
	target, agent, why := t.resolveWhy(saved)
	if target != saved {
		t.st.ActiveTarget, t.st.TargetSetBy = target, state.SetByConfiguration
		t.st.ReapplyRoute = true
		t.resolvedMove = true
		if why != "" {
			t.incidentReturn = &incident.Return{FromKey: incident.TargetKey(saved), Reason: why}
		}
	}
	return target, agent
}

func (t *tick) label(target string) string {
	_, a := t.resolve(target)
	return target + " (" + a.Describe() + ")"
}

func (t *tick) childInput(a adapter.Adapter, gate decide.Control, obs decide.Observation) error {
	t.awaitingChildren = obs.AwaitingChildren
	d := t.decide("child_input", decide.Input{Control: gate, Obs: obs})
	t.res.Action, t.res.Reason = string(d.Action), d.Reason
	t.res.Reprompts = t.st.Reprompts
	if a != nil {
		t.st.LastState = string(obs.State)
	}
	var actErr error
	if !t.opts.DryRun {
		actErr = t.act(a, d)
	}
	return t.record(actErr)
}

func (t *tick) loadControl() (control.File, error) {
	return control.LoadWithSavedHold(t.loop.StateDir, t.opts.SavedHold)
}

func (t *tick) run() error {
	loop, res := t.loop, t.res
	ctl, err := t.loadControl()
	if err != nil {
		return err
	}
	res.Control = ctl.Summary()
	t.ctl = ctl
	t.takeMove()
	defer t.settleMoveIfUnsettled()
	t.briefHold, t.stopRequested = ctl.BriefHold, ctl.Stop
	if ctl.Stop && ctl.StopLanesAt != nil {
		t.stopLanesFor = ctl.StopLanesAt.UTC()
		t.stopLanesDropQueued = ctl.StopLanesDropQueued
	}
	t.enabled = ctl.Enabled
	t.incidentControl = incident.Gate(ctl.Gate())
	if t.st, err = state.Load(loop.StateDir); err != nil {
		return err
	}
	t.incidentStateLoaded = true
	if !loop.PromptContext {
		t.st.ContextSent = nil
	}
	t.wakeAtStart = t.st.LastSendAttemptAt
	t.savedSends = t.st.SendsRecorded
	t.schedule = t.scheduleInput(ctl)
	t.gap = t.gapToReport()
	if !ctl.Stop {
		t.st.StopRequestedSent = false
	}
	t.loadLaneNotices()
	t.restoreLaneNotices(ctl.Stop)
	t.keepCurrentRoute()
	t.loadMetered()
	t.loadModelSwitch()
	target, agent := t.resolveActive()
	res.Target = target
	t.incidentTarget = target
	t.incidentAdapter = agent.Adapter

	gate := ctl.Gate()
	t.repliesDueAtStart = t.settleReplies(target, gate)
	if gate.Stop {
		return t.stop(target, agent, gate)
	}
	if t.opts.StopOnly {
		res.State, res.Action, res.Reason, res.Window = "not observed", string(decide.None), "stop no longer requested; nothing done", "not checked"
		t.keepFailureCounters = true
		return t.record(nil)
	}
	t.refuseLaneRequestsWhileOff()
	if !gate.Enabled || gate.Paused || gate.AwaitingUser || gate.Completed {
		switch {
		case !gate.Enabled:
			res.Reason = "disabled"
		case gate.Paused:
			res.Reason = "paused"
		case gate.AwaitingUser:
			res.Reason = "awaiting user"
		default:
			res.Reason = "completed"
		}
		res.State, res.Window = "not observed", "not checked"
		t.heldCheck = true
		return t.record(nil)
	}
	if loop.Limits.DeadlineReached(t.now) {
		d := t.decide("deadline", decide.Input{Control: gate, DeadlineReached: true})
		res.Action, res.Reason = string(d.Action), d.Reason
		res.State, res.Window = "not observed", "not checked"
		var actErr error
		if !t.opts.DryRun {
			actErr = t.act(nil, d)
		}
		return t.record(actErr)
	}
	if pc := PersonClaimOf(loop.StateDir, t.now); pc != decide.PersonClaimNone {
		if t.move != nil {
			t.settleMove("refused", "person_claim", "a person's claim on this loop's session stood (looptender claim session), so the move to "+t.move.Route+" was dropped; ask again after it is released")
		}
		if pc == decide.PersonClaimHeld {
			t.noticeLongClaim()
		}
		t.personClaimed = true
		d := t.decide("person_claim", decide.Input{Control: gate, PersonClaim: pc})
		res.Action, res.Reason = string(d.Action), d.Reason
		res.State, res.Window = "not observed", "not checked"
		var actErr error
		if d.Action == decide.AwaitUser && !t.opts.DryRun {
			actErr = t.act(nil, d)
		}
		return t.record(actErr)
	}
	if err := t.countUnrecordedSends(); err != nil {
		res.State, res.Window, res.Reason = "not observed", "not checked", "send record unreadable; no automatic provider work"
		return t.record(err)
	}
	if len(t.unsettledBriefs) > 0 {
		res.State, res.Window = "not observed", "not checked"
		return t.record(t.holdForBriefs())
	}
	if err := t.sendAllowance(); err != nil {
		res.State, res.Window = "not observed", "not checked"
		return t.record(t.sendAllowanceFailure(err))
	}
	if timeout := loop.Limits.NoProgressTimeout.Duration; timeout > 0 {
		p, err := t.observeProgress(target, agent)
		if err != nil {
			res.State, res.Window, res.Reason = "not observed", "not checked", "progress allowance unavailable; no automatic provider work"
			if u := state.ProgressUnavailableOf(err); u != nil {
				t.progressUnavailable = u
				res.Reason = "could not verify Git progress: " + u.Text + "; no automatic provider work"
			}
			return t.record(err)
		}
		t.progress = &p
		t.resetUnreadDeferrals()
		if t.gitMoved {
			if err := state.NoteGitProgress(loop.StateDir, t.now, t.opts.DryRun); err != nil {
				t.warn("lane progress could not record the Git change; lane extensions are not renewed in this check: %v", err)
			}
		}
		if p.Reached(t.now, timeout) && (t.networkDown() || t.outageJustEnded()) {
			if credited, err := state.CreditProgress(loop.StateDir, p, t.progressCounted, t.opts.DryRun); err == nil {
				p, t.progressCounted = credited, 0
				t.progress = &p
			}
		}
		if loop.Progress.Lanes {
			t.gitProgressAt = t.laneGitTime(p)
			var yield bool
			p, yield = t.countLaneProgress(p, timeout, target, agent)
			t.progress = &p
			if yield {
				res.Yielded, res.Reason, res.State, res.Window = true, "yielded: busy check reports other work", "not observed", "not checked"
				return t.record(nil)
			}
		}
		verdict := t.unreadVerdict(p, timeout)
		if verdict.Defer {
			res.ProgressHoldDeferred = true
			t.warn("the no-progress hold is deferred: %s could not be read by Git at this check, so whether it progressed is unknown; see status", worktreeWords(len(t.unreadNext.Worktrees)))
		}
		if len(t.awaitingChildren) > 0 {
			res.State, res.Window = "not observed", "not checked"
			if !t.lanesStillAllowed() {
				res.Action, res.Reason = string(decide.None), "controls prevented lane input escalation"
				return t.record(nil)
			}
			if !verdict.Hold {
				return t.childInput(nil, gate, decide.Observation{State: decide.Unknown, AwaitingChildren: t.awaitingChildren})
			}
		}
		if verdict.Hold {
			t.markLaneHold()
			d := t.decide("progress_limit", decide.Input{Control: gate, NoProgressReached: true, LanesTracked: loop.Progress.Lanes, LaneExtensionsOut: t.laneExtensionsOut, UnreadTreatedUnchanged: verdict.AssumedUnchanged})
			res.Action, res.Reason = string(d.Action), d.Reason
			res.State, res.Window = "not observed", "not checked"
			var actErr error
			if !t.opts.DryRun {
				actErr = t.act(nil, d)
			}
			return t.record(actErr)
		}
	}
	if y := loop.Yield; y != nil {
		busy, err := t.opts.Busy(t.ctx, *y)
		if err != nil {
			t.warn("busy check failed; not yielding: %v", err)
		} else if busy {
			res.Yielded, res.Reason, res.State, res.Window = true, "yielded: busy check reports other work", "not observed", "not checked"
			return t.record(nil)
		}
	}
	t.admit()

	t.completeOwnerMove()
	t.completeChildMove()
	t.finishCarriedMoves()
	if held := t.replaceBlockedChildren(); held {
		res.State, res.Window = "not observed", "not checked"
		return t.record(nil)
	}
	moved, held := t.reconcileNewThread()
	if held {
		res.State, res.Window = "not observed", "not checked"
		return t.record(nil)
	}
	if moved {
		target, agent = t.resolve(t.st.Target())
		res.Target, t.incidentTarget, t.incidentAdapter = target, target, agent.Adapter
	}
	if err := t.claimActive(agent); err != nil {
		return err
	}
	a, err := t.newAdapter(agent, loop.StateDir, target)
	if err != nil {
		res.State, res.Window, res.Reason = "not observed", "not checked", "could not build the target's adapter; no action taken"
		t.noteAgentRead(target, agent, decide.Observation{}, err)
		return t.record(err)
	}
	t.observedTarget = target
	obs, err := t.observe(a)
	t.graphChildren(agent.Adapter, target, obs, err != nil)
	reviewProgress := agent.BB.RetryErroredLanes() && len(obs.ErroredChildren) > 0 && len(obs.AwaitingChildren) == 0 && !obs.ChildrenUnverified
	if err == nil && !reviewProgress {
		t.observeLaneProgress(obs, target, agent)
	}
	t.incidentObservation = incident.Observed(obs, agent.Adapter, err != nil)
	t.awaitingInput = obs.AwaitingInput
	t.noteAgentRead(target, agent, obs, err)
	t.recordFormatChanges(a, agent, target)
	if err != nil {
		res.State, res.Reason, res.Window = string(decide.Unknown), "could not verify state; no action taken", "not checked"
		return t.record(err)
	}
	t.countLanes(obs, target, agent)
	obs = t.spendClass(target, obs)
	obs = t.answeredLimit(target, obs)
	t.quietObs = &obs
	t.settleSpend(a, target, obs)
	res.State = string(obs.State)
	t.refreshBBConcurrency(a)
	t.loadProviderRestrictions()
	t.modelSwitch(a, target, agent, obs)
	t.reapplyRoute(target, obs)
	t.noteRouteList()
	t.sessionRecovered = obs.State == decide.Active || obs.State == decide.Idle
	if obs.State == decide.Error {
		res.ErrorClass = string(obs.ErrorClass)
		d := evidence.Clean(obs.Evidence)
		res.ErrorEvidence = &d
	}
	if obs.RetryExpired {
		res.RetrySignal = "expired"
	}
	if obs.RetryDeclined {
		res.RetrySignal = "declined"
	}
	if len(obs.AwaitingChildren) > 0 {
		res.Window = "not checked"
		return t.childInput(a, gate, obs)
	}
	if obs.DeferredInteraction {
		d := t.decide("normal", decide.Input{Control: gate, Obs: obs})
		res.Action, res.Reason, res.Window = string(d.Action), d.Reason, "not checked"
		res.Reprompts, t.st.LastState = t.st.Reprompts, string(obs.State)
		var actErr error
		if !t.opts.DryRun {
			t.deferredInteraction = d.DeferredInteraction
			actErr = t.act(a, d)
			if adopter, ok := a.(adapter.InteractionAdopter); ok && actErr == nil && t.deferredInteraction {
				actErr = adopter.AdoptInteraction(t.ctx)
			}
		}
		return t.record(actErr)
	}
	if obs.AwaitingInput && !t.st.AwaitingReported && !t.opts.DryRun && t.reserveReport("awaiting_input") {
		t.st.AwaitingReported = true
		t.report("await_user", fmt.Sprintf("%s: %s is waiting on a person (pending interaction)", loop.Name, target), map[string]any{"target": target, "pendingInteraction": true})
	} else if !obs.AwaitingInput {
		t.st.AwaitingReported = false
	}
	if !obs.ResetsAt.IsZero() {
		r := obs.ResetsAt.UTC()
		res.ResetsAt = &r
	}
	if !t.limitAnswered {
		t.noteUsageLimit(target, agent, obs)
		t.limitAccountCheck(agent, obs)
	}
	t.noteRouteAccount(agent)
	inWindow, why, err := window.Inside(loop.Window, t.now)
	if err != nil {
		return err
	}
	res.Window = why
	if done, err := t.modelStep(a, target, obs, inWindow); done {
		return t.record(err)
	}

	var summary health.Summary
	handoffFirst := false
	if t.fb != nil {
		if t.reg, err = health.Load(loop.StateDir); err != nil {
			t.reg = nil
			res.Reason = "could not read fallback health; no action taken"
			return t.record(err)
		}
		if ready := t.filterRestrictedSummary(health.Evaluate(t.fb, t.reg, t.now, target, agent.Group)); ready.Meets && t.meteredMove(ready) == nil {
			handoffFirst = obs.State == decide.Error && contains(loop.Errors.FailoverOn, string(obs.ErrorClass))
		}
		if inWindow && !t.opts.DryRun && !handoffFirst {
			t.scheduledProbes(target, agent.Group)
		}
		summary = t.noteRedundancy(target, agent.Group)
	}

	unchangedFor := time.Duration(0)
	progressed := false
	if len(loop.Progress.Repositories) > 0 {
		var f string
		var err error
		if t.progress != nil {
			f = t.progress.Fingerprint
		} else {
			f, err = t.readProgress(t.st.Fingerprint)
		}
		if err != nil {
			res.Reason = "could not fingerprint repositories; no action taken"
			if u := state.ProgressUnavailableOf(err); u != nil {
				t.progressUnavailable = u
				res.Reason = "could not verify Git progress: " + u.Text + "; no action taken"
			}
			return t.record(err)
		}
		if n := state.MissingWorktrees(f); n > 0 {
			t.warn("%d registered Git worktree(s) no longer exist on disk and were left out of the progress fingerprint; run `git worktree prune` in the repository", n)
			res.MissingWorktrees = n
		}
		changed := !state.SameProgress(t.st.Fingerprint, f)
		progressed = t.st.Fingerprint != "" && !t.st.LastProgressAt.IsZero() && changed
		previousFingerprint := t.st.Fingerprint
		t.st.Fingerprint = state.Remember(previousFingerprint, f)
		if previousFingerprint == "" || changed || t.st.LastProgressAt.IsZero() {
			t.st.LastProgressAt = t.now
			t.st.ResetNudges()
		}
		switch {
		case previousFingerprint != "" && changed:
			t.st.ProgressChangedAt, t.st.ProgressBaseline = t.now, false
		case previousFingerprint == "" || t.st.ProgressChangedAt.IsZero():
			t.st.ProgressChangedAt, t.st.ProgressBaseline = t.now, true
		}
		if t.progress != nil {
			t.st.LastProgressAt = t.progress.ChangedAt
			if loop.Progress.Lanes && !t.gitProgressAt.IsZero() && t.gitProgressAt.Before(t.st.LastProgressAt) {
				t.st.LastProgressAt = t.gitProgressAt
			}
		}
		unchangedFor = t.now.Sub(t.st.LastProgressAt)
		res.UnchangedFor = unchangedFor.Truncate(time.Second).String()
	}
	t.reserve = reserveSend + reserveReports + t.reserveNetwork
	unchangedFor = t.stallAfterRetry(obs, target, unchangedFor)
	if obs.State == decide.Active && t.outageKnown() {
		t.networkDown()
	}
	unchangedFor = t.stallSinceActive(obs, unchangedFor)
	sinceWake := 100 * 365 * 24 * time.Hour
	if !t.st.LastSendAttemptAt.IsZero() {
		sinceWake = t.now.Sub(t.st.LastSendAttemptAt)
	}
	sinceReprompt := time.Duration(0)
	if !t.st.LastRepromptAt.IsZero() {
		sinceReprompt = t.now.Sub(t.st.LastRepromptAt)
	}
	if obs.State == decide.Idle || (obs.State == decide.Active && progressed) {
		t.st.Reprompts, t.st.LastRepromptAt = 0, time.Time{}
		t.st.HandoffBriefs = nil
		t.st.ClearDeferrals()
		t.endTurnEpisode()
		t.endUnfamiliarTry()
	}
	if obs.State == decide.Error && obs.SignInTo == "" {
		t.turnWorked(obs)
	}
	if obs.State != decide.Active || t.st.Nudges == 0 {
		t.st.ResetNudges()
	} else if t.st.QueueDeferrals > 0 && !t.st.LastQueueDeferral.IsZero() {
		sinceWake = min(sinceWake, t.now.Sub(t.st.LastQueueDeferral))
	}
	t.anotherErrorDuringTheWait(target, obs)
	failover := t.failoverInput(obs, summary)
	qsInput, qsResetsAt := t.quotaSwitchInput(target)
	prInput, prResetsAt := t.personalReserveInput(target, obs, gate)
	qhInput := t.quotaHoldInput(target)
	ledgerTokens, ledgerCostUSD := t.settleTurnUsage(a, target, obs, gate.Stop)
	t.recordUnrecognizedShapes(a, target, obs, gate.Stop)
	t.recordUnknownError(a, agent, target, obs)
	in := decide.Input{
		Obs: obs, Control: gate, InWindow: inWindow,
		LedgerTokens:    ledgerTokens,
		LedgerCostUSD:   ledgerCostUSD,
		MaxTokens:       loop.Limits.MaxTokens,
		MaxCostEstimate: loop.Limits.MaxCostEstimate,
		UnchangedFor:    unchangedFor, SinceWake: sinceWake,
		ProgressTracked: len(loop.Progress.Repositories) > 0, RetrySilentFor: t.retrySilentFor(obs, target),
		QueuedErrorFor: t.queuedErrorFor(a, obs, target),
		StallAfter:     loop.Progress.StallAfter.Duration, MinWakeInterval: loop.Progress.MinWakeInterval.Duration,
		Failover: failover,
		Nudges:   t.st.Nudges, HeldNudges: t.st.HeldNudges, QueueDeferrals: t.st.QueueDeferrals, MaxNudges: loop.Progress.MaxNudges,
		Reprompts: t.st.Reprompts, MaxReprompts: loop.Errors.MaxReprompts, BackoffKept: t.st.Reprompts == 0 && !t.st.LastRepromptAt.IsZero(),
		SinceLastReprompt: sinceReprompt, Backoff: loop.Errors.Backoff.Duration, NoResetWait: t.noResetWait,
		SwitchBackReady: t.switchBackReady(target), ReturnKeepsLanes: t.returnKeepsLanes(target, agent),
		QuotaSwitch:     qsInput,
		PersonalReserve: prInput,
		HoldAt:          qhInput,
		ObservedOnly:    t.observedOnly(),
		ObservedWake:    t.observedWake(),
		ObservedReset:   t.observedReset(agent),
	}
	in.ChatClosedFor, in.ChatClosedLimit = t.chatClosedFor(obs, ctl), agent.ClosedChatHoldAfter()
	in.MeteredTurn, in.MeteredMove = t.meteredGate(target), t.meteredMove(summary)
	in.UnfamiliarTried, in.UnfamiliarFor = t.unfamiliarTry(target, obs)
	in.SignInAcknowledged = t.signInAcknowledged(obs)
	in.SpendAcknowledged = t.spendAcknowledged(a, obs)
	in.AssignmentReady = t.assignmentObservation(a, obs)
	in.UsageWarning = t.usageWatchObservation()
	in.HostOverload = t.hostOverloadObservation(obs)
	in.LaneSlots = t.laneSlotsInput(obs)
	t.idleTurns, _ = a.(adapter.TurnRecorder)
	if r, ok := a.(adapter.TurnEndReader); ok {
		t.turnEndedAt, _ = r.LastTurnEndedAt()
	}
	in.IdleSpacing = t.idleSpacingInput(obs, ctl)
	in.SendsNearCap, in.IdleUnchanged = t.sendWindowInput(obs, ctl, target, in.IdleSpacing)
	in.RepliesPending = t.repliesDueAtStart
	restricted := obs.State == decide.Error && obs.ErrorClass == decide.ErrRestricted
	if !restricted || t.st.DeclineHeldTarget != target {
		t.st.DeclineHeldTarget = ""
	}
	switch {
	case obs.State == decide.Error && decide.Declined(obs.ErrorClass):
		if !decide.SameDecline(t.st.DeclineHeldAt, t.personResumed(), t.st.LastSendAttemptAt) {
			t.st.DeclineHeldAt = t.now
		}
	case !t.st.DeclineHeldAt.IsZero() && decide.DeclineSettled(t.st.DeclineHeldAt, obs, tellsTurnEnd(a), t.personSteppedIn()):
		t.st.DeclineHeldAt = time.Time{}
	}
	in.AfterDecline = !t.st.DeclineHeldAt.IsZero()
	in.DeclineAcknowledged = restricted && t.st.DeclineHeldTarget == target
	t.observedAgent = agent
	if restricted {
		t.refusedAccount = agent.Account
	}
	in = t.withStandingHolds(in, agent)
	currentProv := routeProvider(agent)
	if in.ProviderRestricted {
		t.providerRestrictedName = currentProv
		if r, ok := accounts.ProviderRestrictionFor(t.providerRestrictions, currentProv); ok {
			t.refusedAccount = r.Account
		}
	}
	if in.AccountHeld {
		t.refusedAccount = agent.Account
	}
	t.recordRestriction(agent, obs, in.DeclineAcknowledged)
	if ctl.Question != nil && !t.opts.DryRun {
		t.withdrawQuestion(ctl.Question.ID)
	}
	refusals := t.gaugeRefusals(obs)
	in.RefusalStreak, in.RefusalAskAfter = refusals.Streak, loop.Refusal.AskAfterCount()
	if t.limitNeedsAStep(in) {
		if !t.opts.DryRun && !t.admission.Defer {
			summary = t.recheckSteps(target, agent.Group, summary)
			t.firstStep = t.firstStepDue(target, agent.Group)
			in.Failover.Available = summary.Meets || t.firstStep
			if in.MeteredMove = t.meteredMove(summary); t.firstStep {
				in.MeteredMove = nil
			}
		}
		in.Failover.StepLater = t.aStepComesLater(target, agent.Group)
		in.Failover.StepWaiting, in.Failover.StepTryDue = t.stepTry(target, obs)
	}
	if obs.State == decide.Error && obs.ErrorClass == decide.ErrRefused {
		in.SinceRefusal = refusals.Since(t.now)
	}
	in.HungTurn = t.hungTurn(obs, progressed, in)
	in.HungStop = t.hungStop(obs, in.HungTurn)
	if failover.Eligible && obs.State == decide.Error && t.fb != nil && !summary.Meets {
		t.warn("handoff refused: %d of the required %d distinct healthy fallbacks", summary.Distinct, summary.Min)
	}
	if len(t.st.ChildErrorsAnnouncedV1) > 0 {
		if len(t.st.ChildErrorsAnnounced) == 0 {
			t.st.ChildErrorsAnnounced = decide.CoverChildren(nil, t.st.ChildErrorsAnnouncedV1, t.now, childErrorMaxCovered)
		}
		t.st.ChildErrorsAnnouncedV1 = nil
	}
	announced, noticeFor := t.keyChildRecords(obs)
	kept, unannounced := announced, []string(nil)
	errored, keyedErrored := t.childHashes(obs.ErroredChildren)
	healthy, keyedHealthy := t.childHashes(obs.HealthyChildren)
	keyed := keyedErrored && keyedHealthy
	if keyed {
		kept, unannounced = decide.CoveredChildren(errored, healthy, announced, !obs.ChildrenUnverified, t.now, loop.Progress.MinWakeInterval.Duration)
	}
	in.UnannouncedErroredChildren = len(unannounced)
	in.ChildErrorNoticeAttempts, in.MaxChildErrorNotices = t.st.ChildErrorNoticeAttempts, loop.Errors.MaxReprompts
	in.UndeliveredKept, in.UnidentifiedKept = t.undeliveredKept, t.unidentifiedKept
	in.OnlyRetryQueued = t.onlyRetryQueued(a, in)
	review := t.recoverLanes(a, agent, obs, decide.Decide(in), inWindow)
	if review.unverified {
		obs.ChildrenUnverified, obs.DirectChildren = true, nil
		if review.pending != "" {
			obs.AwaitingChildren = []string{review.pending}
		}
		in.Obs, in.AssignmentReady, in.LaneSlots = obs, 0, decide.LaneSlots{}
		t.incidentObservation = incident.Observed(obs, agent.Adapter, false)
		t.countLanes(obs, target, agent)
	}
	if reviewProgress {
		t.observeLaneProgress(obs, target, agent)
	}
	if review.controlBlocked {
		res.Action, res.Reason = string(decide.None), "controls prevented lane recovery"
		return t.record(nil)
	}
	if len(obs.AwaitingChildren) > 0 {
		return t.childInput(a, gate, obs)
	}
	obs = t.moveNativeLanes(obs, target, decide.Decide(in), inWindow, nativelane.ResumeHeadless)
	in.Obs = obs
	t.moveLanes(a, agent, obs, decide.Decide(in), inWindow, summary)
	unannounced = t.lanesNotInRecovery(unannounced)
	t.childNoticeKept, t.childNoticeNew = kept, unannounced
	if !t.opts.DryRun {
		t.st.ChildErrorsAnnounced = kept
	}
	if !obs.ChildrenUnverified && keyed {
		if pending := strings.Join(unannounced, ","); pending != noticeFor {
			t.st.ChildErrorNoticeFor, t.st.ChildErrorNoticeAttempts = pending, 0
		}
	}
	res.ErroredChildren, res.ErroredChildrenPartial = len(obs.ErroredChildren), obs.ChildrenUnverified && len(obs.ErroredChildren) > 0
	in.UnannouncedErroredChildren = len(unannounced)
	in.ChildErrorNoticeAttempts, in.MaxChildErrorNotices = t.st.ChildErrorNoticeAttempts, loop.Errors.MaxReprompts
	res.ChildErrorNoticeStopped = len(unannounced) > 0 && in.ChildErrorNoticeAttempts >= in.MaxChildErrorNotices
	in.UnannouncedLanes, in.LaneNoticeAttempts, in.MaxLaneNotices = len(t.nativeLanes.Unannounced), t.nativeLanes.NoticeAttempts, loop.Errors.MaxReprompts
	t.decisionInput = in
	d := t.decide("normal", in)
	if d.Action == decide.AwaitUser && obs.State == decide.Error && obs.SignInTo == "" && !decide.Declined(obs.ErrorClass) && decide.RepromptsSpent(in) && t.st.UnconfirmedReprompts > 0 {
		if decide.StoppedByTurnCap(obs) {
			d.Reason += fmt.Sprintf("; %d re-prompts were recorded but could not be confirmed as sent", t.st.UnconfirmedReprompts)
		} else {
			d.Reason = fmt.Sprintf("%s; %d of them were recorded but could not be confirmed as sent", decide.ErrorPersistedReason, t.st.UnconfirmedReprompts)
		}
	}
	recovering := obs.State == decide.Error || obs.State == decide.Active
	needsNetwork := d.QueueDeferred || d.HeldNudge || d.Action == decide.Reprompt || d.Action == decide.Handoff || d.Action == decide.Nudge || (recovering && d.Action == decide.AwaitUser)
	sendsAnyway := d.Action == decide.SwitchBack || obs.State == decide.Active
	if (needsNetwork && t.networkDown()) || (sendsAnyway && t.networkGated) || (d.Action == decide.Wake && t.networkHoldsWake()) {
		in.NetworkDown = true
		t.decisionInput = in
		d = t.decide("network_down", in)
	}
	personMoved := false
	if t.move != nil && !t.opts.DryRun {
		if c, v := t.personMoveVerdict(target, obs, in, d, t.st.SkipHandoffOnce); v == decide.MoveAllowed {
			d = decide.Decision{Action: decide.Handoff, Reason: v.Reason(c.ID)}
			summary = health.Summary{Healthy: []string{c.ID}}
			personMoved = true
		} else {
			why := v.Reason(t.move.Route)
			if v == decide.MoveCheckHeld && d.Reason != "" {
				why += " (" + string(d.Action) + ": " + d.Reason + ")"
			}
			t.settleMove("refused", string(v), why)
		}
	}
	d = t.gateHostSession(obs, in, d)
	d = t.gateObservedWake(a, d, agent)
	d = decide.GateAdmission(t.admission, d)
	d = t.claudeCredentialDecision(a, agent, obs, in.Control, d)
	t.overloadNotice = d.HostOverloadWake
	if t.st.SkipHandoffOnce && !t.opts.DryRun {
		t.st.SkipHandoffOnce = false
		if d.Action == decide.Handoff || d.Action == decide.SwitchBack {
			d = decide.Decision{Action: decide.None, Reason: "a person resumed after a brief that may have been delivered; no route is briefed on this check"}
		}
	}
	if in.DeclineAcknowledged && !in.ObservedOnly && !t.opts.DryRun && !(d.Action == decide.Reprompt && d.Reason == decide.DeclineAcknowledgedReason) {
		t.st.DeclineHeldTarget = ""
	}
	if personMoved && d.Action != decide.Handoff {
		t.settleMove("refused", "gate_changed", "the move to "+t.move.Route+" was dropped: "+d.Reason)
		personMoved = false
	}
	if !personMoved && !t.opts.DryRun && decide.StepBeforeHandoff(d, obs, t.stepBeforeHandoff != nil) {
		if done, err := t.stepBeforeHandoff(); done {
			return t.record(err)
		}
	}
	handoffAttempted := d.Action == decide.Handoff
	res.Action, res.Reason = string(d.Action), d.Reason
	res.ChildErrorNote = decide.ChildErrorNote(in, d) > 0

	var actErr error
	if d.Action == decide.SwitchBack {
		to := t.returnTo
		if to == "" {
			to = state.Primary
		}
		if to != state.Primary {
			res.Reason = "a more preferred route may be available: " + to
		}
		if t.opts.DryRun {
			res.Handoff = &HandoffNote{From: target, To: to, Reason: "switch_back", DryRun: true}
		} else if moved, err := t.switchBack(target); err != nil {
			actErr = err
		} else if !moved {
			in.SwitchBackReady = false
			t.decisionInput = in
			d = t.decide("switch_back_failed", in)
			if d.Action == decide.Wake && t.networkHoldsWake() {
				in.NetworkDown = true
				t.decisionInput = in
				d = t.decide("network_down", in)
			}
			res.ChildErrorNote = decide.ChildErrorNote(in, d) > 0
			why := " (" + to + " failed its probe; staying on the fallback)"
			if t.switchBackReserveBlocked {
				why = " (" + to + " is still within its personal usage reserve +5% hysteresis; staying on the fallback)"
			}
			if t.switchBackDeferred {
				why = " (no time left in this check to confirm " + to + "; staying on the fallback)"
			}
			if t.networkOffline {
				why = " (network down, so " + to + " was not probed; staying on the fallback)"
			}
			if t.inPlaceWaiting {
				why = " (the thread is mid-turn, and a switch in place to " + to + " waits for a turn boundary)"
			}
			if t.inPlaceHold != "" {
				d, why = decide.Decision{Action: decide.AwaitUser, Reason: t.inPlaceHoldReason()}, ""
			}
			if t.returnHeld {
				d, why = decide.Decision{Action: decide.None, Reason: returnHeldReason}, ""
			}
			res.Action, res.Reason = string(d.Action), d.Reason+why
			actErr = t.act(a, d)
		}
	} else if d.Action == decide.Handoff {
		setBy := t.st.TargetSetBy
		handoffReason := string(obs.ErrorClass)
		if d.QuotaSwitch {
			handoffReason = quotaThresholdReason
		} else if d.ReserveSwitch {
			handoffReason = personalReserveReason
		}
		if personMoved {
			handoffReason = personMoveReason
		}
		toFirst, err := false, error(nil)
		if t.firstStep && !personMoved {
			t.returnTo = state.Primary
			if toFirst, err = t.switchBack(target); !toFirst {
				in.MeteredMove = t.meteredMove(summary)
			}
		}
		moved := toFirst
		if !moved && err == nil && t.inPlaceHold == "" && t.retryKept == "" && !t.returnHeld && (summary.Meets || personMoved || !t.firstStep) {
			moved, err = t.handoff(target, agent, obs, summary, handoffReason)
		}
		left := target
		if setBy == state.SetByTiming {
			left = state.Primary
		}
		if moved && err == nil && !t.opts.DryRun && handoffReason == string(decide.ErrRateLimit) {
			t.st.NoteLimitLeave(target, t.routeIdentity(target), t.now, obs.ResetsAt)
		}
		if moved && !toFirst && err == nil && !t.opts.DryRun {
			resets := obs.ResetsAt
			if d.QuotaSwitch && qsResetsAt != nil {
				resets = *qsResetsAt
			} else if d.ReserveSwitch && prResetsAt != nil {
				resets = *prResetsAt
			}
			if left == state.Primary {
				t.st.PrimaryResetsAt = resets
			}
			t.noteMeteredFailure(target, obs, t.now)
			t.dropReturnsFrom(t.st.Target())
			t.st.NoteLeftRoute(left, t.now, resets)
			if personMoved {
				t.settleMove("moved", t.movedCode(), t.movedNote(t.st.Target()))
			}
		}
		if err != nil {
			actErr = err
			if personMoved {
				t.settleMove("failed", "failed", "the move to "+t.move.Route+" failed: "+err.Error())
			}
		} else if !moved {
			why := " (no fallback could take over; see probes and warnings)"
			if t.probesDeferred && !personMoved {
				t.st.HandoffDeferrals++
			}
			if t.retryReleased {
				in.Obs.Queued, in.OnlyRetryQueued = 0, false
				t.decisionInput = in
			}
			switch {
			case t.retryKept != "":
				d = decide.Decision{Action: decide.None, Reason: t.retryKept}
				why = ""
			case t.returnHeld:
				d = decide.Decision{Action: decide.None, Reason: returnHeldReason}
				why = ""
			case t.inPlaceHold != "":
				d = decide.Decision{Action: decide.AwaitUser, Reason: t.inPlaceHoldReason()}
				why = ""
			case personMoved && t.newThreadUnresolved && t.st.NewThreadIntent != nil:
				d = decide.Decision{Action: decide.AwaitUser, Reason: unsettledReason(t.st.NewThreadIntent)}
				why = ""
			case personMoved:
				d = decide.Decision{Action: decide.None, Reason: t.notMovedReason(t.move.Route)}
				why = ""
			case t.probesDeferred && t.st.HandoffDeferrals <= t.deferralCap():
				in.HandoffDeferred = true
				t.decisionInput = in
				d = t.decide("handoff_deferred", in)
				why = " (this check ran out of time)"
			case t.probesDeferred:
				in.Failover.Available = false
				d = t.decide("handoff_failed", in)
				why = fmt.Sprintf(" (no fallback could be confirmed within the check's time budget in %d checks of this error episode; see probes and warnings)", t.st.HandoffDeferrals)
			case t.newThreadCapped && !(handoffReason == string(decide.ErrRateLimit) && in.Failover.StepLater):
				d = decide.Decision{Action: decide.AwaitUser, Reason: decide.NewThreadCapReason}
				why = ""
			case t.newThreadUnresolved && t.st.NewThreadIntent != nil:
				d = decide.Decision{Action: decide.AwaitUser, Reason: unsettledReason(t.st.NewThreadIntent)}
				why = ""
			case handoffFirst && inWindow && !t.opts.DryRun && t.lateScheduledProbes(target, agent.Group) && t.st.HandoffDeferrals < t.deferralCap():
				t.st.HandoffDeferrals++
				in.HandoffDeferred = true
				t.decisionInput = in
				d = t.decide("handoff_deferred", in)
				why = " (the confirmed fallbacks did not take over; fallbacks due for a scheduled probe had been held back for them and are probed before a re-prompt is spent)"
			default:
				in.Failover.Available = false
				d = t.decide("handoff_failed", in)
				if res.Handoff != nil && len(res.Handoff.Tried) == 0 && len(res.Handoff.Skipped) > 0 {
					why = " (every confirmed fallback is capped or backing off after rejecting its handoff brief)"
				}
			}
			d.Reason += why
			if personMoved && d.Action == decide.AwaitUser {
				t.settleMove("held", "held", "the move to "+t.move.Route+" holds the loop for a person: "+d.Reason)
			} else if personMoved {
				t.settleMove("not_moved", "not_moved", d.Reason)
			}
			res.Action, res.Reason = string(d.Action), d.Reason
			if !t.opts.DryRun {
				actErr = t.act(a, d)
			}
		}
	} else {
		a = t.timingStep(a, d, obs, gate)
		if d.Action == decide.Wake && t.routeNeedsRepair() {
			res.Action, res.Reason = string(decide.None), "timing route not established; waiting for repair before wake"
		} else if !t.opts.DryRun {
			actErr = t.act(a, d)
		}
	}
	if t.opts.DryRun && res.Action == string(decide.Reprompt) {
		_, canRetry := a.(adapter.TurnRetrier)
		res.Recovery = string(decide.RecoverBy(decide.Decision{Action: decide.Reprompt}, obs, canRetry))
	}
	if errors.Is(actErr, prompt.ErrGoalText) {
		actErr = t.holdForGoalText()
	}
	if errors.Is(actErr, state.ErrSendLimit) || errors.Is(actErr, state.ErrSendLedger) {
		actErr = t.sendAllowanceFailure(actErr)
	}
	if errors.Is(actErr, state.ErrSendRecord) {
		res.Action, res.Reason = string(decide.None), state.ErrSendRecord.Error()
	}
	if !t.opts.DryRun && actErr == nil && res.Action == string(d.Action) && decide.StartRequestedLanes(d, obs, inWindow, t.now) {
		t.startRequestedLanes(t.ctx)
	}
	t.reserve = reserveReports + t.reserveNetwork
	if handoffFirst && !handoffAttempted && inWindow && !t.opts.DryRun && t.reg != nil {
		t.lateScheduledProbes(t.st.Target(), agent.Group)
	}
	if t.reg != nil && !t.opts.DryRun {
		if err := t.reg.Save(loop.StateDir); err != nil && actErr == nil {
			actErr = err
		}
	}
	t.readContext(a, target, d, obs, t.st.LastState)
	t.readLaneModels(a, target, obs)
	if res.Action == string(d.Action) {
		t.noteIdleSpacing(t.decisionInput, d)
	}
	t.noteStepWait(target, obs)
	t.reportLongLimitWait(target, obs)
	t.tellLimitWaitBegan(target, obs)
	t.reportChildErrors(target, obs)
	t.scanPeers()
	t.st.LastState = string(obs.State)
	res.Reprompts = t.st.Reprompts
	return t.record(actErr)
}

func (t *tick) stop(target string, agent config.Agent, gate decide.Control) error {
	t.heldCheck = true
	t.refuseRequestedLanes("the loop was stopped")
	res := t.res
	res.Window = "not checked"
	t.reserve = min(t.reserve, minReportTime)
	claimed, err := t.claimOther(agent)
	switch {
	case claimed != nil && claimed.Stuck():
		t.reportStuckClaim(claimed)
		t.warn("stop proceeds past a stuck session claim")
	case claimed != nil:
		res.State, res.Reason = "not observed", "another loop is acting on this session"
		return claimed
	case err != nil:
		t.warn("stop proceeds without the session claim: %v", err)
	}
	a, err := t.newAdapter(agent, t.loop.StateDir, target)
	if err != nil {
		res.State, res.Reason = "not observed", "stop requested; could not build the target's adapter"
		return t.record(err)
	}
	t.observedTarget = target
	obs, err := t.observe(a)
	t.graphChildren(agent.Adapter, target, obs, err != nil)
	t.incidentObservation = incident.Observed(obs, agent.Adapter, err != nil)
	t.awaitingInput = obs.AwaitingInput
	if err != nil {
		res.State, res.Reason = string(decide.Unknown), "stop requested; could not verify state"
		t.stopLanes(a)
		t.finishLaneStop(parentNotObserved)
		return t.record(err)
	}
	t.countLanes(obs, target, agent)
	res.State = string(obs.State)
	if obs.State == decide.Error {
		res.ErrorClass = string(obs.ErrorClass)
		d := evidence.Clean(obs.Evidence)
		res.ErrorEvidence = &d
	}
	if err := t.countUnrecordedSends(); err != nil {
		t.warn("%v", err)
	}
	briefs := append(append([]control.Brief(nil), t.briefHold...), t.unsettledBriefs...)
	unrecorded := t.unrecordedCreations()
	if (len(briefs) > 0 || len(unrecorded) > 0) && !t.st.StopRequestedSent {
		t.st.LastState = string(obs.State)
		res.Action, res.Reason = string(decide.Stop), "stop requested; stopping every conversation that may have the task"
		if t.opts.DryRun {
			return t.record(nil)
		}
		var errs []error
		var stopped []string
		waiting := false
		stopOne := func(id string, a adapter.Adapter) {
			if _, err := t.reserveSend("stop", id); err != nil {
				t.warn("the stop to %s could not be recorded before it was made: %v", id, err)
			}
			if err := a.Stop(t.ctx); err != nil && !errors.As(err, new(adapter.ErrUnsupported)) {
				errs = append(errs, fmt.Errorf("stop %s: %w", id, err))
				return
			}
			stopped = append(stopped, id)
		}
		own := t.isCaller(agent)
		if !own {
			stopOne(target, a)
		}
		seen := map[string]bool{target: true}
		for _, b := range briefs {
			if seen[b.Target] {
				continue
			}
			seen[b.Target] = true
			if b.Target != state.Primary {
				if _, ok := t.fb.Find(b.Target); t.fb == nil || !ok {
					t.warn("a brief went to %s, which is no longer configured, so keepgoing cannot stop it: stop that conversation by hand", b.Target)
					continue
				}
			}
			id, agent := t.resolve(b.Target)
			claimed, err := t.claimOther(agent)
			switch {
			case claimed != nil && claimed.Stuck():
				t.reportStuckClaim(claimed)
				t.warn("stop of %s proceeds past a stuck session claim", b.Target)
			case claimed != nil:
				t.warn("stop of %s waits: another loop's check is acting on that session; the next check stops it", b.Target)
				waiting = true
				continue
			case err != nil:
				t.warn("stop of %s proceeds without the session claim: %v", b.Target, err)
			}
			ba, err := t.newAdapter(agent, t.loop.StateDir, id)
			if err != nil {
				errs = append(errs, fmt.Errorf("stop %s: %w", b.Target, err))
				continue
			}
			stopOne(b.Target, ba)
		}
		var late []func()
		if len(unrecorded) > 0 {
			late, errs = t.stopUnrecordedThreads(unrecorded, stopOne, errs)
		}
		t.stopLanes(a)
		for _, f := range late {
			f()
		}
		if own {
			t.warn("this command runs in %s; it is stopped last", target)
			stopOne(target, a)
		}
		parent := parentStopFailed
		if slices.Contains(stopped, target) {
			parent = parentStopped
		}
		t.stopsMade = stopped
		t.finishLaneStop(parent)
		if len(errs) == 0 && !waiting {
			t.st.StopRequestedSent = true
		}
		if len(t.unsettledBriefs) > 0 {
			if err := t.holdForBriefs(); err != nil {
				errs = append(errs, err)
			}
		}
		return t.record(errors.Join(errs...))
	}
	if len(t.unsettledBriefs) > 0 {
		t.st.LastState = string(obs.State)
		t.stopLanes(a)
		t.finishLaneStop(parentStoppedEarlier)
		return t.record(t.holdForBriefs())
	}
	d := t.decide("stop", decide.Input{Obs: obs, Control: gate})
	if d.Action == decide.Stop && t.st.StopRequestedSent {
		d = decide.Decision{Action: decide.None, Reason: "stop already requested"}
	}
	res.Action, res.Reason = string(d.Action), d.Reason
	var actErr error
	parent := parentNotRunning
	if t.st.StopRequestedSent {
		parent = parentStoppedEarlier
	}
	stopParent := !t.opts.DryRun && d.Action == decide.Stop
	caller := stopParent && t.isCaller(agent)
	if caller {
		t.stopLanes(a)
		t.warn("this command runs in %s; it is stopped last", target)
	}
	if stopParent {
		actErr = t.act(a, d)
		parent = parentStopped
		if actErr != nil {
			parent = parentStopFailed
		}
	}
	t.st.LastState = string(obs.State)
	if !caller {
		t.stopLanes(a)
	}
	t.finishLaneStop(parent)
	return t.record(actErr)
}

func (t *tick) scheduledProbes(active, activeGroup string) (ran int) {
	if t.admission.Defer {
		return 0
	}
	for _, c := range t.fb.Candidates {
		if !t.scheduledProbeApplies(c, active, activeGroup) {
			continue
		}
		due, _ := t.reg.Due(c, t.fb.Probe, t.now)
		if !due {
			continue
		}
		if t.networkDown() {
			t.skipProbe(c.ID, probe.Scheduled, "network_down")
			continue
		}
		if t.left() < t.fb.Probe.Timeout.Duration {
			t.skipProbe(c.ID, probe.Scheduled, "tick_timeout")
			continue
		}
		r := t.runProbe(c, probe.Scheduled, t.fb.Probe.Timeout.Duration)
		r.At, r.Tier = t.now, probe.Scheduled
		t.reg.Record(c.ID, r)
		t.probeSucceeded = t.probeSucceeded || r.OK
		ran++
		t.keepFailure(c.ID, r)
		t.res.Probes = append(t.res.Probes, ProbeNote{ID: c.ID, Tier: r.Tier, OK: r.OK, ErrorClass: r.ErrorClass, Detail: r.Detail})
		t.incidentProbes.Add(c.ID, string(r.Tier), r.OK, r.ErrorClass)
		if !r.OK {
			t.report("probe_failed", fmt.Sprintf("%s: scheduled probe of %s failed (%s)", t.loop.Name, c.ID, r.ErrorClass), map[string]any{"candidate": c.ID, "probe": r})
		}
	}
	if t.timingProbe() {
		ran++
	}
	return ran
}

func (t *tick) timingProbe() bool {
	if !t.loop.TimingActive() || t.fb == nil || t.reg == nil {
		return false
	}
	c := t.loop.PrimaryCandidate()
	if probeSpends(c) {
		return false
	}
	due, _, near := t.reg.TimingProbe(c, *t.loop.Timing, t.fb.Probe, probe.UsageIdentity(c), t.now)
	if !due {
		return false
	}
	if t.networkDown() {
		t.skipProbe(c.ID, probe.Scheduled, "network_down")
		return false
	}
	if t.left() < t.fb.Probe.Timeout.Duration {
		t.skipProbe(c.ID, probe.Scheduled, "tick_timeout")
		return false
	}
	r := t.runProbe(c, probe.Scheduled, t.fb.Probe.Timeout.Duration)
	r.At, r.Tier = t.now, probe.Scheduled
	t.reg.Record(c.ID, r)
	t.probeSucceeded = t.probeSucceeded || r.OK
	if near != nil {
		t.reg.MarkNearReset(c.ID, *near, t.now)
	}
	t.keepFailure(c.ID, r)
	t.res.Probes = append(t.res.Probes, ProbeNote{ID: c.ID, Tier: r.Tier, OK: r.OK, ErrorClass: r.ErrorClass, Detail: r.Detail})
	t.incidentProbes.Add(c.ID, string(r.Tier), r.OK, r.ErrorClass)
	if !r.OK {
		t.report("probe_failed", fmt.Sprintf("%s: timing probe of %s failed (%s)", t.loop.Name, c.ID, r.ErrorClass), map[string]any{"candidate": c.ID, "probe": r})
	}
	return true
}

func childrenLeft(obs decide.Observation, from config.Agent, to config.Candidate) handoff.ChildrenLeft {
	if from.BB != nil && to.Agent.BB != nil && !to.Agent.BB.NewThread && from.BB.Thread != "" && from.BB.Thread == to.Agent.BB.Thread {
		return handoff.ChildrenLeft{}
	}
	return handoff.ChildrenLeft{Working: obs.ActiveChildren, Unverified: obs.ChildrenUnverified}
}

func (t *tick) handoff(from string, fromAgent config.Agent, obs decide.Observation, summary health.Summary, reason string) (bool, error) {
	t.handoffObs = obs
	note := &HandoffNote{From: from, Reason: reason, DryRun: t.opts.DryRun}
	t.res.Handoff = note
	if t.opts.DryRun {
		for _, id := range summary.Healthy {
			c, _ := t.fb.Find(id)
			if skip := t.handoffSkip(from, c, reason, false); skip.why != "" {
				note.Skipped = append(note.Skipped, id+": "+skip.why)
				continue
			}
			note.WouldCreateThread = isNewThread(c)
			note.To = id
			return true, nil
		}
		return len(summary.Healthy) == 0, nil
	}
	if t.st.NewThreadIntent != nil {
		t.newThreadUnresolved = true
		return false, nil
	}
	for _, id := range t.handoffOrder(summary) {
		if err := t.sendAllowance(); err != nil {
			return false, err
		}
		c, _ := t.fb.Find(id)
		if skip := t.handoffSkip(from, c, reason, metered(c.Agent)); skip.why != "" {
			note.Skipped = append(note.Skipped, id+": "+skip.why)
			continue
		}
		brief, err := handoff.ComposeBrief(t.loop, handoff.Facts{Loop: t.loop.Name, At: t.now, From: t.label(from), To: id + " (" + c.Describe() + ")", Reason: reason, Children: childrenLeft(obs, fromAgent, c),
			AwayLine: decide.CarriesAwayLine(decide.Decision{Action: decide.Handoff}, t.decisionInput)})
		if err != nil {
			return false, fmt.Errorf("handoff brief: %w", err)
		}
		brief = prompt.WithAgreementChange(brief, state.LoadAgreementSent(t.loop.StateDir))
		if metered(c.Agent) {
			t.skipProbe(id, probe.Exact, MeteredNoProbe)
			note.Tried = append(note.Tried, id)
		} else if next, stop := t.confirmTarget(id, from, reason, c, note); stop {
			break
		} else if next {
			continue
		}
		if isNewThread(c) {
			if !t.releaseQueuedRetry() {
				return false, nil
			}
			thread, err := t.createThread(from, fromAgent, c, brief, reason)
			switch {
			case errors.Is(err, state.ErrSendLimit) || errors.Is(err, state.ErrSendLedger) || errors.Is(err, state.ErrSendRecord) || errors.As(err, new(personClaimError)):
				return false, err
			case errors.Is(err, errNewThreadUnsettled):
				t.newThreadUnresolved = true
				t.reserve = reserveReports
				return false, nil
			case err != nil:
				t.warn("handoff to %s: new thread not created: %v", id, err)
				t.rejectHandoffBrief(id)
				continue
			}
			t.reserve = reserveReports
			t.moveToCreated(&state.NewThreadIntent{Candidate: id, From: from, Continues: t.st.NewThreads[id].Continues, Reason: reason}, thread, note)
			return true, nil
		}
		var undetermined *session.UndeterminedError
		if claimed, err := t.claimOther(c.Agent); claimed != nil {
			note.Skipped = append(note.Skipped, id+": another loop is acting on its session")
			continue
		} else if errors.As(err, &undetermined) {
			t.warn("handoff to %s is not protected by a session claim: %v", id, err)
		} else if err != nil {
			note.Skipped = append(note.Skipped, id+": its session claim is unsafe ("+err.Error()+")")
			continue
		}
		if !t.releaseQueuedRetry() {
			return false, nil
		}
		c.Agent = t.switchedAgent(c.ID, c.Agent)
		ta, err := t.newAdapter(c.Agent, t.loop.StateDir, c.ID)
		if err != nil {
			t.warn("handoff to %s: %v", id, err)
			t.rejectHandoffBrief(id)
			continue
		}
		switched, onRoute := false, false
		if t.inPlaceMove(c.Agent) {
			v := t.switchInPlace(ta, c.Agent)
			note.InPlace = string(v)
			switched, onRoute = v == decide.InPlaceConfirmed, v.Switched()
			switch {
			case v.Switched():
			case v == decide.InPlaceNotIdle:
				note.Skipped = append(note.Skipped, id+": the thread is mid-turn; a switch in place waits for a turn boundary")
				continue
			case v == decide.InPlaceUnknown:
				t.inPlaceHold = id
				return false, nil
			default:
				t.warn("handoff to %s: switch in place: %s", id, v)
				t.rejectHandoffBrief(id)
				continue
			}
		} else if act, ok := ta.(adapter.Activator); ok {
			if err := act.Activate(t.ctx); err != nil {
				t.warn("handoff to %s: activate: %v", id, err)
				t.rejectHandoffBrief(id)
				continue
			}
			switched = setsModel(c.Agent)
			onRoute = switched
		}
		if _, err := t.reserveSend("handoff", id); err != nil {
			return false, err
		}
		if err := t.send(ta, brief, adapter.ModeAuto, id, "handoff"); err != nil {
			t.warn("handoff to %s: send: %v", id, err)
			t.rejectHandoffBrief(id)
			if h := t.unsentBrief(fromAgent, c.Agent, switched, onRoute, err); h != decide.UnsentNoHold {
				t.inPlaceHold, t.inPlaceUnsent = id, h
				return false, nil
			}
			continue
		}
		t.st.ClearBriefs()
		t.st.ClearChildErrors()
		note.To = id
		t.st.ActiveTarget, t.st.LastHandoffAt, t.st.LastSendAttemptAt = id, t.now, t.now
		t.st.TargetSetBy = state.SetByHandoff
		t.routeApplied()
		t.st.Handoffs++
		t.st.Reprompts, t.st.LastRepromptAt = 0, time.Time{}
		t.res.Target = id
		t.reserve = reserveReports + t.reserveNetwork
		t.report("handoff", fmt.Sprintf("%s: handed off from %s to %s (%s)", t.loop.Name, from, id, reason), map[string]any{"from": from, "to": id, "reason": reason, "tried": note.Tried})
		return true, nil
	}
	return false, nil
}

func (t *tick) confirmTarget(id, from, reason string, c config.Candidate, note *HandoffNote) (next, stop bool) {
	timeout, ok := t.probeBudget(t.fb.Probe.Timeout.Duration)
	if !ok {
		t.skipProbe(id, probe.Exact, "tick_timeout")
		t.probesDeferred = true
		return false, true
	}
	r := t.runProbe(c, probe.Exact, timeout)
	if r.TimedOut && timeout < t.fb.Probe.Timeout.Duration && t.st.ExactCut[id]+1 < t.deferralCap() {
		if t.st.ExactCut == nil {
			t.st.ExactCut = map[string]int{}
		}
		t.st.ExactCut[id]++
		t.skipProbe(id, probe.Exact, "cut_short")
		t.probesDeferred = true
		return true, false
	}
	delete(t.st.ExactCut, id)
	r.At, r.Tier = t.now, probe.Exact
	t.reg.Record(id, r)
	t.probeSucceeded = t.probeSucceeded || r.OK
	t.keepFailure(id, r)
	t.res.Probes = append(t.res.Probes, ProbeNote{ID: id, Tier: r.Tier, OK: r.OK, ErrorClass: r.ErrorClass, Detail: r.Detail})
	t.incidentProbes.Add(id, string(r.Tier), r.OK, r.ErrorClass)
	note.Tried = append(note.Tried, id)
	if !r.OK {
		return true, false
	}
	if reason == personalReserveReason {
		if why := t.reserveTargetSkip(from, c, r.Usage, true); why != "" {
			note.Skipped = append(note.Skipped, id+": "+why)
			return true, false
		}
	}
	return false, false
}

func (t *tick) handoffBriefs(id string) decide.BriefAttempts {
	r := t.st.HandoffBriefs[id]
	return decide.BriefAttempts{Failed: r.Failed, LastAt: r.LastAt}
}

func (t *tick) rejectHandoffBrief(id string) {
	a := decide.BriefRejected(t.handoffBriefs(id), t.now)
	if t.st.HandoffBriefs == nil {
		t.st.HandoffBriefs = map[string]state.BriefRecord{}
	}
	t.st.HandoffBriefs[id] = state.BriefRecord{Failed: a.Failed, LastAt: a.LastAt}
}

func (t *tick) rejectSwitchBack(from, to string) {
	if to != state.Primary {
		t.st.NoteReturnRejected(to, false)
		if n := t.st.Returns[to].Rejected; n == max(t.loop.Errors.MaxReprompts, 1) && t.reserveReport("switch_back_stopped:"+to) {
			t.report("switch_back", fmt.Sprintf("%s: switch-back to %s stopped after it rejected %d briefs; staying on %s until resume or until the loop leaves %s again", t.loop.Name, to, n, from, to),
				map[string]any{"from": from, "to": to, "stopped": true, "rejected": n})
		}
		return
	}
	t.st.SwitchBackRejected++
	if t.st.SwitchBackRejected == t.loop.Errors.MaxReprompts && t.reserveReport("switch_back_stopped") {
		t.report("switch_back", fmt.Sprintf("%s: switch-back stopped after the primary rejected %d briefs; staying on %s until resume, retarget or the next handoff", t.loop.Name, t.st.SwitchBackRejected, from),
			map[string]any{"from": from, "to": to, "stopped": true, "rejected": t.st.SwitchBackRejected})
	}
}

func (t *tick) quotaSwitchInput(target string) (decide.QuotaSwitch, *time.Time) {
	var cand config.Candidate
	if target == state.Primary {
		cand = t.loop.PrimaryCandidate()
	} else if c, ok := t.fb.Find(target); ok {
		cand = c
	} else {
		return decide.QuotaSwitch{}, nil
	}
	if math.IsNaN(cand.SwitchAt) || math.IsInf(cand.SwitchAt, 0) || cand.SwitchAt <= 0 || cand.SwitchAt > 1 {
		return decide.QuotaSwitch{}, nil
	}
	maxAge := config.DefaultProbeTTL
	if t.fb != nil && t.fb.Probe.TTL.Duration > 0 {
		maxAge = t.fb.Probe.TTL.Duration
	}

	var probeUsage *probe.Usage
	if t.reg != nil {
		identity := probe.UsageIdentity(cand)
		if e := t.reg.Candidates[cand.ID]; e != nil && e.Usage.For(identity) {
			probeUsage = e.Usage
		}
	}
	pQS, pReset, pUsable := evalQuotaUsage(probeUsage.ForModel(cand.Model()), cand.SwitchAt, t.now, maxAge)

	if cand.Account != "" && t.opts.AccountQuota != nil {
		if au, ok := t.opts.AccountQuota(cand.Account); ok && accountQuotaMatchesProvider(cand.Provider, au.Source) {
			aQS, aReset, aUsable := evalQuotaUsage(au.ForModel(cand.Model()), cand.SwitchAt, t.now, maxAge)
			if aUsable && (!pUsable || au.At.After(probeUsage.At)) {
				return aQS, aReset
			}
		}
	}

	if probeUsage != nil {
		return pQS, pReset
	}
	return decide.QuotaSwitch{Threshold: cand.SwitchAt}, nil
}

func accountQuotaMatchesProvider(candProvider, source string) bool {
	switch source {
	case probe.UsageSourceClaude:
		return candProvider == "claude-code"
	case probe.UsageSourceCodex:
		return candProvider == "codex"
	default:
		return false
	}
}

func evalQuotaUsage(u *probe.Usage, threshold float64, now time.Time, maxAge time.Duration) (decide.QuotaSwitch, *time.Time, bool) {
	if u == nil || u.At.IsZero() || len(u.Windows) == 0 {
		return decide.QuotaSwitch{Threshold: threshold}, nil, false
	}
	var highest float64
	var winKey string
	var winReset *time.Time
	activeWindows := 0
	for _, w := range u.Windows {
		if w.ResetsAt != nil && !w.ResetsAt.After(now) {
			continue
		}
		if math.IsNaN(w.Used) || math.IsInf(w.Used, 0) || w.Used < 0 || w.Used > 1 {
			continue
		}
		activeWindows++
		if activeWindows == 1 || w.Used > highest {
			highest = w.Used
			winKey = w.Key
		}
		if w.Used >= threshold && w.ResetsAt != nil {
			if winReset == nil || w.ResetsAt.After(*winReset) {
				rt := *w.ResetsAt
				winReset = &rt
			}
		}
	}
	age := now.Sub(u.At)
	qs := decide.QuotaSwitch{
		Threshold:        threshold,
		ReadingAvailable: true,
		HighestUsed:      highest,
		ReadingAge:       age,
		MaxAge:           maxAge,
		Stale:            activeWindows == 0,
		Window:           winKey,
		WindowName:       accounts.QuotaWindowName(winKey),
	}
	usable := activeWindows > 0 && maxAge > 0 && age >= 0 && age <= maxAge
	return qs, winReset, usable
}

func (t *tick) switchBackReady(target string) bool {
	t.returnTo = ""
	sb := t.loop.SwitchBack
	if !sb.Enabled || target == state.Primary || t.st.LastHandoffAt.IsZero() {
		return false
	}
	if t.st.TargetSetBy == state.SetByTiming {
		return false
	}
	if decide.BriefGate(decide.BriefAttempts{Failed: t.st.SwitchBackRejected}, t.now, t.loop.Errors.MaxReprompts, 0) == decide.BriefCapped {
		t.warn("switch-back stopped: a more preferred route rejected switch-back briefs, or the provider refused or restricted its probe (count %d); staying on %s until resume, retarget or the next handoff", t.st.SwitchBackRejected, target)
		return false
	}
	routes := t.routesAbove(target)
	for i := range routes {
		if routes[i].Skip == "" && !t.stepRested(routes[i].ID) {
			routes[i].Skip = decide.StepRestingReason
		}
	}
	c := decide.ChooseReturn(decide.ReturnInput{
		Now: t.now, OnRouteSince: t.st.LastHandoffAt,
		ProbesLastDay: t.st.ReturnProbesInDay(t.now),
		Routes:        routes,
		Policy:        t.returnPolicy(),
	})
	if c.Capped {
		t.warn("switch-back waits: %s (%d in 24 hours); staying on %s", c.Reason, sb.MaxProbesPerDay, target)
	}
	t.returnTo = c.ID
	return c.ID != ""
}

func (t *tick) returnKeepsLanes(target string, now config.Agent) bool {
	if t.returnTo == "" || now.Adapter != "bb" || now.BB == nil || now.BB.Thread == "" {
		return false
	}
	to := t.loop.Agent
	if t.returnTo != state.Primary {
		c, ok := t.fb.Find(t.returnTo)
		if !ok || isNewThread(c) {
			return false
		}
		to = c.Agent
	}
	if to.Adapter != "bb" || to.BB == nil || to.BB.Thread == "" {
		return false
	}
	return to.BB.Thread == now.BB.Thread || t.lanesFollowBack(target)
}

func (t *tick) routesAbove(target string) []decide.ReturnRoute {
	first := t.returnRoute(state.Primary)
	switch {
	case t.routeHold(t.loop.Agent) != "":
		first.Skip = t.routeHold(t.loop.Agent)
	case probeSpends(t.loop.PrimaryCandidate()):
		first.Skip = MeteredNoProbe
	}
	routes := []decide.ReturnRoute{first}
	if t.fb == nil {
		return routes
	}
	for _, c := range t.fb.Candidates {
		if c.ID == target {
			break
		}
		r := t.returnRoute(c.ID)
		if t.reg != nil {
			if e := t.reg.Candidates[c.ID]; e != nil && e.Last != nil && !e.Last.OK && e.Last.At.After(r.LastTry) && !e.Last.At.Before(t.st.LastHandoffAt) {
				r.LastTry, r.Failed = e.Last.At, max(r.Failed, 1)
			}
		}
		switch {
		case c.Disabled:
			r.Skip = "disabled"
		case t.routeHold(c.Agent) != "":
			r.Skip = t.routeHold(c.Agent)
		case isNewThread(c):
			r.Skip = "starts a new conversation"
		case probeSpends(c):
			r.Skip = MeteredNoProbe
		case decide.BriefGate(t.handoffBriefs(c.ID), t.now, t.loop.Errors.MaxReprompts, t.loop.Errors.Backoff.Duration) != decide.BriefAllowed:
			r.Skip = "its briefs were rejected"
		case t.st.Returns[c.ID].Declined:
			r.Skip = "the provider refused or restricted its probe"
		case t.st.Returns[c.ID].Rejected >= max(t.loop.Errors.MaxReprompts, 1):
			r.Skip = "it rejected switch-back briefs"
		}
		routes = append(routes, r)
	}
	return routes
}

func (t *tick) returnRoute(id string) decide.ReturnRoute {
	rec := t.st.Returns[id]
	r := decide.ReturnRoute{ID: id, LeftAt: rec.LeftAt, ResetsAt: rec.ResetsAt, Failed: rec.Failed, LastTry: rec.LastTry}
	if id == state.Primary {
		r.ResetsAt = t.st.PrimaryResetsAt
		if t.st.LastSwitchBackTry.After(r.LastTry) {
			r.LastTry = t.st.LastSwitchBackTry
			r.Failed = max(r.Failed, 1)
		}
	}
	if t.reg != nil {
		if e := t.reg.Candidates[id]; e != nil && e.Last != nil && e.Last.ErrorClass == string(decide.ErrRateLimit) && e.Last.ResetsAt != nil {
			r.ResetsAt = decide.ResetFromCheck(r, t.st.LastHandoffAt, e.Last.At, *e.Last.ResetsAt)
		}
	}
	r.Reserve = t.returnReserveFor(id)
	return r
}

func (t *tick) switchBack(from string) (bool, error) {
	to := t.returnTo
	if to == "" {
		to = state.Primary
	}
	c := t.loop.PrimaryCandidate()
	toAgent := t.loop.Agent
	toLabel := "primary (" + t.loop.Describe() + ")"
	if to != state.Primary {
		fc, ok := t.fb.Find(to)
		if !ok || fc.Disabled || isNewThread(fc) {
			return false, nil
		}
		c, toAgent, toLabel = fc, fc.Agent, to+" ("+fc.Describe()+")"
	}
	if probeSpends(c) {
		t.skipProbe(to, probe.Exact, MeteredNoProbe)
		return false, nil
	}
	configured := config.DefaultProbeTimeout
	if t.fb != nil {
		configured = t.fb.Probe.Timeout.Duration
	}
	if t.networkDown() {
		t.skipProbe(to, probe.Exact, "network_down")
		t.switchBackDeferred = true
		return false, nil
	}
	if t.left() < configured {
		t.skipProbe(to, probe.Exact, "tick_timeout")
		t.switchBackDeferred = true
		return false, nil
	}
	r := t.runProbe(c, probe.Exact, configured)
	if to == state.Primary {
		t.st.LastSwitchBackTry = t.now
	}
	t.st.NoteReturnProbe(to, t.now, r.OK)
	r.At, r.Tier = t.now, probe.Exact
	if t.reg != nil {
		t.reg.Record(to, r)
	}
	t.keepFailure(to, r)
	t.res.Probes = append(t.res.Probes, ProbeNote{ID: to, Tier: r.Tier, OK: r.OK, ErrorClass: r.ErrorClass, Detail: r.Detail})
	t.incidentProbes.Add(to, string(r.Tier), r.OK, r.ErrorClass)
	if !r.OK {
		t.report("probe_failed", fmt.Sprintf("%s: switch-back probe of %s failed (%s); staying on %s", t.loop.Name, to, r.ErrorClass, from), map[string]any{"candidate": to, "probe": r})
		if decide.Declined(decide.ErrorClass(r.ErrorClass)) && to != state.Primary {
			t.st.NoteReturnRejected(to, true)
			t.report("switch_back", fmt.Sprintf("%s: switch-back to %s stopped: the provider refused or restricted its probe (%s); staying on %s", t.loop.Name, to, r.ErrorClass, from),
				map[string]any{"from": from, "to": to, "stopped": true, "declined": r.ErrorClass})
		} else if decide.Declined(decide.ErrorClass(r.ErrorClass)) && t.st.SwitchBackRejected < t.loop.Errors.MaxReprompts {
			t.st.SwitchBackRejected = t.loop.Errors.MaxReprompts
			t.report("switch_back", fmt.Sprintf("%s: switch-back stopped: the provider refused or restricted the probe of %s (%s); staying on %s until resume, retarget or the next handoff", t.loop.Name, to, r.ErrorClass, from),
				map[string]any{"from": from, "to": to, "stopped": true, "declined": r.ErrorClass})
		}
		return false, nil
	}
	if t.switchBackBlockedByProbeReserve(to, c, r.Usage) {
		t.switchBackReserveBlocked = true
		t.warn("switch-back waits: %s is still within its personal usage reserve +5%% hysteresis; staying on %s", to, from)
		return false, nil
	}
	brief, err := handoff.ComposeBrief(t.loop, handoff.Facts{Loop: t.loop.Name, At: t.now, From: t.label(from), To: toLabel, SwitchBack: true, ToFallback: to != state.Primary,
		AwayLine: decide.CarriesAwayLine(decide.Decision{Action: decide.SwitchBack}, t.decisionInput)})
	if err != nil {
		return false, fmt.Errorf("switch-back brief: %w", err)
	}
	brief = prompt.WithAgreementChange(brief, state.LoadAgreementSent(t.loop.StateDir))
	var undetermined *session.UndeterminedError
	if claimed, err := t.claimOther(toAgent); claimed != nil {
		t.warn("switch-back waits: %v", claimed)
		t.switchBackDeferred = true
		return false, nil
	} else if errors.As(err, &undetermined) {
		t.warn("switch-back is not protected by a session claim: %v", err)
	} else if err != nil {
		t.warn("switch-back waits: its session claim is unsafe (%v)", err)
		t.switchBackDeferred = true
		return false, nil
	}
	if !t.releaseQueuedRetry() {
		return false, nil
	}
	toAgent = t.switchedAgent(to, toAgent)
	pa, err := t.newAdapter(toAgent, t.loop.StateDir, to)
	if err != nil {
		t.rejectSwitchBack(from, to)
		return false, err
	}
	_, fromAgent := t.resolve(from)
	switched, onRoute := false, false
	if t.inPlaceMove(toAgent) {
		v := t.switchInPlace(pa, toAgent)
		switched, onRoute = v == decide.InPlaceConfirmed, v.Switched()
		switch {
		case v.Switched():
		case v == decide.InPlaceNotIdle:
			t.inPlaceWaiting = true
			return false, nil
		case v == decide.InPlaceUnknown:
			t.inPlaceHold = to
			return false, nil
		default:
			t.warn("switch-back: switch %s in place: %s", to, v)
			t.rejectSwitchBack(from, to)
			return false, nil
		}
	} else if act, ok := pa.(adapter.Activator); ok {
		if err := act.Activate(t.ctx); err != nil {
			t.warn("switch-back: activate %s: %v", to, err)
			t.rejectSwitchBack(from, to)
			return false, nil
		}
		switched = setsModel(toAgent)
		onRoute = switched
	}
	bothBB := fromAgent.Adapter == "bb" && fromAgent.BB != nil && toAgent.Adapter == "bb" && toAgent.BB != nil
	if bothBB && t.moveLanesAhead(from, fromAgent.BB.Thread, toAgent.BB.Thread) && t.heldNow() {
		t.bringLanesBack()
		t.returnHeld = true
		return false, nil
	}
	var lanesFinished []string
	if bothBB {
		lanesFinished = slices.Clone(t.notices.Finished)
		brief = prompt.WithLanesFinished(brief, lanesFinished)
	}
	bbMove := to == state.Primary && bothBB
	ownerBefore, afterBefore := t.st.PendingOwnerMove, len(t.afterSave)
	undoOwner := func() {
		if bbMove {
			t.st.PendingOwnerMove, t.afterSave = ownerBefore, t.afterSave[:afterBefore]
			t.saveOwnerMove()
		}
	}
	if bbMove {
		t.followOwner(fromAgent.BB.Thread, toAgent.BB.Thread, "switch_back")
		t.saveOwnerMove()
	}
	if _, err := t.reserveSend("switch_back", to); err != nil {
		undoOwner()
		t.bringLanesBack()
		return false, err
	}
	if err := t.send(pa, brief, adapter.ModeAuto, to, "switch_back"); err != nil {
		t.warn("switch-back: send to %s: %v", to, err)
		undoOwner()
		t.rejectSwitchBack(from, to)
		h := t.unsentBrief(fromAgent, toAgent, switched, onRoute, err)
		if h != decide.UnsentNoHold {
			t.inPlaceHold, t.inPlaceUnsent = to, h
		}
		if h != decide.UnsentUnknown {
			t.bringLanesBack()
		}
		return false, nil
	}
	t.lanesFinishedSent(lanesFinished, nil)
	t.afterSave = append(t.afterSave, t.lanesArrived)
	t.res.Handoff = &HandoffNote{From: from, To: to, Reason: "switch_back"}
	if bothBB {
		t.planChildMove(from, fromAgent.BB.Thread, toAgent.BB.Thread)
	}
	t.res.Target = to
	t.st.ActiveTarget, t.st.LastHandoffAt, t.st.LastSendAttemptAt = to, t.now, t.now
	t.st.TargetSetBy = state.SetBySwitchBack
	t.routeApplied()
	t.clearReturnsFrom(to)
	t.st.ClearBriefs()
	t.st.ClearChildErrors()
	t.st.ResetNudges()
	t.st.Reprompts, t.st.LastRepromptAt = 0, time.Time{}
	t.reserve = reserveReports + t.reserveNetwork
	what := "the primary"
	if to != state.Primary {
		what = to + ", the most preferred route available"
	}
	details := map[string]any{"from": from, "to": to}
	left := t.workingLanesLeft(details)
	t.report("switch_back", fmt.Sprintf("%s: switched back from %s to %s%s", t.loop.Name, from, what, left), details)
	return true, nil
}

func (t *tick) clearReturnsFrom(to string) {
	if to == state.Primary {
		t.st.Returns = nil
		t.st.PrimaryResetsAt, t.st.LastSwitchBackTry = time.Time{}, time.Time{}
		return
	}
	t.dropReturnsFrom(to)
}

func (t *tick) dropReturnsFrom(to string) {
	if to == state.Primary {
		return
	}
	keep := map[string]bool{state.Primary: true}
	if t.fb != nil {
		for _, c := range t.fb.Candidates {
			if c.ID == to {
				break
			}
			keep[c.ID] = true
		}
	}
	for id := range t.st.Returns {
		if !keep[id] {
			delete(t.st.Returns, id)
		}
	}
}

func (t *tick) keepFailure(id string, r probe.Result) {
	if err := probe.KeepFailure(t.loop.StateDir, id, r); err != nil {
		t.warn("could not keep failed probe output for %s: %v", id, err)
	}
}

func (t *tick) act(a adapter.Adapter, d decide.Decision) error {
	loop := t.loop
	if d.QueueDeferred {
		t.st.Nudges++
		t.st.QueueDeferrals++
		t.st.LastQueueDeferral = t.now
		return nil
	}
	if d.HeldNudge {
		c := decide.Attempted(decide.Nudge, decide.Counters{
			Nudges: t.st.Nudges, Reprompts: t.st.Reprompts, LastSendAt: t.st.LastSendAttemptAt, LastRepromptAt: t.st.LastRepromptAt,
		}, t.now)
		t.st.Nudges, t.st.Reprompts, t.st.LastSendAttemptAt, t.st.LastRepromptAt = c.Nudges, c.Reprompts, c.LastSendAt, c.LastRepromptAt
		t.st.HeldNudges++
		t.st.LastHeldNudgeAt, t.heldNudge = t.now, true
		if t.st.HungTurn != nil {
			t.st.HungTurn.HeldNudges++
		}
		if d.StopHungTurn {
			t.stopHungTurn(a)
		}
		return nil
	}
	switch d.Action {
	case decide.Wake, decide.Nudge, decide.Reprompt:
		if d.StepWait {
			t.noteStepTry()
		}
		reserved := false
		if r, ok := a.(adapter.TurnRetrier); ok && decide.RecoverBy(d, t.decisionInput.Obs, true) == decide.RecoverByTurnRetry {
			done, err := t.retryTurn(a, r, d)
			if done {
				return err
			}
			reserved = true
		}
		text, err := prompt.ComposeWakeOnChange(loop, t.wakeFacts(), func(id string, revision uint64) bool {
			conversation, known := conversationKey(a)
			form, _ := prompt.ChooseGoalForm(prompt.GoalFacts{Last: t.st.GoalCopy, Target: t.res.Target,
				Conversation: conversation, ConversationKnown: known, GoalID: id, GoalRevision: revision, Now: t.now})
			return form == prompt.GoalShort && prompt.WorkingAgreementObserver(loop.StateDir).Revision() == state.LoadAgreementSent(t.loop.StateDir)
		})
		if errors.Is(err, prompt.ErrGoalText) {
			return t.holdForGoalText()
		}
		if err != nil {
			return err
		}
		text = prompt.WithAgreementChange(text, state.LoadAgreementSent(t.loop.StateDir))
		if !decide.CarriesAwayLine(d, t.decisionInput) {
			text = prompt.WithoutAwayLine(text)
		}
		mode := adapter.ModeAuto
		if d.Action == decide.Nudge {
			mode = adapter.ModeQueue
		}
		if d.Reason == decide.TurnCapReason {
			text = prompt.WithTurnCap(text)
		}
		childErrors := decide.ChildErrorNote(t.decisionInput, d)
		if d.ChildErrorWake {
			text = prompt.ChildErrorsOnlyRetried(childErrors, t.decisionInput.Obs.ActiveChildren, t.lanesRetried)
		} else {
			text = prompt.WithChildErrorsRetried(text, childErrors, t.lanesRetried)
		}
		if childErrors > 0 {
			if n := t.lanesAtLimit; n > 0 {
				text = prompt.WithLimitedLanes(text, n, t.lanesLimitUntil, t.lanesLimitWindow.Words())
				t.res.LanesLimited = n
			}
		}
		text, laneIDs := t.laneNoticeText(d, text)
		text, usageCarried := t.usageWarningText(d, text)
		if d.HostOverloadWake {
			text = prompt.HostOverloadOnly(t.decisionInput.Obs.ActiveChildren)
			usageCarried = false
		}
		if d.LaneSlotsWake {
			var backlogStatus string
			if loop.PRBacklog != nil {
				backlogStatus = t.st.PRBacklog.Status(loop.PRBacklog.Policy(), t.now)
			}
			text = prompt.LaneSlotsOnly(t.decisionInput.Obs.ActiveChildren, t.decisionInput.LaneSlots.Slots, t.recordedReadyAssignments(), backlogStatus)
			usageCarried, laneIDs = false, nil
		}
		t.planMessages(d)
		var stepCarried bool
		if !text.NoticeOnly {
			text.Text, stepCarried = t.withModelStepNote(text.Text)
		}
		if !d.ChildErrorWake {
			text = t.withContextImportLine(text, a)
		}
		var backlogNotice *backlogDelivery
		if d.Action == decide.Wake && !d.AssignmentWake && !text.NoticeOnly && loop.PRBacklog != nil {
			var allowed bool
			text, backlogNotice, allowed = t.withBacklog(a, text)
			if !allowed {
				t.res.Action, t.res.Reason = string(decide.None), "controls changed during backlog consultation; no wake sent"
				return nil
			}
		}
		var assignmentAllowed bool
		text, assignmentAllowed = t.prepareAssignment(a, d, text)
		if !assignmentAllowed {
			return nil
		}
		t.carryReplies(d, text)
		if d.ReplyWake && len(t.carried) == 0 {
			t.res.Action, t.res.Reason = string(decide.None), "the reply was withdrawn or could not be read before it was sent; nothing was sent"
			return nil
		}
		if !reserved {
			action := string(d.Action)
			if d.Reason == decide.RefusedContinueReason {
				action = refusalContinueAction
			}
			if d.ReplyWake {
				action = replyAction
			}
			if _, err := t.reserveSend(action, t.res.Target); err != nil {
				t.untakeReplies()
				return err
			}
		}
		if err := t.recordLaneSlotsNotice(d); err != nil {
			t.untakeReplies()
			return err
		}
		if err := t.consumeAssignment(); err != nil {
			t.untakeReplies()
			return err
		}
		t.res.Recovery = ""
		if d.Action == decide.Reprompt {
			t.res.Recovery = string(decide.RecoverByPrompt)
		}
		text = t.withLanesLine(d, text, usageCarried)
		text, movedTold := t.lanesMovedText(d, text)
		text, nativeTold := t.nativeMovesText(d, text)
		text, finishedTold := t.lanesFinishedText(d, text)
		text = t.carryMessages(text)
		text.Text = reply.Compose(t.carried, text.Text)
		err = t.send(a, text, mode, t.res.Target, string(d.Action))
		t.messagesSent(err)
		t.repliesSent(t.carried, err)
		t.noteBacklog(backlogNotice, err)
		t.reserve = reserveReports + t.reserveNetwork
		var refused adapter.ErrNotStarted
		if errors.As(err, &refused) {
			return t.startRefused(refused.Reason)
		}
		t.childNoticeSent(childErrors, err)
		t.lanesMovedSent(movedTold, err)
		if err == nil && len(nativeTold) > 0 {
			if nativelane.MovesTold(loop.StateDir, nativeTold) != nil {
				t.warn("a lane move notice could not be saved and may be repeated")
			}
		}
		t.lanesFinishedSent(finishedTold, err)
		t.laneNoticeSent(laneIDs, err)
		t.usageWarningSent(usageCarried, err)
		t.res.LanesLine = t.lanes.carried && err == nil
		if d.HostOverloadWake && err == nil {
			t.hostEp().OverloadToldAt = t.now
			t.saveHostEpisode()
			t.res.HostOverloadTold = true
		}
		t.modelStepNoteSent(stepCarried, err)
		if d.Reason == decide.DeclineAcknowledgedReason {
			t.st.DeclineHeldTarget = ""
		}
		before := decide.Counters{Nudges: t.st.Nudges, Reprompts: t.st.Reprompts, LastSendAt: t.st.LastSendAttemptAt, LastRepromptAt: t.st.LastRepromptAt}
		c := decide.Attempted(d.Action, before, t.now)
		if d.Reason == decide.RefusedContinueReason {
			c.Reprompts, c.LastRepromptAt = before.Reprompts, before.LastRepromptAt
			t.st.Refusals.LastContinueAt = t.now
			if err == nil {
				t.st.Refusals.Seen, t.st.Refusals.Continued = false, true
			}
		}
		t.st.Nudges, t.st.Reprompts, t.st.LastSendAttemptAt, t.st.LastRepromptAt = c.Nudges, c.Reprompts, c.LastSendAt, c.LastRepromptAt
		if d.IdleWake && err == nil {
			t.recordIdleWake(t.decisionInput, childErrors > 0)
			t.recordWakeCache(a)
		}
		if err != nil {
			var unsupported adapter.ErrUnsupported
			if errors.As(err, &unsupported) {
				t.warn("%s adapter: %v", a.Name(), err)
				return nil
			}
			return err
		}
		if n := len(t.carried); n > 0 {
			t.report(string(d.Action), fmt.Sprintf("%s: %s %s (%s); carried %d person's reply, %d bytes", loop.Name, d.Action, t.res.Target, d.Reason, n, replyBytes(t.carried)), map[string]any{"replies": n})
		} else {
			t.report(string(d.Action), fmt.Sprintf("%s: %s %s (%s)", loop.Name, d.Action, t.res.Target, d.Reason), nil)
		}
	case decide.AwaitUser:
		kind := ""
		switch d.Reason {
		case decide.RefusalAskReason:
			kind = control.QuestionRefused
		case decide.RestrictedReason:
			kind = control.QuestionRestricted
		}
		var usage *state.UsageAfterError
		if agent, ok := t.routeAgent(t.res.Target); ok && kind == "" && decide.AsksAboutUnknownError(d, t.decisionInput) {
			kind, usage = control.QuestionUnknownError, t.usageAfterError(a, agent)
		}
		evidence := []control.Evidence(nil)
		if kind != "" {
			evidence = t.questionEvidence(kind, usage)
		}
		if usage != nil {
			evidence = append(evidence, t.stepDownEvidence(a)...)
		}
		var raised, superseded string
		if _, err := control.Update(loop.StateDir, func(f *control.File) {
			f.AwaitingUser, f.Note, f.AwaitingOrigin = true, d.Reason, nil
			f.EpisodeHold = f.EpisodeHold || d.EpisodeSpent
			if kind == "" {
				return
			}
			q, err := control.NewQuestion(kind, t.opts.Version, t.res.Target, t.now, evidence, *f)
			if err != nil {
				t.warn("the question for this hold could not be raised: %v", err)
				return
			}
			if usage != nil && !t.limitAnswerHelps(a, usage) {
				q.Options = slices.DeleteFunc(q.Options, func(o control.Option) bool { return o.ID == control.AnswerAsLimit })
			}
			if f.Question != nil {
				superseded = f.Question.ID
			}
			f.Question, raised = q, q.ID
		}); err != nil {
			return err
		}
		if kind == control.QuestionRefused {
			t.st.Refusals.Asked = true
		}
		if superseded != "" {
			t.questionRecord("question_withdrawn", superseded)
		}
		if raised != "" {
			t.questionRecord("question_raised", raised)
		}
		if obs := t.decisionInput.Obs; obs.SignInTo != "" && d.Reason == decide.SignInReason(obs.SignInTo) {
			obs.ErrorTurn = signInHoldKey(obs.ErrorTurn, t.now)
			obs.ErrorTurnOutput = false
			t.turnWorked(obs)
		}
		if d.Reason == decide.SpendClassReason {
			t.noteSpendHold(a)
		}
		if d.Reason == decide.RestrictedReason {
			t.st.DeclineHeldTarget, t.st.DeclineHeldAt = t.res.Target, t.now
		}
		data := map[string]any{"target": t.res.Target}
		if d.Reason == decide.SendLimitReason {
			data["hold"] = "send_limit"
		}
		if d.SpendHold {
			data["hold"] = "spend"
		}
		if d.Reason == decide.ProviderRestrictedReason {
			data["hold"] = "provider_restricted"
			if t.providerRestrictedName != "" {
				data["provider"] = t.providerRestrictedName
			}
		}
		if d.Reason == decide.AccountHeldReason {
			data["hold"] = "account_held"
		}
		if d.Reason == decide.AccountHoldsUnreadableReason {
			data["hold"] = "account_holds_unreadable"
		}
		if (d.Reason == decide.RestrictedReason || d.Reason == decide.ProviderRestrictedReason || d.Reason == decide.AccountHeldReason) && t.refusedAccount != "" {
			data["account"] = t.refusedAccount
		}
		if d.Reason == decide.ProviderRestrictionUnreadableReason {
			data["hold"] = "provider_restriction_unreadable"
		}
		if kind != "" {
			data["hold"] = kind
		}
		if len(t.awaitingChildren) > 0 {
			data["children"] = t.awaitingChildren
			data["pendingInteraction"] = true
		}
		if t.deferredInteraction {
			data["deferredInteraction"] = true
		}
		text := fmt.Sprintf("%s: needs a person: %s", loop.Name, d.Reason)
		if kind == control.QuestionRefused {
			g := t.st.Refusals
			day, recovered := g.InLastDay(t.now)
			text = fmt.Sprintf("%s: needs a person: the model or provider has declined %d turns in a row on %s. keepgoing has stopped sending continues and is asking how this loop should proceed. False flags are common: in the last 24 hours %d turns were declined on this loop and %d recovered after a continue. keepgoing resume goes on continuing; keepgoing pause or keepgoing stop ends it.",
				loop.Name, g.Streak, t.res.Target, day, recovered)
			data["streak"], data["lastDay"], data["recoveredLastDay"] = g.Streak, day, recovered
		}
		if usage != nil {
			text = t.unknownErrorText(usage)
		}
		notice := t.holdNoticeFor(d.Reason)
		if t.alreadyTold(notice) {
			return nil
		}
		if notice != nil {
			t.findWaiting(notice)
			text = notice.describe(text, data)
		}
		if sent, _ := t.reportSent("await_user", text, data); sent {
			t.noteHoldNotice(notice)
		}
	case decide.Stop:
		if _, err := t.reserveSend("stop", t.res.Target); err != nil {
			t.warn("the stop could not be recorded before it was made, so a later check may make it again: %v", err)
		}
		err := a.Stop(t.ctx)
		var unsupported adapter.ErrUnsupported
		if errors.As(err, &unsupported) {
			t.warn("%s adapter cannot stop a running turn; nothing more will be sent", a.Name())
			err = nil
		}
		if err != nil {
			return err
		}
		t.st.StopRequestedSent = true
		t.parentStopped = true
		if !t.laneReportToCome() {
			t.report("stop", fmt.Sprintf("%s: stopped %s", loop.Name, t.res.Target), nil)
		}
	}
	return nil
}

func (t *tick) startRefused(reason string) error {
	if err := state.RefundSend(t.loop.StateDir, t.loop.Limits.MaxSends, t.st.SendsRecorded); err != nil {
		return err
	}
	t.res.Recovery = ""
	t.res.Reason = adapter.ErrNotStarted{Reason: reason}.Error()
	if t.st.StartRefused != nil && t.st.StartRefused.Reason == reason {
		return nil
	}
	t.st.StartRefused = &state.StartRefused{Since: t.now, Reason: reason}
	t.report("error", fmt.Sprintf("%s: no turn can be started: %s", t.loop.Name, reason), map[string]any{"target": t.res.Target, "cause": "start_refused"})
	return nil
}

func (t *tick) childNoticeSent(childErrors int, err error) {
	switch {
	case childErrors == 0:
	case err == nil:
		t.st.ChildErrorsAnnounced = decide.CoverChildren(t.childNoticeKept, t.childNoticeNew, t.now, childErrorMaxCovered)
		t.st.ChildErrorNoticeFor, t.st.ChildErrorNoticeAttempts = "", 0
	default:
		t.st.ChildErrorNoticeAttempts++
	}
}

func (t *tick) admitSend(target string) error {
	if t.opts.BeforeSend == nil {
		return nil
	}
	return t.opts.BeforeSend(target)
}

func (t *tick) send(a adapter.Adapter, message prompt.Message, mode adapter.Mode, target, action string) error {
	var sentContext *state.ContextSent
	if t.loop.PromptContext && !message.NoticeOnly {
		message, sentContext = t.withContext(message, target, action)
	}
	if a.Name() == "bb" {
		message = prompt.WithWakeHeader(t.wakeDisplayName(a), message)
	}
	attempt := t.graphBegin(target, action, string(mode), message)
	conversation, _ := conversationKey(a)
	err := t.admitSend(target)
	if err == nil {
		var finishSpend func(error)
		if finishSpend, err = t.beginSpend(a, target); err == nil {
			err = a.Send(t.ctx, message.Text, mode)
			finishSpend(err)
		}
		if t.opts.AfterSend != nil {
			t.opts.AfterSend(target, err)
		}
	}
	outcome := "adapter_returned"
	var refused adapter.ErrNotStarted
	switch {
	case errors.As(err, &refused):
		outcome = "not_started"
	case err != nil:
		outcome = "adapter_error"
	}
	if outcome != "not_started" {
		t.st.StartRefused = nil
	}
	graphOutcome := outcome
	if outcome == "not_started" {
		graphOutcome = "adapter_error"
	}
	t.graphFinish(attempt, graphOutcome)
	t.st.LastPromptSend = &state.PromptSend{
		Version: 1, CheckAt: t.now, Target: target, Action: action, Mode: string(mode), Outcome: outcome,
		GoalID: message.GoalID, GoalRevision: message.GoalRevision, ContextBytes: message.ContextBytes,
		Bytes: len(message.Text), GoalForm: message.GoalForm,
	}
	t.sentContext(sentContext, message.ContextBytes, outcome, err)
	t.noteGoalCopy(message, target, conversation, outcome == "adapter_returned")
	return err
}

func (t *tick) sentContext(rec *state.ContextSent, n int, outcome string, err error) {
	if rec == nil {
		return
	}
	if outcome != "not_started" {
		t.contextBytes += n
	}
	if err == nil {
		t.st.ContextSent = rec
	}
}

func (t *tick) wakeDisplayName(a adapter.Adapter) string {
	thread := ""
	if k, ok := a.(adapter.ConversationKeyer); ok {
		if key, known := k.ConversationKey(); known {
			thread = key
		}
	}
	label, _ := t.shownName(thread)
	return label
}

func (t *tick) shownName(thread string) (label, source string) {
	name, nameErr := state.LoadDisplayName(t.loop.StateDir)
	var title *state.ThreadTitle
	if thread != "" {
		title, _ = state.LoadThreadTitle(t.loop.StateDir)
	}
	return displayname.Resolve(t.loop.Name, thread, name, nameErr, title)
}

func conversationKey(a adapter.Adapter) (string, bool) {
	k, ok := a.(adapter.ConversationKeyer)
	if !ok {
		return "", false
	}
	key, known := k.ConversationKey()
	return prompt.ConversationHash(key), known
}

func (t *tick) noteGoalCopy(m prompt.Message, target, conversation string, returned bool) {
	if returned && !m.NoticeOnly && m.GoalForm != prompt.GoalShort {
		if err := state.SaveAgreementSent(t.loop.StateDir, m.Agreement); err != nil {
			t.warn("%v; the next wake may repeat the working agreement", err)
		}
	}
	switch m.GoalForm {
	case prompt.GoalFull:
		t.st.GoalCopy = nil
		if returned {
			t.st.GoalCopy = &state.GoalCopy{Version: 1, At: t.now, Target: target, Conversation: conversation,
				GoalID: m.GoalID, GoalRevision: m.GoalRevision}
		}
	case prompt.GoalShort:
		if g := t.st.GoalCopy; returned && g != nil {
			g.ShortSends++
			if g.Conversation == "" {
				g.Conversation = conversation
			}
		}
	}
}

func (t *tick) record(actErr error) error {
	var claimed personClaimError
	if errors.As(actErr, &claimed) {
		t.res.Action, t.res.Reason, actErr = string(decide.None), claimed.reason(), nil
	}
	t.settleMoveAtEnd()
	t.settleLaneIdle()
	t.st.LimitResetsAt = t.limitResetsAt
	if t.st.LastSendAttemptAt.After(t.wakeAtStart) && !t.heldNudge {
		t.st.LastSentAt = t.st.LastSendAttemptAt
	}
	t.settleAgentRead()
	t.settleAgentPending()
	t.settleQuietLoop(actErr)
	t.noteCheckGap()
	state.NoteScheduleGap(&t.st, t.schedule, t.now)
	reportGap := t.markCheckGap()
	t.st.CheckedAt = t.now
	if !t.turnRetryAlreadyQueued && !t.opts.DryRun {
		t.st.TurnRetryNoOps = 0
	}
	outcome := "succeeded"
	if t.opts.DryRun {
		outcome = "dry_run"
	}
	if actErr != nil {
		outcome = "failed"
	}
	t.clearOutageSeenBack()
	t.noteNetwork()
	switch {
	case t.keepFailureCounters:
	case outcome == "failed" || outcome == "succeeded" && t.agentStateUnknown():
		if t.st.FailedChecks == 0 {
			t.st.FailedSince = t.now
		}
		t.st.FailedChecks++
	case outcome == "succeeded":
		t.st.FailedChecks, t.st.FailedSince = 0, time.Time{}
	}
	t.st.LastCheck = &state.Check{At: t.now, Version: t.opts.Version,
		Target: t.res.Target, ObservedTarget: t.observedTarget, ObservedState: t.res.State, AwaitingInput: t.awaitingInput, RetrySignal: t.res.RetrySignal, ErroredChildren: t.res.ErroredChildren, ErroredChildrenPartial: t.res.ErroredChildrenPartial, ChildErrorNoticeStopped: t.res.ChildErrorNoticeStopped,
		Action: t.res.Action, Reason: t.res.Reason, Outcome: outcome, DryRun: t.opts.DryRun}
	if at := t.opts.LastConfigReadAt; !at.IsZero() {
		t.st.LastCheck.ConfigUnavailable = &state.ConfigUnavailable{LastReadAt: at.UTC()}
	}
	if r := t.opts.Routine; !t.opts.DryRun && r.Source != "" {
		t.st.StartedBy = &state.Routine{Source: r.Source, Routine: r.Routine}
	} else if !t.opts.DryRun {
		t.st.StartedBy = nil
	}
	if t.st.UnconfirmedReprompts > t.st.Reprompts {
		t.st.UnconfirmedReprompts = t.st.Reprompts
	}
	t.st.CheckFinishedAt = t.now.Add(max(0, t.opts.Clock().Sub(t.startClock)))
	t.saveRouteRecord()
	if err := state.Save(t.loop.StateDir, t.st); err != nil {
		return errors.Join(actErr, err)
	}
	if !t.opts.DryRun {
		runner.ForgetLoopTurnExcept(t.loop.StateDir, t.st.Target())
	}
	if err := state.SaveErrorEvidence(t.loop.StateDir, t.now, t.res.ErrorEvidence); err != nil {
		t.warn("structured error evidence could not be recorded: %v", err)
	}
	if !t.opts.DryRun {
		if t.unreadNext != nil {
			if err := state.SaveUnread(t.loop.StateDir, t.unreadNext); err != nil {
				t.warn("which worktrees Git could not read was not recorded: %v", err)
			}
		}
		if u := t.progressUnavailable; u != nil {
			u.At = t.now
		}
		if err := state.SaveProgressUnavailable(t.loop.StateDir, t.progressUnavailable); err != nil {
			t.warn("why Git progress could not be verified was not recorded: %v", err)
		}
	}
	if t.opts.Executable != "" && !t.opts.DryRun {
		_ = t.opts.ExecutableImage.Record(t.loop.StateDir, t.opts.Version, t.now)
	}
	t.returnSaved = t.incidentReturn != nil
	if !t.opts.DryRun && t.st.SendsRecorded > t.savedSends {
		if err := state.Settle(t.loop.StateDir, t.st.SendsRecorded); err != nil {
			t.warn("the send records were recorded in state.json but could not be marked settled in sends.json: %v", err)
		}
	}
	for _, f := range t.afterSave {
		f()
	}
	t.graphClose()
	ev := state.Event{At: t.now, Loop: t.loop.Name, Event: "tick", Action: t.res.Action, Reason: t.res.Reason, State: t.res.State, Target: t.res.Target, ErrorEvidence: t.res.ErrorEvidence, Outcome: outcome}
	t.noteLanes(&ev)
	extra := map[string]any{}
	if actErr != nil {
		ev.Error = actErr.Error()
		if !t.quietFailure {
			t.report("error", fmt.Sprintf("%s: tick failed: %v", t.loop.Name, actErr), nil)
		}
	}
	if reportGap {
		t.reportCheckGap()
	}
	if t.res.DryRun {
		extra["dryRun"] = true
	}
	if a := t.res.Admission; a != nil && (a.Deferred || a.Unknown) {
		extra["admission"] = a
	}
	if t.res.Handoff != nil {
		extra["handoff"] = t.res.Handoff
	}
	if t.res.Routes != nil {
		extra["routes"] = t.res.Routes
	}
	if len(t.res.Probes) > 0 {
		extra["probes"] = t.res.Probes
	}
	if len(t.res.PeerOverdue) > 0 {
		extra["peerOverdue"] = t.res.PeerOverdue
	}
	if len(t.res.Warnings) > 0 {
		extra["warnings"] = t.res.Warnings
	}
	if c := t.st.LastCheck.ConfigUnavailable; c != nil {
		extra["configUnavailable"] = c
	}
	if n := t.unreadNext; n != nil && len(n.Worktrees) > 0 {
		extra["unreadWorktrees"] = n.Worktrees
	}
	if len(extra) > 0 {
		ev.Extra = extra
	}
	if err := state.Append(t.loop.StateDir, ev); err != nil {
		return err
	}
	for _, r := range t.res.Replies {
		if err := state.Append(t.loop.StateDir, state.Event{At: t.now, Loop: t.loop.Name, Event: "reply", Target: t.res.Target, Outcome: r.Outcome,
			Extra: map[string]any{"id": r.ID, "bytes": r.Bytes, "surface": r.Surface}}); err != nil {
			return err
		}
	}
	t.res.Outcome, t.res.Recorded = outcome, true
	return actErr
}

func runBusy(ctx context.Context, y config.Yield) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, y.Timeout.Duration)
	defer cancel()
	cmd := exec.CommandContext(ctx, y.BusyCommand[0], y.BusyCommand[1:]...)
	winbatch.Quote(cmd)
	cmd.Env = envvar.WithoutSupervisorSession(os.Environ())
	err := cmd.Run()
	if err == nil {
		return true, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) && ctx.Err() == nil {
		return false, nil
	}
	return false, err
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func (t *tick) reserveSend(action, target string, key ...string) (int64, error) {
	max := t.loop.Limits.MaxSends
	notSend := action == "stop" || strings.HasPrefix(action, "stop:") || strings.HasPrefix(action, "report:")
	if notSend || action == replyAction {
		max = 0
	}
	if t.admission.Defer && !notSend && !t.overloadNotice {
		return 0, fmt.Errorf("%w: %s", ErrDeferredByLoad, t.admission.Reason)
	}
	if !notSend && action != laneRetryAction && action != state.LaneMoveAction && action != laneStopAction && action != childSuccessorAction {
		if pc := PersonClaimOf(t.loop.StateDir, t.now); pc != decide.PersonClaimNone {
			return 0, personClaimError{claim: pc}
		}
	}
	intent := state.SendIntent{At: t.now, Action: action, Target: target}
	if len(key) > 0 {
		intent.Key = key[0]
	}
	seq, err := state.Reserve(t.loop.StateDir, max, t.savedSends, intent)
	if err != nil {
		return 0, err
	}
	if !t.sendsRead && (action == laneStopAction || action == "report:"+laneStopReport) {
		return seq, nil
	}
	t.st.SendsRecorded = seq
	return seq, nil
}

func (t *tick) laneReportToCome() bool {
	if t.stopLanesFor.IsZero() {
		return false
	}
	l := t.st.LaneStop
	return l == nil || !l.For.Equal(t.stopLanesFor) || !l.Reported
}

func (t *tick) isCaller(agent config.Agent) bool {
	return t.opts.CallerThread != "" && agent.Adapter == "bb" && agent.BB != nil && agent.BB.Thread == t.opts.CallerThread
}

const GoalTextHoldReason = "the goal text a person confirmed is missing or is not the text that was recorded; nothing was sent"

func (t *tick) holdForGoalText() error {
	t.res.Action, t.res.Reason = string(decide.AwaitUser), GoalTextHoldReason
	if t.opts.DryRun {
		return nil
	}
	_, err := control.Update(t.loop.StateDir, func(f *control.File) {
		f.AwaitingUser, f.Note, f.AwaitingOrigin = true, GoalTextHoldReason, nil
	})
	return err
}

func (t *tick) holdForBriefs() error {
	reason := briefsReason(t.unsettledBriefs, t.st.Target(), t.stopRequested)
	if t.res.Action == string(decide.Stop) {
		t.res.Reason += "; then held: " + reason
	} else {
		t.res.Action, t.res.Reason = string(decide.AwaitUser), reason
	}
	if t.opts.DryRun {
		return nil
	}
	briefs := t.unsettledBriefs
	if _, err := control.Update(t.loop.StateDir, func(f *control.File) {
		f.AwaitingUser, f.Note, f.AwaitingOrigin = true, reason, nil
		f.BriefHold = append(f.BriefHold, briefs...)
	}); err != nil {
		t.st = t.stBeforeRecords
		what := "nothing was sent"
		if len(t.stopsMade) > 0 {
			what = "stops were sent to " + strings.Join(t.stopsMade, " and ")
		}
		t.res.Reason = "a brief to another conversation may have been delivered, but the hold for it could not be saved; nothing was settled, and " + what
		if len(t.stopsMade) == 0 {
			t.res.Action = string(decide.None)
		}
		return err
	}
	t.report("await_user", fmt.Sprintf("%s: needs a person: %s", t.loop.Name, reason), map[string]any{"target": t.res.Target})
	return nil
}

func briefsReason(briefs []control.Brief, current string, stopRequested bool) string {
	var names []string
	for _, b := range briefs {
		kind := "a handoff brief to " + b.Target
		if b.Action == "switch_back" {
			kind = "a switch-back brief to " + b.Target
		}
		names = append(names, kind)
	}
	resume := "`keepgoing resume`"
	if stopRequested {
		resume = "`keepgoing resume --keep-stop` (a stop is requested, and a plain `keepgoing resume` would cancel it)"
	}
	return strings.Join(names, " and ") + " may have been delivered. Check that conversation: if it took the task, run `keepgoing retarget <id>` and then " + resume + ", so the loop follows it; if not, run " + resume + ", and the loop stays on " + current + " and briefs no route on the next check"
}

func copyState(f state.File) state.File {
	b, _ := json.Marshal(f)
	var c state.File
	if json.Unmarshal(b, &c) != nil {
		return f
	}
	return c
}

func (t *tick) scheduleInput(ctl control.File) state.ScheduleInput {
	return ScheduleInput(&t.loop, ctl, t.opts.Daemon)
}

func windowID(w *config.Window) string {
	days := make([]string, 0, len(w.Days))
	for d, span := range w.Days {
		days = append(days, d+"="+strings.Join(span, "-"))
	}
	slices.Sort(days)
	sum := sha256.Sum256([]byte(w.TZ + "|" + strings.Join(days, ",")))
	return hex.EncodeToString(sum[:8])
}

type DaemonInfo struct {
	StartedAt, LastPassAt, LastPassStartedAt, NextCheckAt time.Time
}

func ScheduleInput(loop *config.Loop, ctl control.File, d DaemonInfo) state.ScheduleInput {
	in := state.ScheduleInput{DaemonInterval: loop.Daemon.Interval.Duration, Enabled: ctl.Gate().Enabled,
		Held: ctl.Paused || ctl.AwaitingUser || ctl.Completed, StopRequested: ctl.Stop, ControlChangedAt: ctl.UpdatedAt,
		DaemonStartedAt: d.StartedAt, DaemonLastPassAt: d.LastPassAt, DaemonLastPassStartedAt: d.LastPassStartedAt, DaemonNextCheckAt: d.NextCheckAt,
		TurnedAwayAt: state.TurnedAwayAt(loop.StateDir)}
	if w := loop.Window; w != nil {
		in.WindowID = windowID(w)
		in.InWindow = func(from, to time.Time) time.Duration {
			if d, err := window.Overlap(w, from, to); err == nil {
				return d
			}
			return to.Sub(from)
		}
	}
	return in
}

func (t *tick) gapToReport() *state.Gap {
	if g := t.st.CheckGapPending; g != nil {
		c := *g
		return &c
	}
	sch := state.ScheduleOf(t.st, t.schedule, t.now)
	if !sch.Overdue {
		return nil
	}
	from := sch.LastCheckAt
	if from.IsZero() {
		from = sch.From
	}
	return &state.Gap{From: from, To: t.now, For: sch.For, Usual: sch.Usual, Threshold: sch.Threshold, Windowed: t.schedule.InWindow != nil,
		StartedBy: sch.StartedBy, Blocked: sch.Blocked, NotRecorded: sch.NotRecorded}
}

func (t *tick) markCheckGap() bool {
	g := t.gap
	if g == nil || !t.loop.Report.ReportsEvent(checkGapEvent) {
		if !t.opts.DryRun {
			t.st.CheckGapPending = nil
		}
		return false
	}
	if t.opts.DryRun {
		t.st.CheckGapPending = g
		return false
	}
	t.st.CheckGapPending = nil
	return true
}

func (t *tick) reportCheckGap() {
	g := t.gap
	length := state.ShortDuration(g.For)
	if g.Windowed {
		length += " of its working hours"
	}
	text := fmt.Sprintf("%s: no check was recorded from %s to %s (%s%s)", t.loop.Name, g.From.UTC().Format(time.RFC3339), g.To.UTC().Format(time.RFC3339), length, usualClause(g))
	switch r := g.StartedBy; {
	case g.NotRecorded:
		text += ": the daemon was running checks, but they were not being recorded; its error output says why."
	case g.Blocked:
		text += ": checks were started, but each found an earlier check still running, which may have hung."
	case r != nil && r.Source == state.RoutineBBAutomation:
		text += ": the computer may have slept, or the BB automation that runs this loop (" + r.Routine + ") may have disabled itself and been turned back on; check it in BB's Automations."
	default:
		text += ": the computer may have slept, or the scheduler that runs keepgoing tick had stopped."
	}
	text += " Checks are running again."
	data := map[string]any{"lastCheckAt": g.From, "gap": state.ShortDuration(g.For)}
	if g.Usual > 0 {
		data["usual"] = state.ShortDuration(g.Usual)
	}
	t.report(checkGapEvent, text, data)
}

func usualClause(g *state.Gap) string {
	if g.Usual <= 0 {
		return fmt.Sprintf(", longer than the %s a loop may go without a check before its usual interval is known", state.ShortDuration(g.Threshold))
	}
	return ", where checks normally run every " + state.ShortDuration(g.Usual)
}

const checkGapEvent = "check_gap"

func (t *tick) reserveReport(key string) bool {
	if _, err := t.reserveSend("report:"+key, t.res.Target); err != nil {
		t.warn("report not sent, because the record of sending it could not be saved: %v", err)
		return false
	}
	return true
}

func (t *tick) countUnrecordedSends() error {
	l, err := state.LoadLedger(t.loop.StateDir)
	if err != nil {
		return t.sendRecordUnreadable(err)
	}
	t.sendsRead = true
	if !t.opts.DryRun {
		t.st.SendRecordUnreadable = false
	}
	settled := max(t.st.SendsRecorded, l.Settled)
	t.savedSends = settled
	t.stBeforeRecords = copyState(t.st)
	if !t.opts.DryRun {
		defer func() { t.st.ResumedBriefs = nil }()
	}
	for _, p := range l.Unrecorded(settled) {
		if p.Action == "handoff" || p.Action == "switch_back" {
			b := control.Brief{Action: p.Action, Target: p.Target}
			if !slices.Contains(t.st.ResumedBriefs, state.Brief(b)) {
				t.unsettledBriefs = append(t.unsettledBriefs, b)
			}
		}
		if t.opts.DryRun {
			continue
		}
		t.st.SendsRecorded = max(t.st.SendsRecorded, p.Seq)
		agentSend := true
		switch decide.Action(p.Action) {
		case decide.Wake, decide.Nudge, decide.Reprompt:
			c := decide.Attempted(decide.Action(p.Action), decide.Counters{
				Nudges: t.st.Nudges, Reprompts: t.st.Reprompts, LastSendAt: t.st.LastSendAttemptAt, LastRepromptAt: t.st.LastRepromptAt,
			}, p.At)
			t.st.Nudges, t.st.Reprompts, t.st.LastSendAttemptAt, t.st.LastRepromptAt = c.Nudges, c.Reprompts, c.LastSendAt, c.LastRepromptAt
			if p.Action == string(decide.Reprompt) {
				t.st.UnconfirmedReprompts++
			}
		case refusalContinueAction:
			g := &t.st.Refusals
			if p.At.After(g.LastContinueAt) {
				g.LastContinueAt = p.At
			}
			g.Continued = true
			if p.At.After(t.st.LastSendAttemptAt) {
				t.st.LastSendAttemptAt = p.At
			}
		case "handoff", "switch_back":
		case "new_thread", childSuccessorAction:
			agentSend = false
		case state.LaneMoveAction:
			agentSend = false
			if t.laneCharges == nil {
				t.laneCharges = map[string]int64{}
			}
			t.laneCharges[p.Key] = p.Seq
		case laneRetryAction:
			agentSend = false
			if _, agent := t.resolve(t.st.Target()); agent.BB.RetryErroredLanes() && t.st.Lanes != nil {
				l := t.st.Lanes
				r := l.Retries[p.Key]
				if r.DayStart.IsZero() {
					r.DayStart = p.At
				}
				r.Attempts, r.DayRetries, r.LastAt, r.NoOps = r.Attempts+1, r.DayRetries+1, p.At, 0
				if l.Retries == nil {
					l.Retries = map[string]state.LaneRetry{}
				}
				l.Retries[p.Key] = r
				l.EpisodeRetries++
				t.warn("a lane retry was recorded at %s but that check could not save what happened, so it may have been made; it is counted as made", p.At.Format(time.RFC3339))
			}
		case "child_notice":
			if t.st.ChildErrorNoticeFor != p.Key {
				t.st.ChildErrorNoticeFor, t.st.ChildErrorNoticeAttempts = p.Key, 0
			}
			t.st.ChildErrorNoticeAttempts++
		case "stop":
			agentSend = false
			t.warn("a stop to %s was recorded at %s but that check could not save what happened, so it may not have been made; it is made again if the stop is still requested", p.Target, p.At.Format(time.RFC3339))
		case laneStopAction, "report:" + laneStopReport:
			agentSend = false
		case "report:awaiting_input":
			t.st.AwaitingReported, agentSend = true, false
		case "report:hung_turn":
			if t.st.HungTurn != nil {
				t.st.HungTurn.Reported = true
			}
			agentSend = false
		case "report:degraded", "report:recovered":
			t.st.Degraded, agentSend = p.Action == "report:degraded", false
		case "report:switch_back_stopped":
			t.st.SwitchBackRejected, agentSend = max(t.st.SwitchBackRejected, t.loop.Errors.MaxReprompts), false
		case "report:routes-unreadable", "report:routes-readable":
			t.st.RoutesUnreadable = p.Action == "report:routes-unreadable"
		}
		if strings.HasPrefix(p.Action, "report:") {
			agentSend = false
		}
		if agentSend && p.At.After(t.st.LastSendAttemptAt) {
			t.st.LastSendAttemptAt = p.At
		}
		if agentSend {
			t.warn("a %s to %s was recorded at %s but that check could not save what happened, so it may have been sent; it is counted as sent", p.Action, p.Target, p.At.Format(time.RFC3339))
		}
	}
	return nil
}

func (t *tick) sendRecordUnreadable(err error) error {
	if t.st.SendRecordUnreadable {
		t.quietFailure = true
	}
	if !t.opts.DryRun {
		t.st.SendRecordUnreadable = true
	}
	if t.loop.Limits.MaxSends == 0 {
		return fmt.Errorf("%w: restore it from a copy; deleting it loses the record of sends not yet counted", errSendRecordUnreadable)
	}
	return err
}

var errSendRecordUnreadable = errors.New("the send record sends.json cannot be read, so nothing is sent")

func (t *tick) sendAllowance() error {
	if t.loop.Limits.MaxSends == 0 {
		return nil
	}
	used, err := state.LoadSends(t.loop.StateDir)
	if err != nil {
		return err
	}
	if used >= t.loop.Limits.MaxSends {
		return state.ErrSendLimit
	}
	return nil
}

func (t *tick) sendAllowanceFailure(err error) error {
	if !errors.Is(err, state.ErrSendLimit) {
		t.res.Action, t.res.Reason = string(decide.None), "send allowance unavailable; no further automatic work"
		return err
	}
	d := t.decide("send_limit", decide.Input{Control: decide.Control{Enabled: true}, SendLimitReached: true})
	t.res.Action, t.res.Reason = string(d.Action), d.Reason
	if t.opts.DryRun {
		return nil
	}
	return t.act(nil, d)
}

func (t *tick) savedProgress() (*state.Progress, error) {
	previous, err := state.LoadProgress(t.loop.StateDir)
	if err != nil {
		return nil, err
	}
	if previous != nil && t.now.Before(previous.ObservedAt) {
		return nil, state.ErrProgressLedger
	}
	t.progressExisted = previous != nil
	if previous != nil {
		t.progressPrevObserved = previous.ObservedAt
		elapsed := t.now.Sub(previous.ObservedAt)
		missed := min(t.missedTime(), elapsed)
		held := t.ctl.ProgressHeld(t.loop.StateDir, previous.ObservedAt, t.now.Add(-missed), t.now)
		previous.ChangedAt = previous.ChangedAt.Add(missed)
		previous.Held += held
		t.progressCounted = elapsed - missed - held
	}
	return previous, nil
}

func (t *tick) observeProgress(target string, agent config.Agent) (state.Progress, error) {
	previous, err := t.savedProgress()
	if err != nil {
		return state.Progress{}, err
	}
	if previous != nil && t.chatStayedClosed(previous.ObservedAt, target, agent) {
		previous.Held += t.progressCounted
		t.progressCounted = 0
	}
	repositories := state.ProgressRepositories(t.loop.Progress.Repositories)
	carried := ""
	if previous != nil {
		carried = previous.Fingerprint
	}
	fingerprint, err := t.readProgress(carried)
	if err != nil {
		if u := state.ProgressUnavailableOf(err); u != nil {
			return state.Progress{}, progressError{text: "could not verify Git progress: " + u.Text + "; no automatic provider work. " + u.Fix, cause: err}
		}
		return state.Progress{}, fmt.Errorf("could not verify Git progress; no automatic provider work")
	}
	sources := state.ProgressSources(repositories)
	t.gitMoved = previous != nil && previous.Sources == sources && !state.SameProgress(previous.Fingerprint, fingerprint)
	return state.ObserveProgress(t.loop.StateDir, previous, sources, fingerprint, t.now, t.opts.DryRun)
}

func (t *tick) newAdapter(a config.Agent, stateDir, target string) (adapter.Adapter, error) {
	if t.opts.StopOnly {
		a, _ = stopAgent(a, t.st)
	}
	if !t.opts.DryRun && !t.opts.StopOnly {
		a = coordinatorRequestFolder(a, stateDir)
	}
	ad, err := t.opts.NewAdapter(t.switchedAgent(target, a), stateDir, target)
	if c, ok := ad.(adapter.CheckTimer); ok && err == nil {
		c.CheckAt(t.now)
	}
	return ad, err
}

const (
	minProbeTime       = 10 * time.Second
	minReportTime      = 10 * time.Second
	repairRouteTime    = 30 * time.Second
	observeTimeout     = 90 * time.Second
	checkTail          = config.TickTail
	reserveFingerprint = state.FingerprintTimeout
	reserveSend        = 60 * time.Second
	reserveReports     = maxLateReports * minReportTime
)

func tickBudget(l config.Loop) time.Duration {
	if d := l.TickTimeout.Duration; d > 0 {
		return d
	}
	return config.DefaultTickTimeout
}

func (t *tick) left() time.Duration {
	return t.deadline.Sub(t.opts.Clock()) - t.reserve
}

func (t *tick) probeBudget(configured time.Duration) (time.Duration, bool) {
	left := t.left()
	if left < minProbeTime {
		return 0, false
	}
	return min(configured, left), true
}

func (t *tick) deferralCap() int {
	return max(t.loop.Errors.MaxReprompts, 1)
}

const MeteredNoProbe = "metered_no_probe"

func probeSpends(c config.Candidate) bool {
	if c.BillingBasis() == billing.Metered {
		return true
	}
	b, ok := config.CheckAccountBilling(c.Agent)
	return ok && !b.Unreadable && b.Check.Derived.Basis == billing.Metered
}

func (t *tick) skipProbe(id string, tier probe.Tier, why string) {
	t.res.Probes = append(t.res.Probes, ProbeNote{ID: id, Tier: tier, Skipped: why})
	if !t.budgetWarned && why == "tick_timeout" {
		t.budgetWarned = true
		t.warn("the check's time budget (loop.tick_timeout) left no room for every fallback probe; skipped probes stay due")
	}
}

func (t *tick) observe(a adapter.Adapter) (decide.Observation, error) {
	limit := observeTimeout - t.observeSpent
	ctx, cancel := context.WithTimeout(t.ctx, limit)
	defer cancel()
	var signals adapter.SignalExitReporter
	before := 0
	if k, ok := a.(adapter.SignalExitReporter); ok {
		signals, before = k, k.SignalExits()
	}
	observe := a.Observe
	if scoped, ok := a.(interface {
		ObserveForLaneMoves(context.Context) (decide.Observation, error)
	}); ok && t.cfg != nil && t.cfg.FallbackSet.AllowsNativeMoves() && !t.opts.StopOnly {
		observe = scoped.ObserveForLaneMoves
	}
	obs, err := observe(ctx)
	if signals != nil {
		if n := signals.SignalExits() - before; n > 0 {
			t.warn("%d provider command(s) during this observation terminated by a Unix signal outside the adapter timeout/cancellation; signal source and cause are unknown; affected reads remain unverified", n)
		}
	}
	if err == nil && ctx.Err() != nil {
		err = fmt.Errorf("observation exceeded %s", limit)
	}
	if err == nil {
		obs = t.observeNativeLanes(ctx, obs)
	}
	if th, ok := a.(interface{ ObservedThread() string }); ok && err == nil && obs.Title != "" && !t.opts.DryRun {
		_ = state.NoteThreadTitle(t.loop.StateDir, th.ObservedThread(), obs.Title, t.cfg.RouteLabels(), t.now)
	}
	if c, ok := a.(adapter.CLIPather); ok && !t.opts.DryRun && !t.opts.StopOnly {
		if p := c.CLIPath(); p != "" {
			t.st.BBPath = p
			recordBBProgram(t.loop.StateDir, p, os.Getenv("PATH"))
		}
	}
	return obs, err
}

func connectivityProbe(cfg *config.Config) (netretry.Probe, bool) {
	timeout := cfg.Loop.NetworkCheckTimeout()
	n := cfg.Loop.Network
	return netretry.Probe{URL: n.URL, Command: n.Command, Timeout: timeout}, timeout > 0
}

func Connectivity(cfg *config.Config) func(context.Context) bool {
	p, on := connectivityProbe(cfg)
	if !on {
		return nil
	}
	return p.Online
}

func networkCheck(cfg *config.Config, online func(context.Context) bool) func(context.Context) netretry.Finding {
	if online != nil {
		return func(ctx context.Context) netretry.Finding {
			if online(ctx) {
				return netretry.Reached
			}
			return netretry.Unreachable
		}
	}
	p, on := connectivityProbe(cfg)
	if !on {
		return nil
	}
	return p.Check
}

func (t *tick) checkNetwork() {
	if t.networkChecked {
		return
	}
	t.networkChecked = true
	ctx, cancel := context.WithTimeout(t.ctx, t.reserveNetwork)
	found := t.opts.CheckNetwork(ctx)
	cancel()
	t.networkOffline, t.networkInconclusive = found != netretry.Reached, found == netretry.Inconclusive
	t.releaseNetworkReserve()
}

func (t *tick) clearOutageSeenBack() {
	back := t.opts.NetworkSeenBack
	if !t.heldCheck || t.networkChecked || t.opts.DryRun || back.IsZero() || t.st.NetworkDownSince.IsZero() || back.Before(t.st.NetworkDownSince) {
		return
	}
	t.networkChecked, t.networkOffline = true, false
}

func (t *tick) networkHoldsWake() bool {
	if t.opts.CheckNetwork == nil || t.opts.DryRun {
		return false
	}
	t.checkNetwork()
	switch {
	case !t.networkOffline:
		return false
	case t.networkInconclusive:
		t.warn("the connectivity check could not run, so it does not hold back a wake (loop.network)")
		return false
	case state.NetworkCheckSetAsideForWakes(t.loop.StateDir):
		return t.wakeDespiteCheck()
	case !t.networkDown():
		return false
	}
	if !t.wakesReleased {
		return true
	}
	return t.wakeDespiteCheck()
}

func (t *tick) setCheckAsideForWakes() {
	t.wakesReleased = true
	if err := state.SetNetworkCheckAsideForWakes(t.loop.StateDir, t.now); err != nil {
		t.warn("could not record that the connectivity check is set aside for wakes: %v", err)
	}
}

func (t *tick) wakeDespiteCheck() bool {
	t.networkGated, t.outageJudged = false, false
	t.res.Network = "down_untrusted"
	t.warn("the connectivity check is failing but was set aside for wakes after a long outage, so it does not hold back a wake until it passes once. Run `keepgoing doctor` to test loop.network")
	return false
}

func (t *tick) networkDown() bool {
	if t.opts.CheckNetwork == nil || t.opts.DryRun {
		return false
	}
	t.checkNetwork()
	if t.networkOffline && !t.outageJudged {
		t.outageJudged = true
		t.networkGated = !t.st.NetworkDistrusted
		if t.networkGated && t.verifyDue() {
			t.verifyOutage()
		}
		if t.networkGated {
			t.res.Network = "down"
			t.warn("network down: the connectivity check failed, so nothing that needs the network was attempted (loop.network)")
		} else {
			t.res.Network = "down_untrusted"
			t.warn("the connectivity check is failing but the provider answered a probe, so the check is not believed for this outage and the ordinary rules apply. Run `keepgoing doctor` to test loop.network")
		}
	}
	return t.networkGated
}

func (t *tick) networkDownFor() time.Duration {
	if t.st.NetworkDownSince.IsZero() {
		return 0
	}
	return max(time.Duration(0), t.now.Sub(t.st.NetworkDownSince))
}

func (t *tick) verifyAfter() time.Duration {
	if d := t.loop.Network.VerifyAfter.Duration; d > 0 {
		return d
	}
	return config.DefaultNetworkVerifyAfter
}

const verifyMaxInterval = 7 * 24 * time.Hour

func (t *tick) verifyInterval() time.Duration {
	d := t.verifyAfter()
	for i := 0; i < t.st.NetworkVerifications && d < verifyMaxInterval; i++ {
		d *= 2
	}
	return min(d, verifyMaxInterval)
}

func (t *tick) verifyDue() bool {
	if t.st.NetworkVerifiedAt.IsZero() {
		return t.networkDownFor() >= t.verifyAfter()
	}
	return t.now.Sub(t.st.NetworkVerifiedAt) >= t.verifyInterval()
}

func (t *tick) outageKnown() bool {
	return !t.st.NetworkDownSince.IsZero() && !t.st.NetworkDistrusted
}

func (t *tick) outageJustEnded() bool {
	return t.networkChecked && !t.networkOffline && t.outageKnown()
}

func (t *tick) currentCandidate() config.Candidate {
	if t.st.Target() != state.Primary && t.fb != nil {
		if found, ok := t.fb.Find(t.st.Target()); ok {
			return found
		}
	}
	return t.loop.PrimaryCandidate()
}

func (t *tick) lookOverdue() bool {
	since, every := t.st.NetworkVerifiedAt, t.verifyInterval()
	if since.IsZero() {
		since, every = t.st.NetworkDownSince, t.verifyAfter()
	}
	return !since.IsZero() && t.now.Sub(since) >= 2*every
}

func (t *tick) lookNotMade() {
	if t.lookOverdue() && !state.NetworkCheckSetAsideForWakes(t.loop.StateDir) {
		t.setCheckAsideForWakes()
	}
}

func (t *tick) verifyOutage() {
	c := t.currentCandidate()
	configured := config.DefaultProbeTimeout
	if t.fb != nil {
		configured = t.fb.Probe.Timeout.Duration
	}
	how := "No probe is configured for this target, so keepgoing cannot tell a real outage from a check target that the computer running Looptender cannot reach."
	look, tested := decide.LookCannotTell, false
	if c.Probe.Kind != "" {
		if t.admission.Defer {
			return
		}
		timeout, ok := t.probeBudget(configured)
		if !ok {
			t.lookNotMade()
			return
		}
		r := t.runProbe(c, probe.Exact, timeout)
		if r.TimedOut && timeout < configured {
			t.lookNotMade()
			return
		}
		tested = true
		t.res.Probes = append(t.res.Probes, ProbeNote{ID: c.ID, Tier: probe.Exact, OK: r.OK, ErrorClass: r.ErrorClass, Detail: "connectivity verification"})
		look = decide.JudgeNetworkLook(r.OK, r.TimedOut, decide.ErrorClass(r.ErrorClass), t.st.NetworkVerifications)
		switch {
		case look == decide.LookDown:
			how = "A direct probe of the provider did not get through either, so this looks like a real outage."
		case r.TimedOut:
			how = "A direct probe of the provider timed out again, which does not say whether the network is down."
		default:
			how = fmt.Sprintf("A direct probe of the provider failed (%s), which does not say whether the network is down.", cmp.Or(r.ErrorClass, string(decide.ErrUnknown)))
		}
		if look == decide.LookReached {
			t.st.NetworkDistrusted, t.networkGated = true, false
			t.setCheckAsideForWakes()
			t.st.NetworkVerifiedAt = t.now
			t.st.NetworkVerifications++
			return
		}
	}
	t.st.NetworkVerifiedAt = t.now
	t.st.NetworkVerifications++
	aside := state.NetworkCheckSetAsideForWakes(t.loop.StateDir)
	released := look == decide.LookCannotTell && !aside
	if released {
		t.setCheckAsideForWakes()
	}
	if tested && !released && !t.st.NetworkReportedAt.IsZero() {
		return
	}
	waiting := "idle wakes, re-prompts, handoffs and fallback probes"
	if released || aside {
		waiting = "re-prompts, handoffs and fallback probes"
		how += " An idle session is woken from now on, whatever the check says, until the check passes once."
	}
	text := fmt.Sprintf("%s: keepgoing's connectivity check has failed for %s, so %s are waiting. %s If the network is in fact working, run `keepgoing doctor` and review loop.network. keepgoing keeps waiting and looks again in %s.",
		t.loop.Name, t.networkDownFor().Truncate(time.Minute), waiting, how, t.verifyInterval())
	ctx, cancel, ok := t.reportContext("network_wait", text)
	if !ok {
		return
	}
	defer cancel()
	if err := t.opts.Reporter.Report(ctx, report.Event{Type: "network_wait", Loop: t.loop.Name, Text: text, At: t.now,
		Data: map[string]any{"downSince": t.st.NetworkDownSince, "providerTested": tested}}); err != nil {
		t.warn("report network_wait: %v; it is attempted again at the next look", err)
		return
	}
	t.st.NetworkReportedAt = t.now
}

const (
	cadenceWindow   = 5
	cadenceMinGaps  = state.CadenceMinGaps
	missedGapFactor = 3
)

func (t *tick) usualInterval() time.Duration {
	if len(t.st.RecentCheckGaps) < cadenceMinGaps {
		return 0
	}
	usual := t.loop.Daemon.Interval.Duration
	for _, g := range t.st.RecentCheckGaps {
		usual = max(usual, g)
	}
	return usual
}

func (t *tick) missedTime() time.Duration {
	usual := t.usualInterval()
	if usual <= 0 || t.st.CheckedAt.IsZero() {
		return 0
	}
	gap := t.now.Sub(t.st.CheckedAt)
	if gap <= missedGapFactor*usual {
		return 0
	}
	return gap - usual
}

func (t *tick) noteCheckGap() {
	if t.st.CheckedAt.IsZero() || !t.now.After(t.st.CheckedAt) {
		return
	}
	gap := t.now.Sub(t.st.CheckedAt)
	if usual := t.usualInterval(); usual > 0 {
		gap = min(gap, missedGapFactor*usual)
	}
	gaps := append(t.st.RecentCheckGaps, gap)
	t.st.RecentCheckGaps = gaps[max(0, len(gaps)-cadenceWindow):]
}

func (t *tick) noteNetwork() {
	if t.opts.DryRun {
		return
	}
	switch {
	case t.networkChecked && !t.networkOffline:
		if t.outageKnown() && t.progress != nil {
			if p, err := state.CreditProgress(t.loop.StateDir, *t.progress, t.progressCounted, false); err == nil {
				t.progress, t.progressCounted = &p, 0
			}
		}
		if !t.st.NetworkDownSince.IsZero() {
			t.res.Network, t.res.NetworkDownFor = "restored", t.networkDownFor().Truncate(time.Second).String()
			t.warn("network back: the connectivity check passed after failing for %s", t.networkDownFor().Truncate(time.Second))
		}
		t.st.NetworkDownSince, t.st.NetworkVerifiedAt, t.st.NetworkReportedAt, t.st.NetworkDistrusted, t.st.NetworkVerifications = time.Time{}, time.Time{}, time.Time{}, false, 0
		if err := state.BelieveNetworkCheckForWakes(t.loop.StateDir); err != nil {
			t.warn("could not clear the record that the connectivity check is set aside for wakes: %v", err)
		}
		t.forgetNetworkSeenDown()
	case t.networkOffline && t.outageJudged:
		if t.st.NetworkDownSince.IsZero() {
			t.st.NetworkDownSince = t.now
		}
		if err := state.NoteNetworkSeenDown(t.loop.StateDir, t.now); err != nil {
			t.warn("could not record when the network was last seen down: %v", err)
		}
		if t.probeSucceeded {
			t.st.NetworkDistrusted = true
			t.setCheckAsideForWakes()
		}
		if t.networkGated && t.progress != nil {
			if p, err := state.CreditProgress(t.loop.StateDir, *t.progress, t.progressCounted, false); err == nil {
				t.progress = &p
			} else {
				t.warn("could not credit the outage to the no-progress allowance")
			}
		}
	case t.sessionRecovered:
		t.st.NetworkDownSince, t.st.NetworkVerifiedAt, t.st.NetworkReportedAt, t.st.NetworkDistrusted, t.st.NetworkVerifications = time.Time{}, time.Time{}, time.Time{}, false, 0
		t.forgetNetworkSeenDown()
	}
}

func (t *tick) forgetNetworkSeenDown() {
	if err := state.ForgetNetworkSeenDown(t.loop.StateDir); err != nil {
		t.warn("could not clear the record of when the network was last seen down: %v", err)
	}
}

var essentialReports = map[string]bool{
	"await_user": true, "error": true, "stop": true, "handoff": true, "switch_back": true,
	"complete": true, limitWaitEvent: true, childErrorEvent: true, laneRecoveryEvent: true, "network_wait": true, checkGapEvent: true, hungTurnEvent: true, refusalStreakEvent: true,
	"timing": true,
}

const maxLateReports = 3

func (t *tick) canReport(typ string) bool {
	if (typ == limitWaitEvent || typ == childErrorEvent || typ == laneRecoveryEvent) && t.networkDown() {
		return false
	}
	return t.left() >= minReportTime || (essentialReports[typ] && t.lateReports < maxLateReports)
}

func (t *tick) reportContext(typ, text string) (context.Context, context.CancelFunc, bool) {
	if left := t.left(); left >= minReportTime {
		ctx, cancel := context.WithTimeout(t.ctx, left)
		return ctx, cancel, true
	}
	if !essentialReports[typ] || t.lateReports >= maxLateReports {
		t.warn("report %s not sent: no time left in this check (loop.tick_timeout)", typ)
		if d, ok := t.opts.Reporter.(report.Dropper); ok {
			if err := d.Dropped(report.Event{Type: typ, Loop: t.loop.Name, Text: text, At: t.now}); err != nil {
				t.warn("report %s: %v", typ, err)
			}
		}
		return nil, nil, false
	}
	t.lateReports++
	ctx, cancel := context.WithTimeout(t.ctx, minReportTime)
	return ctx, cancel, true
}

func (t *tick) noteRedundancy(target, group string) health.Summary {
	summary := t.filterRestrictedSummary(health.Evaluate(t.fb, t.reg, t.now, target, group))
	t.res.Redundancy = &summary
	key := "recovered"
	if !summary.Meets {
		key = "degraded"
	}
	if degraded := !summary.Meets; degraded != t.st.Degraded && !t.opts.DryRun && !t.cfg.RouteList.Unreadable && t.reserveReport(key) {
		t.st.Degraded = degraded
		if degraded {
			t.report("degraded", fmt.Sprintf("%s: only %d of the required %d distinct healthy fallbacks; handoffs are refused", t.loop.Name, summary.Distinct, summary.Min), map[string]any{"redundancy": summary})
		} else {
			t.report("recovered", fmt.Sprintf("%s: %d distinct healthy fallbacks again", t.loop.Name, summary.Distinct), map[string]any{"redundancy": summary})
		}
	}
	return summary
}

func (t *tick) lateScheduledProbes(target, group string) bool {
	if t.lateProbed || t.reg == nil {
		return false
	}
	t.lateProbed = true
	before := len(t.res.Probes)
	if t.scheduledProbes(target, group) > 0 {
		t.noteRedundancy(target, group)
	}
	return len(t.res.Probes) > before
}

func (t *tick) releaseNetworkReserve() {
	t.reserve -= t.reserveNetwork
	t.reserveNetwork = 0
}

func (t *tick) stallSinceActive(obs decide.Observation, unchanged time.Duration) time.Duration {
	since := t.st.ActiveSince
	switch {
	case obs.State != decide.Active:
		since = time.Time{}
	case t.st.LastState == string(decide.Error) || t.networkGated || t.outageKnown():
		since = t.now
	default:
		if missed := t.missedTime(); missed > 0 {
			if changed := t.now.Add(-unchanged); since.Before(changed) {
				since = changed
			}
			if since = since.Add(missed); since.After(t.now) {
				since = t.now
			}
		}
	}
	if !t.opts.DryRun {
		t.st.ActiveSince = since
	}
	if obs.State == decide.Active && !since.IsZero() {
		unchanged = min(unchanged, max(time.Duration(0), t.now.Sub(since)))
	}
	return unchanged
}

func (t *tick) routeApplied() {
	t.st.ReapplyRoute = false
	if t.st.Timing != nil {
		t.st.Timing.Pending = nil
	}
}
