package turncheck

import (
	"strings"
	"testing"
	"time"
)

func TestClaudeCodeTurns(t *testing.T) {
	line := func(v map[string]any) string { return transcriptLine(t, v) }
	text := func(ts, s string) string {
		return line(map[string]any{"type": "assistant", "timestamp": ts, "message": map[string]any{"content": []any{map[string]any{"type": "text", "text": s}}}})
	}
	tool := func(ts, name string, input map[string]any) string {
		return line(map[string]any{"type": "assistant", "timestamp": ts, "message": map[string]any{"content": []any{map[string]any{"type": "tool_use", "name": name, "input": input}}}})
	}
	body := strings.Join([]string{
		line(map[string]any{"type": "user", "sessionId": "example-session", "cwd": "/example/repo", "timestamp": "2030-01-02T03:00:00Z", "message": map[string]any{"content": "why did you skip the example review"}}),
		text("2030-01-02T03:00:05Z", "Sorry."),
		tool("2030-01-02T03:00:06Z", "Write", map[string]any{"file_path": "/example/memory/review.md"}),
		tool("2030-01-02T03:00:07Z", "Bash", map[string]any{"command": "cat /example/memory/MEMORY.md"}),
		tool("2030-01-02T03:00:08Z", "Bash", map[string]any{"command": "echo x >> /example/memory/MEMORY.md"}),
		line(map[string]any{"type": "user", "timestamp": "2030-01-02T03:00:09Z", "message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "content": "ok"}}}}),
		text("2030-01-02T03:00:10Z", "Recorded."),
		`not json`,
		line(map[string]any{"type": "user", "isSidechain": true, "timestamp": "2030-01-02T03:30:00Z", "message": map[string]any{"content": "sidechain"}}),
		line(map[string]any{"type": "user", "timestamp": "2030-01-02T04:00:00Z", "message": map[string]any{"content": "thanks"}}),
		text("2030-01-02T04:00:03Z", "From now on I'll run the example linter."),
	}, "\n")
	turns, err := ClaudeCodeTurns(strings.NewReader(body))
	if err != nil || len(turns) != 2 {
		t.Fatalf("turns %d %v", len(turns), err)
	}
	first := turns[0]
	if first.SessionID != "example-session" || first.Cwd != "/example/repo" || first.Person != "why did you skip the example review" || first.Assistant != "Sorry.\n\nRecorded." {
		t.Fatalf("first %+v", first)
	}
	if want := time.Date(2030, 1, 2, 3, 0, 10, 0, time.UTC); !first.End.Equal(want) {
		t.Fatalf("end %v", first.End)
	}
	if len(first.Writes) != 1 || len(first.Commands) != 1 || !first.TouchedAny([]string{"/example/memory"}) || first.TouchedAny([]string{"/example/other"}) {
		t.Fatalf("writes %v commands %v", first.Writes, first.Commands)
	}
	if turns[1].TouchedAny([]string{"/example/memory"}) || turns[1].Person != "thanks" {
		t.Fatalf("second %+v", turns[1])
	}
}
