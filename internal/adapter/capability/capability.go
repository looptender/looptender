package capability

import (
	"fmt"
	"strings"
)

type Status string

const (
	Yes     Status = "yes"
	Partial Status = "partial"
	Missing Status = "missing"
	NA      Status = "n/a"
)

type Evidence string

const (
	Live    Evidence = "live"
	Fixture Evidence = "fixture"
	None    Evidence = "none"
)

type Ref struct {
	Path string
	Test string
}

type Cell struct {
	Status   Status
	Evidence Evidence
	Note     string
	Refs     []Ref
}

type Adapter struct {
	ID                    string
	Title                 string
	Registered            bool
	Files                 []string
	Inputs                []string
	Activator, WakePoller bool
	TurnRetrier           bool
	LaneRecoverer         bool
	LaneStopper           bool
	SessionEvidence       bool
	ContextReader         bool
	TurnRecorder          bool
}

type Behaviour struct {
	ID    string
	Title string
	What  string
	Cells map[string]Cell
}

var Adapters = []Adapter{
	{ID: "bb", Title: "BB thread", Registered: true, Activator: true, WakePoller: true, TurnRetrier: true, LaneRecoverer: true, LaneStopper: true, SessionEvidence: true, ContextReader: true,
		Files: []string{"internal/adapter/bb/bb.go", "internal/adapter/bb/children.go", "internal/adapter/bb/assignment.go", "internal/adapter/bb/cursor.go", "internal/adapter/bb/lanes.go", "internal/adapter/bb/wake.go"},
		Inputs: []string{"ActiveChildIDs", "ActiveChildren", "AwaitingChildren", "AwaitingInput", "Background", "ChildOutcome", "ChildTitles", "ChildrenUnverified", "DirectChildren", "ErrorClass", "ErroredChildren", "Evidence",
			"ErrorTurn", "ErrorTurnOutput", "Gone", "HealthyChildren", "LimitModel", "LimitWindow", "ModelFallback", "NoResetLimit", "Queued", "ResetsAt", "RetryDeclined", "RetryExpired", "RetryKnown", "RetryUnverified", "Retrying", "State", "Title", "Turn", "TurnCompletedAt", "TurnModel", "TurnUnknown", "Turns", "Unfamiliar"}},
	{ID: "claude", Title: "Claude Code headless", Registered: true, SessionEvidence: true, TurnRecorder: true,
		Files:  []string{"internal/adapter/runner/claude.go", "internal/adapter/runner/spec.go"},
		Inputs: []string{"ErrorClass", "Evidence", "LimitWindow", "MoveLoginBlocked", "MoveWindows", "ResetsAt", "SessionLost", "State", "TurnCompletedAt", "Unfamiliar"}},
	{ID: "codex", Title: "Codex headless", Registered: true, SessionEvidence: true, TurnRecorder: true,
		Files:  []string{"internal/adapter/runner/codex.go", "internal/adapter/runner/spec.go"},
		Inputs: []string{"ErrorClass", "Evidence", "LimitWindow", "MoveLoginBlocked", "ResetsAt", "SessionLost", "State", "TurnCompletedAt", "Unfamiliar"}},
	{ID: "cursor", Title: "Grok Build (formerly Cursor) headless or ACP", Registered: true, SessionEvidence: true,
		Files:  []string{"internal/adapter/runner/cursor.go", "internal/adapter/runner/grok_acp.go"},
		Inputs: []string{"ErrorClass", "ErrorTurn", "Evidence", "ResetUnknown", "ResetsAt", "SignInTo", "State"}},
	{ID: "antigravity", Title: "Antigravity ACP", Registered: true,
		Files: []string{"internal/adapter/runner/antigravity_protocol.go", "internal/adapter/runner/antigravity_acp_protocol.go", "internal/adapter/runner/antigravity_acp_exchange.go", "internal/adapter/runner/antigravity_acp_hold.go",
			"internal/adapter/runner/antigravity_runner.go", "internal/adapter/runner/antigravity_worker.go", "internal/adapter/runner/antigravity_limits.go", "internal/adapter/runner/antigravity_usage_limit.go"},
		Inputs: []string{"AwaitingInput", "Background", "DeferredInteraction", "ErrorClass", "Evidence", "IdleUsageLimit", "LimitWindow", "ResetUnknown", "ResetsAt", "SessionLost", "State", "Turn", "TurnCompletedAt"}},
	{ID: "acp", Title: "Generic ACP", Registered: true,
		Files:  []string{"internal/adapter/runner/acp_generic.go", "internal/adapter/runner/antigravity_runner.go"},
		Inputs: []string{"DeferredInteraction", "ErrorClass", "Evidence", "ResetUnknown", "ResetsAt", "SessionLost", "State", "Turn", "TurnCompletedAt"}},
	{ID: "process", Title: "Generic process", Registered: true,
		Files:  []string{"internal/adapter/process/process.go"},
		Inputs: []string{"AwaitingInput", "Background", "ErrorClass", "Evidence", "Gone", "Queued", "State", "Unfamiliar"}},
	{ID: "sessionpipe", Title: "Sessionpipe (observed)", Registered: true,
		Files:  []string{"internal/adapter/sessionpipe/sessionpipe.go", "internal/adapter/sessionpipe/children.go", "internal/adapter/sessionpipe/limits.go"},
		Inputs: []string{"ActiveChildren", "AwaitingInput", "Background", "ChildrenUnverified", "ErrorClass", "ErrorTurn", "Evidence", "Gone", "GoneSince", "IdleUsageLimit", "LimitWindow", "ResetUnknown", "ResetsAt", "State"}},
	{ID: "custom", Title: "Agent defined in configuration", Registered: true, TurnRecorder: true,
		Files:  []string{"internal/adapter/runner/definition.go", "internal/adapter/runner/spec.go"},
		Inputs: []string{"DeferredInteraction", "ErrorClass", "Evidence", "ResetsAt", "SessionLost", "State", "TurnCompletedAt", "Unfamiliar"}},
}

var ObservationFields = []string{"ActiveChildIDs", "ActiveChildren", "AwaitingChildren", "AwaitingInput", "Background", "ChildOutcome", "ChildTitles", "ChildrenUnverified", "DeferredInteraction", "DirectChildren", "ErrorClass",
	"ErrorTurn", "ErrorTurnOutput", "ErroredChildren", "Evidence", "Gone", "GoneSince", "HealthyChildren", "IdleUsageLimit", "LimitModel", "LimitWindow", "ModelFallback", "MoveLoginBlocked", "MoveWindows", "NoResetLimit", "Queued", "ResetUnknown", "ResetsAt", "RetryDeclined", "RetryExpired", "RetryKnown", "RetryUnverified", "Retrying", "SessionLost", "SignInTo", "State", "Title", "Turn", "TurnCompletedAt", "TurnModel", "TurnUnknown", "Turns", "Unfamiliar"}

type ProviderEvidence struct {
	ClaudeCode, Codex Evidence
	Note              string
}

var BBProviders = []struct{ ID, Title string }{{"claude-code", "Claude Code"}, {"codex", "Codex"}}

var BBByProvider = map[string]ProviderEvidence{
	"observe":          {Live, Live, "A supervised coordinator has run on a BB Codex thread for several days, as well as on BB Claude Code threads."},
	"error_classes":    {Live, Fixture, "No Codex limit inside a BB thread has been seen classified by looptender."},
	"retry_expiry":     {Fixture, Fixture, "The provider of the one live loop is not recorded, so neither provider column claims it."},
	"child_awareness":  {Live, Fixture, "BB listed 50 lanes under the new Codex parent. That list does not show whether a check withheld a wake while a lane was working."},
	"new_conversation": {Fixture, Live, "The January 1 handoff created a Codex thread. Claude Code was the source. Taking over in a new Claude Code thread remains unverified."},
	"handoff_source":   {Live, Fixture, "No handoff away from a BB Codex thread has been seen."},
	"handoff_target":   {Live, Live, "Codex took over in a new thread at a Claude Code weekly limit. Taking over in an existing Codex thread remains unverified."},
	"probes":           {Live, Live, "A BB candidate is probed through its provider's CLI; the Claude Code and Codex probes have both run live."},
	"quota":            {Live, Live, "Readings come from each provider's probe; both have been recorded live."},
	"run_graph":        {Live, Fixture, "The live check's target was a BB Claude Code thread."},
	"stop":             {Live, Fixture, "No stop of a BB Codex thread has been seen."},
	"permissions":      {Live, Live, "Permission prompts have been seen on BB threads on both providers."},
}

func (p ProviderEvidence) For(id string) Evidence {
	if id == "codex" {
		return p.Codex
	}
	return p.ClaudeCode
}

func bbEvidence(row string, c Cell, provider string) Evidence {
	if p, ok := BBByProvider[row]; ok {
		return p.For(provider)
	}
	return c.Evidence
}

func t(path, test string) Ref { return Ref{Path: path, Test: test} }
func d(path string) Ref       { return Ref{Path: path} }

var (
	notRegistered = Cell{Status: Missing, Evidence: None, Note: "Not supported by the Antigravity ACP adapter.", Refs: []Ref{d("docs/antigravity.md")}}
	headless      = []string{"claude", "codex", "cursor"}
)

func same(c Cell, ids ...string) map[string]Cell {
	m := map[string]Cell{}
	for _, id := range ids {
		m[id] = c
	}
	return m
}

func merge(maps ...map[string]Cell) map[string]Cell {
	out := map[string]Cell{"antigravity": notRegistered}
	for _, m := range maps {
		for id, c := range m {
			out[id] = c
		}
	}
	return out
}

const (
	bbTest        = "internal/adapter/bb/bb_test.go"
	agConformance = "internal/adapter/conformance/antigravity_test.go"
	runnerTest    = "internal/adapter/runner/runner_test.go"
	cursorTest    = "internal/adapter/runner/cursor_test.go"
	processTest   = "internal/adapter/process/process_test.go"
	superTest     = "internal/supervise/supervise_test.go"
	graphTest     = "internal/supervise/graph_test.go"
	offlineTest   = "internal/scenario/headless_outage_test.go"
	offlineBBTest = "internal/supervise/offline_scenario_unix_test.go"
	networkTest   = "internal/supervise/network_test.go"
	networkDoc    = "docs/operations.md#network-outages"
	providers     = "docs/integrations.md#agent-providers"
	waitingLive   = "docs/run-discovery.md#live-check-waiting-on"
	limitMoveLive = "docs/live-account-journey.md#a-live-move-from-codex-to-claude-code-2026-12-25"
	runsLive      = "docs/run-discovery.md#live-check"
	fakeDecision  = "The decision is the same for every adapter and is tested with a fake adapter, not with this one."
	contextDoc    = "docs/operations.md#supervision-context-in-sends"
	idleDoc       = "docs/configuration.md#spacing-idle-wakes-that-changed-nothing"
	idleDayTest   = "internal/scenario/headless_idle_day_test.go"
	idleSuperTest = "internal/supervise/idlespacing_test.go"
	noTurnFact    = "Spaced by the same rule, but the adapter reports no turn fact, so the comparison is incomplete: `hold_after` never holds, and a turn started by another kind of wake is not seen."
)

