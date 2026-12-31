package bb

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
)

func TestALaneSessionActsOnTheLaneAlone(t *testing.T) {
	a, _ := newFake(`{"thread":{"status":"idle"}}`, `[]`, false)
	a.childProviders = map[string]string{"thr_child": "claude-code", "thr_example123": "claude-code"}
	var calls [][]string
	a.run = func(_ context.Context, stdin string, args ...string) ([]byte, error) {
		calls = append(calls, append(append([]string{}, args...), stdin))
		if args[1] == "show" {
			return []byte(`{"thread":{"id":"thr_child","status":"error","providerId":"claude-code","queuedMessageCount":0},"executionOptions":{"model":"example-large","reasoningLevel":"high","permissionMode":"accept-edits"}}`), nil
		}
		return []byte(`{"ok":true}`), nil
	}
	for _, id := range []string{"thr_unlisted", "thr_example123", "--self", ""} {
		if _, ok := a.LaneSession(id); ok {
			t.Errorf("%q was opened", id)
		}
	}
	lane, ok := a.LaneSession("thr_child")
	if !ok {
		t.Fatal("not opened")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	want := decide.ThreadOptions{Read: true, State: decide.Error, Provider: "claude-code", OptionsKnown: true, Model: "example-large", Reasoning: "high", Permission: "accept-edits"}
	if o := lane.ThreadOptions(ctx); o != want {
		t.Fatalf("%+v", o)
	}
	if err := lane.SetModel(ctx, "example-small", "low"); err != nil {
		t.Fatal(err)
	}
	if err := lane.Send(ctx, "Please continue.", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	if got := [][]string{
		{"thread", "show", "thr_child", "--json", ""},
		{"thread", "update", "thr_child", "--json", "--model", "example-small", "--reasoning-level", "low", ""},
		{"thread", "tell", "thr_child", "--message-file", "-", "--mode", "auto", "--json", "Please continue."},
	}; !reflect.DeepEqual(calls, got) {
		t.Fatalf("%q", calls)
	}
	if a.cfg.Thread != "thr_example123" {
		t.Fatal("the coordinator's own thread changed")
	}
}
