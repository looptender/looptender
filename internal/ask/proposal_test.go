package ask

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const proposalFixtureSnapshot = `{
	"schemaVersion": 2,
	"readAt": "2026-12-07T09:00:00Z",
	"loops": [
		{"key": "l000000000001", "name": "example-api", "state": "supervising", "can": ["pause", "stop"], "routeMode": "standard", "routeCan": ["own"], "archived": false},
		{"key": "l000000000002", "name": "example-docs", "state": "waiting_for_you", "can": ["resume", "stop"], "routeMode": "own", "routeCan": ["follow_standard"], "archived": false},
		{"key": "l000000000003", "name": "example-gone", "state": "archived", "can": ["pause", "stop", "resume"], "routeCan": ["own", "follow_standard"], "archived": true}
	],
	"accounts": {
		"state": "available",
		"defaultRouteOrder": false,
		"items": [
			{"id": "acct-a", "label": "Example A", "provider": "claude-code", "reservePercent": 10},
			{"id": "acct-b", "label": "Example B", "provider": "codex", "reservePercent": 0}
		]
	}
}`

func TestValidateProposalAcceptedCases(t *testing.T) {
	cat := ParseCatalog(json.RawMessage(proposalFixtureSnapshot)).Saying("pause example-api and resume example-docs", "the reserve on Example A and on Example B")

	cases := []struct {
		name               string
		raw                string
		wantKind           string
		wantAction         string
		wantTarget         string
		wantPreparePath    string
		wantConfirmPath    string
		wantPrepareBody    string
		wantConfirmBody    string
		wantRequiresAllow  bool
		wantReservePercent *int
		wantEnabled        *bool
	}{
		{
			name:            "loop pause",
			raw:             `{"kind":"loop","action":"pause","key":"l000000000001"}`,
			wantKind:        "loop",
			wantAction:      "pause",
			wantTarget:      "example-api",
			wantPreparePath: "api/v2/loops/l000000000001/prepare",
			wantConfirmPath: "api/v2/loops/l000000000001/confirm",
			wantPrepareBody: `{"action":"pause"}`,
			wantConfirmBody: `{"action":"pause"}`,
		},
		{
			name:            "loop stop",
			raw:             `{"kind":"loop","action":"stop","key":"l000000000001"}`,
			wantKind:        "loop",
			wantAction:      "stop",
			wantTarget:      "example-api",
			wantPreparePath: "api/v2/loops/l000000000001/prepare",
			wantConfirmPath: "api/v2/loops/l000000000001/confirm",
			wantPrepareBody: `{"action":"stop"}`,
			wantConfirmBody: `{"action":"stop"}`,
		},
		{
			name:            "loop resume",
			raw:             `{"kind":"loop","action":"resume","key":"l000000000002"}`,
			wantKind:        "loop",
			wantAction:      "resume",
			wantTarget:      "example-docs",
			wantPreparePath: "api/v2/loops/l000000000002/prepare",
			wantConfirmPath: "api/v2/loops/l000000000002/confirm",
			wantPrepareBody: `{"action":"resume"}`,
			wantConfirmBody: `{"action":"resume"}`,
		},
		{
			name:              "loop pin own",
			raw:               `{"kind":"loop","action":"own","key":"l000000000001"}`,
			wantKind:          "loop",
			wantAction:        "own",
			wantTarget:        "example-api",
			wantPreparePath:   "api/v2/loops/l000000000001/prepare",
			wantConfirmPath:   "api/v2/loops/l000000000001/confirm",
			wantPrepareBody:   `{"action":"own"}`,
			wantConfirmBody:   `{"action":"own"}`,
			wantRequiresAllow: true,
		},
		{
			name:              "loop set_route_pin own alias",
			raw:               `{"kind":"loop","action":"set_route_pin","key":"l000000000001","mode":"own"}`,
			wantKind:          "loop",
			wantAction:        "own",
			wantTarget:        "example-api",
			wantPreparePath:   "api/v2/loops/l000000000001/prepare",
			wantConfirmPath:   "api/v2/loops/l000000000001/confirm",
			wantPrepareBody:   `{"action":"own"}`,
			wantConfirmBody:   `{"action":"own"}`,
			wantRequiresAllow: true,
		},
		{
			name:              "loop follow_standard",
			raw:               `{"kind":"loop","action":"follow_standard","key":"l000000000002"}`,
			wantKind:          "loop",
			wantAction:        "follow_standard",
			wantTarget:        "example-docs",
			wantPreparePath:   "api/v2/loops/l000000000002/prepare",
			wantConfirmPath:   "api/v2/loops/l000000000002/confirm",
			wantPrepareBody:   `{"action":"follow_standard"}`,
			wantConfirmBody:   `{"action":"follow_standard"}`,
			wantRequiresAllow: true,
		},
		{
			name:              "loop set_route_pin standard alias",
			raw:               `{"kind":"loop","action":"set_route_pin","key":"l000000000002","mode":"standard"}`,
			wantKind:          "loop",
			wantAction:        "follow_standard",
			wantTarget:        "example-docs",
			wantPreparePath:   "api/v2/loops/l000000000002/prepare",
			wantConfirmPath:   "api/v2/loops/l000000000002/confirm",
			wantPrepareBody:   `{"action":"follow_standard"}`,
			wantConfirmBody:   `{"action":"follow_standard"}`,
			wantRequiresAllow: true,
		},
		{
			name:               "account set_account_reserve",
			raw:                `{"kind":"account","action":"set_account_reserve","account":"acct-a","reservePercent":25}`,
			wantKind:           "account",
			wantAction:         "set_account_reserve",
			wantTarget:         "Example A",
			wantPreparePath:    "api/v2/accounts/prepare",
			wantConfirmPath:    "api/v2/accounts/confirm",
			wantPrepareBody:    `{"account":"acct-a","action":"set_account_reserve","reservePercent":25}`,
			wantConfirmBody:    `{"action":"set_account_reserve"}`,
			wantRequiresAllow:  true,
			wantReservePercent: intPtr(25),
		},
		{
			name:               "account set_reserve alias at zero",
			raw:                `{"kind":"account","action":"set_reserve","account":"acct-b","reservePercent":0}`,
			wantKind:           "account",
			wantAction:         "set_account_reserve",
			wantTarget:         "Example B",
			wantPreparePath:    "api/v2/accounts/prepare",
			wantConfirmPath:    "api/v2/accounts/confirm",
			wantPrepareBody:    `{"account":"acct-b","action":"set_account_reserve","reservePercent":0}`,
			wantConfirmBody:    `{"action":"set_account_reserve"}`,
			wantRequiresAllow:  true,
			wantReservePercent: intPtr(0),
		},
		{
			name:              "account set_default_route_order true",
			raw:               `{"kind":"account","action":"set_default_route_order","enabled":true}`,
			wantKind:          "account",
			wantAction:        "set_default_route_order",
			wantTarget:        "Accounts default route order",
			wantPreparePath:   "api/v2/accounts/prepare",
			wantConfirmPath:   "api/v2/accounts/confirm",
			wantPrepareBody:   `{"action":"set_default_route_order","enabled":true}`,
			wantConfirmBody:   `{"action":"set_default_route_order"}`,
			wantRequiresAllow: true,
			wantEnabled:       boolPtr(true),
		},
		{
			name:              "account set_default_route_order false",
			raw:               `{"kind":"account","action":"set_default_route_order","enabled":false}`,
			wantKind:          "account",
			wantAction:        "set_default_route_order",
			wantTarget:        "Accounts default route order",
			wantPreparePath:   "api/v2/accounts/prepare",
			wantConfirmPath:   "api/v2/accounts/confirm",
			wantPrepareBody:   `{"action":"set_default_route_order","enabled":false}`,
			wantConfirmBody:   `{"action":"set_default_route_order"}`,
			wantRequiresAllow: true,
			wantEnabled:       boolPtr(false),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ValidateProposal(json.RawMessage(tc.raw), cat)
			if got == nil {
				t.Fatalf("ValidateProposal(%s) = nil", tc.raw)
			}
			if got.Kind != tc.wantKind || got.Action != tc.wantAction || got.Target != tc.wantTarget {
				t.Fatalf("got %+v", got)
			}
			if got.PreparePath != tc.wantPreparePath || got.ConfirmPath != tc.wantConfirmPath {
				t.Fatalf("paths = %q / %q", got.PreparePath, got.ConfirmPath)
			}
			if got.RequiresAllowChanges != tc.wantRequiresAllow {
				t.Fatalf("requiresAllowChanges = %v, want %v", got.RequiresAllowChanges, tc.wantRequiresAllow)
			}
			if got.Title == "" || got.Summary == "" {
				t.Fatalf("missing core title/summary: %+v", got)
			}
			pb, _ := json.Marshal(got.PrepareBody)
			cb, _ := json.Marshal(got.ConfirmBody)
			if string(pb) != tc.wantPrepareBody || string(cb) != tc.wantConfirmBody {
				t.Fatalf("bodies = %s / %s, want %s / %s", pb, cb, tc.wantPrepareBody, tc.wantConfirmBody)
			}
			if tc.wantReservePercent != nil && (got.ReservePercent == nil || *got.ReservePercent != *tc.wantReservePercent) {
				t.Fatalf("reservePercent = %v, want %d", got.ReservePercent, *tc.wantReservePercent)
			}
			if tc.wantEnabled != nil && (got.Enabled == nil || *got.Enabled != *tc.wantEnabled) {
				t.Fatalf("enabled = %v, want %v", got.Enabled, *tc.wantEnabled)
			}
		})
	}
}

