// Package contract is the runner contract (roadmap K1) as data: for each
// registered adapter, one declaration of how a turn starts and resumes, how
// the prompt is passed, where completion, waiting on a person, error classes
// and limit resets are read from, how a turn is stopped, what the agent does
// itself, and which continuity and transfer operations it supports.
//
// A declaration is a statement about code that already exists. It grants no
// authority and changes no behaviour: nothing in the supervisor reads it to
// decide. Tests in internal/adapter/conformance tie every declaration to the
// adapter it describes (runner.Spec, the capability matrix and the adapter
// conformance suite), so a declaration that drifts from the code fails.
//
// The package imports nothing from looptender, so a runner, a definition
// (K2) or a protocol transport (K4) can depend on it.
package contract

import "sort"

// Transport is how looptender reaches the agent.
type Transport string

const (
	// TurnPerProcess: one detached process per turn, owned by a looptender
	// wrapper (Claude Code, Codex, Cursor, agents defined in configuration).
	TurnPerProcess Transport = "turn-per-process"
	// ProtocolSession: one owned protocol exchange per turn over stdio
	// (Agent Client Protocol: Antigravity).
	ProtocolSession Transport = "protocol-session"
	// HostThread: a conversation a host application runs and exposes through
	// its own command-line interface (BB).
	HostThread Transport = "host-thread"
	// StatusCommands: three commands the person configured (generic process).
	StatusCommands Transport = "status-commands"
	// ObservedEvents: a structured event file another tool writes; read only
	// (Sessionpipe).
	ObservedEvents Transport = "observed-events"
)

// Resume is how a later turn continues the same conversation.
type Resume string

const (
	// ResumeExactSession: the identity the agent reported is saved in the
	// state directory and passed back; never "the most recent".
	ResumeExactSession Resume = "exact-session"
	// ResumeHostThread: the configured thread is the conversation; every send
	// goes to that thread ID and nothing is saved to continue it.
	ResumeHostThread Resume = "host-thread"
	// ResumeByCommand: the person's resume command owns session identity.
	ResumeByCommand Resume = "by-command"
	// ResumeDeclared: an agent defined in configuration declares it.
	ResumeDeclared Resume = "declared-by-definition"
	// ResumeNone: looptender never continues the conversation itself.
	ResumeNone Resume = "none"
)

// Prompt is how a send passes its prompt. It is never in argv or the
// environment (the conformance case send-once enforces it).
type Prompt string

const (
	PromptStdin Prompt = "stdin" // from a private file, on standard input
	PromptFile  Prompt = "file"  // the path of a private 0600 file
	// PromptProtocol: inside a protocol request written to the owned
	// process's standard input (ACP session/prompt).
	PromptProtocol Prompt = "protocol"
	// PromptDeclared: standard input or a private file, as an agent defined
	// in configuration declares.
	PromptDeclared Prompt = "declared-by-definition"
	// PromptNone: the adapter never sends a prompt of its own.
	PromptNone Prompt = "none"
)

// Stop is how a running turn is stopped.
type Stop string

const (
	// StopOwnedProcess: only a process looptender started and still owns,
	// through its live wrapper; a saved PID never authorizes a signal.
	StopOwnedProcess Stop = "owned-process"
	// StopHostCommand: the host's own stop for the configured thread.
	StopHostCommand Stop = "host-command"
	// StopConfiguredCommand: the person's stop command, when configured.
	StopConfiguredCommand Stop = "configured-command"
	// StopDeclared: the owned process, only when an agent defined in
	// configuration declares that it can be stopped.
	StopDeclared Stop = "declared-by-definition"
	// StopNone: looptender cannot stop it.
	StopNone Stop = "none"
)

// Source says where one kind of evidence is read from. Structured false means
// "not established", not "known absent": nothing may rely on it, and the
// evidence it would give is unknown.
type Source struct {
	Structured bool
	// From names the structured fields or events, or says why there are none.
	From string
}

// Itself is what the agent does on its own. Retries, FailsOver and Schedules
// describe a self-supervising agent (K3); no registered agent declares them.
type Itself struct {
	Retries   bool
	FailsOver bool
	Schedules bool
	ChildWork bool
}

// Support is a continuity operation's status for one adapter.
type Support string

