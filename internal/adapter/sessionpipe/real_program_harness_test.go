package sessionpipe

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/testsessionpipe"
)

const harnessFixtures = "conformance/harness/"

type harnessStep struct {
	fixture   string
	event     string
	payload   map[string]any
	eventType string
	count     int
	want      decide.Observation
}

func observed(state decide.State) decide.Observation {
	return decide.Observation{State: state, ErrorClass: decide.ErrNone}
}

func with(base map[string]any, extra map[string]any) map[string]any {
	out := maps.Clone(base)
	maps.Copy(out, extra)
	return out
}

var (
	idle    = observed(decide.Idle)
	working = observed(decide.Active)
	waiting = decide.Observation{State: decide.Active, AwaitingInput: true, ErrorClass: decide.ErrNone}
	gone    = decide.Observation{State: decide.Idle, Gone: true, ErrorClass: decide.ErrNone}
	failed  = decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}
)

const fictionalAnswer = "Fictional answer."

func codexSteps(l *testsessionpipe.Lab) []harnessStep {
	const turn = "0bbbbbbb-2222-7333-8444-555555555555"
	ends := map[string]any{
		"session_id":      l.ID,
		"transcript_path": filepath.Join(l.Home, ".codex", "sessions", "2026", "01", "01", "rollout-2026-01-01T12-00-00-"+l.ID+".jsonl"),
		"cwd":             l.Work,
	}
	base := with(ends, map[string]any{"model": "example-model", "permission_mode": "default"})
	return []harnessStep{
		{"codex/session-start.json", "SessionStart", with(base, map[string]any{"hook_event_name": "SessionStart", "source": "startup"}), "session.started", 1, idle},
		{"codex/user-prompt-submit.json", "UserPromptSubmit", with(base, map[string]any{"hook_event_name": "UserPromptSubmit", "turn_id": turn, "prompt": testsessionpipe.Prompt}), "turn.started", 1, working},
		{"codex/permission-request.json", "PermissionRequest", with(base, map[string]any{"hook_event_name": "PermissionRequest", "turn_id": turn, "tool_name": "Bash",
			"tool_input": map[string]any{"command": "touch fictional-file", "description": "Fictional permission request"}}), "attention.needed", 1, waiting},
		{"codex/stop.json", "Stop", with(base, map[string]any{"hook_event_name": "Stop", "turn_id": turn, "stop_hook_active": false, "last_assistant_message": fictionalAnswer}), "turn.ended", 1, idle},
		{"codex/session-end.json", "SessionEnd", with(ends, map[string]any{"hook_event_name": "SessionEnd", "reason": "other"}), "session.ended", 1, gone},
	}
}

func geminiSteps(l *testsessionpipe.Lab) []harnessStep {
	base := map[string]any{
		"session_id":      l.ID,
		"transcript_path": filepath.Join(l.Home, ".gemini", "tmp", "0123456789abcdef", "chats", "session-2026-01-01T12-00-00-"+l.ID[:8]+".jsonl"),
		"cwd":             l.Work,
		"timestamp":       "2026-01-01T12:00:00.000Z",
	}
	prompt := with(base, map[string]any{"hook_event_name": "BeforeAgent", "prompt": testsessionpipe.Prompt})
	answer := with(base, map[string]any{"hook_event_name": "AfterAgent", "prompt": testsessionpipe.Prompt, "prompt_response": fictionalAnswer})
	return []harnessStep{
		{"gemini-cli/session-start.json", "SessionStart", with(base, map[string]any{"hook_event_name": "SessionStart", "source": "startup"}), "session.started", 1, idle},
		{"gemini-cli/before-agent.json", "BeforeAgent", prompt, "turn.started", 1, working},
		{"gemini-cli/notification.json", "Notification", with(base, map[string]any{"hook_event_name": "Notification", "notification_type": "ToolPermission",
			"message": "Fictional permission request", "details": map[string]any{"tool": "run_shell_command"}}), "attention.needed", 1, waiting},
		{"gemini-cli/after-agent.json", "AfterAgent", answer, "turn.ended", 1, idle},
		{"gemini-cli/before-agent.json", "BeforeAgent", prompt, "turn.started", 2, working},
		{"gemini-cli/notification-2.json", "Notification", with(base, map[string]any{"hook_event_name": "Notification", "notification_type": "ToolConfirmation",
			"message": "Fictional question"}), "attention.needed", 2, waiting},
		{"gemini-cli/after-agent.json", "AfterAgent", answer, "turn.ended", 2, idle},
		{"gemini-cli/session-end.json", "SessionEnd", with(base, map[string]any{"hook_event_name": "SessionEnd", "reason": "exit"}), "session.ended", 1, gone},
	}
}