func TestValidateProposalDropsDisallowedAndInvalid(t *testing.T) {
	cat := ParseCatalog(json.RawMessage(proposalFixtureSnapshot)).Saying("pause example-api and resume example-docs", "the reserve on Example A and on Example B")

	dropped := []struct {
		name string
		raw  string
	}{
		{"null", `null`},
		{"batch array", `[{"kind":"loop","action":"pause","key":"l000000000001"}]`},
		{"primitive", `"pause"`},
		{"unknown kind grant", `{"kind":"grant","action":"enroll","key":"l000000000001"}`},
		{"unknown kind authority", `{"kind":"authority","action":"raise"}`},
		{"unknown kind ask", `{"kind":"ask","action":"set_routes"}`},
		{"unknown kind settings", `{"kind":"settings","action":"set_caps"}`},
		{"unknown kind lane", `{"kind":"lane","action":"lanes_enable","key":"l000000000001"}`},
		{"unknown kind build", `{"kind":"build","action":"replace_build","key":"l000000000001"}`},
		{"unknown kind rules", `{"kind":"rules","action":"shared_rules"}`},
		{"unknown kind decisions", `{"kind":"decisions","action":"record"}`},
		{"unknown kind allowance", `{"kind":"allowance","action":"set_send_allowance","key":"l000000000001"}`},
		{"unknown kind override", `{"kind":"override","action":"accept_predecessor_hold","key":"l000000000001"}`},
		{"unknown kind review_level", `{"kind":"review_level","action":"set"}`},
		{"disallowed loop action archive", `{"kind":"loop","action":"archive","key":"l000000000001"}`},
		{"disallowed loop action replace_build", `{"kind":"loop","action":"build_replace","key":"l000000000001"}`},
		{"disallowed loop action lanes_enable", `{"kind":"loop","action":"lanes_enable","key":"l000000000001"}`},
		{"disallowed account action set_account_order", `{"kind":"account","action":"set_account_order"}`},
		{"disallowed account action remove", `{"kind":"account","action":"remove","account":"acct-a"}`},
		{"disallowed account action connect", `{"kind":"account","action":"connect","account":"acct-a"}`},
		{"unknown loop key", `{"kind":"loop","action":"pause","key":"l999999999999"}`},
		{"path traversal loop key", `{"kind":"loop","action":"pause","key":"../accounts"}`},
		{"archived loop", `{"kind":"loop","action":"pause","key":"l000000000003"}`},
		{"ineligible loop action resume on supervising", `{"kind":"loop","action":"resume","key":"l000000000001"}`},
		{"ineligible loop action pause on waiting", `{"kind":"loop","action":"pause","key":"l000000000002"}`},
		{"ineligible route action follow_standard on standard loop", `{"kind":"loop","action":"follow_standard","key":"l000000000001"}`},
		{"ineligible route action own on own loop", `{"kind":"loop","action":"own","key":"l000000000002"}`},
		{"set_route_pin missing mode", `{"kind":"loop","action":"set_route_pin","key":"l000000000001"}`},
		{"set_route_pin invalid mode", `{"kind":"loop","action":"set_route_pin","key":"l000000000001","mode":"auto"}`},
		{"own with unexpected mode", `{"kind":"loop","action":"own","key":"l000000000001","mode":"own"}`},
		{"loop pause with account field", `{"kind":"loop","action":"pause","key":"l000000000001","account":"acct-a"}`},
		{"unknown account id", `{"kind":"account","action":"set_account_reserve","account":"acct-missing","reservePercent":15}`},
		{"account label instead of id", `{"kind":"account","action":"set_account_reserve","account":"Example A","reservePercent":15}`},
		{"reserve negative", `{"kind":"account","action":"set_account_reserve","account":"acct-a","reservePercent":-5}`},
		{"reserve above 50", `{"kind":"account","action":"set_account_reserve","account":"acct-a","reservePercent":55}`},
		{"reserve not multiple of 5", `{"kind":"account","action":"set_account_reserve","account":"acct-a","reservePercent":17}`},
		{"reserve missing percent", `{"kind":"account","action":"set_account_reserve","account":"acct-a"}`},
		{"default route order missing enabled", `{"kind":"account","action":"set_default_route_order"}`},
		{"default route order with account", `{"kind":"account","action":"set_default_route_order","enabled":true,"account":"acct-a"}`},
		{"extra unknown field confirm", `{"kind":"loop","action":"pause","key":"l000000000001","confirm":true}`},
		{"extra unknown field title", `{"kind":"loop","action":"pause","key":"l000000000001","title":"spoofed"}`},
		{"extra unknown field lanes", `{"kind":"loop","action":"stop","key":"l000000000001","lanes":true}`},
		{"trailing json tokens", `{"kind":"loop","action":"pause","key":"l000000000001"}{"extra":1}`},
	}

	for _, tc := range dropped {
		t.Run(tc.name, func(t *testing.T) {
			if got := ValidateProposal(json.RawMessage(tc.raw), cat); got != nil {
				t.Fatalf("expected nil for %s, got %+v", tc.raw, got)
			}
		})
	}

	if got := ValidateProposal(json.RawMessage(`{"kind":"loop","action":"pause","key":"l000000000001"}`), Catalog{}); got != nil {
		t.Fatalf("empty catalog accepted proposal: %+v", got)
	}
	noAccts := ParseCatalog(json.RawMessage(`{"accounts":{"state":"unavailable","items":[{"id":"acct-a","label":"Example A"}]}}`)).Saying("the reserve on Example A")
	if got := ValidateProposal(json.RawMessage(`{"kind":"account","action":"set_account_reserve","account":"acct-a","reservePercent":20}`), noAccts); got != nil {
		t.Fatalf("unavailable accounts catalog accepted reserve proposal: %+v", got)
	}
	if got := ValidateProposal(json.RawMessage(`{"kind":"account","action":"set_default_route_order","enabled":true}`), noAccts); got != nil {
		t.Fatalf("unavailable accounts catalog accepted route-order proposal: %+v", got)
	}
}