const (
	Supported      Support = "supported"
	Unsupported    Support = "unsupported"     // explicitly not available
	NotEstablished Support = "not-established" // no evidence either way
)

// Continuity declares the continuity and transfer operations separately, as
// the roadmap's K1 asks. A Supported operation is still bound by the loop's
// controls, holds, budgets and ownership; it grants nothing.
type Continuity struct {
	// SameSession: a later turn continues the same conversation.
	SameSession Support
	// AttachExisting: supervise a conversation looptender did not start.
	AttachExisting Support
	// ExplicitTransfer: supervision of the target's conversation can be moved
	// by an explicit transfer with one owner at a time (`transfer`, BB only).
	ExplicitTransfer Support
	// SuccessorLink: a structured link from a conversation to the one that
	// carries its work on (a handoff into a new conversation).
	SuccessorLink Support
	// HostCoordination: the host reports the conversation's own lanes in a
	// structured form (count, state, retry, stop).
	HostCoordination Support
}

// Conformance says whether the adapter conformance suite runs this adapter
// against a stand-in, and if not, why.
type Conformance struct {
	Runs bool
	Why  string
}

// Contract is one adapter's runner contract.
type Contract struct {
	Adapter   string
	Transport Transport
	// Start is how a fresh turn or conversation begins.
	Start  string
	Resume Resume
	Prompt Prompt
	// Completion is where a finished, healthy turn is read from.
	Completion Source
	// Waiting is where waiting on a person is read from.
	Waiting Source
	// Errors is where an error class is read from. Prose and standard error
	// never classify.
	Errors Source
	// Limits is where a usage limit's reset time or window is read from. The
	// rate_limit class itself is an error class (Errors).
	Limits     Source
	Stop       Stop
	Itself     Itself
	Continuity Continuity
	Suite      Conformance
}

// Declared is what the conformance suite checks a subject against.
type Declared struct {
	ExactResume, Stoppable, StructuredErrors, StructuredWaiting bool
}

// Declared derives the conformance declarations from the contract.
func (c Contract) Declared() Declared {
	return Declared{
		ExactResume:       c.Resume == ResumeExactSession,
		Stoppable:         c.Stop != StopNone && c.Stop != StopDeclared,
		StructuredErrors:  c.Errors.Structured,
		StructuredWaiting: c.Waiting.Structured,
	}
}

// For returns the contract of a registered adapter.
func For(adapter string) (Contract, bool) {
	c, ok := contracts[adapter]
	return c, ok
}

// Adapters lists every adapter with a contract, sorted.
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
		Limits:     Source{From: "no structured reset time; a limit is only an error class"},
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
		Start:      "agent -p --output-format stream-json; prompt on private stdin",
		Resume:     ResumeExactSession,
		Prompt:     PromptStdin,
		Completion: Source{true, "the stream-json initialization and terminal result success pair, and exit code 0"},
		Waiting:    notEstablished,
		Errors:     Source{From: "the CLI reports no structured failure classes; every failure is unknown"},
		Limits:     Source{From: "a usage limit is reported on standard error only"},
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
		Errors:     Source{From: "no structured failure classes are mapped; every failure is unknown"},
		Limits:     Source{From: "quota is read by accounts usage, not by a turn"},
		Stop:       StopOwnedProcess,
		Continuity: Continuity{SameSession: Supported, AttachExisting: Unsupported, ExplicitTransfer: Unsupported, SuccessorLink: NotEstablished, HostCoordination: Unsupported},
		// The stand-in cannot stage a permission request yet, so the waiting
		// declaration is reported as unchecked by declared-matches.
		Suite: Conformance{Runs: true},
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
		Errors:     Source{From: "error classes appear only above tier 0, which is refused"},
		Limits:     Source{From: "usage limits appear only above tier 0"},
		Stop:       StopNone,
		Continuity: Continuity{SameSession: Unsupported, AttachExisting: Supported, ExplicitTransfer: Unsupported, SuccessorLink: Unsupported, HostCoordination: NotEstablished},
		Suite:      Conformance{Why: "an observed target is never sent to or stopped; its reader has its own fixtures in internal/adapter/sessionpipe"},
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
		Suite:      Conformance{Why: "each definition is its own agent; definitions run the built-in fixture journeys in internal/adapter/runner (K2)"},
	},
}