var Matrix = []Behaviour{
	{ID: "assignment_completion", Title: "Explicit whole-objective completion guard", What: "Separately opt in to current goal/review-bound attestation and completed acknowledged direct-child obligations; never infer whole-objective acceptance from idle or missing workers.", Cells: merge(map[string]Cell{
		"bb":      {Yes, Fixture, "Command-layer guard only (v0.3.0). Fresh bounded structured inventory/interaction checks, owner/target/source revalidation, reviewed historical completed absence and supervised hold-clear refusal. No new schema, automatic completion or installed/live claim.", []Ref{t("cmd/looptender/assignment_completion_test.go", "TestAssignmentCompletionJourneyAndHistoricalAbsence"), t("cmd/looptender/assignment_completion_test.go", "TestAssignmentCompletionPublicationRevalidation"), d("docs/assignments.md#whole-objective-completion-review")}},
		"claude":  {NA, None, "Requires a BB primary and explicit assignment lifecycle.", nil},
		"codex":   {NA, None, "Requires a BB primary and explicit assignment lifecycle.", nil},
		"cursor":  {NA, None, "Requires a BB primary and explicit assignment lifecycle.", nil},
		"process": {NA, None, "Requires a BB primary and explicit assignment lifecycle.", nil},
	})},
	{ID: "observe", Title: "Observe state", What: "Report idle, active, error or unknown from structured status, never from transcript text.",
		Cells: merge(map[string]Cell{
			"bb":          {Yes, Live, "Thread status, log events and the interaction list.", []Ref{d(providers), t(bbTest, "TestObserveIdle")}},
			"claude":      {Yes, Fixture, "The turn's process state, exit code and result object.", []Ref{t(runnerTest, "TestClaudeTurnLifecycle")}},
			"codex":       {Yes, Fixture, "The turn's process state, exit code and event stream.", []Ref{t(runnerTest, "TestCodexTurn")}},
			"cursor":      {Yes, Live, "The turn's process state, exit code and bounded event stream. Live once in print mode, on one CLI version on macOS, and once through ACP with Grok 1.0.116 on macOS.", []Ref{d("docs/cursor.md#grok-live-check-1-0-116"), d("docs/cursor.md"), t(cursorTest, "TestCursorLifecycleOnThisPlatform")}},
			"process":     {Yes, Fixture, "The JSON the status command prints.", []Ref{t(processTest, "TestObserveJSON")}},
			"antigravity": {Yes, Fixture, "The owned worker's phase, exit and the session/prompt reply's stopReason; the adapter conformance suite runs it against a stand-in ACP agent.", []Ref{d("docs/antigravity.md#detached-runner"), t(agConformance, "TestAntigravityRunnerKeepsTheContract")}},
		})},
	{ID: "error_classes", Title: "Structured error classes", What: "Classify a failure as rate_limit, auth, restricted, refused, overloaded or network from structured fields. Anything else is unknown, and unknown never fails over.",
		Cells: merge(map[string]Cell{
			"bb":          {Yes, Live, "From real provider error and rate-limit events.", []Ref{d(providers), t(bbTest, "TestObserveStructuredRateLimit")}},
			"claude":      {Yes, Fixture, "Recorded on Claude Code 2.1.337 at a weekly limit for all models with --output-format stream-json --verbose. The result had is_error true and api_error_status 429 despite subtype success. The rejected rate_limit_event supplied the reset time. Looptender requests json for turns and cannot rely on receiving that event.", []Ref{t(runnerTest, "TestClaudeErrorClassification"), t("internal/adapter/runner/claude_result_precedence_test.go", "TestClaudeStructuredFailureOverridesExitZero")}},
			"codex":       {Yes, Live, "Live for a usage limit, read from the app-server's structured snapshot because the event stream carries it only as prose. Other classes are fixture-only.", []Ref{d(providers), t(runnerTest, "TestCodexTurnLimitClassifiedFromAppServerNotProse")}},
			"cursor":      {Partial, Fixture, "With cursor.transport acp, -32003 on session/prompt is a limit only with advertised quota or a rate-limited retry_state for that turn. Conflicting or uncertain retry evidence makes it unknown even with quota. A reset needs a future RFC 3339 data.resetsAt within 35 days. A -32000 reply to initialize, session/new, session/resume or session/prompt identifies the failed turn and holds for sign-in. A person can resume that turn once on the same route. Stand-in frames only. Print mode failures remain unknown.", []Ref{d("docs/cursor.md#the-acp-transport"), t("internal/adapter/runner/grok_acp_test.go", "TestGrokACPGateReadsOnlyA429AsALimit"), t("internal/adapter/runner/grok_acp_test.go", "TestGrokRunnerClassifiesOnlyARateLimit"), t("internal/adapter/runner/grok_acp_test.go", "TestGrokReadsAQuotaResetOnlyWhenItIsAFutureRFC3339Time"), t("internal/adapter/runner/grok_acp_test.go", "TestGrokAuthIdentity"), t("internal/adapter/runner/grok_acp_test.go", "TestGrokRetryEvidence"), t("internal/supervise/hostsession_test.go", "TestSignInResumeAppliesOnceToTheHeldTurn"), t(cursorTest, "TestCursorFailuresRemainUnknown")}},
			"process":     {Yes, Fixture, "From errorClass in the status JSON or the exit_codes map.", []Ref{t(processTest, "TestObserveExitCodeMap")}},
			"antigravity": {Partial, Fixture, "Refused, from the ACP stopReason, and rate_limit with its reset while the session is idle, from a fresh model-free agy /usage reading (at most ten minutes old) that shows the route's model family spent; the limit is read before a prompt is sent, never from a failure. A prompt answered with ACP's Quota exceeded error (-32003) by an agent that advertised quota is rate_limit, with its reset from a future RFC 3339 data.resetsAt at most 35 days ahead, or an unknown reset; agy has not been seen sending it. Every other failed turn but a refusal is unknown: agy's -32603 carries no field that tells a usage limit from an account restriction. After a JSON-RPC error answering the prompt, one model-free agy /usage reading for the route's model family is saved with the turn and shown as evidence; it never sets a reset or hands off. ACP's Authentication required error (-32000) answering session setup or the prompt, before any permission request, is unknown with evidence unauthenticated: it tells the person to sign in, takes no usage reading and never hands off; agy 1.6.5 sent it for session/new in a signed-out stand-in run. A real limit has not been captured.", []Ref{t("internal/adapter/runner/antigravity_limits_test.go", "TestAntigravityRunnerShowsSignInNeededAndNeverMoves"), d("docs/antigravity.md#usage-limits"), t("internal/adapter/runner/antigravity_limits_test.go", "TestAntigravityRunnerReadsUsageOnceAfterAPromptErrorAndNeverInfersALimit"), t("internal/adapter/runner/antigravity_limits_test.go", "TestAntigravityRunnerTakesACPQuotaExceededAsALimitWithoutAUsageRead"), t("internal/adapter/runner/antigravity_limits_test.go", "TestAntigravityUsageCheckIsBoundedAfterTheFailure"), t("internal/adapter/runner/antigravity_usage_limit_test.go", "TestAntigravityUsageLimit"), t("internal/adapter/runner/antigravity_usage_limit_test.go", "TestAntigravityRunnerReadsUsageBeforeASendOncePerFreshWindow")}},
		})},
	{ID: "restricted", Title: "Refusals continue, restrictions hold", What: "Recognise, from a structured field, a provider denying permission (restricted) or a model or provider declining the turn (refused). A restriction holds for a person at once and a person's resume asks for exactly one more try. A refusal is continued in the same session with spacing that grows to 10 minutes, and after refusal.ask_after refusals in a row asks a person; until a turn finishes without a refusal, no error on that route moves the work. A restriction outranks a refusal. A restriction holds every route of its provider on the device; only a billing_error on a route that states its account holds that account alone. Neither ever causes a handoff. A refusal no structured field reports stays unknown or looks like a finished turn.",
		Cells: merge(map[string]Cell{
			"bb":          {Partial, Fixture, "Restricted: a provider error with HTTP 403, a permission code or oauth_org_not_allowed, in any field, including BB's category \"unauthorized\" with status 403. Refused: BB's category \"policy\". Shapes read from BB 0.48.1's bundled providers, not captured live. A model refusal that ends a turn normally is not reported by BB in a structured form and looks idle. When the provider answers with another model after a refusal (provider/modelFallback with reason refusal), that is a timeline note only: no hold and no continue. An errored turn is named by its thread and the log position of its start, so a refused turn is counted once.", []Ref{t("internal/adapter/bb/bb_test.go", "TestObserveForbiddenIsRestricted"), t("internal/adapter/bb/bb_test.go", "TestObserveNamesTheErroredTurn"), t("internal/adapter/bb/bb_test.go", "TestObserveModelFallbackAfterARefusal"), t("internal/adapter/bb/bb_test.go", "TestObservePolicyBlockIsRefused"), t("internal/decide/restricted_test.go", "TestRestrictedHoldsAndNeverMoves"), t("internal/decide/restricted_test.go", "TestRefusedContinuesWithSpacingAndNeverMoves")}},
			"claude":      {Yes, Fixture, "Restricted: HTTP 403 in api_error_status, or a permission code in any result field. Refused: stop_reason \"refusal\", which Claude Code documents for a declined turn, whether or not the result is marked as an error. Neither has been captured from the real CLI.", []Ref{t(runnerTest, "TestClaudeErrorClassification"), t("internal/decide/restricted_test.go", "TestRestrictedHoldsAndNeverMoves"), t("internal/decide/restricted_test.go", "TestRefusedContinuesWithSpacingAndNeverMoves")}},
			"codex":       {Partial, Fixture, "Restricted: an event carrying HTTP 403 or a permission code. Refused: the codes cyberPolicy and misalignmentPolicyViolation, or the type policy. Whether codex exec prints those codes was not captured; a failure carried only as a message is unknown or looks like a finished turn.", []Ref{t(runnerTest, "TestParseCodexEventsRestricted"), t("internal/decide/restricted_test.go", "TestRestrictedHoldsAndNeverMoves"), t("internal/decide/restricted_test.go", "TestRefusedContinuesWithSpacingAndNeverMoves")}},
			"cursor":      {Partial, Fixture, "With cursor.transport acp only: refused is the ACP stopReason \"refusal\"; a 403 is -32603 and stays unknown, so restricted is never reported. Stand-in frames only. The print transport reports neither.", []Ref{t("internal/adapter/runner/grok_acp_test.go", "TestGrokRunnerClassifiesOnlyARateLimit"), t("internal/decide/restricted_test.go", "TestRefusedContinuesWithSpacingAndNeverMoves")}},
			"process":     {Yes, Fixture, "When the status command reports errorClass restricted or refused, or an exit code is mapped to either.", []Ref{t(processTest, "TestObserveRestricted"), t("internal/decide/restricted_test.go", "TestRestrictedHoldsAndNeverMoves"), t("internal/decide/restricted_test.go", "TestRefusedContinuesWithSpacingAndNeverMoves")}},
			"antigravity": {Partial, Fixture, "Refused: the ACP stopReason \"refusal\". Restricted is not reported in a structured form. Not captured from the real CLI.", []Ref{t("internal/adapter/runner/antigravity_limits_test.go", "TestAntigravityACPGateRecordsRefusal"), t("internal/adapter/runner/antigravity_runner_test.go", "TestAntigravityRunnerFailuresAreNeverLimits")}},
		})},
	{ID: "retry_expiry", Title: "Stale retry-notice expiry", What: "Stop honouring a provider's \"retrying\" notice when nothing fresh stands behind it.",
		Cells: merge(map[string]Cell{
			"bb": {Yes, Live, "The age-based expiry is running on one live loop. Dropping a fresh notice at once when BB's retry plugin has declined the failure and has nothing pending is fixture-tested only.", []Ref{d("docs/operations.md#bb-retry-and-stall-handling"), t("internal/adapter/bb/stale_retry_test.go", "TestStaleRetryNoticeOnErroredThreadExpires"), t("internal/adapter/bb/retry_plugin_test.go", "TestDeclinedRetryNoticeIsDroppedAtOnce")}},
		}, same(Cell{NA, None, "A headless turn is one process that is running, finished or gone. The CLI retries inside that process and reports no retry notice that could go stale.", nil}, headless...),
			same(Cell{NA, None, "The status contract has no retry notice.", nil}, "process"))},
	{ID: "reprompt", Title: "Recover a failed turn: re-prompt", What: "After an error, send the task prompt again, with backoff, up to errors.max_reprompts, then ask for a person.",
		Cells: merge(map[string]Cell{
			"bb":      {Yes, Fixture, fakeDecision + " A real retry exhaustion and explicit resume were observed once.", []Ref{t(superTest, "TestErrorRepromptsThenAwaitsUser"), d(providers)}},
			"claude":  {Yes, Fixture, "Run end to end with a stand-in CLI.", []Ref{t(offlineTest, "TestScenarioHeadlessOutage")}},
			"codex":   {Yes, Fixture, "Run end to end with a stand-in CLI.", []Ref{t(offlineTest, "TestScenarioHeadlessOutage")}},
			"cursor":  {Yes, Live, "A failed turn is re-prompted in its verified session. Live once after a usage-limit failure and after a stop; connection loss is fixture-only (including stand-in any-duration outage recovery).", []Ref{d("docs/cursor.md"), t("internal/adapter/runner/cursor_recovery_test.go", "TestCursorRecoversInitializedSessionAfterWrapperCrash"), t(cursorTest, "TestCursorConnectionLossKeepsSessionAndStaysUnknown"), t(offlineTest, "TestScenarioHeadlessOutage")}},
			"process": {Yes, Fixture, fakeDecision, []Ref{t(superTest, "TestErrorRepromptsThenAwaitsUser")}},
		})},
	{ID: "session_resume", Title: "Recover a failed turn: exact session resume", What: "Continue the same conversation by its saved identifier, never \"the most recent\".",
		Cells: merge(map[string]Cell{
			"bb":          {NA, None, "The configured thread is the conversation; every message goes to that thread ID.", nil},
			"claude":      {Yes, Fixture, "--resume with the saved session ID. Holds a finished or crashed attempt with no usable identity (v0.3.0); explicit session reset permits one fresh attempt and preserves supervision holds.", []Ref{t(runnerTest, "TestClaudeTurnLifecycle"), t(offlineTest, "TestScenarioHeadlessOutage")}},
			"codex":       {Yes, Fixture, "exec resume with the saved thread ID. Holds a finished or crashed attempt with no usable identity (v0.3.0); explicit session reset permits one fresh attempt and preserves supervision holds.", []Ref{t(runnerTest, "TestCodexResumeArgs"), t(offlineTest, "TestScenarioHeadlessOutage")}},
			"cursor":      {Yes, Live, "--resume with the saved session ID, live once across three turns; verified end to end across stand-in outages too. A new conversation is refused when the previous turn's identity is unverified, unless that turn exited 1 having written nothing on a CLI version whose start order is verified. With cursor.transport acp, session/resume with the saved ACP session ID, live once with Grok 1.0.116 on macOS, only under the GROK_HOME it was started under; under another the loop holds as session lost (fixture only).", []Ref{d("docs/cursor.md#grok-live-check-1-0-116"), t("internal/adapter/runner/grok_acp_test.go", "TestGrokSessionIsBoundToTheGrokHomeItWasCreatedUnder"), d("docs/cursor.md"), t(cursorTest, "TestCursorSessionSafety"), t(cursorTest, "TestCursorFreshStartNeedsExactShapeAndVerifiedVersion"), t(offlineTest, "TestScenarioHeadlessOutage")}},
			"process":     {NA, None, "The resume command owns session identity.", nil},
			"antigravity": {Yes, Fixture, "session/resume with the saved ACP session ID; never session/new in its place. A resume answered with an error is followed by one session/load, and only -32002 answering it holds as a lost session; any other error but -32000 answering it is shown as evidence that the saved conversation could not be opened and stays unknown; session reset forgets the saved conversation so the next turn starts a new one. The adapter conformance suite checks resume after a restart against a stand-in.", []Ref{t("internal/adapter/runner/antigravity_limits_test.go", "TestAntigravityRunnerHoldsALostConversationAndNeverStartsAnother"), t("internal/adapter/runner/antigravity_reset_test.go", "TestAntigravityResetStartsANewConversationOnTheNextSend"), d("docs/antigravity.md#detached-runner"), t(agConformance, "TestAntigravityRunnerKeepsTheContract")}},
		})},
	{ID: "turn_retry", Title: "Recover a failed turn: retry the turn", What: "Ask the provider to retry the failed turn itself, instead of sending a new prompt.",
		Cells: merge(map[string]Cell{
			"bb": {Yes, Fixture, "A re-prompt of a thread in a network, overloaded or unknown error runs `bb thread retry`, which re-submits the failed turn by reference with no new prompt, under the re-prompt cap, backoff and send allowance. The prompt is sent only when BB reports no failed turn or has no such command. No live thread has been retried by looptender.",
				[]Ref{t("internal/adapter/bb/turn_retry_test.go", "TestRetryFailedTurnReadsOnlyTheStructuredResult"), t("internal/supervise/turnretry_test.go", "TestFailedTurnIsRetriedByReferenceNotPromptedAgain"), t("internal/supervise/turnretry_test.go", "TestTurnRetryAfterAnOutageOfAnyLength"), t("cmd/looptender/turn_retry_test.go", "TestTickRetriesAFailedBBTurnByReference"), d("docs/operations.md#recovering-a-failed-bb-turn-by-retry")}},
		}, same(Cell{Missing, None, "A re-prompt is always a new turn in the resumed session.", nil}, headless...),
			same(Cell{Missing, None, "The contract has a resume command only.", nil}, "process"))},
	{ID: "network", Title: "Connection loss and the network check", What: "Tell an outage from a provider failure, wait it out without spending re-prompts or probes, and act on the first check after it returns.",
		Cells: merge(map[string]Cell{
			"bb":      {Yes, Fixture, "The supervisor checks connectivity before an idle wake, re-prompt, handoff, hold for an errored thread or probe, and waits while it fails. Run for outages of 20 minutes to 3 weeks with a stand-in bb. A turn whose log (Turn) shows it silent since before an outage or a sleep has the nudges due to it held back, not sent; a log that cannot be read (TurnUnknown) changes nothing.", []Ref{t(offlineBBTest, "TestOfflineForAnyLengthThenRecoversOnce"), t("internal/supervise/hungturn_vs_main_test.go", "TestHungTurnActsAsTheStallRuleExceptForTheNudges"), d(networkDoc), d("docs/operations.md#a-turn-that-hung-through-an-outage")}},
			"claude":  {Yes, Fixture, "As for BB. A turn already running when the network drops is lost; nothing else is spent, and no hold is raised. Run end to end with a stand-in CLI.", []Ref{t(offlineTest, "TestScenarioHeadlessOutage"), t(offlineTest, "TestScenarioHeadlessIdleOutage"), d(networkDoc)}},
			"codex":   {Yes, Fixture, "As for Claude Code.", []Ref{t(offlineTest, "TestScenarioHeadlessOutage"), d(networkDoc)}},
			"cursor":  {Yes, Fixture, "As for Claude Code and Codex, with connection/reconnecting records and no provider probe: a turn already running when the network drops is lost, nothing else is spent, and no hold is raised. Run end to end with a stand-in CLI (`agent`). No live outage has been observed.", []Ref{t(offlineTest, "TestScenarioHeadlessOutage"), t(networkTest, "TestOutageDoesNotSpendRepromptsOrProbes"), d(networkDoc)}},
			"process": {Yes, Fixture, fakeDecision, []Ref{t(networkTest, "TestOutageDoesNotSpendRepromptsOrProbes"), d(networkDoc)}},
		})},
	{ID: "idle_spacing", Title: "Idle wake spacing", What: "With `progress.idle_spacing`, space idle wakes after which no change looptender watches was seen (files Git does not track yet are not counted), from structured facts only, and with `hold_after` hold in place of a wake only when the comparison is complete. A changed fact (a hold released, a goal revision, a lane result, Git progress, a resume, another turn) wakes at the next check; an error, a limit, stop and pause follow their own rules first.",
		Cells: map[string]Cell{
			"bb":          {Yes, Fixture, "The turn fact is BB's count of turn requests and starts: the wake's own turn is expected, and any other turn, such as a person's message, starts the count over. The wake goes to the same thread. With `prompt_goal_on_change` the goal is one line; the wake policy and task are sent in full.", []Ref{t("cmd/looptender/idle_spacing_test.go", "TestIdleSpacingSpacesUnchangedIdleWakes"), t("cmd/looptender/idle_spacing_test.go", "TestIdleSpacingHoldAfterHoldsAndResumeWakes"), d(idleDoc)}},
			"claude":      {Yes, Fixture, "The turn fact is the runner's record of its last turn. A turn that finished with exit code 0 leaves the session idle; the turn the wake started is expected, and any other turn starts the count over, so `hold_after` can hold. Each wake resumes the exact saved session. With `prompt_goal_on_change` the goal is one line; the wake policy and task are sent in full. Run with a stand-in CLI over a simulated idle day at the default 5-minute check interval.", []Ref{t(idleDayTest, "TestScenarioHeadlessIdleDay"), t(idleDayTest, "TestScenarioHeadlessIdleSpacingMustWake"), t(idleSuperTest, "TestIdleSpacingInputFactsFromTheRunnersLastTurn"), d(idleDoc)}},
			"codex":       {Yes, Fixture, "As for Claude Code.", []Ref{t(idleDayTest, "TestScenarioHeadlessIdleDay"), t(idleDayTest, "TestScenarioHeadlessIdleSpacingMustWake"), d(idleDoc)}},
			"custom":      {Yes, Fixture, "The same runner record as Claude Code and Codex. A wake resumes the saved session only when the definition declares exact resume; otherwise each wake starts a new conversation.", []Ref{t(idleSuperTest, "TestIdleSpacingInputFactsFromTheRunnersLastTurn"), d(idleDoc)}},
			"cursor":      {Partial, Fixture, noTurnFact + " Each wake resumes the saved session.", []Ref{t("internal/decide/idle_spacing_test.go", "TestHeadlessIdleSpacingKeepsTheMustWakeCases"), t(idleSuperTest, "TestIdleSpacingFactsWithoutATurnFactAreIncomplete"), d(idleDoc)}},
			"antigravity": {Partial, Fixture, noTurnFact + " Each wake resumes the saved ACP session.", []Ref{t("internal/decide/idle_spacing_test.go", "TestHeadlessIdleSpacingKeepsTheMustWakeCases"), t(idleSuperTest, "TestIdleSpacingFactsWithoutATurnFactAreIncomplete"), d(idleDoc)}},
			"process":     {Partial, Fixture, noTurnFact + " The resume command owns the session.", []Ref{t("internal/decide/idle_spacing_test.go", "TestHeadlessIdleSpacingKeepsTheMustWakeCases"), t(idleSuperTest, "TestIdleSpacingFactsWithoutATurnFactAreIncomplete"), d(idleDoc)}},
		}},
	{ID: "turn_end", Title: "Telling a normal turn end", What: "Say from a structured record that a turn ended normally, and not by a refusal, an interruption or a limit. Only this brings the [away line](away-mode.md#what-agents-are-told) back after a refusal, policy block or restriction. Where an adapter cannot tell, the line waits until a person resumes the loop or a new away state starts. An adapter that declares nothing cannot tell.",
		Cells: merge(map[string]Cell{
			"bb":          {Partial, Fixture, "Only on a Codex thread: `turn/completed` with status `completed`. In recorded threads a turn a person stopped read as `interrupted` and a policy block as `failed`. A Claude Code thread also records a person's stop as `interrupted`, but how it records a refusal was not seen, and some turns that carried a provider error read as completed, so it cannot tell. A thread on an ACP provider records a refusal as completed, so it cannot tell either.", []Ref{t("internal/adapter/bb/turnend_test.go", "TestOnlyACodexTurnReportedCompletedCountsAsANormalEnd")}},
			"claude":      {Yes, Fixture, "The result's `subtype` is `success`, `is_error` is false, no API error is set, `stop_reason` is `end_turn`, `terminal_reason` is `completed` or absent, and the exit code is 0. Any other value is not a normal end.", []Ref{t("internal/adapter/runner/turn_end_test.go", "TestOnlyAPlainClaudeSuccessIsANormalEnd")}},
			"codex":       {Yes, Fixture, "`turn.completed` with no `turn.failed` after it, no refusal or restriction code, and exit code 0.", []Ref{t("internal/adapter/runner/turn_end_test.go", "TestOnlyACompletedCodexTurnIsANormalEnd")}},
			"cursor":      {Missing, None, "The CLI's success event does not say whether the turn was refused. Grok Build over ACP uses the Antigravity runner and does tell.", nil},
			"antigravity": {Yes, Fixture, "The ACP stop reason is `end_turn`, nothing waits for a person, and the exit code is 0.", []Ref{t("internal/adapter/runner/antigravity_runner_test.go", "TestAntigravityRunnerTwoTurnsResumeExactlyOnThisPlatform")}},
			"process":     {Missing, None, "The status JSON does not say how a turn ended.", nil},
		})},
	{ID: "child_awareness", Title: "Child-work awareness", What: "Normally hold a parent that is not in error while conversations it started are still working, and say which. A parent in error is recovered regardless.",
		Cells: merge(map[string]Cell{
			"bb": {Yes, Live, "Direct child threads are listed and verified on each check.", []Ref{d(waitingLive), t("internal/adapter/bb/children_test.go", "TestObserveActiveChildSuppressesParentUntilFinished")}},
		}, same(Cell{NA, None, "A headless turn has no child conversations outside its own process. Subagents the CLI starts live and end inside the turn.", nil}, headless...),
			map[string]Cell{"process": {Partial, Fixture, "A background count in the status JSON holds the loop. No child identities are reported.", []Ref{t(processTest, "TestObserveJSON")}}})},
	{ID: "assignment_coordination", Title: "Explicit independent-work coordinator wake", What: "Permit one existing coordinator wake alongside healthy busy direct children, only for explicitly declared independent assignments with current typed idle evidence.",
		Cells: merge(map[string]Cell{"bb": {Yes, Fixture, "Separate assignment_coordination opt-in. Exact revision-bound readiness, complete current direct-child evidence and one bounded optional revalidation; existing holds, cadence and send allowances retain precedence. Durable pre-delivery attempt consumption prevents automatic replay; no child dispatch, self-resume, authenticated handoff or mandatory turn-end hook. No installed/live acceptance.", []Ref{t("cmd/looptender/assignment_scheduling_test.go", "TestAssignmentSchedulingFullJourney"), t("internal/supervise/assignment_age_test.go", "TestAssignmentObservationTimeCountsTowardGrantAge"), d("docs/assignments.md")}}}, same(Cell{NA, None, "This BB direct-child assignment contract is not supported by this adapter.", nil}, "claude", "codex", "cursor", "process", "custom"))},
	{ID: "child_notice", Title: "Child failure notice and report", What: "Tell the parent conversation, and optionally the owner, when a child fails.",
		Cells: merge(map[string]Cell{
			"bb": {Yes, Fixture, "Running on one live loop; a notice has not been captured there.", []Ref{t("internal/adapter/bb/children_test.go", "TestChildWorkListsErroredChildren"), d("docs/operations.md")}},
		}, same(Cell{NA, None, "No child conversations.", nil}, headless...), same(Cell{NA, None, "No child identities are reported.", nil}, "process"))},
	{ID: "child_recovery", Title: "Lane recovery: retry a failed child's turn", What: "Ask the provider to retry the failed turn of a lane (a direct child conversation) that was seen working and then failed with a connection, overload or unknown error.",
		Cells: merge(map[string]Cell{
			"bb": {Yes, Fixture, "Opt-in with `bb.children.retry_errored`, off by default. Runs `bb thread retry` on the lane, by reference and with no message, at most 5 lanes a check, 3 attempts a lane 10 minutes apart and 20 retries a failure (all configurable). To tell what failed, the typed fields of the lane's event log are read (event type, error category and codes, will-retry flag); message text is never decoded or stored. Lane recovery never messages, stops, creates or moves a lane (only an explicit `stop --lanes` stops one), leaves another loop's lane alone, and one waiting on a person, rate limited or needing a login is left alone. No live lane has been retried by looptender. The only other read of a lane's log is the separate opt-in `bb.children.record_models` (v0.4.0, fixture-tested): two typed fields of each lane's first turn request, for the count of lanes by model in `status`; it acts on no lane.",
				[]Ref{t("internal/adapter/bb/lanes_test.go", "TestInspectLaneEstablishesEachFact"), t("internal/adapter/bb/lanes_test.go", "TestLaneMessageTextIsNeverDecodedOrStored"), t("internal/supervise/lanes_test.go", "TestLaneRetriesAreBoundedPerCheckPerLaneAndReportedOnce"), t("internal/supervise/lanes_test.go", "TestLanesWaitOutAnOutageOfAnyLength"), t("cmd/looptender/lane_recovery_test.go", "TestEndToEndFailedLaneIsRetriedByReferenceWhenOptedIn"), t("internal/scenario/outage_test.go", "TestScenarioOutage"), t("internal/adapter/bb/lanemodel_test.go", "TestReadLaneModel"), d("docs/operations.md#lane-recovery"), d("docs/operations.md#what-lanes-were-started-with")}},
		}, same(Cell{Missing, None, "No child conversations to recover.", nil}, headless...), same(Cell{Missing, None, "No child identities are reported.", nil}, "process"))},
	{ID: "handoff_source", Title: "Handoff away from it", What: "When it is the active target and hits a configured error class, move the loop to a confirmed fallback.",
		Cells: merge(map[string]Cell{
			"bb":          {Yes, Live, "A rate-limited primary handed off on a live loop.", []Ref{d(runsLive), t(superTest, "TestHandoffToFirstCandidatePassingExactProbe")}},
			"claude":      {Yes, Fixture, fakeDecision, []Ref{t(superTest, "TestHandoffToFirstCandidatePassingExactProbe")}},
			"codex":       {Yes, Live, "Live once on macOS: a weekly usage limit that was already reached before the loop's first turn moved it to Claude Code. A limit met during work has not been seen.", []Ref{d(limitMoveLive), t(superTest, "TestHandoffToFirstCandidatePassingExactProbe")}},
			"cursor":      {Partial, Fixture, "With cursor.transport acp, a confirmed limit without a reset time hands off to a confirmed fallback. With none the loop gets one re-prompt and then holds for a person. Uncertain or conflicting retry evidence prevents handoff even with advertised quota. A sign-in request holds on the same route. The print transport refuses fallbacks. A real limit has not been captured.", []Ref{d("docs/cursor.md#the-acp-transport"), t("internal/supervise/unknown_reset_test.go", "TestALimitWithNoResetTimeHandsOffToAConfirmedFallback"), t("internal/config/cursor_test.go", "TestCursorLoopsTakeFallbacksOnlyThroughACP")}},
			"antigravity": {Yes, Fixture, "From the usage reading, before a send: an idle Antigravity route whose fresh model-free /usage reading shows its model family spent is a rate_limit, so it waits for a near reset or hands off. A failed turn hands off only when ACP's Quota exceeded error (-32003) answered the prompt from an agent that advertised quota; any other failed turn never hands off, whatever the reading, so a limit reached mid-turn without -32003 holds once before the next reading. A stand-in ACP agent was used; a real spent window has not been captured.", []Ref{d("docs/antigravity.md#usage-limits"), t("internal/supervise/antigravity_runner_test.go", "TestAntigravityPrimaryAtASpentWindowBeforeASend"), t("internal/supervise/antigravity_runner_test.go", "TestAntigravityFailedTurnAtASpentWindowDoesNotHandOff"), t("internal/supervise/antigravity_runner_test.go", "TestAntigravityQuotaExceededTurnHandsOffToAConfirmedFallback"), t("internal/supervise/antigravity_runner_test.go", "TestAntigravityPrivateMinus32003WithoutQuotaDoesNotHandOff"), t("internal/supervise/antigravity_runner_test.go", "TestAntigravityPrimaryWithRoomDoesNotHandOff")}},
			"process":     {Yes, Fixture, fakeDecision, []Ref{t(superTest, "TestHandoffToFirstCandidatePassingExactProbe")}},
		})},
	{ID: "handoff_target", Title: "Handoff to it", What: "Be a fallback candidate that takes the work over after an exact probe.",
		Cells: merge(map[string]Cell{
			"bb":          {Yes, Live, "An existing thread, with an optional model switch before the brief, or a new thread when configured.", []Ref{d(runsLive), d("docs/live-account-journey.md#bb-handoff-to-codex-2027-01-01"), t(bbTest, "TestSendStopActivate")}},
			"claude":      {Yes, Live, "Live once on macOS: it took over from Codex at a usage limit and ran two turns. Guided setup creates it; that path was run only against stand-in CLIs.", []Ref{d(limitMoveLive), d("docs/fallbacks.md")}},
			"codex":       {Yes, Fixture, "Guided setup creates it; run only against stand-in CLIs.", []Ref{d("docs/fallbacks.md")}},
			"cursor":      {Partial, Fixture, "With cursor.transport acp only, with its own GROK_HOME for another account; confirmed by the model-free grok probe. Guided fallbacks add writes it. Run only against stand-in agents.", []Ref{d("docs/cursor.md#the-acp-transport"), t("cmd/looptender/fallbacks_add_grok_test.go", "TestFallbacksAddWritesAGrokBuildFallback"), t("internal/config/cursor_test.go", "TestCursorFallbacksNeedTheACPTransport"), t("internal/probe/grok_test.go", "TestGrokProbeIsModelFree")}},
			"antigravity": {Yes, Fixture, "Written by hand with antigravity.model and the antigravity probe; the first handoff brief starts a new ACP conversation, and a later handoff to the same candidate resumes it. Guided setup does not create it. Run only against a stand-in ACP agent.", []Ref{d("docs/fallbacks.md#candidates"), t("internal/supervise/antigravity_runner_test.go", "TestAntigravityCandidateTakesOverInANewConversation")}},
			"process":     {Yes, Fixture, fakeDecision, []Ref{t(superTest, "TestHandoffToFirstCandidatePassingExactProbe")}},
		})},
	{ID: "switch_back", Title: "Switch-back", What: "Return to the primary once its limit has lifted, when enabled.",
		Cells: merge(map[string]Cell{
			"bb":          {Yes, Fixture, fakeDecision, []Ref{t(superTest, "TestSwitchBackAfterThePrimaryResets")}},
			"claude":      {Yes, Fixture, fakeDecision, []Ref{t(superTest, "TestSwitchBackAfterThePrimaryResets")}},
			"codex":       {Yes, Fixture, fakeDecision, []Ref{t(superTest, "TestSwitchBackAfterThePrimaryResets")}},
			"cursor":      {Partial, Fixture, fakeDecision + " With cursor.transport acp only; the primary is probed with the model-free grok probe, which cannot see whether the limit has lifted. A supervisor tick switched back to a stand-in Grok Build primary after the grok probe.", []Ref{t("internal/supervise/grok_candidate_test.go", "TestSwitchBackToAGrokBuildPrimaryProbesItWithGrok"), t("internal/probe/grok_test.go", "TestGrokProbeIsModelFree")}},
			"antigravity": {Partial, Fixture, "Configuration accepts it and the primary is probed with the model-free antigravity probe, but no test switches back to an Antigravity primary, resumes its saved conversation or meets its deferred hold; an Antigravity primary leaves on its own only at a spent usage reading or ACP's Quota exceeded error (-32003).", []Ref{t(superTest, "TestSwitchBackAfterThePrimaryResets"), t("internal/probe/antigravity_test.go", "TestAntigravityProbeIsModelFree")}},
			"process":     {Yes, Fixture, fakeDecision, []Ref{t(superTest, "TestSwitchBackAfterThePrimaryResets")}},
		})},
	{ID: "probes", Title: "Probes", What: "Check a candidate's account and model with a small real request before relying on it.",
		Cells: merge(map[string]Cell{
			"bb":          {Yes, Live, "A BB candidate is probed through its provider's CLI (Claude Code or Codex), not through BB.", []Ref{d(providers), t("internal/probe/probe_test.go", "TestClaudeProbe")}},
			"claude":      {Yes, Live, "One real healthy probe.", []Ref{d(providers), t("internal/probe/probe_test.go", "TestClaudeProbe")}},
			"codex":       {Yes, Live, "A real probe, and a real probe on a limited account.", []Ref{d(providers), t("internal/probe/probe_test.go", "TestCodexProbe")}},
			"cursor":      {Partial, Fixture, "With cursor.transport acp only, and model-free: grok agent --no-leader stdio, initialize only (never authenticate), and the model in the initialize model list. No session is opened and no request reaches a model, so it proves neither that the model answers nor that a limit has lifted. Run only against stand-in agents.", []Ref{d("docs/cursor.md#the-acp-transport"), t("internal/probe/grok_test.go", "TestGrokProbeIsModelFree"), t("internal/adapter/runner/grok_probe_test.go", "TestGrokProbeSendsNoSessionOrPrompt")}},
			"antigravity": {Partial, Fixture, "Model-free, so it sends no request to the model: agy login --status, the model in agy models, and room in the model family's /usage windows. It does not prove the model answers. Run only against stand-in CLIs.", []Ref{d("docs/fallbacks.md#probes"), t("internal/probe/antigravity_test.go", "TestAntigravityProbeIsModelFree")}},
			"process":     {Yes, Fixture, "A command probe.", []Ref{t("internal/probe/probe_test.go", "TestCommandProbe")}},
		})},
	{ID: "quota", Title: "Quota readings", What: "Record how much of a usage window is used, from structured fields a probe already returns.",
		Cells: merge(map[string]Cell{
			"bb":      {Partial, Live, "Readings come from the candidate's provider probe. BB's own rate-limit events supply reset times only.", []Ref{d("docs/fallbacks.md"), d(providers)}},
			"claude":  {Yes, Live, "One real manual probe recorded a reading.", []Ref{d(providers), t("internal/probe/probe_test.go", "TestClaudeProbeJudgesStreamAndPlainOutputAlike")}},
			"codex":   {Partial, Live, "Structured usage is collected after successful probes and unknown failures, without another model call. Successful-probe collection is fixture-tested; the failed-probe limit lookup has live evidence.", []Ref{t("internal/probe/probe_test.go", "TestCodexProbeRecordsUsageFromSuccessfulAndUnknownProbes")}},
			"cursor":  {Missing, None, "No probe contract.", nil},
			"process": {Missing, None, "A command probe reports health only.", nil},
		})},
	{ID: "context", Title: "Context window reading", What: "Record how much of the model's context window the supervised conversation uses, for status only. No decision, send, allowance or hold reads it.",
		Cells: merge(map[string]Cell{
			"bb":    {Yes, Fixture, "`bb thread context <thread> --json` for the supervised thread only, never a lane: used tokens, the window and BB's estimated flag. Read after a check's wake, re-prompt or nudge, or when it first sees a turn ended, within what is left of the check's budget, and once by `init` on an existing thread for a context import's cost estimate; anything malformed, slow or missing (older bb) is unavailable. The shape was seen on one bb build; the parser runs against fixtures only.", []Ref{t("internal/adapter/bb/context_test.go", "TestReadContextAcceptsOnlyTheKnownShape"), t("internal/supervise/context_test.go", "TestContextReadingChangesNoDecision"), d("docs/operations.md#context-window-reading")}},
			"codex": {Missing, None, "Unavailable. The per-turn token counts in the event stream are recorded as turn usage, which is not a context window size.", nil},
		}, same(Cell{Missing, None, "Unavailable: no reading is taken.", nil}, "claude", "cursor", "process"))},
	{ID: "prompt_context", Title: "Supervision context in sends", What: "With `loop.prompt_context` (off by default), append the loop's supervision context, as `context` shows it, to wakes, nudges, re-prompts and handoff briefs: on the first send after the key is turned on, after a control save (enable, resume, a change of owner), with every handoff and switch-back brief, and when its content changes. Never to the notice-only lane-error wake. With the key off every sent byte is unchanged.",
		Cells: merge(map[string]Cell{
			"bb": {Yes, Fixture, "Last in the text `bb thread tell` sends, after the fixed wake header and the whole message; in a thread looptender creates for a handoff, last in its first message. BB has no session reset, so only the events above send it again. Run against a stand-in bb only.",
				[]Ref{t("internal/scenario/prompt_context_test.go", "TestScenarioPromptContextBB"), t("internal/supervise/promptcontext_test.go", "TestPromptContextOnlyWhereDue"), t("internal/supervise/promptcontext_test.go", "TestPromptContextInANewThreadsFirstMessage"), t("internal/supervise/sent_bytes_test.go", "TestPromptContextOffSendsMainBytes"), d(contextDoc)}},
			"claude": {Yes, Fixture, "Last in the turn's prompt, on standard input or in the private prompt file, with no wake header. The turn that a `session reset` starts, a new conversation, carries it again. Never in a probe's request. Run against a stand-in CLI only.",
				[]Ref{t("internal/scenario/prompt_context_test.go", "TestScenarioPromptContextHeadless"), t("internal/supervise/promptcontext_test.go", "TestPromptContextAfterASessionReset"), d(contextDoc)}},
			"codex": {Yes, Fixture, "As for Claude Code, through the same runner. The scenario runs with Claude Code's stand-in only.",
				[]Ref{t("internal/supervise/promptcontext_test.go", "TestPromptContextAfterASessionReset"), d(contextDoc)}},
			"cursor": {Yes, Fixture, "Last in the prompt the Grok Build (formerly Cursor) runner sends. looptender cannot see a new Grok Build conversation, and the turn after `session reset` does not get it again either, so only the events above send it again. " + fakeDecision,
				[]Ref{t("internal/supervise/promptcontext_test.go", "TestPromptContextResendRules"), d(contextDoc)}},
			"process": {Yes, Fixture, "Last on the resume command's standard input, after the prompt. The status, stop and probe commands never receive it. looptender cannot see which conversation the command reaches, so a new one there does not send it again; a pause and resume does.",
				[]Ref{t("internal/supervise/promptcontext_process_unix_test.go", "TestPromptContextOnAProcessStandIn"), d(contextDoc)}},
		})},
	{ID: "turn_usage", Title: "Turn usage reading", What: "Record the token counts the agent reports for each finished turn, for status only. No decision, send, allowance or hold reads it, and no figure the agent did not report is estimated.",
		Cells: merge(map[string]Cell{
			"codex":  {Yes, Fixture, "The typed usage object of `turn.completed` in `codex exec --json` and `codex exec resume --json`: input, cached input, cache write input, output and reasoning output tokens. Codex counts cached input inside input and reasoning inside output; both are taken out, so each token counts once. Only plain integers up to ten billion are kept; anything else is absent. Because `codex exec resume --json` reports cumulative session-to-date totals on each resumed turn, the runner keeps a private per-session watermark (`codex-turn-usage.json`, mode `0600`) in the target's runner directory and emits nonnegative per-turn deltas. Repeat reads of the same turn are idempotent, a new session resets the watermark, a counter decrease excludes that counter for the turn and resets its baseline without emitting a negative count, and the first resumed turn after an upgrade without an existing watermark seeds the baseline instead of recording the session's prior cumulative total as one turn. Each turn is counted once, by its run record. The parser and differencing run against fixtures only.", []Ref{t("internal/adapter/runner/turnusage_test.go", "TestCodexTurnUsageReadsOnlyTypedCounts"), t("internal/adapter/runner/turnusage_test.go", "TestCodexCumulativeTurnUsageDeltas"), t("internal/supervise/turnusage_test.go", "TestTurnUsageChangesNoDecision"), t("internal/supervise/turnusage_test.go", "TestSuperviseCodexCumulativeTurnUsageAndWakeCache"), d("docs/operations.md#turn-usage-reading")}},
			"cursor": {Partial, Live, "With cursor.transport acp only: the counts Grok Build puts in the session/prompt result, under _meta.usage: input, cached input, cache write input, output and reasoning output tokens of that turn. Input leaves out cached and cache write input, and output leaves out reasoning, so each token counts once. Recorded live for three turns with Grok 1.0.116 on macOS, one of them cancelled at a permission request; ACP does not define the field. A result marked incomplete is not read. The print transport's counts are not read.", []Ref{d("docs/cursor.md#grok-live-check-1-0-116"), t("internal/adapter/runner/grok_usage_test.go", "TestGrokTurnUsageReadsOnlyTypedCounts"), t("internal/adapter/runner/grok_usage_test.go", "TestGrokRunnerReportsATurnsTokenCounts"), d("docs/operations.md#turn-usage-reading")}},
			"claude": {Missing, None, "Not captured: no Claude Code result object with usage fields has been recorded, so none is read.", []Ref{t("internal/adapter/runner/turnusage_test.go", "TestClaudeReportsNoTurnUsage")}},
		}, same(Cell{Missing, None, "Unavailable: the agent reports no per-turn token counts that are read.", nil}, "bb", "process"))},
	{ID: "new_conversation", Title: "Handoff into a new conversation", What: "Take the work over in a conversation that did not exist before the handoff.",
		Cells: merge(map[string]Cell{
			"bb":      {Yes, Live, "A candidate with bb.new_thread can receive a handoff in a new thread within loop.limits.max_new_threads.", []Ref{d("docs/live-account-journey.md#bb-handoff-to-codex-2027-01-01"), t("internal/supervise/newthread_test.go", "TestHandoffToANewThreadCreatesItOnce"), d("docs/fallbacks.md")}},
			"claude":  {Yes, Fixture, "A headless candidate has no saved session, so the handoff brief starts one.", []Ref{t(runnerTest, "TestClaudeTurnLifecycle")}},
			"codex":   {Yes, Fixture, "A headless candidate has no saved session, so the handoff brief starts one.", []Ref{t(runnerTest, "TestCodexTurn")}},
			"cursor":  {Partial, Fixture, "With cursor.transport acp only: a candidate has no saved session, so the handoff brief opens one with session/new. A stand-in ACP agent took over through a supervisor tick; one that needed a sign-in held the loop for a person.", []Ref{t("internal/supervise/grok_candidate_test.go", "TestGrokBuildCandidateTakesOverInANewConversation"), t("internal/supervise/grok_candidate_test.go", "TestGrokBuildCandidateThatNeedsASignInHoldsForAPerson")}},
			"process": {NA, None, "The resume command decides which conversation receives the brief.", nil},
		})},
	{ID: "run_graph", Title: "Run graph and looptender runs", What: "Record runs, sends and the conversation reference, and show them offline.",
		Cells: merge(map[string]Cell{
			"bb": {Yes, Live, "The configured thread, labelled configured.", []Ref{d(runsLive), t(graphTest, "TestTickRecordsRunIntentBeforeSendSessionAndGoal")}},
		}, same(Cell{Yes, Fixture, "The runner's saved resume ID, labelled observed.", []Ref{t(graphTest, "TestHeadlessTargetRecordsItsSavedSession")}}, headless...),
			map[string]Cell{"process": {Partial, Fixture, "Runs and sends are recorded. No conversation reference exists to record.", []Ref{t(graphTest, "TestHeadlessTargetRecordsNoChildListing")}}})},
	{ID: "stop", Title: "Stop and owned cancellation", What: "Stop a running turn on request, signalling only a process looptender itself started and still owns.",
		Cells: merge(map[string]Cell{
			"bb":          {Yes, Live, "bb thread stop on the configured thread.", []Ref{d(providers), t(bbTest, "TestSendStopActivate")}},
			"claude":      {Yes, Fixture, "The live turn wrapper stops its own process group on a private per-turn request. A saved PID never authorizes a signal.", []Ref{t(runnerTest, "TestStopKillsTurnAndCrashIsUnknown"), d("docs/testing.md#lifecycle-and-platform-review")}},
			"codex":       {Yes, Fixture, "The same wrapper as Claude Code.", []Ref{t(runnerTest, "TestStopKillsTurnAndCrashIsUnknown")}},
			"cursor":      {Yes, Live, "The same wrapper. Live once on macOS; a helper process Cursor leaves running per project is not managed.", []Ref{d("docs/cursor.md"), t(cursorTest, "TestCursorOwnedStopOnThisPlatform")}},
			"process":     {Partial, Fixture, "Only if a stop command is configured; looptender owns no process to cancel.", []Ref{t(processTest, "TestStopUnsupported")}},
			"antigravity": {Yes, Fixture, "The owned worker stops its own process group; a saved PID never authorizes a signal. The adapter conformance suite checks it against a stand-in.", []Ref{d("docs/antigravity.md#detached-runner"), t(agConformance, "TestAntigravityRunnerKeepsTheContract")}},
		})},
	{ID: "stop_lanes", Title: "Stop the lanes too", What: "On a person's request (`keepgoing stop --lanes`), stop the conversations the supervised one started, and theirs, along with it.",
		Cells: merge(map[string]Cell{
			"bb": {Yes, Fixture, "Verified descendants by parentThreadId, 3 levels and 50 threads at most; running ones and those in error with a retry queued are stopped with `bb thread stop`, BB's own queued retry is cancelled and a message that was never delivered is kept, only with `--drop-queued`, the messages queued in a lane that has not started or is idle are deleted with `bb thread queue delete`, and another loop's lane is left to that loop. Each stop is recorded first. Run against a stand-in bb only.",
				[]Ref{t("internal/supervise/lanestop_test.go", "TestStopWithLanesStopsTheRunningLanesOnce"), t("internal/supervise/lanestop_test.go", "TestLaneStopRecoversAfterACheckKilledMidStop"), t("internal/scenario/stop_lanes_test.go", "TestScenarioStopLanesNow"), d("docs/operations.md#stopping-the-lanes-too")}},
		}, same(Cell{NA, None, "Not applicable: a headless turn has no child conversations outside its own process. The stop goes ahead and its report says lanes do not apply.", nil}, headless...),
			same(Cell{NA, None, "Not applicable: no child identities are reported. The stop goes ahead and its report says lanes do not apply.", nil}, "process"))},
	{ID: "permissions", Title: "Permission prompts", What: "Notice that the agent is waiting for a person to approve something, hold, and report it once.",
		Cells: merge(map[string]Cell{
			"bb":      {Yes, Live, "From the interaction list; shapes come from real lifecycle events.", []Ref{d(providers), t(bbTest, "TestPendingInteractionMeansWaitingOnAPerson")}},
			"claude":  {Missing, None, "permission_mode is passed to the CLI. A headless turn cannot wait for approval and reports no typed permission state.", []Ref{d("docs/configuration.md")}},
			"codex":   {Missing, None, "The sandbox setting is passed to the CLI. No typed permission state is read.", []Ref{d("docs/configuration.md")}},
			"cursor":  {Partial, Live, "No force or approval flag is added. Print mode has no typed permission-wait signal. Through the ACP transport the gate cancels permission requests, and questions sent as ACP forms (it declares form elicitation and answers cancel), and saves a durable DeferredInteraction hold (stand-in fixtures). It holds the same way on Grok Build's own question and plan approval requests, _x.ai/ask_user_question and _x.ai/exit_plan_mode. Grok 1.0.116 sent all three requests in offline runs with a stand-in model; no ACP form was seen. Live once, with Grok 1.0.116 on macOS: a permission request held the loop and nothing was written. A question and a plan approval were not seen with a real login.", []Ref{d("docs/cursor.md#grok-live-check-1-0-116"), d("docs/cursor.md#grok-questions-1-0-116"), t("internal/adapter/runner/acp_question_profiles_test.go", "TestGrokACPHoldsOnItsOwnQuestionAndPlanApproval"), t("internal/adapter/runner/acp_question_profiles_test.go", "TestGenericAndGrokACPExchangesSaveTheHoldBeforeAnsweringAQuestion")}},
			"process": {Yes, Fixture, "awaitingInput in the status JSON.", []Ref{t(processTest, "TestObserveAwaitingInput")}},
		}, map[string]Cell{"antigravity": {Yes, Fixture, "ACP gate cancels permission requests, and questions sent as ACP forms (it declares form elicitation and answers cancel), and saves a durable DeferredInteraction hold, reported once its worker exits (stand-in fixtures). A real agy has not been seen sending a form. Questions asked only in message text and silent permission rules remain open.", []Ref{d("docs/antigravity.md")}}})},
}

