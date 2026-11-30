package bb

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter"
)

const laneRequest = `{"seq":1,"type":"client/turn/requested","data":{"input":"private fixture text","execution":{"model":"example-model-large","reasoningLevel":"medium","serviceTier":"default"}}}`

// ReadLaneModel reads the provider from the lane's show reply and the model
// and effort from the typed fields of its first turn request, and nothing
// else: one bounded log read, no message text, no title.
func TestReadLaneModel(t *testing.T) {
	show := func(provider string) string {
		return `{"thread":{"id":"thr_child","parentThreadId":"thr_example123","status":"idle","title":"private fixture text","providerId":` + provider + `}}`
	}
	for _, tc := range []struct {
		name, show, log string
		logErr          bool
		want            adapter.LaneModel
		fail            bool
	}{
		{"reported", show(`"example-provider"`), `[` + laneRequest + `]`, false, adapter.LaneModel{Provider: "example-provider", Model: "example-model-large", Effort: "medium"}, false},
		{"the first turn request, not a later one", show(`"example-provider"`),
			`[{"seq":1,"type":"client/thread/start","data":{}},` + strings.Replace(laneRequest, `"seq":1`, `"seq":2`, 1) + `,{"seq":3,"type":"client/turn/requested","data":{"execution":{"model":"example-model-small","reasoningLevel":"low"}}}]`,
			false, adapter.LaneModel{Provider: "example-provider", Model: "example-model-large", Effort: "medium"}, false},
		{"an older BB with no execution fields: not reported", show(`"example-provider"`), `[{"seq":1,"type":"client/turn/requested","data":{"input":"private fixture text"}}]`, false, adapter.LaneModel{Provider: "example-provider"}, false},
		{"model without an effort", show(`"example-provider"`), `[{"seq":1,"type":"client/turn/requested","data":{"execution":{"model":"example-model-large"}}}]`, false, adapter.LaneModel{Provider: "example-provider", Model: "example-model-large"}, false},
		{"no turn request yet: not reported", show(`"example-provider"`), `[{"seq":1,"type":"client/thread/start","data":{}}]`, false, adapter.LaneModel{Provider: "example-provider"}, false},
		{"an empty log: not reported", show(`"example-provider"`), `[]`, false, adapter.LaneModel{Provider: "example-provider"}, false},
		{"no provider in the show reply", strings.Replace(show(`""`), `,"providerId":""`, "", 1), `[` + laneRequest + `]`, false, adapter.LaneModel{Model: "example-model-large", Effort: "medium"}, false},
		{"values that are not plain names are dropped", show(`"Example Provider"`), `[{"seq":1,"type":"client/turn/requested","data":{"execution":{"model":"a model with spaces","reasoningLevel":"Very High!"}}}]`, false, adapter.LaneModel{}, false},
		{"values of the wrong type are dropped", show(`"example-provider"`), `[{"seq":1,"type":"client/turn/requested","data":{"execution":{"model":7,"reasoningLevel":["high"]}}}]`, false, adapter.LaneModel{Provider: "example-provider"}, false},
		{"an over-long model is dropped", show(`"example-provider"`), `[{"seq":1,"type":"client/turn/requested","data":{"execution":{"model":"` + strings.Repeat("m", 81) + `","reasoningLevel":"high"}}}]`, false, adapter.LaneModel{Provider: "example-provider", Effort: "high"}, false},
		// A lane that cannot be read is an error that still names its provider.
		{"the log cannot be read", show(`"example-provider"`), `[`, false, adapter.LaneModel{Provider: "example-provider"}, true},
		{"the log command fails", show(`"example-provider"`), `[` + laneRequest + `]`, true, adapter.LaneModel{Provider: "example-provider"}, true},
		{"an error envelope in place of events", show(`"example-provider"`), `{"ok":false,"error":{"code":"thread_not_found"}}`, false, adapter.LaneModel{Provider: "example-provider"}, true},
		{"output at the bound is read", show(`"example-provider"`), `[` + laneRequest + `]` + strings.Repeat(" ", laneModelMaxOutput-len(`[`+laneRequest+`]`)), false, adapter.LaneModel{Provider: "example-provider", Model: "example-model-large", Effort: "medium"}, false},
		{"output over the bound is refused unparsed", show(`"example-provider"`), `[` + laneRequest + `]` + strings.Repeat(" ", laneModelMaxOutput), false, adapter.LaneModel{Provider: "example-provider"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newFake(`{"thread":{"status":"idle"}}`, `[]`, false)
			logs := 0
			a.run = func(ctx context.Context, stdin string, args ...string) ([]byte, error) {
				if _, ok := ctx.Deadline(); !ok || stdin != "" {
					t.Fatal("unbounded or mutating lane query")
				}
				switch {
				case reflect.DeepEqual(args, []string{"thread", "list", "--parent-thread", "thr_example123", "--include-hidden", "--json"}):
					return []byte(`[{"id":"thr_child"}]`), nil
				case reflect.DeepEqual(args, []string{"thread", "show", "thr_child", "--json"}):
					return []byte(tc.show), nil
				case reflect.DeepEqual(args, []string{"thread", "interactions", "list", "thr_child", "--json"}):
					return []byte(`[]`), nil
				case reflect.DeepEqual(args, []string{"thread", "log", "thr_child", "--json", "--limit", "8"}):
					logs++
					if tc.logErr {
						return []byte(tc.log), errors.New("exit 1")
					}
					return []byte(tc.log), nil
				}
				t.Fatalf("unexpected command: %v", args)
				return nil, nil
			}
			a.childWork(context.Background())
			ctx, cancel := context.WithTimeout(context.Background(), a.Timeout)
			defer cancel()
			got, err := a.ReadLaneModel(ctx, "thr_child")
			if (err != nil) != tc.fail || got != tc.want || logs != 1 {
				t.Fatalf("got %+v err %v logs %d, want %+v fail %v", got, err, logs, tc.want, tc.fail)
			}
			if err != nil && strings.Contains(err.Error(), "private") {
				t.Fatalf("error carries fixture text: %v", err)
			}
		})
	}
}

// Only a lane the last listing verified as a direct child is read: any other
// ID is refused before bb is called.
func TestReadLaneModelRefusesWhatWasNotVerified(t *testing.T) {
	a, _ := newFake(`{"thread":{"status":"idle"}}`, `[]`, false)
	a.run = func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("bb called for an unverified lane")
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), a.Timeout)
	defer cancel()
	for _, id := range []string{"thr_child", "thr_example123", "--self", ""} {
		if _, err := a.ReadLaneModel(ctx, id); err == nil {
			t.Fatalf("%q read without a verified listing", id)
		}
	}
	a.childProviders = map[string]string{"thr_example123": "example-provider", "--self": "example-provider"}
	for _, id := range []string{"thr_example123", "--self"} {
		if _, err := a.ReadLaneModel(ctx, id); err == nil {
			t.Fatalf("%q read", id)
		}
	}
}
