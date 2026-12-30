package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/session"
)

func TestStatusFirstLineFollowsAnObservedSessionFromCheckToCheck(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	dir := t.TempDir()
	t.Setenv(registryDirEnv, filepath.Join(dir, "registry"))
	t.Setenv(session.DirEnv, filepath.Join(dir, "sessions"))
	const id = "12345678-1234-4123-8123-123456789abc"
	cfg := filepath.Join(dir, "looptender.yaml")
	events := filepath.Join(dir, "events.jsonl")
	body := "version: 1\nloop:\n  name: example-observed\n  state_dir: state\n  adapter: sessionpipe\n  sessionpipe:\n    session: claude-code:" + id + "\n    events_file: events.jsonl\n"
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	command := func(args ...string) string {
		t.Helper()
		var out, errOut bytes.Buffer
		if code := run(context.Background(), append(args, "-c", cfg), &out, &errOut); code != exitOK {
			t.Fatalf("%s exit %d: %s %s", args[0], code, out.String(), errOut.String())
		}
		return out.String()
	}
	command("enable")
	start := time.Now().UTC().Add(-time.Minute)
	seq := 0
	event := func(typ string, data map[string]any) {
		t.Helper()
		seq++
		if data == nil {
			data = map[string]any{}
		}
		line, err := json.Marshal(map[string]any{
			"protocol": 1, "id": "01JD0000000000000000000000", "type": typ, "tier": 0,
			"time":    start.Add(time.Duration(seq) * time.Second).Format("2006-01-02T15:04:05.000Z"),
			"harness": map[string]any{"name": "claude-code", "version": "2.1.0"},
			"session": map[string]any{"id": id, "seq": seq, "machine": "example-machine"},
			"privacy": map[string]any{"rulesets": []string{}, "pii": false},
			"data":    data,
		})
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(events, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(append(line, '\n')); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	for _, step := range []struct {
		typ  string
		data map[string]any
		want string
	}{
		{"session.started", nil, "summary:   enabled; between turns; observed only"},
		{"turn.started", nil, "summary:   enabled; working; observed only"},
		{"attention.needed", map[string]any{"attention_id": "att-1", "kind": "permission"}, "summary:   enabled; waiting on a person; observed only"},
		{"turn.ended", map[string]any{"reason": "stop"}, "summary:   enabled; between turns; observed only"},
	} {
		event(step.typ, step.data)
		command("tick")
		first, _, _ := strings.Cut(command("status"), "\n")
		if !strings.HasPrefix(first, step.want) {
			t.Errorf("after %s and a check, status begins %q, want it to begin %q", step.typ, first, step.want)
		}
	}
}
