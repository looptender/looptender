package main

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestDoctorTestedVersionEvaluation(t *testing.T) {
	cases := []struct {
		name       string
		agent      config.Agent
		version    string
		wantStatus string
		wantMsg    string
		wantFix    string
	}{
		{
			name:       "claude recorded version",
			agent:      config.Agent{Adapter: "claude", Claude: &config.Claude{}},
			version:    "2.1.341",
			wantStatus: "ok",
			wantMsg:    "2.1.341",
		},
		{
			name:       "claude outside recorded versions warns",
			agent:      config.Agent{Adapter: "claude", Claude: &config.Claude{}},
			version:    "2.2.0",
			wantStatus: "warning",
			wantMsg:    "outside the recorded tested versions",
			wantFix:    "docs/adapters.md",
		},
		{
			name:       "bb meeting minimum version",
			agent:      config.Agent{Adapter: "bb", BB: &config.BB{}},
			version:    "0.48.1",
			wantStatus: "ok",
			wantMsg:    "meets the minimum tested version 0.48.0",
		},
		{
			name:       "bb below minimum version warns",
			agent:      config.Agent{Adapter: "bb", BB: &config.BB{}},
			version:    "0.47.9",
			wantStatus: "warning",
			wantMsg:    "below the minimum tested version 0.48.0",
			wantFix:    "0.48.0",
		},
		{
			name:       "codex unpinned stays ok",
			agent:      config.Agent{Adapter: "codex", Codex: &config.Codex{}},
			version:    "0.1.0",
			wantStatus: "ok",
			wantMsg:    "No tested version range is recorded",
		},
		{
			name:       "cursor acp unpinned stays ok without inspected wording",
			agent:      config.Agent{Adapter: "cursor", Cursor: &config.Cursor{Transport: "acp"}},
			version:    "1.0.106",
			wantStatus: "ok",
			wantMsg:    "No tested version range is recorded",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var r doctorReport
			doctorAgentTestedVersion(&r, "agent.primary.version", tc.agent, tc.version)
			got := doctorCheckByID(t, r, "agent.primary.version")
			if got.Status != tc.wantStatus {
				t.Fatalf("status = %q, want %q (%+v)", got.Status, tc.wantStatus, got)
			}
			if !strings.Contains(got.Message, tc.wantMsg) {
				t.Fatalf("message %q does not contain %q", got.Message, tc.wantMsg)
			}
			if tc.wantFix != "" && !strings.Contains(got.Fix, tc.wantFix) {
				t.Fatalf("fix %q does not contain %q", got.Fix, tc.wantFix)
			}
			if tc.agent.Cursor != nil && tc.agent.Cursor.ACP() && strings.Contains(got.Message, "inspected") {
				t.Fatalf("cursor acp message should not mention inspected: %q", got.Message)
			}
		})
	}
}

func TestDoctorWarnsOutsideTestedVersionsEndToEnd(t *testing.T) {
	t.Run("bb below minimum", func(t *testing.T) {
		f := newDoctorFixture(t)
		code, r, _ := f.run(t, func(_ context.Context, _ string, args []string, _ map[string]string, _ string) ([]byte, error) {
			if reflect.DeepEqual(args, []string{"--version"}) {
				return []byte("bb 0.47.9\n"), nil
			}
			if reflect.DeepEqual(args, []string{"concurrency-limit", "status", "--json"}) {
				return []byte(`{"globalLimit":null,"hostOverrides":[],"hosts":[]}`), nil
			}
			return []byte(`{"thread":{"id":"thr_example","status":"idle"}}`), nil
		})
		v := doctorCheckByID(t, r, "agent.primary.version")
		if code != 0 || v.Status != "warning" || !strings.Contains(v.Message, "0.48.0") || !strings.Contains(v.Fix, "docs/adapters.md") {
			t.Fatalf("code=%d check=%+v", code, v)
		}
	})

	t.Run("claude outside tested versions", func(t *testing.T) {
		f := newDoctorFixture(t)
		f.loop["adapter"] = "claude"
		delete(f.loop, "bb")
		f.loop["claude"] = map[string]any{"cli": f.executable, "workdir": f.root}
		f.save(t)
		code, r, _ := f.run(t, func(_ context.Context, _ string, args []string, _ map[string]string, _ string) ([]byte, error) {
			if reflect.DeepEqual(args, []string{"--version"}) {
				return []byte("2.2.0 (Claude Code)\n"), nil
			}
			return []byte(`{"loggedIn":true}`), nil
		})
		v := doctorCheckByID(t, r, "agent.primary.version")
		if code != 0 || v.Status != "warning" || !strings.Contains(v.Message, "2.1.337") || !strings.Contains(v.Fix, "docs/adapters.md") {
			t.Fatalf("code=%d check=%+v", code, v)
		}
	})
}