type proposalReader struct {
	snapshot json.RawMessage
	failSnap bool
}

func (r proposalReader) Snapshot(context.Context) (json.RawMessage, error) {
	if r.failSnap {
		return nil, errors.New("snapshot unavailable")
	}
	return r.snapshot, nil
}
func (proposalReader) MemoryIndex(context.Context) (json.RawMessage, error) {
	return json.RawMessage(`{"notes":[]}`), nil
}
func (proposalReader) MemoryRecall(_ context.Context, q string) (json.RawMessage, error) {
	return json.Marshal(map[string]string{"query": q})
}
func (proposalReader) LimitsPlan(context.Context) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (proposalReader) MemoryDue(context.Context) (json.RawMessage, error) {
	return json.RawMessage(`{"due":[]}`), nil
}
func (proposalReader) MemoryDecisions(context.Context) (json.RawMessage, error) {
	return json.RawMessage(`{"items":[]}`), nil
}
func (proposalReader) MemoryRecord(_ context.Context, id string) (json.RawMessage, error) {
	return json.Marshal(map[string]string{"id": id})
}

func TestServiceValidatesAndPersistsProposal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ask")
	now := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	cfg := DefaultConfig()
	cfg.Routes = []Route{haiku}
	if err := SaveConfig(dir, cfg, now); err != nil {
		t.Fatal(err)
	}
	eng := &stubEngine{
		provider: "claude-code",
		script: []stubTurn{
			{
				calls: []string{"snapshot"},
				answer: func(ids []string) string {
					b, _ := json.Marshal(map[string]any{
						"parts":   []any{map[string]string{"t": "Prepared a pause card for "}, map[string]string{"loop": "l000000000001"}},
						"cites":   []any{map[string]string{"call": ids[0]}},
						"prepare": map[string]any{"kind": "loop", "action": "pause", "key": "l000000000001"},
					})
					return string(b)
				},
				result: answered(""),
			},
		},
	}
	accounts := func(id string) (Account, error) {
		return Account{ID: id, Label: "Example A", Provider: "claude-code"}, nil
	}
	svc := NewService(dir, Engines{"claude-code": eng}, proposalReader{snapshot: json.RawMessage(proposalFixtureSnapshot)}, accounts, "/example/looptender", func() time.Time { return now })

	convID, exID, err := svc.Ask("pause example-api", "", "")
	if err != nil {
		t.Fatal(err)
	}
	svc.Wait(convID)

	loaded, err := NewStore(dir).Load(convID)
	if err != nil {
		t.Fatal(err)
	}
	ex, ok := findExchange(loaded, exID)
	if !ok || ex.Answer == nil || ex.Answer.Prepare == nil {
		t.Fatalf("expected persisted proposal, got %+v", ex)
	}
	p := ex.Answer.Prepare
	if p.Kind != "loop" || p.Action != "pause" || p.Key != "l000000000001" || p.PreparePath != "api/v2/loops/l000000000001/prepare" {
		t.Fatalf("proposal = %+v", p)
	}
	if len(ex.Answer.Sources) != 1 || ex.Answer.Sources[0].Call != "call_1" || ex.ToolCalls != 1 {
		t.Fatalf("live proposal validation must not alter tool calls or cites: sources=%+v calls=%d", ex.Answer.Sources, ex.ToolCalls)
	}
}

