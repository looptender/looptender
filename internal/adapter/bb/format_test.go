package bb

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func formatKeys(t *testing.T, a *Adapter) []string {
	t.Helper()
	var out []string
	for _, s := range a.UnrecognizedShapes() {
		if s.Source != "bb_status" || s.Kind != "field" || state.SanitizeShapeKey(s.Key) != s.Key {
			t.Errorf("%+v", s)
		}
		out = append(out, s.Key)
	}
	return out
}

func TestBBFormatChanges(t *testing.T) {
	const idle = `{"thread":{"status":"idle"}}`
	failed := providerError("rate-limit", 429, "rate_limit_event", false)
	limits := `{"type":"provider/rateLimits/updated","data":{"providerThreadId":"p1","rateLimits":{"status":"allowed","windows":[]}}}`
	done := `{"type":"turn/completed","data":{"providerThreadId":"p1","status":"completed"}}`
	for name, c := range map[string]struct {
		show string
		logs []string
		want []string
	}{
		"as expected":                    {`{"thread":{"status":"error","providerId":"codex","queuedMessageCount":0}}`, []string{failed, limits, done}, nil},
		"an error with nulls":            {idle, []string{providerError("network", nil, "x", nil)}, nil},
		"an error with no details":       {idle, []string{`{"type":"provider/error","data":{"message":"example"}}`}, nil},
		"added fields and a new event":   {`{"thread":{"status":"idle","exampleNew":1}}`, []string{`{"type":"example/new","data":{"a":1}}`}, nil},
		"no status":                      {`{"thread":{"state":"idle"}}`, nil, []string{"missing.thread.status"}},
		"a status of another type":       {`{"thread":{"status":{"name":"idle"}}}`, nil, []string{"type.thread.status:object"}},
		"no thread":                      {`{"conversation":{"status":"idle"}}`, nil, []string{"missing.thread"}},
		"an error with no category":      {idle, []string{strings.Replace(failed, `"category"`, `"kind"`, 1)}, []string{"missing.errorInfo.category"}},
		"an HTTP status as text":         {idle, []string{strings.Replace(failed, `429`, `"429"`, 1)}, []string{"type.errorInfo.httpStatusCode:string"}},
		"a retry flag of another type":   {idle, []string{strings.Replace(failed, `"willRetry":false`, `"willRetry":"no"`, 1)}, []string{"type.provider/error.willRetry:string"}},
		"a turn that ends without a say": {idle, []string{strings.Replace(done, `"status"`, `"outcome"`, 1)}, []string{"missing.turn/completed.status"}},
		"limits renamed":                 {idle, []string{strings.Replace(limits, `"rateLimits"`, `"limits"`, 1)}, []string{"missing.rateLimits"}},
		"limits with no status":          {idle, []string{strings.Replace(limits, `"status"`, `"state"`, 1)}, []string{"missing.rateLimits.status"}},
		"an event with no type":          {idle, []string{`{"kind":"turn/started","data":{}}`}, []string{"missing.event.type"}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			first, _ := newFake(idle, "["+turnStarted+"]", false)
			first.WithStateDir(dir)
			if _, err := first.Observe(context.Background()); err != nil {
				t.Fatal(err)
			}
			a, _ := newFake(c.show, "["+strings.Join(append([]string{turnStarted}, c.logs...), ",")+"]", false)
			a.WithStateDir(dir)
			_, _ = a.Observe(context.Background())
			if got := formatKeys(t, a); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestBBFormatIsNotJudgedOnHistoryOrRepeated(t *testing.T) {
	log := "[" + turnStarted + `,{"type":"turn/completed","data":{"providerThreadId":"p1"}}]`
	dir := t.TempDir()
	for range 2 {
		a, _ := newFake(`{"thread":{"status":"idle"}}`, log, false)
		a.WithStateDir(dir)
		if obs, err := a.Observe(context.Background()); err != nil || obs.State != decide.Idle {
			t.Fatalf("%+v %v", obs, err)
		}
		if got := formatKeys(t, a); got != nil {
			t.Fatalf("%q", got)
		}
	}
	a, _ := newFake(`{"thread":{"state":"idle"}}`, log, false)
	for range 2 {
		_, _ = a.Observe(context.Background())
	}
	if got := formatKeys(t, a); len(got) != 1 {
		t.Fatalf("%q", got)
	}
	good, _ := newFake(`{"thread":{"status":"idle"}}`, log, false)
	a.run = good.run
	_, _ = a.Observe(context.Background())
	if got := formatKeys(t, a); got != nil {
		t.Fatalf("a change is still reported after a check without it: %q", got)
	}
}

func TestABBLogThatCannotBeReadNamesWhatChanged(t *testing.T) {
	for log, want := range map[string]string{
		`[{"seq":"one","type":"turn/started","data":{}}]`: "type.event.seq:string",
		`{"events":[]}`: "type.log:object",
	} {
		a, _ := newFake(`{"thread":{"status":"idle"}}`, `[]`, false)
		run := a.run
		a.run = func(ctx context.Context, stdin string, args ...string) ([]byte, error) {
			if args[1] == "log" {
				return []byte(log), nil
			}
			return run(ctx, stdin, args...)
		}
		_, _ = a.Observe(context.Background())
		if got := formatKeys(t, a); !reflect.DeepEqual(got, []string{want}) {
			t.Errorf("%s: %q", log, got)
		}
	}
}
