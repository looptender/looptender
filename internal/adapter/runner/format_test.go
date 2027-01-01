package runner

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func fieldKeys(t *testing.T, shapes []adapter.UnrecognizedShape) []string {
	t.Helper()
	var out []string
	for _, s := range shapes {
		if s.Kind != adapter.ShapeField {
			continue
		}
		if state.SanitizeShapeKey(s.Key) != s.Key {
			t.Errorf("%s would not be readable in the record", s.Key)
		}
		out = append(out, s.Key)
	}
	return out
}

const claudeDone = `{"type":"result","subtype":"success","is_error":false,"api_error_status":null,"session_id":"00000000-0000-4000-8000-000000000001","stop_reason":"end_turn","terminal_reason":"completed","total_cost_usd":0.1,"usage":{"input_tokens":1,"output_tokens":2,"cache_read_input_tokens":3},"modelUsage":{"example-model":{}}}`

func TestClaudeFormatChanges(t *testing.T) {
	change := func(old, now string) string {
		t.Helper()
		if !strings.Contains(claudeDone, old) {
			t.Fatalf("%s is not in the example", old)
		}
		return strings.Replace(claudeDone, old, now, 1)
	}
	failed := change(`"is_error":false`, `"is_error":true`)
	for name, c := range map[string]struct {
		out  string
		exit int
		want []string
	}{
		"as expected":                      {claudeDone, 0, nil},
		"an added field":                   {change(`"subtype"`, `"example_new":1,"subtype"`), 0, nil},
		"a new value":                      {change(`"end_turn"`, `"example_stop"`), 0, nil},
		"no session":                       {change(`"session_id"`, `"sessionId"`), 0, []string{"missing.session_id"}},
		"no usage":                         {change(`"usage"`, `"tokens"`), 0, []string{"missing.usage"}},
		"no count":                         {change(`"input_tokens"`, `"in"`), 0, []string{"missing.usage.input_tokens"}},
		"no cost":                          {change(`"total_cost_usd"`, `"cost"`), 0, []string{"missing.total_cost_usd"}},
		"no cost after an error":           {strings.Replace(failed, `"total_cost_usd"`, `"cost"`, 1), 1, nil},
		"an error flag of another type":    {change(`"is_error":false`, `"is_error":"no"`), 0, []string{"type.is_error:string"}},
		"a subtype of another type":        {change(`"subtype":"success"`, `"subtype":{"name":"success"}`), 0, []string{"type.subtype:object"}},
		"no result, though it ended well":  {`{"type":"assistant"}`, 0, []string{"missing.result"}},
		"no result after a failed program": {`{"type":"assistant"}`, 1, nil},
		"no output":                        {"\n", 0, nil},
	} {
		t.Run(name, func(t *testing.T) {
			r := claudeSpec.Read(Status{Stdout: []byte(`{"type":"system","subtype":"init"}` + "\n" + c.out + "\n"), Record: Record{}, ExitCode: c.exit})
			if name == "no output" {
				r = claudeSpec.Read(Status{Stdout: []byte(c.out)})
			}
			if got := fieldKeys(t, r.UnrecognizedShapes); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestCodexFormatChanges(t *testing.T) {
	const started = `{"type":"thread.started","thread_id":"00000000-0000-4000-8000-0000000000c1"}`
	const done = `{"type":"turn.completed","usage":{"input_tokens":1,"cached_input_tokens":0,"output_tokens":2}}`
	for name, c := range map[string]struct {
		lines []string
		exit  int
		want  []string
	}{
		"as expected":                  {[]string{started, done}, 0, nil},
		"no thread":                    {[]string{`{"type":"thread.started","id":"x"}`, done}, 0, []string{"missing.thread.started.thread_id"}},
		"a thread of another type":     {[]string{`{"type":"thread.started","thread_id":7}`, done}, 0, []string{"type.thread.started.thread_id:number"}},
		"no usage":                     {[]string{started, `{"type":"turn.completed"}`}, 0, []string{"missing.turn.completed.usage"}},
		"a count of another type":      {[]string{started, `{"type":"turn.completed","usage":{"input_tokens":"1","output_tokens":2}}`}, 0, []string{"type.usage.input_tokens:string"}},
		"a failure as expected":        {[]string{started, `{"type":"error","message":"example"}`, `{"type":"turn.failed","error":{"message":"example"}}`}, 1, nil},
		"a failure code as a number":   {[]string{started, `{"type":"turn.failed","error":{"code":12}}`}, 1, []string{"type.turn.failed.error.code:number"}},
		"a failure as a word":          {[]string{started, `{"type":"turn.failed","error":"example"}`}, 1, []string{"type.turn.failed.error:string"}},
		"no end, though it ended well": {[]string{started}, 0, []string{"missing.turn.completed"}},
		"no end after a stop":          {[]string{started}, 143, nil},
	} {
		t.Run(name, func(t *testing.T) {
			r := codexSpec.Read(Status{Stdout: []byte(strings.Join(c.lines, "\n") + "\n"), ExitCode: c.exit})
			if got := fieldKeys(t, r.UnrecognizedShapes); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestAChangedFormatChangesNoDecision(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"run.json": `{"pid":1,"stopKey":"k","startedAt":"2026-04-01T10:00:00Z","argv0":"absent"}`,
		"stdout":   strings.Replace(claudeDone, `"usage"`, `"tokens"`, 1),
		"exit":     "0\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h := NewClaude(config.Claude{CLI: "claude"}, dir)
	obs, err := h.Observe(context.Background())
	if err != nil || obs.State != decide.Idle || obs.ErrorClass != decide.ErrNone {
		t.Fatalf("%+v %v", obs, err)
	}
	if got := fieldKeys(t, h.UnrecognizedShapes()); !reflect.DeepEqual(got, []string{"missing.usage"}) {
		t.Fatalf("%q", got)
	}
}

func TestANewCodexEventCountsOnlyWithoutTheTurnsEnding(t *testing.T) {
	const news = `{"type":"example.new"}`
	for name, c := range map[string]struct {
		last string
		want int
	}{
		"with its ending":    {`{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":2}}`, 0},
		"without its ending": {`{"type":"turn.started"}`, 2},
	} {
		r := codexSpec.Read(Status{Stdout: []byte(news + "\n" + c.last + "\n")})
		if got := adapter.FormatShapes(r.UnrecognizedShapes); len(got) != c.want {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