const (
	definedTest     = "internal/adapter/runner/definition_unix_test.go"
	definedReadTest = "internal/adapter/runner/definition_test.go"
	definedScenario = "internal/scenario/defined_agent_test.go"
	definedDoc      = "docs/configuration.md#an-agent-defined-in-configuration"
)

var customCells = map[string]Cell{
	"assignment_completion": {NA, None, "Requires a BB primary and explicit assignment lifecycle.", nil},
	"observe":               {Yes, Fixture, "The turn's process state, its exit code and the JSON fields the definition names. Output over the definition's limit is not read.", []Ref{t(definedTest, "TestDefinedAgentTurnLifecycle"), t(definedTest, "TestDefinedAgentOutputBound")}},
	"error_classes":         {Partial, Fixture, "With structured_errors: the codes, HTTP status field and exit codes the definition maps. Everything else, and every failure without that declaration, is unknown.", []Ref{t(definedTest, "TestDefinedAgentErrorClassification"), t(definedReadTest, "TestDefinitionReadings")}},
	"retry_expiry":          {NA, None, "A turn is one process that is running, finished or gone, as for the built-in headless agents.", nil},
	"reprompt":              {Yes, Fixture, "Run end to end with a stand-in agent.", []Ref{t(definedScenario, "TestDefinedAgentJourney")}},
	"session_resume":        {Partial, Fixture, "With exact_resume: the resume command with the saved session identifier, read from a declared field or file. An unusable saved identifier, or (since v0.3.0) a finished/crashed attempt with no identifier, holds the loop for a person; no new conversation is started in its place until someone runs looptender session reset. Without exact_resume every turn starts a new session.", []Ref{t(definedTest, "TestDefinedAgentTurnLifecycle"), t(definedTest, "TestDefinedAgentLostSessionHoldsInsteadOfStartingAnother"), t(definedReadTest, "TestDefinitionSessionFile")}},
	"turn_retry":            {Missing, None, "A re-prompt is always a new turn.", nil},
	"turn_end":              {Partial, Fixture, "The person's own `finished` rule decides. When it reads a field of the result, a turn that matches it ended normally; a rule on exit codes alone cannot tell.", []Ref{t("internal/adapter/runner/turn_end_test.go", "TestACustomAgentTellsOnlyWhenItsFinishedRuleReadsAField")}},
	"network":               {Yes, Fixture, "As for the built-in headless agents. A turn already running when the network drops is lost; nothing else is sent and no hold is raised until the network returns. Run end to end with a stand-in agent.", []Ref{t(definedScenario, "TestDefinedAgentOutage"), d(networkDoc)}},
	"child_awareness":       {NA, None, "A definition cannot declare work that outlives a turn, so none is assumed.", nil},
	"child_notice":          {NA, None, "No child conversations.", nil},
	"handoff_source":        {Yes, Fixture, fakeDecision, []Ref{t(superTest, "TestHandoffToFirstCandidatePassingExactProbe")}},
	"handoff_target":        {Partial, Fixture, "With a probe in the definition, or a command probe. Guided setup does not create it; the candidate is written by hand.", []Ref{t("internal/config/custom_test.go", "TestCustomAgentDefinition"), d(definedDoc)}},
	"switch_back":           {Yes, Fixture, fakeDecision, []Ref{t(superTest, "TestSwitchBackAfterThePrimaryResets")}},
	"probes":                {Partial, Fixture, "With a probe in the definition: one small request with the prompt passed as a turn's is, judged by the finished and error rules.", []Ref{t("internal/probe/custom_test.go", "TestCustomProbe")}},
	"context":               {Missing, None, "Unavailable: a definition declares no context window reading.", nil},
	"turn_usage":            {Missing, None, "Unavailable: a definition declares no per-turn token counts.", nil},
	"quota":                 {Missing, None, "No usage reading is taken. A limit lookup, when defined, only says whether an unclassified failure is a usage limit and when it resets.", []Ref{t(definedTest, "TestDefinedAgentLimitLookup")}},
	"new_conversation":      {Yes, Fixture, "A candidate has no saved session, so the handoff brief starts one.", []Ref{t(definedTest, "TestDefinedAgentTurnLifecycle")}},
	"prompt_context":        {Yes, Fixture, "Last in the prompt, passed as the definition declares, with no wake header. With exact_resume, the turn a `session reset` starts carries it again; without it every turn starts a new session, so every turn carries it. " + fakeDecision, []Ref{t("internal/supervise/promptcontext_test.go", "TestPromptContextAfterASessionReset"), d(contextDoc)}},
	"run_graph":             {Partial, Fixture, "Runs and sends are recorded. The session identifier is the agent's own shape and is not shown.", []Ref{t(definedReadTest, "TestDefinitionBecomesASpecification")}},
	"stop":                  {Partial, Fixture, "With can_be_stopped: the same wrapper as the built-in headless agents. Without it a stop is refused and nothing is signalled.", []Ref{t(definedTest, "TestDefinedAgentStop")}},
	"restricted":            {Partial, Fixture, "A definition may map its agent's own codes or exit codes to restricted or refused, and HTTP 403 in http_status_field is restricted; either in any field wins over a limit and over a matching finished rule, and restricted wins over refused. Validation refuses a definition that maps a code looptender itself reads as a refusal or restriction to a class a loop may fail over on. What the agent does not report in a declared field stays unknown or looks like a finished turn.", []Ref{t(definedReadTest, "TestDefinitionDeclaredRefusalsAndRestrictions"), t(definedReadTest, "TestDeclinedTurnIsNotFinished"), t("internal/config/custom_test.go", "TestCustomDefinitionCannotRelabelARefusalAsALimit")}},
	"child_recovery":        {Missing, None, "A defined agent reports no child conversations to recover.", nil},
	"stop_lanes":            {NA, None, "Not applicable: a defined agent reports no child conversations. The stop goes ahead and its report says lanes do not apply.", nil},
	"permissions":           {Partial, Fixture, "With structured_waiting: a turn that ends on the declared waiting rule raises one awaiting-user hold. Nothing is approved or answered.", []Ref{t(definedTest, "TestDefinedAgentWaitingRaisesOneHold")}},
}

