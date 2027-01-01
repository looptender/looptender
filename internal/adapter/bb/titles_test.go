package bb

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestSourceTitleMetadata(t *testing.T) {
	const useful = "Repair the example index"
	for _, tc := range []struct {
		name, out string
		fail      bool
		want      string
	}{
		{"custom source name", `{"thread":{"id":"thr_source","title":"Repair the example index","titleFallback":"Ignore this fallback"}}`, false, useful},
		{"fallback name", `{"thread":{"id":"thr_source","title":null,"titleFallback":"Repair the example index"}}`, false, useful},
		{"default name", `{"thread":{"id":"thr_source","title":"Continue from @thread:thr_before.","titleFallback":"Repair the example index"}}`, false, useful},
		{"generic fallback", `{"thread":{"id":"thr_source","titleFallback":"Continue from @thread:thr_before."}}`, false, ""},
		{"no metadata", `{"thread":{"id":"thr_source"}}`, false, ""},
		{"empty metadata", `{"thread":{"id":"thr_source","title":"  ","titleFallback":null}}`, false, ""},
		{"wrong thread", `{"thread":{"id":"thr_other","title":"Repair the example index"}}`, false, ""},
		{"missing thread", `{}`, false, ""},
		{"malformed", `{`, false, ""},
		{"wrong title type", `{"thread":{"id":"thr_source","title":3}}`, false, ""},
		{"structured error", `{"ok":false,"error":{"code":"thread_not_found","message":"fixture detail"}}`, false, ""},
		{"command error", `{"thread":{"id":"thr_source","title":"Repair the example index"}}`, true, ""},
		{"control characters", `{"thread":{"id":"thr_source","title":"Repair\nindex"}}`, false, ""},
		{"legacy generated", `{"thread":{"id":"thr_source","title":"keepgoing: example-loop (continued, 12345678)"}}`, false, ""},
		{"successive handoff", `{"thread":{"id":"thr_source","title":"From “Repair the example index” · keepgoing: example-loop (continued, 12345678)"}}`, false, useful},
		{"continued by name", `{"thread":{"id":"thr_source","title":"Repair the example index · continued 12345678"}}`, false, useful},
		{"model is attributed to source", `{"thread":{"id":"thr_source","title":"Coordinator (example-model high)"}}`, false, "Coordinator (example-model high)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newFake(`{}`, `[]`, false)
			calls := 0
			a.run = func(_ context.Context, stdin string, args ...string) ([]byte, error) {
				calls++
				if stdin != "" || !reflect.DeepEqual(args, []string{"thread", "show", "thr_source", "--json"}) {
					t.Fatalf("unexpected call: %q %v", stdin, args)
				}
				if tc.fail {
					return []byte(tc.out), errors.New("fixture failure")
				}
				return []byte(tc.out), nil
			}
			if got := a.SourceTitle(context.Background(), "thr_source"); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
			if calls != 1 {
				t.Fatalf("calls %d", calls)
			}
		})
	}
}

func TestSourceTitleBoundsAndInvalidSource(t *testing.T) {
	a, _ := newFake(`{}`, `[]`, false)
	calls := 0
	a.run = func(_ context.Context, _ string, _ ...string) ([]byte, error) {
		calls++
		return []byte(`{"thread":{"id":"thr_source","title":"` + strings.Repeat("界", 200) + `"}}`), nil
	}
	if got := a.SourceTitle(context.Background(), "--help"); got != "" || calls != 0 {
		t.Fatalf("invalid source %q calls %d", got, calls)
	}
	want := strings.Repeat("界", 120) + "…"
	if got := a.SourceTitle(context.Background(), "thr_source"); got != want {
		t.Fatalf("bounded title %q", got)
	}
}

func TestSpawnPreservesExplicitCustomTitle(t *testing.T) {
	a, _ := newFake(`{}`, `[]`, false)
	calls := 0
	a.run = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		calls++
		if args[1] != "spawn" {
			t.Fatalf("custom title triggered another action: %v", args)
		}
		for i, arg := range args {
			if arg == "--title" && args[i+1] != "Owner-selected task name" {
				t.Fatalf("custom name changed: %v", args)
			}
		}
		return []byte(`{"id":"thr_successor"}`), nil
	}
	_, err := a.Spawn(context.Background(), SpawnRequest{Place: Place{Project: "proj_example", Environment: "env_example"}, Provider: "codex", Permission: "accept-edits", Title: "Owner-selected task name", Prompt: "fictional task"})
	if err != nil || calls != 1 {
		t.Fatalf("spawn %v calls %d", err, calls)
	}
}