func antigravitySteps(l *testsessionpipe.Lab) []harnessStep {
	brain := filepath.Join(l.Home, ".gemini", "antigravity", "brain", l.ID)
	base := map[string]any{
		"conversationId":        l.ID,
		"workspacePaths":        []string{"file://" + filepath.ToSlash(l.Work)},
		"transcriptPath":        filepath.Join(brain, ".system_generated", "logs", "transcript.jsonl"),
		"artifactDirectoryPath": brain,
		"modelName":             "example-model",
	}
	return []harnessStep{
		{"antigravity/pre-invocation.json", "PreInvocation", with(base, map[string]any{"invocationNum": 0, "initialNumSteps": 0, "executionNum": 0}), "turn.started", 1, working},
		{"antigravity/stop.json", "Stop", with(base, map[string]any{"executionNum": 0, "terminationReason": "COMPLETED", "fullyIdle": true}), "turn.ended", 1, idle},
		{"antigravity/pre-invocation.json", "PreInvocation", with(base, map[string]any{"invocationNum": 0, "initialNumSteps": 2, "executionNum": 1}), "turn.started", 2, working},
		{"antigravity/stop-error.json", "Stop", with(base, map[string]any{"executionNum": 1, "terminationReason": "ERROR", "fullyIdle": true, "error": "Fictional model request failure"}), "turn.ended", 2, failed},
	}
}

func devinSteps(l *testsessionpipe.Lab) []harnessStep {
	const prompt = "3bbbbbbb-2222-4333-8444-555555555555"
	l.HookEnv("DEVIN_PROJECT_DIR", l.Work)
	base := map[string]any{"session_id": l.ID}
	return []harnessStep{
		{"devin/session-start.json", "SessionStart", with(base, map[string]any{"hook_event_name": "SessionStart", "source": "startup"}), "session.started", 1, idle},
		{"devin/user-prompt-submit.json", "UserPromptSubmit", with(base, map[string]any{"hook_event_name": "UserPromptSubmit", "prompt": testsessionpipe.Prompt, "prompt_id": prompt}), "turn.started", 1, working},
		{"devin/permission-request.json", "PermissionRequest", with(base, map[string]any{"hook_event_name": "PermissionRequest", "prompt_id": prompt, "tool_name": "exec",
			"tool_input": map[string]any{"command": "touch fictional-file"}, "tool_use_id": "call_fictional#0001"}), "attention.needed", 1, waiting},
		{"devin/stop.json", "Stop", with(base, map[string]any{"hook_event_name": "Stop", "last_assistant_message": fictionalAnswer, "prompt_id": prompt, "stop_hook_active": false}), "turn.ended", 1, idle},
		{"devin/session-end.json", "SessionEnd", with(base, map[string]any{"hook_event_name": "SessionEnd", "prompt_id": prompt, "reason": "other"}), "session.ended", 1, gone},
	}
}