const (
	spTest       = "internal/adapter/sessionpipe/sessionpipe_test.go"
	spDoc        = "docs/sessionpipe.md#observed-sessions"
	spLimitsDoc  = "docs/sessionpipe.md#limits-from-a-tier-1-file-opt-in"
	spLimitsTest = "internal/adapter/sessionpipe/limits_test.go"
	spDecide     = "internal/decide/observed_test.go"
	spConfig     = "internal/config/sessionpipe_test.go"
	spObserved   = "An observed Sessionpipe loop sends nothing unless wakes are enabled. With wake_only it can wake an idle session and, with limits_file, send one wake after a known usage limit resets."
)

var (
	spNever          = Cell{NA, None, spObserved, []Ref{d(spDoc)}}
	spNoRoutes       = Cell{NA, None, spObserved + " Configuration refuses fallbacks, routes, switch-back and timing for it.", []Ref{t(spConfig, "TestSessionpipeTargetIsStandaloneAndPromptless")}}
	sessionpipeCells = map[string]Cell{
		"observe":          {Yes, Fixture, "A tier-0 sessionpipe file sink the person adds: the session's turn, heartbeat, attention and session events, from an allowlist of types and protocol words. A line above tier 0 makes the file unreadable until it is replaced. Silence past stale_after is unknown, never idle. Titles, folders and every other field are never kept.", []Ref{t(spTest, "TestObserveTierZeroLifecycle"), t(spTest, "TestObserveSilenceIsUnknown"), t(spTest, "TestObserveRefusesAboveTierZero"), t(spTest, "TestObserveKeepsNoText")}},
		"turn_end":         {Missing, None, "Tier 0 gives no reason beyond stop, interrupt and error, so a refused turn can read as stopped.", nil},
		"error_classes":    {Partial, Fixture, "Off unless a person opts in. Tier 0 says that a turn ended in error, not why, so every error is unknown. With `sessionpipe.limits_file`, a second, separate tier-1 file sink, the harness's own class of an errored turn is looked up in a fixed table per harness: Claude Code `rate_limit` and `authentication_failed`; Codex `usage_limit_exceeded`, `server_overloaded`, `unauthorized` and `cyber_policy`. Any other class, and any other harness, stays unknown. The session's own usage windows give the reset time; without a spent window the reset is unknown. A known limit gives the wait and the reset time and stops wakes into it; the loop still has no fallbacks. The reader uses event metadata and the turn end reason to match turns. It skips tool names, paths and message text. The Claude Code path is also run against the real program; the Codex classes are fixtures only.", []Ref{t(spTest, "TestErrorTurnHasNoClass"), t(spLimitsTest, "TestHarnessClassTable"), t(spLimitsTest, "TestTierOneFileGivesTheClassOfTheErroredTurn"), t(spLimitsTest, "TestIdleSessionAtASpentWindowReadsAsAtALimit"), t(spLimitsTest, "TestLimitsFileAboveTierOneIsNotRead"), t(spDecide, "TestObservedLimitWaitsAndDeclinedTurnsHold"), d(spLimitsDoc)}},
		"restricted":       {Partial, Fixture, "Only with `sessionpipe.limits_file`. A class the table maps to restricted or refused holds the loop for a person at once: the session is never woken or re-prompted for it and it is never read as a limit, whatever the usage windows say. The table has one such class today, Codex `cyber_policy`; Claude Code reports none in a turn's error class, so a declined Claude Code turn still reads as unknown or as finished.", []Ref{t(spLimitsTest, "TestTierOneFileGivesTheClassOfTheErroredTurn"), t(spDecide, "TestObservedLimitWaitsAndDeclinedTurnsHold"), d(spLimitsDoc)}},
		"reprompt":         {NA, None, spObserved + " An errored session is recorded and never re-prompted.", []Ref{t(spDecide, "TestObservedTargetIsNeverWoken")}},
		"child_awareness":  {Partial, Fixture, "The count of background work a turn's end reports. With `sessionpipe.children: observed` (v0.7.0), also a count of the sessions in the same tier-0 file that name the observed session as `parent_id` or `delegated_by`: one that is working keeps an opted-in loop from being woken, and one that went silent or an overfull set reads as unverified. Their ids are kept only as digests; none is ever woken, stopped, messaged or adopted as a lane. Claude Code and Codex subagents are tier-1 events inside the parent session and are not read.", []Ref{t(spTest, "TestObserveTierZeroLifecycle"), t("internal/adapter/sessionpipe/children_test.go", "TestObservedChildrenCountAsChildWork"), t("internal/adapter/sessionpipe/children_test.go", "TestChildrenAreNotReadWithoutTheKey"), d("docs/sessionpipe.md#observed-children")}},
		"handoff_source":   spNoRoutes,
		"handoff_target":   spNoRoutes,
		"switch_back":      spNoRoutes,
		"probes":           spNoRoutes,
		"new_conversation": spNoRoutes,
		"quota":            {Missing, None, "No usage reading is recorded. sessionpipe reports usage windows only at tier 1; with `sessionpipe.limits_file` the session's own windows are read only to tell that a window is spent and when it resets.", []Ref{d(spLimitsDoc)}},
		"context":          {Missing, None, "sessionpipe reports no context window size.", nil},
		"turn_usage":       {Missing, None, "sessionpipe reports no per-turn token counts at tier 0.", nil},
		"stop":             {NA, None, "looptender never stops an observed session. A stop request ends checking; the session is not signalled.", []Ref{t(spDecide, "TestObservedTargetIsNeverWoken"), t(spTest, "TestSendAndStopAreUnsupported")}},
		"idle_spacing":     {Partial, Fixture, "Only with `sessionpipe.send: wake_only`: idle wakes are spaced by the same rule and never held, because `hold_after` is set aside for an observed session.", []Ref{t("internal/decide/idle_spacing_test.go", "TestObservedWakeIsSpacedButNeverHeld"), d(idleDoc)}},
		"permissions":      {Yes, Fixture, "attention.needed of kind permission, question or elicitation reads as waiting on a person until attention.cleared or the session's next turn event. Nothing is answered.", []Ref{t(spTest, "TestObserveWaitingOnPerson")}},
	}
)