func TestServiceFailsClosedOnSnapshotErrorForProposal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ask")
	now := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	cfg := DefaultConfig()
	cfg.Routes = []Route{haiku}
	if err := SaveConfig(dir, cfg, now); err != nil {
		t.Fatal(err)
	}
	eng := &stubEngine{
		provider: "claude-code",
		script: []stubTurn{
			{
				result: answered(`{"parts":[{"t":"Try pausing."}],"cites":[],"prepare":{"kind":"loop","action":"pause","key":"l000000000001"}}`),
			},
		},
	}
	accounts := func(id string) (Account, error) {
		return Account{ID: id, Label: "Example A", Provider: "claude-code"}, nil
	}
	svc := NewService(dir, Engines{"claude-code": eng}, proposalReader{failSnap: true}, accounts, "/example/looptender", func() time.Time { return now })

	convID, exID, err := svc.Ask("pause example-api", "", "")
	if err != nil {
		t.Fatal(err)
	}
	svc.Wait(convID)

	conv, err := svc.Conversation(convID)
	if err != nil {
		t.Fatal(err)
	}
	ex, _ := findExchange(conv, exID)
	if ex.Answer == nil || ex.Answer.Prepare != nil {
		t.Fatalf("proposal must be dropped when live snapshot fails: %+v", ex.Answer)
	}
}