func grokBuildSteps(l *testsessionpipe.Lab) []harnessStep {
	const prompt = "4bbbbbbb-2222-4333-8444-555555555555"
	transcript := filepath.Join(l.Home, ".grok", "sessions", "example", l.ID, "updates.jsonl")
	event := func(camel, snake string, extra map[string]any) map[string]any {
		return with(map[string]any{
			"hookEventName": camel, "hook_event_name": snake, "sessionId": l.ID, "session_id": l.ID,
			"cwd": l.Work, "workspaceRoot": l.Work, "timestamp": "2026-01-01T12:00:00.000000+00:00",
			"transcriptPath": transcript, "transcript_path": transcript, "permissionMode": "default", "permission_mode": "default",
		}, extra)
	}
	submit := event("user_prompt_submit", "UserPromptSubmit", map[string]any{"promptId": prompt, "prompt": testsessionpipe.Prompt})
	return []harnessStep{
		{"grok-build/session-start.json", "SessionStart", event("session_start", "SessionStart", map[string]any{"source": "new"}), "session.started", 1, idle},
		{"grok-build/user-prompt-submit.json", "UserPromptSubmit", submit, "turn.started", 1, working},
		{"grok-build/notification-permission.json", "Notification", event("notification", "Notification", map[string]any{"notificationType": "permission_prompt", "notification_type": "permission_prompt",
			"message": "Fictional permission request", "level": "info"}), "attention.needed", 1, waiting},
		{"grok-build/stop-cancelled-permission.json", "StopCancelled", event("stop_cancelled", "StopCancelled", map[string]any{"promptId": prompt, "reason": "permission_cancelled", "cancelledBy": "user",
			"lastAssistantMessage": fictionalAnswer, "last_assistant_message": fictionalAnswer}), "turn.ended", 1, idle},
		{"grok-build/user-prompt-submit.json", "UserPromptSubmit", submit, "turn.started", 2, working},
		{"grok-build/stop.json", "Stop", event("stop", "Stop", map[string]any{"promptId": prompt, "reason": "end_turn", "stopHookActive": false, "stop_hook_active": false,
			"lastAssistantMessage": fictionalAnswer, "last_assistant_message": fictionalAnswer, "backgroundTasks": []any{}, "sessionCrons": []any{}}), "turn.ended", 2, idle},
		{"grok-build/session-end.json", "SessionEnd", event("session_end", "SessionEnd", map[string]any{"reason": "shutdown"}), "session.ended", 1, gone},
	}
}

func autopilotSteps(l *testsessionpipe.Lab) []harnessStep {
	own := strings.Replace(l.ID, ".", "_", 1)
	event := func(name string, extra map[string]any) map[string]any {
		return with(map[string]any{
			"event": name, "hook_event_name": name, "session_id": own, "cwd": l.Work, "client": "autopilot", "beacon.harness.name": "autopilot",
			"autopilot_version": "0.0.0", "hook_payload_version": 1, "transcript_format": "claude-jsonl",
			"transcript_path": filepath.Join(l.Home, ".local", "share", "autopilot", "sessions", own+".jsonl"),
		}, extra)
	}
	submit := event("UserPromptSubmit", map[string]any{"prompt": testsessionpipe.Prompt, "tier": "medium"})
	return []harnessStep{
		{"autopilot/session-start.json", "SessionStart", event("SessionStart", map[string]any{"source": "startup", "model": "example/model", "provider": "custom"}), "session.started", 1, idle},
		{"autopilot/user-prompt-submit.json", "UserPromptSubmit", submit, "turn.started", 1, working},
		{"autopilot/permission-request-bash.json", "PermissionRequest", event("PermissionRequest", map[string]any{"tool": "bash", "tool_call_id": "call_fictional_1", "args": map[string]any{"command": "ls"},
			"tier": "medium", "mode": "edit", "tool_name": "Bash", "autopilot_tool_name": "bash", "tool_input": map[string]any{"command": "ls"}, "tool_use_id": "call_fictional_1", "permission_mode": "default"}), "attention.needed", 1, waiting},
		{"autopilot/stop.json", "Stop", event("Stop", map[string]any{"last_assistant_message": fictionalAnswer}), "turn.ended", 1, idle},
		{"autopilot/user-prompt-submit.json", "UserPromptSubmit", submit, "turn.started", 2, working},
		{"autopilot/stop-failure-error.json", "StopFailure", event("StopFailure", map[string]any{"error": "model_error", "is_interrupt": false}), "turn.ended", 2, failed},
		{"autopilot/session-end.json", "SessionEnd", event("SessionEnd", map[string]any{"reason": "exit"}), "session.ended", 1, gone},
	}
}

