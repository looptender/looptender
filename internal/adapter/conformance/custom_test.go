package conformance

import (
	"fmt"
	"os"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

// customDefinitionYAML is an agent defined in configuration, written only
// from the fictional agent's documented interface in standin_custom_test.go.
// Paths are single-quoted so a Windows path needs no escaping.
const customDefinitionYAML = `version: 1
loop:
  name: example-loop
  state_dir: state
  prompt: Continue the loop.
  adapter: custom
  custom:
    name: example-agent
    workdir: '%[2]s'
    definition:
      start: ['%[1]s', run, --json]
      resume: ['%[1]s', run, --json, --session, '{session}']
      prompt: stdin
      output:
        format: jsonl
        select: {field: type, equals: result}
      session: {field: session}
      finished: {exit_codes: [0], field: status, equals: [ok]}
      waiting: {exit_codes: [2], field: status, equals: [needs_input]}
      errors:
        field: error.code
        classes: {quota_exceeded: rate_limit, unauthorized: auth, overloaded: overloaded}
      limits:
        argv: ['%[1]s', limits, --json]
        blocked: {field: blocked, equals: ["true"]}
      capabilities: {exact_resume: true, can_be_stopped: true, structured_errors: true, structured_waiting: true}
`

// editCustom, when set by a control, changes the definition after parsing.
var editCustom func(*config.Custom)

// customAgent loads the definition through the configuration parser, as a
// loop would, with this test binary as the agent's executable.
func customAgent(t *testing.T, workdir string, env map[string]string) config.Agent {
	t.Helper()
	cfg, err := config.Parse([]byte(fmt.Sprintf(customDefinitionYAML, os.Args[0], workdir)))
	if err != nil {
		t.Fatalf("custom definition: %v", err)
	}
	// The stand-in's part is chosen through the environment, as a person's
	// own agent would read its settings.
	cfg.Loop.Custom.Env = map[string]string{}
	for k, v := range env {
		cfg.Loop.Custom.Env[k] = v
	}
	cfg.Loop.Custom.Env[envPart] = "example-agent"
	if editCustom != nil {
		editCustom(cfg.Loop.Custom)
	}
	return cfg.Loop.Agent
}

// declaredByDefinition is what a definition declares about its agent. The
// contract for custom declares only that the definition says.
func declaredByDefinition(c config.Custom) Declared {
	caps := c.Definition.Capabilities
	return Declared{ExactResume: caps.ExactResume, Stoppable: caps.CanBeStopped, StructuredErrors: caps.StructuredErrors, StructuredWaiting: caps.StructuredWaiting}
}

// Failing controls: a definition that declares a capability but misstates
// the agent's documented interface for it is caught by the suite, not taken
// on trust. The unedited definition passes the same cases (see
// TestBuiltInAdaptersKeepTheContract).
func TestAMisstatedDefinitionFailsTheSuite(t *testing.T) {
	for _, c := range []struct {
		name, fails string
		edit        func(*config.Custom)
	}{
		{"limit code not mapped", "structured-errors-only", func(c *config.Custom) { delete(c.Definition.Errors.Classes, "quota_exceeded") }},
		{"wrong waiting exit code", "waiting-on-person", func(c *config.Custom) { c.Definition.Waiting.ExitCodes = []int{3} }},
	} {
		t.Run(c.name, func(t *testing.T) {
			editCustom = c.edit
			t.Cleanup(func() { editCustom = nil })
			build := func() (Subject, error) { return subject(t, "custom"), nil }
			s, _ := build()
			verdict := map[string]Outcome{}
			for _, r := range Run(t.Context(), s, Options{Fresh: build}) {
				verdict[r.ID] = r.Outcome
			}
			if verdict[c.fails] != Fail || verdict["declared-matches"] != Fail {
				t.Fatalf("not caught: %s %s, declared-matches %s", c.fails, verdict[c.fails], verdict["declared-matches"])
			}
		})
	}
}