var (
	acpNotSupported = Cell{Status: Missing, Evidence: None, Note: "Not supported by the generic ACP adapter.", Refs: []Ref{d("docs/configuration.md#generic-acp-agent")}}
	acpCells        = map[string]Cell{
		"assignment_completion":   {NA, None, "Requires a BB primary and explicit assignment lifecycle.", nil},
		"assignment_coordination": {NA, None, "This BB direct-child assignment contract is not supported by this adapter.", nil},
		"observe":                 {Yes, Fixture, "The owned worker's phase, exit and the session/prompt reply's stopReason; the adapter conformance suite runs it against a stand-in stdio ACP agent.", []Ref{d("docs/configuration.md#generic-acp-agent"), t("internal/adapter/conformance/acp_generic_test.go", "TestGenericACPRunnerKeepsTheContract")}},
		"error_classes":           {Partial, Fixture, "From structured ACP replies only: stopReason refusal is refused; -32000 is auth; -32003 answering session/prompt is rate_limit only when initialize advertised quota (with reset read from a future RFC 3339 data.resetsAt at most 35 days ahead, else reset unknown); unadvertised -32003, -32603 and non-JSON output stay unknown. Stand-in fixtures only.", []Ref{t("internal/adapter/runner/acp_generic_test.go", "TestGenericACPRunnerQuotaExceededRequiresCapability"), t("internal/adapter/runner/acp_generic_test.go", "TestGenericACPRunnerClassifiesErrorsAndRefusals")}},
		"restricted":              {Partial, Fixture, "Refused: the ACP stopReason \"refusal\" stays distinct from rate limits. Restricted is not reported in a structured form. Stand-in fixtures only.", []Ref{t("internal/adapter/runner/acp_generic_test.go", "TestGenericACPRunnerClassifiesErrorsAndRefusals")}},
		"retry_expiry":            {NA, None, "A headless ACP turn is one detached worker exchange; it reports no retry notice that could go stale.", nil},
		"reprompt":                {Yes, Fixture, fakeDecision, []Ref{t(superTest, "TestErrorRepromptsThenAwaitsUser")}},
		"session_resume":          {Yes, Fixture, "session/resume with the saved ACP session ID across restarts, or session/load with the same ID when the agent advertises loadSession and not session/resume; -32002 (session discarded/not found) from either reports SessionLost and holds for a person instead of falling back to session/new; session reset forgets the saved session so the next turn starts a new one. An agent that advertises neither is refused before a session opens. Stand-in fixtures only.", []Ref{t("internal/adapter/runner/acp_generic_test.go", "TestGenericACPRunnerSessionNewThenResumeAcrossRestart"), t("internal/adapter/runner/acp_generic_test.go", "TestGenericACPRunnerDiscardedSessionFailsClosed"), t("internal/adapter/runner/acp_load_test.go", "TestGenericACPRunnerLoadsSavedSessionWhenResumeIsNotAdvertised"), t("internal/adapter/runner/acp_load_test.go", "TestGenericACPRunnerLoadOfDiscardedSessionFailsClosed"), t("internal/adapter/conformance/acp_generic_test.go", "TestGenericACPRunnerKeepsTheContract")}},
		"turn_retry":              {Missing, None, "A re-prompt is always a new turn in the resumed session.", nil},
		"idle_spacing":            {Partial, Fixture, noTurnFact + " Each wake resumes the saved ACP session.", []Ref{t("internal/decide/idle_spacing_test.go", "TestHeadlessIdleSpacingKeepsTheMustWakeCases"), t(idleSuperTest, "TestIdleSpacingFactsWithoutATurnFactAreIncomplete"), d(idleDoc)}},
		"turn_end":                {Yes, Fixture, "The ACP stopReason is `end_turn`, nothing waits for a person, and the exit code is 0; LastTurnEndedAt reports the worker's finish time.", []Ref{t("internal/adapter/runner/acp_generic_test.go", "TestGenericACPRunnerTurnEndReader")}},
		"handoff_source":          {Yes, Fixture, "Hands off to a confirmed fallback when a turn fails with capability-gated ACP Quota exceeded (-32003); unadvertised -32003, -32000 auth errors and refusals never hand off. Stand-in fixtures only.", []Ref{t("internal/supervise/acp_fallback_test.go", "TestACPPrimaryQuotaExceededHandoffAndModelFreeSwitchBack"), t("internal/supervise/acp_fallback_test.go", "TestACPUnadvertisedQuotaAndAuthErrorsNeverHandOffOrProbeHealthy")}},
		"handoff_target":          {Yes, Fixture, "Takes over in a new ACP conversation on the first handoff and resumes the saved session on a subsequent handoff; probed with the model-free acp probe. Stand-in fixtures only.", []Ref{t("internal/supervise/acp_fallback_test.go", "TestACPCandidateTakesOverAndResumesOnSubsequentHandoff")}},
		"switch_back":             {Yes, Fixture, "Uses the model-free acp probe (initialize, auth/status only when agentCapabilities.auth.status is advertised, and quota/status when advertised) to stay on fallback while quota is exhausted and switch back once headroom returns. Stand-in fixtures only.", []Ref{t("internal/supervise/acp_fallback_test.go", "TestACPPrimaryQuotaExceededHandoffAndModelFreeSwitchBack")}},
		"probes":                  {Partial, Fixture, "Model-free (probe.kind: acp): runs initialize, auth/status only when agentCapabilities.auth.status is advertised, and quota/status when agentCapabilities.quota is advertised; never opens a session or sends a prompt. Fails closed as unknown when the agent advertises neither session/resume nor loadSession, when quota is not advertised or when no meters are reported. Stand-in fixtures only.", []Ref{d("docs/fallbacks.md#probes"), t("internal/probe/acp_test.go", "TestACPProbeIsModelFreeAndClassifiesStructuredReplies")}},
		"new_conversation":        {Yes, Fixture, "A fallback candidate has no saved session, so the first handoff opens one with session/new and a later handoff reopens it with session/resume (session/load when the agent advertises only that; the fixture uses session/resume). Stand-in fixtures only.", []Ref{t("internal/supervise/acp_fallback_test.go", "TestACPCandidateTakesOverAndResumesOnSubsequentHandoff")}},
		"child_awareness":         {NA, None, "A headless ACP turn has no child conversations outside its own process.", nil},
		"child_notice":            {NA, None, "No child conversations.", nil},
		"child_recovery":          {Missing, None, "No child conversations to recover.", nil},
		"stop":                    {Yes, Fixture, "The owned worker stops its own process group; a saved PID never authorizes a signal. The adapter conformance suite checks it against a stand-in.", []Ref{t("internal/adapter/conformance/acp_generic_test.go", "TestGenericACPRunnerKeepsTheContract")}},
		"stop_lanes":              {NA, None, "Not applicable: a headless ACP turn has no child conversations outside its own process.", nil},
		"permissions":             {Yes, Fixture, "ACP gate cancels session/request_permission requests, and questions sent as ACP forms (it declares form elicitation and answers cancel), and saves a durable DeferredInteraction hold adopted via AdoptInteraction across restarts (stand-in fixtures). No real agent has been seen sending a form.", []Ref{t("internal/adapter/runner/acp_generic_test.go", "TestGenericACPRunnerPermissionHoldAndAdopt"), t("internal/adapter/conformance/acp_generic_test.go", "TestGenericACPRunnerKeepsTheContract")}},
	}
)

