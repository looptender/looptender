package contract

import "sort"

type Transport string

const (
	TurnPerProcess  Transport = "turn-per-process"
	ProtocolSession Transport = "protocol-session"
	HostThread      Transport = "host-thread"
	StatusCommands  Transport = "status-commands"
	ObservedEvents  Transport = "observed-events"
)

type Resume string

const (
	ResumeExactSession Resume = "exact-session"
	ResumeHostThread   Resume = "host-thread"
	ResumeByCommand    Resume = "by-command"
	ResumeDeclared     Resume = "declared-by-definition"
	ResumeNone         Resume = "none"
)

type Prompt string

const (
	PromptStdin    Prompt = "stdin"
	PromptFile     Prompt = "file"
	PromptProtocol Prompt = "protocol"
	PromptDeclared Prompt = "declared-by-definition"
	PromptNone     Prompt = "none"
)

type Stop string

const (
	StopOwnedProcess      Stop = "owned-process"
	StopHostCommand       Stop = "host-command"
	StopConfiguredCommand Stop = "configured-command"
	StopDeclared          Stop = "declared-by-definition"
	StopNone              Stop = "none"
)

type Source struct {
	Structured bool
	From       string
}

type Itself struct {
	Retries   bool
	FailsOver bool
	Schedules bool
	ChildWork bool
}

type Support string

const (
	Supported      Support = "supported"
	Unsupported    Support = "unsupported"
	NotEstablished Support = "not-established"
)

type Continuity struct {
	SameSession      Support
	AttachExisting   Support
	ExplicitTransfer Support
	SuccessorLink    Support
	HostCoordination Support
}

type Conformance struct {
	Runs bool
	Why  string
}

type Contract struct {
	Adapter    string
	Transport  Transport
	Start      string
	Resume     Resume
	Prompt     Prompt
	Completion Source
	Waiting    Source
	Errors     Source
	Limits     Source
	Stop       Stop
	Itself     Itself
	Continuity Continuity
	Suite      Conformance
}

type Declared struct {
	ExactResume, Stoppable, StructuredErrors, StructuredWaiting bool
}

func (c Contract) Declared() Declared {
	return Declared{
		ExactResume:       c.Resume == ResumeExactSession,
		Stoppable:         c.Stop != StopNone && c.Stop != StopDeclared,
		StructuredErrors:  c.Errors.Structured,
		StructuredWaiting: c.Waiting.Structured,
	}
}

func For(adapter string) (Contract, bool) {
	c, ok := contracts[adapter]
	return c, ok
}

