package sharedpaths

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestSharedPathsDescriptorFrozenBinding(t *testing.T) {
	var fixture map[string]json.RawMessage
	bindingFixture(t, "operations.json", &fixture)
	value := requestFixture(t, "describe")
	r, e := ParseRequest("describe", fixture["describeRequest"])
	if e != nil {
		t.Fatal(e)
	}
	token, _, _, e := descriptorToken(r, value, strings.Repeat("a", 64), []string{"/fiction/repo"})
	if e != nil {
		t.Fatal(e)
	}
	var expected struct{ Token string }
	if e = json.Unmarshal(fixture["describeResponse"], &expected); e != nil {
		t.Fatal(e)
	}
	if token != expected.Token {
		t.Fatal("descriptor differs from frozen vector")
	}
	for _, change := range []func(){func() { r.Executable = "other" }, func() { r.Record.ConfigPath = "/fiction/changed" }, func() { value["record"].(map[string]any)["id"] = "changed" }} {
		change()
		next, _, _, e := descriptorToken(r, value, strings.Repeat("a", 64), []string{"/fiction/repo"})
		if e != nil || next == token {
			t.Fatal("binding insensitive")
		}
	}
	if !errors.Is(errCleanupUnknown, errUnavailable) {
		t.Fatal("cleanup error lost compatibility")
	}
}

type advancingJSON struct{ advance func() }

func (v advancingJSON) MarshalJSON() ([]byte, error) { v.advance(); return []byte(`"serialized"`), nil }

func TestSharedPathsOperationFinalFences(t *testing.T) {
	raw := requestJSON(t, requestFixture(t, "describe"))
	start := time.Unix(100, 0)
	for _, stage := range []string{"closing", "serialization"} {
		for _, offset := range []time.Duration{20*time.Second - time.Nanosecond, 20 * time.Second, 20*time.Second + time.Nanosecond} {
			t.Run(stage+offset.String(), func(t *testing.T) {
				current := start
				run := func(context.Context, Request, map[string]any, budget) (operationResult, string) {
					out := operationResult{"version": 1, "outcome": "available"}
					if stage == "closing" {
						current = start.Add(offset)
					} else {
						out["x"] = advancingJSON{func() { current = start.Add(offset) }}
					}
					return out, ""
				}
				got := prepareOperation(context.Background(), "describe", raw, start, func() time.Time { return current }, run)
				refused := strings.Contains(string(got), `"code":"deadline"`)
				if refused != (offset >= 20*time.Second) {
					t.Fatalf("final fence: %s", got)
				}
			})
		}
	}
	for _, cancelled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		current := start
		run := func(context.Context, Request, map[string]any, budget) (operationResult, string) {
			if cancelled {
				cancel()
			} else {
				current = start.Add(20 * time.Second)
			}
			return operationResult{"private": "NEVER"}, "cleanup_unknown"
		}
		got := prepareOperation(ctx, "describe", raw, start, func() time.Time { return current }, run)
		cancel()
		if string(got) != string(refusal("cleanup_unknown")) {
			t.Fatal(string(got))
		}
	}
}

func TestSharedPathsOperationAdmissionAndOutputBounds(t *testing.T) {
	raw := requestJSON(t, requestFixture(t, "describe"))
	start := time.Now()
	calls := 0
	run := func(context.Context, Request, map[string]any, budget) (operationResult, string) {
		calls++
		return operationResult{"private": strings.Repeat("x", 1025)}, ""
	}
	got := prepareOperation(context.Background(), "describe", []byte(`{"private":"NEVER"}`), start, time.Now, run)
	if calls != 0 || string(got) != string(refusal("invalid_request")) {
		t.Fatal("invalid request reached reader")
	}
	got = prepareOperation(context.Background(), "describe", raw, start, time.Now, run)
	if calls != 1 || string(got) != string(refusal("resource_limit")) {
		t.Fatal("overflow returned partial/private output")
	}
}