func cursorSteps(l *testsessionpipe.Lab) []harnessStep {
	event := func(name string, extra map[string]any) map[string]any {
		return with(map[string]any{
			"conversation_id": l.ID, "session_id": l.ID, "generation_id": "gen-fictional-001", "model": "example-model", "model_id": "example-model",
			"model_params": []any{}, "hook_event_name": name, "cursor_version": "0000.00.00-example", "workspace_roots": []string{l.Work}, "user_email": nil,
			"transcript_path": filepath.Join(l.Home, ".cursor", "projects", "example", "agent-transcripts", l.ID, l.ID+".jsonl"),
		}, extra)
	}
	submit := event("beforeSubmitPrompt", map[string]any{"prompt": testsessionpipe.Prompt, "attachments": []any{}})
	stop := func(status string) map[string]any {
		return event("stop", map[string]any{"status": status, "loop_count": 0})
	}
	return []harnessStep{
		{"cursor/session-start.json", "sessionStart", event("sessionStart", map[string]any{"is_background_agent": false, "composer_mode": "agent"}), "session.started", 1, idle},
		{"cursor/before-submit-prompt.json", "beforeSubmitPrompt", submit, "turn.started", 1, working},
		{"cursor/stop.json", "stop", stop("completed"), "turn.ended", 1, idle},
		{"cursor/before-submit-prompt.json", "beforeSubmitPrompt", submit, "turn.started", 2, working},
		{"cursor/stop-aborted.json", "stop", stop("aborted"), "turn.ended", 2, idle},
		{"cursor/before-submit-prompt.json", "beforeSubmitPrompt", submit, "turn.started", 3, working},
		{"cursor/stop-error.json", "stop", stop("error"), "turn.ended", 3, failed},
		{"cursor/session-end.json", "sessionEnd", event("sessionEnd", map[string]any{"reason": "completed", "duration_ms": 1000, "is_background_agent": false, "final_status": "completed"}), "session.ended", 1, gone},
	}
}

func copilotSteps(l *testsessionpipe.Lab) []harnessStep {
	base := map[string]any{"sessionId": l.ID, "timestamp": 1767268800000, "cwd": l.Work}
	submit := with(base, map[string]any{"prompt": testsessionpipe.Prompt})
	return []harnessStep{
		{"copilot-cli/session-start.json", "sessionStart", with(base, map[string]any{"source": "new"}), "session.started", 1, idle},
		{"copilot-cli/user-prompt-submitted.json", "userPromptSubmitted", submit, "turn.started", 1, working},
		{"copilot-cli/permission-request.json", "permissionRequest", with(base, map[string]any{"toolName": "bash", "toolArgs": map[string]any{"command": "touch fictional-file"}}), "attention.needed", 1, waiting},
		{"copilot-cli/agent-stop.json", "agentStop", with(base, map[string]any{"stopReason": "end_turn", "stop_hook_active": false,
			"transcriptPath": filepath.Join(l.Home, ".copilot", "session-state", l.ID, "events.jsonl")}), "turn.ended", 1, idle},
		{"copilot-cli/user-prompt-submitted.json", "userPromptSubmitted", submit, "turn.started", 2, working},
		{"copilot-cli/error-occurred-fatal.json", "errorOccurred", with(base, map[string]any{"error": map[string]any{"name": "ExampleError", "message": "Fictional failure"},
			"errorContext": "model_call", "recoverable": false}), "turn.ended", 2, failed},
		{"copilot-cli/session-end.json", "sessionEnd", with(base, map[string]any{"reason": "complete"}), "session.ended", 1, gone},
	}
}