func TestProposalToolListRemainsStrictlyReadOnly(t *testing.T) {
	want := []string{"snapshot", "loop", "lanes", "limits_plan", "memory_index", "cortex_recall", "cortex_due", "decisions", "record"}
	if got := ToolNames(); !slices.Equal(got, want) {
		t.Fatalf("ToolNames() = %v, want %v", got, want)
	}
	sys := SystemPrompt(8)
	if !strings.Contains(sys, "never execute changes") || !strings.Contains(sys, `"prepare"`) {
		t.Fatalf("system prompt missing read-only proposal guidance")
	}
}

func TestServiceProposalConcurrentRace(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ask")
	now := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	cfg := DefaultConfig()
	cfg.Routes = []Route{haiku}
	if err := SaveConfig(dir, cfg, now); err != nil {
		t.Fatal(err)
	}
	eng := &stubEngine{
		provider: "claude-code",
		script: []stubTurn{
			{
				calls: []string{"snapshot"},
				answer: func(ids []string) string {
					return `{"parts":[{"t":"Ready to review."}],"cites":[{"call":"` + ids[0] + `"}],"prepare":{"kind":"account","action":"set_account_reserve","account":"acct-a","reservePercent":20}}`
				},
				result: answered(""),
			},
		},
	}
	accounts := func(id string) (Account, error) {
		return Account{ID: id, Label: "Example A", Provider: "claude-code"}, nil
	}
	svc := NewService(dir, Engines{"claude-code": eng}, proposalReader{snapshot: json.RawMessage(proposalFixtureSnapshot)}, accounts, "/example/looptender", func() time.Time { return now })

	convID, exID, err := svc.Ask("set the reserve of Example A to 20", "", "")
	if err != nil {
		t.Fatal(err)
	}
	evCh, cancel := svc.Subscribe(convID)
	defer cancel()

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				_ = svc.Status()
				_, _ = svc.Conversation(convID)
			}
		}()
	}
	svc.Wait(convID)
	wg.Wait()

	select {
	case ev := <-evCh:
		if ev.Exchange == nil || ev.Exchange.ID != exID || ev.Exchange.Answer == nil || ev.Exchange.Answer.Prepare == nil {
			t.Fatalf("event missing validated proposal: %+v", ev)
		}
	default:
		t.Fatal("expected exchange event")
	}
	if _, err := os.Stat(filepath.Join(dir, conversationsDir, convID+".json")); err != nil {
		t.Fatalf("conversation file missing: %v", err)
	}
}

func intPtr(v int) *int    { return &v }
func boolPtr(v bool) *bool { return &v }