func Adapters() []string {
	out := make([]string, 0, len(contracts))
	for id := range contracts {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

var notEstablished = Source{From: "no structured evidence is established"}

var contracts = map[string]Contract{
	"claude": {
		Adapter:    "claude",
		Transport:  TurnPerProcess,
		Start:      "claude -p --output-format json with the loop's flags",
		Resume:     ResumeExactSession,
		Prompt:     PromptStdin,
		Completion: Source{true, "the last result object (is_error false, subtype success) and exit code 0"},
		Waiting:    notEstablished,
		Errors:     Source{true, "result is_error, subtype, api_error_status and terminal_reason"},
		Limits:     Source{true, "a rejected rate_limit_event in the turn's output gives the limit and its reset; without one a limit is only an error class. Fixture only: no real turn has been seen to print it"},
		Stop:       StopOwnedProcess,
		Continuity: Continuity{SameSession: Supported, AttachExisting: Unsupported, ExplicitTransfer: Unsupported, SuccessorLink: NotEstablished, HostCoordination: Unsupported},
		Suite:      Conformance{Runs: true},
	},
	"codex": {
		Adapter:    "codex",
		Transport:  TurnPerProcess,
		Start:      "codex exec --json with the loop's flags, prompt marker - last",
		Resume:     ResumeExactSession,
		Prompt:     PromptStdin,
		Completion: Source{true, "turn.completed in the JSONL event stream and exit code 0"},
		Waiting:    notEstablished,
		Errors:     Source{true, "turn.failed and error events and their codes"},
		Limits:     Source{true, "the app-server rate-limit snapshot, asked only for an unclassified failure"},
		Stop:       StopOwnedProcess,
		Continuity: Continuity{SameSession: Supported, AttachExisting: Unsupported, ExplicitTransfer: Unsupported, SuccessorLink: NotEstablished, HostCoordination: Unsupported},
		Suite:      Conformance{Runs: true},
	},
	"cursor": {
		Adapter:    "cursor",
		Transport:  TurnPerProcess,
		Start:      "agent -p --output-format stream-json with the prompt on private stdin; with cursor.transport acp, grok agent --no-leader stdio: initialize, session/new or session/resume (authenticate once, only with cursor.authenticate and a stored login, after the open answers -32000), then session/prompt",
		Resume:     ResumeExactSession,
		Prompt:     PromptStdin,
		Completion: Source{true, "the stream-json initialization and terminal result success pair, and exit code 0"},
		Waiting:    notEstablished,
		Errors:     Source{true, "with cursor.transport acp, the JSON-RPC error -32003 answering session/prompt (rate limit, reset unknown) only when initialize advertised quota or Grok's _x.ai/session_notification retry_state in that turn had error_type rate_limited, or, with no error_type, was type exhausted with is_rate_limited true, otherwise unknown, and the stopReason refusal; the print transport reports no structured failure classes"},
		Limits:     Source{true, "with cursor.transport acp, -32003 marks a rate limit only when initialize advertised quota or Grok's _x.ai/session_notification retry_state in that turn had error_type rate_limited, or, with no error_type, was type exhausted with is_rate_limited true; a reset is read only from a future RFC 3339 data.resetsAt at most 35 days ahead, which Grok Build has not sent; the print transport reports a usage limit on standard error only"},
		Stop:       StopOwnedProcess,
		Continuity: Continuity{SameSession: Supported, AttachExisting: Unsupported, ExplicitTransfer: Unsupported, SuccessorLink: NotEstablished, HostCoordination: Unsupported},
		Suite:      Conformance{Runs: true},
	},
	"antigravity": {
		Adapter:    "antigravity",
		Transport:  ProtocolSession,
		Start:      "agy acp --stdio: initialize, then session/new, then session/prompt in one owned exchange",
		Resume:     ResumeExactSession,
		Prompt:     PromptProtocol,
		Completion: Source{true, "the session/prompt reply's stopReason end_turn and the worker's exit"},
		Waiting:    Source{true, "session/request_permission, cancelled and saved as a durable interaction hold"},
		Errors:     Source{true, "the session/prompt reply's stopReason refusal; the JSON-RPC error -32003 answering session/prompt (ACP Quota exceeded) as rate_limit, only when initialize advertised quota; rate_limit for an idle session, from the usage reading; every other failed turn is unknown, because agy's -32603 does not tell a limit from a restriction"},
		Limits:     Source{true, "a fresh model-free /usage reading for the route's model family, taken before a send while the session is idle; and -32003, whose reset is read only from a future RFC 3339 data.resetsAt at most 35 days ahead"},
		Stop:       StopOwnedProcess,
		Continuity: Continuity{SameSession: Supported, AttachExisting: Unsupported, ExplicitTransfer: Unsupported, SuccessorLink: NotEstablished, HostCoordination: Unsupported},
		Suite:      Conformance{Runs: true},
	},
	"acp": {
		Adapter:    "acp",
		Transport:  ProtocolSession,
		Start:      "the configured acp.command argv directly (no shell): initialize, then session/new or session/resume, then session/prompt in one owned exchange",
		Resume:     ResumeExactSession,
		Prompt:     PromptProtocol,
		Completion: Source{true, "the session/prompt reply's stopReason end_turn and the worker's exit code 0"},
		Waiting:    Source{true, "session/request_permission, cancelled and saved as a durable DeferredInteraction hold"},
		Errors:     Source{true, "stopReason refusal as refused; -32000 as auth; -32002 on session/resume as session lost (never falls back to session/new); -32003 on session/prompt as rate_limit only when initialize advertised quota; -32603 and every other error stay unknown"},
		Limits:     Source{true, "-32003 answering session/prompt when initialize advertised quota, with reset read only from a future RFC 3339 data.resetsAt at most 35 days ahead"},
		Stop:       StopOwnedProcess,
		Continuity: Continuity{SameSession: Supported, AttachExisting: Unsupported, ExplicitTransfer: Unsupported, SuccessorLink: NotEstablished, HostCoordination: Unsupported},
		Suite:      Conformance{Runs: true},
	},
	"bb": {
		Adapter:    "bb",
		Transport:  HostThread,
		Start:      "bb thread tell on the configured thread; a fallback opted in with new_thread gets one created thread at handoff",
		Resume:     ResumeHostThread,
		Prompt:     PromptStdin,
		Completion: Source{true, "thread show status and the thread log's turn events"},
		Waiting:    Source{true, "pending entries of thread interactions list, or interaction lifecycle events"},
		Errors:     Source{true, "provider/error events: errorInfo category, httpStatusCode and providerCode"},
		Limits:     Source{true, "provider/rateLimits/updated events: window and reset time"},
		Stop:       StopHostCommand,
		Itself:     Itself{ChildWork: true},
		Continuity: Continuity{SameSession: Supported, AttachExisting: Supported, ExplicitTransfer: Supported, SuccessorLink: Supported, HostCoordination: Supported},
		Suite:      Conformance{Runs: true},
	},
	"process": {
		Adapter:    "process",
		Transport:  StatusCommands,
		Start:      "the configured resume command; the prompt on its standard input",
		Resume:     ResumeByCommand,
		Prompt:     PromptStdin,
		Completion: Source{true, "the state field of the status command's JSON"},
		Waiting:    Source{true, "awaitingInput in the status command's JSON"},
		Errors:     Source{true, "errorClass in the status command's JSON"},
		Limits:     Source{From: "the status JSON carries no reset time"},
		Stop:       StopConfiguredCommand,
		Continuity: Continuity{SameSession: NotEstablished, AttachExisting: Supported, ExplicitTransfer: Unsupported, SuccessorLink: NotEstablished, HostCoordination: NotEstablished},
		Suite:      Conformance{Runs: true},
	},
	"sessionpipe": {
		Adapter:    "sessionpipe",
		Transport:  ObservedEvents,
		Start:      "never; an opt-in wake_only send goes through sessionpipe ask",
		Resume:     ResumeNone,
		Prompt:     PromptNone,
		Completion: Source{true, "tier-0 session and turn events in the file the person configured"},
		Waiting:    Source{true, "the tier-0 attention kind, without its words"},
		Errors:     Source{true, "only for a loop that opts in with sessionpipe.limits_file: the error class of a turn's end in a separate tier-1 file, through a fixed table per harness; tier 0 carries none"},
		Limits:     Source{true, "only for a loop that opts in with sessionpipe.limits_file: the session's usage windows in a separate tier-1 file; tier 0 carries none"},
		Stop:       StopNone,
		Continuity: Continuity{SameSession: Unsupported, AttachExisting: Supported, ExplicitTransfer: Unsupported, SuccessorLink: Unsupported, HostCoordination: NotEstablished},
		Suite:      Conformance{Runs: true, Why: "tier-0 observation, error classes from a fictional tier-1 limits file, and wake_only send-once with a fictional ask command, excluding stop"},
	},
	"custom": {
		Adapter:    "custom",
		Transport:  TurnPerProcess,
		Start:      "the definition's start command",
		Resume:     ResumeDeclared,
		Prompt:     PromptDeclared,
		Completion: Source{true, "the exit codes and JSON fields the definition declares"},
		Waiting:    Source{From: "only when the definition declares it"},
		Errors:     Source{From: "only the codes the definition maps; every other failure is unknown"},
		Limits:     Source{From: "only when the definition declares a reset field"},
		Stop:       StopDeclared,
		Continuity: Continuity{SameSession: NotEstablished, AttachExisting: Unsupported, ExplicitTransfer: Unsupported, SuccessorLink: NotEstablished, HostCoordination: Unsupported},
		Suite:      Conformance{Runs: true},
	},
}