func opencodeSteps(l *testsessionpipe.Lab) []harnessStep {
	event := func(id, name string, data map[string]any) map[string]any {
		return map[string]any{"id": id, "type": name, "created": 1767268800000, "directory": l.Work, "data": with(map[string]any{"sessionID": l.ID}, data)}
	}
	prompt := map[string]any{"sessionID": l.ID, "messageID": "msg-fictional-1", "prompt": testsessionpipe.Prompt, "directory": l.Work}
	return []harnessStep{
		{"opencode/session-created.json", "session.created", event("evt_01", "session.created", map[string]any{"projectID": "prj_fictional", "location": map[string]any{"directory": l.Work},
			"slug": "fictional", "title": "Fictional title", "model": map[string]any{"providerID": "example", "id": "example-model"}, "version": "0.0.0"}), "session.started", 1, idle},
		{"opencode/session-prompt.json", "session.prompt", prompt, "turn.started", 1, working},
		{"opencode/permission-asked.json", "permission.asked", event("evt_03", "permission.asked", map[string]any{"id": "per_fictional_1", "action": "bash",
			"resources": []string{"touch fictional-file"}, "message": "Fictional permission request"}), "attention.needed", 1, waiting},
		{"opencode/permission-replied.json", "permission.replied", event("evt_04", "permission.replied", map[string]any{"requestID": "per_fictional_1", "reply": "once"}), "attention.cleared", 1, working},
		{"opencode/session-execution-succeeded.json", "session.execution.succeeded", event("evt_05", "session.execution.succeeded", nil), "turn.ended", 1, idle},
		{"opencode/session-prompt.json", "session.prompt", prompt, "turn.started", 2, working},
		{"opencode/session-execution-interrupted.json", "session.execution.interrupted", event("evt_06", "session.execution.interrupted", map[string]any{"reason": "user"}), "turn.ended", 2, idle},
		{"opencode/session-prompt.json", "session.prompt", prompt, "turn.started", 3, working},
		{"opencode/session-execution-failed.json", "session.execution.failed", event("evt_07", "session.execution.failed", map[string]any{"error": map[string]any{"type": "example.failure", "message": "Fictional failure"}}), "turn.ended", 3, failed},
		{"opencode/session-deleted.json", "session.deleted", event("evt_09", "session.deleted", nil), "session.ended", 1, gone},
	}
}

func TestRealProgramReadsEachHarnessItsFixturesCover(t *testing.T) {
	harnesses := []struct {
		name  string
		id    string
		steps func(*testsessionpipe.Lab) []harnessStep
	}{
		{"codex", "0aaaaaaa-1111-7222-8333-444444444444", codexSteps},
		{"gemini-cli", "1aaaaaaa-1111-4222-8333-444444444444", geminiSteps},
		{"antigravity", "2aaaaaaa-1111-4222-8333-444444444444", antigravitySteps},
		{"devin", "fictional-example", devinSteps},
		{"grok-build", "4aaaaaaa-1111-7222-8333-444444444444", grokBuildSteps},
		{"autopilot", "2026-01-01T12-00-00-000Z.fictional-example-task", autopilotSteps},
		{"cursor", "6aaaaaaa-1111-4222-8333-444444444444", cursorSteps},
		{"copilot-cli", "7aaaaaaa-1111-4222-8333-444444444444", copilotSteps},
		{"opencode", "ses-0FICTIONAL0001", opencodeSteps},
	}
	for _, harness := range harnesses {
		t.Run(harness.name, func(t *testing.T) {
			lab := testsessionpipe.StartFor(t, harness.name, harness.id)
			dir := t.TempDir()
			a := New(config.Sessionpipe{Session: lab.Session, EventsFile: lab.EventsFile}, dir)
			for i, step := range harness.steps(lab) {
				lab.Send(step.event, step.payload)
				lab.WaitFor(step.eventType, step.count)
				got, err := a.Observe(t.Context())
				if err != nil {
					t.Fatalf("step %d, shaped as %s%s: sessionpipe %s: %v", i+1, harnessFixtures, step.fixture, lab.Version, err)
				}
				if got.State != step.want.State || got.AwaitingInput != step.want.AwaitingInput || got.Gone != step.want.Gone || got.ErrorClass != step.want.ErrorClass {
					t.Fatalf("step %d, shaped as %s%s: sessionpipe %s read as state %q awaiting %v gone %v class %q, want state %q awaiting %v gone %v class %q; the file holds %q",
						i+1, harnessFixtures, step.fixture, lab.Version, got.State, got.AwaitingInput, got.Gone, got.ErrorClass,
						step.want.State, step.want.AwaitingInput, step.want.Gone, step.want.ErrorClass, lab.Types())
				}
			}
			record, err := os.ReadFile(filepath.Join(dir, ReadStateFile))
			if err != nil {
				t.Fatal(err)
			}
			for _, private := range []string{testsessionpipe.Folder, "Fictional", "example-model", "example-machine"} {
				if strings.Contains(string(record), private) {
					t.Errorf("the reader's record keeps %q from sessionpipe %s's file", private, lab.Version)
				}
			}
		})
	}
}