var Overwritten []string

func init() {
	for i := range Matrix {
		_, custom := customCells[Matrix[i].ID]
		_, acp := acpCells[Matrix[i].ID]
		for id, replaced := range map[string]bool{"custom": custom, "acp": acp, "sessionpipe": true} {
			if _, set := Matrix[i].Cells[id]; set && replaced {
				Overwritten = append(Overwritten, Matrix[i].ID+"/"+id)
			}
		}
		if c, ok := customCells[Matrix[i].ID]; ok {
			Matrix[i].Cells["custom"] = c
		}
		if c, ok := acpCells[Matrix[i].ID]; ok {
			Matrix[i].Cells["acp"] = c
		} else {
			Matrix[i].Cells["acp"] = acpNotSupported
		}
		if c, ok := sessionpipeCells[Matrix[i].ID]; ok {
			Matrix[i].Cells["sessionpipe"] = c
		} else {
			Matrix[i].Cells["sessionpipe"] = spNever
		}
	}
}

func Render() string {
	var b strings.Builder
	b.WriteString("| Behaviour |")
	for _, a := range Adapters {
		if a.ID == "bb" {
			for _, p := range BBProviders {
				fmt.Fprintf(&b, " %s · %s |", a.Title, p.Title)
			}
			continue
		}
		fmt.Fprintf(&b, " %s |", a.Title)
	}
	b.WriteString("\n| --- |")
	for _, a := range Adapters {
		if a.ID == "bb" {
			for range BBProviders {
				b.WriteString(" --- |")
			}
			continue
		}
		b.WriteString(" --- |")
	}
	b.WriteString("\n")
	cell := func(c Cell, e Evidence) {
		if c.Status == NA {
			b.WriteString(" n/a |")
		} else {
			fmt.Fprintf(&b, " %s · %s |", c.Status, e)
		}
	}
	for _, row := range Matrix {
		fmt.Fprintf(&b, "| [%s](#%s) |", row.Title, anchor(row.Title))
		for _, a := range Adapters {
			c := row.Cells[a.ID]
			if a.ID == "bb" {
				for _, p := range BBProviders {
					cell(c, bbEvidence(row.ID, c, p.ID))
				}
				continue
			}
			cell(c, c.Evidence)
		}
		b.WriteString("\n")
	}
	for _, row := range Matrix {
		fmt.Fprintf(&b, "\n### %s\n\n%s\n\n", row.Title, row.What)
		for _, a := range Adapters {
			c := row.Cells[a.ID]
			fmt.Fprintf(&b, "- **%s:** %s", a.Title, c.Status)
			if c.Status != NA {
				fmt.Fprintf(&b, ", evidence %s", c.Evidence)
			}
			fmt.Fprintf(&b, ". %s", c.Note)
			if p, ok := BBByProvider[row.ID]; ok && a.ID == "bb" {
				fmt.Fprintf(&b, " By provider: on Claude Code %s, on Codex %s. %s", p.ClaudeCode, p.Codex, p.Note)
			}
			for _, r := range c.Refs {
				name := r.Path[strings.LastIndex(r.Path, "/")+1:]
				link := "../" + r.Path
				if strings.HasPrefix(r.Path, "docs/") {
					link = strings.TrimPrefix(r.Path, "docs/")
				}
				if r.Test != "" {
					fmt.Fprintf(&b, " [`%s`](%s)", r.Test, link)
				} else {
					fmt.Fprintf(&b, " [%s](%s)", name, link)
				}
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

func anchor(title string) string {
	var out strings.Builder
	for _, r := range strings.ToLower(title) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-':
			out.WriteRune(r)
		case r == ' ':
			out.WriteRune('-')
		}
	}
	return out.String()
}
