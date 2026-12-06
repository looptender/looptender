package conformance

import (
	"sort"
	"testing"

	"github.com/looptender/looptender/internal/adapter/capability"
	"github.com/looptender/looptender/internal/adapter/contract"
	"github.com/looptender/looptender/internal/adapter/runner"
)

// builtInSubjects are the registered adapters TestBuiltInAdaptersKeepTheContract
// runs against stand-ins. Antigravity runs in TestAntigravityRunnerKeepsTheContract.
var builtInSubjects = []string{"process", "claude", "codex", "cursor", "bb", "custom"}

// suiteRuns is every adapter the suite runs against a stand-in.
var suiteRuns = append([]string{"antigravity"}, builtInSubjects...)

// declaredBy is a subject's declarations, taken from its runner contract.
func declaredBy(t *testing.T, kind string) Declared {
	t.Helper()
	c, ok := contract.For(kind)
	if !ok {
		t.Fatalf("%s has no runner contract in internal/adapter/contract", kind)
	}
	d := c.Declared()
	return Declared{ExactResume: d.ExactResume, Stoppable: d.Stoppable, StructuredErrors: d.StructuredErrors, StructuredWaiting: d.StructuredWaiting}
}

func has(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func cell(t *testing.T, row, id string) capability.Cell {
	t.Helper()
	for _, b := range capability.Matrix {
		if b.ID == row {
			c, ok := b.Cells[id]
			if !ok {
				t.Fatalf("capability row %s has no cell for %s", row, id)
			}
			return c
		}
	}
	t.Fatalf("capability matrix has no row %s", row)
	return capability.Cell{}
}

// Every registered adapter has exactly one contract, and the contract names
// whether the conformance suite runs it.
func TestEveryAdapterHasARunnerContract(t *testing.T) {
	var registered []string
	for _, a := range capability.Adapters {
		if a.Registered {
			registered = append(registered, a.ID)
		}
	}
	sort.Strings(registered)
	got := contract.Adapters()
	if len(got) != len(registered) {
		t.Fatalf("contracts %v, registered adapters %v: add or remove a contract", got, registered)
	}
	for i := range got {
		if got[i] != registered[i] {
			t.Fatalf("contracts %v, registered adapters %v", got, registered)
		}
	}
	for _, id := range got {
		c, _ := contract.For(id)
		if c.Adapter != id {
			t.Errorf("contract under %s names adapter %q", id, c.Adapter)
		}
		if c.Suite.Runs != has(suiteRuns, id) {
			t.Errorf("%s: contract says the suite runs it: %v; the suite's subjects say %v", id, c.Suite.Runs, has(suiteRuns, id))
		}
		if !c.Suite.Runs && c.Suite.Why == "" {
			t.Errorf("%s: the suite does not run it and its contract does not say why", id)
		}
		if c.Start == "" || c.Completion.From == "" || c.Waiting.From == "" || c.Errors.From == "" || c.Limits.From == "" {
			t.Errorf("%s: every part of a contract says where it comes from", id)
		}
		// Self-supervision is vocabulary for K3; nothing acts on it yet.
		if c.Itself.Retries || c.Itself.FailsOver || c.Itself.Schedules {
			t.Errorf("%s: a registered agent may not declare self-supervision until something acts on it", id)
		}
		// A continued conversation is the same session or the same thread.
		same := c.Resume == contract.ResumeExactSession || c.Resume == contract.ResumeHostThread
		if same != (c.Continuity.SameSession == contract.Supported) {
			t.Errorf("%s: resume %s disagrees with same-session continuation %s", id, c.Resume, c.Continuity.SameSession)
		}
	}
}

// The two agents on runner.Spec declare what their specification declares.
func TestContractsMatchTheirRunnerSpec(t *testing.T) {
	for _, id := range []string{"claude", "codex"} {
		spec, ok := runner.SpecFor(id)
		if !ok {
			t.Fatalf("%s is not a registered specification", id)
		}
		c, _ := contract.For(id)
		caps, d := spec.Capabilities, c.Declared()
		if d.ExactResume != caps.ExactResume || d.Stoppable != caps.Stoppable || d.StructuredErrors != caps.StructuredErrors || d.StructuredWaiting != caps.StructuredWaiting {
			t.Errorf("%s: contract declares %+v, runner.Spec %+v", id, d, caps)
		}
		if c.Itself != (contract.Itself{Retries: caps.RetriesItself, FailsOver: caps.FailsOverItself, Schedules: caps.SchedulesItself, ChildWork: caps.ChildWork}) {
			t.Errorf("%s: contract says the agent itself does %+v; runner.Spec %+v", id, c.Itself, caps)
		}
		if string(c.Prompt) != string(spec.Prompt) {
			t.Errorf("%s: contract passes the prompt by %s, runner.Spec by %s", id, c.Prompt, spec.Prompt)
		}
		if c.Limits.Structured != (spec.Limits != nil) {
			t.Errorf("%s: contract structured limits %v; runner.Spec has a limit lookup: %v", id, c.Limits.Structured, spec.Limits != nil)
		}
		if c.Transport != contract.TurnPerProcess || c.Stop != contract.StopOwnedProcess {
			t.Errorf("%s: a runner.Spec agent runs one owned process per turn", id)
		}
	}
}

// Each contract agrees with the capability matrix, whose observation inputs
// are themselves tied to the adapters' code.
func TestContractsMatchTheCapabilityMatrix(t *testing.T) {
	inputs := map[string][]string{}
	adapters := map[string]capability.Adapter{}
	for _, a := range capability.Adapters {
		inputs[a.ID], adapters[a.ID] = a.Inputs, a
	}
	yes := func(c capability.Cell) bool { return c.Status == capability.Yes || c.Status == capability.Partial }
	for _, id := range contract.Adapters() {
		c, _ := contract.For(id)
		// An agent defined in configuration declares these itself.
		defined := c.Resume == contract.ResumeDeclared
		if !defined {
			if c.Waiting.Structured != has(inputs[id], "AwaitingInput") {
				t.Errorf("%s: structured waiting %v, but the adapter sets AwaitingInput: %v", id, c.Waiting.Structured, has(inputs[id], "AwaitingInput"))
			}
			if c.Limits.Structured != has(inputs[id], "ResetsAt") {
				t.Errorf("%s: structured limits %v, but the adapter sets ResetsAt: %v", id, c.Limits.Structured, has(inputs[id], "ResetsAt"))
			}
			if got := yes(cell(t, "error_classes", id)); c.Errors.Structured != got {
				t.Errorf("%s: structured errors %v, capability matrix %v", id, c.Errors.Structured, got)
			}
		}
		if got := cell(t, "session_resume", id).Status == capability.Yes; (c.Resume == contract.ResumeExactSession) != got {
			t.Errorf("%s: resume %s, capability matrix exact session resume yes: %v", id, c.Resume, got)
		}
		if got := yes(cell(t, "stop", id)); (c.Stop != contract.StopNone) != got {
			t.Errorf("%s: stop %s, capability matrix stop %v", id, c.Stop, got)
		}
		if c.Itself.ChildWork && cell(t, "child_awareness", id).Status != capability.Yes {
			t.Errorf("%s: declares child work, capability matrix child awareness is not yes", id)
		}
		if got := adapters[id].LaneStopper; (c.Continuity.HostCoordination == contract.Supported) != got {
			t.Errorf("%s: host coordination %s, lane stopper %v", id, c.Continuity.HostCoordination, got)
		}
	}
}

// A failing control: a contract that claims more than its adapter keeps is
// caught by the suite's declared-matches case, not taken on trust. BB keeps
// no session of its own (the configured thread is the conversation), so a
// claim of exact resume must fail.
func TestAnOverclaimingContractFailsDeclaredMatches(t *testing.T) {
	claimed := declaredBy(t, "bb")
	if claimed.ExactResume {
		t.Fatal("this control expects BB's contract not to declare exact resume")
	}
	claimed.ExactResume = true
	build := func() (Subject, error) {
		s := subject(t, "bb")
		s.Declared = claimed
		return s, nil
	}
	s, _ := build()
	verdict := map[string]Outcome{}
	for _, r := range Run(t.Context(), s, Options{Fresh: build}) {
		verdict[r.ID] = r.Outcome
	}
	if verdict["exact-resume"] != Fail || verdict["declared-matches"] != Fail {
		t.Fatalf("an overclaimed exact resume was not caught: exact-resume %s, declared-matches %s", verdict["exact-resume"], verdict["declared-matches"])
	}
}
