package bb

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestParseConcurrencyLimitMatchesBBSchema(t *testing.T) {
	raw := []byte(`{"globalLimit":null,"hostOverrides":[],"hosts":[{"id":"host_example123","name":"Example Host Private Name","status":"connected","availableParallelism":16,"automaticLimit":16,"effectiveLimit":16,"override":null}]}`)
	lim, err := ParseConcurrencyLimit(raw, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if lim.HostID != "host_example123" || lim.HostStatus != "connected" || lim.EffectiveLimit != 16 || lim.AutomaticLimit != 16 || lim.AvailableParallelism != 16 || lim.Override != nil || lim.GlobalLimit != nil {
		t.Fatalf("unexpected limit: %+v", lim)
	}
	b, _ := json.Marshal(lim)
	if strings.Contains(string(b), "Example Host Private Name") {
		t.Fatalf("human host name leaked into marshaled struct: %s", b)
	}
}

func TestParseConcurrencyLimitOverridesAndHosts(t *testing.T) {
	raw := []byte(`{"globalLimit":10,"hostOverrides":[{"hostId":"host_example_a","limit":4}],"hosts":[{"id":"host_example_a","name":"Host A","status":"connected","availableParallelism":12,"automaticLimit":12,"effectiveLimit":4,"override":4},{"id":"host_example_b","name":"Host B","status":"connected","availableParallelism":8,"automaticLimit":8,"effectiveLimit":8,"override":null}]}`)

	// Ambiguous multiple connected hosts without hostID returns ErrConcurrencyHostAmbiguous.
	if _, err := ParseConcurrencyLimit(raw, ""); !errors.Is(err, ErrConcurrencyHostAmbiguous) {
		t.Fatalf("expected ErrConcurrencyHostAmbiguous when multiple connected hosts are present without hostID, got %v", err)
	}

	// Explicit hostID selects matching host and captures override + globalLimit.
	lim, err := ParseConcurrencyLimit(raw, "host_example_a")
	if err != nil {
		t.Fatalf("unexpected error for explicit hostID: %v", err)
	}
	if lim.EffectiveLimit != 4 || lim.AutomaticLimit != 12 || lim.Override == nil || *lim.Override != 4 || lim.GlobalLimit == nil || *lim.GlobalLimit != 10 {
		t.Fatalf("unexpected override limit: %+v", lim)
	}

	// Only one connected host among multiple hosts selects the connected one unambiguously.
	oneConnected := []byte(`{"globalLimit":null,"hosts":[{"id":"host_old","status":"disconnected","availableParallelism":8,"automaticLimit":8,"effectiveLimit":8,"override":null},{"id":"host_active","status":"connected","availableParallelism":12,"automaticLimit":12,"effectiveLimit":6,"override":6}]}`)
	lim2, err := ParseConcurrencyLimit(oneConnected, "")
	if err != nil || lim2.HostID != "host_active" || lim2.EffectiveLimit != 6 {
		t.Fatalf("expected connected host fallback, got %+v (%v)", lim2, err)
	}
}

func TestReadConcurrencyLimitFailures(t *testing.T) {
	cases := []struct {
		name   string
		hostID string
		out    string
		err    error
	}{
		{"command error", "", `{}`, errors.New("exit status 1")},
		{"timeout stopped", "", "", errStopped},
		{"empty output", "", "", nil},
		{"error envelope", "", `{"ok":false,"error":{"code":"unknown_command"}}`, nil},
		{"malformed json", "", `{not json`, nil},
		{"wrong shape missing hosts", "", `{"thread":{"id":"thr_example123"}}`, nil},
		{"empty hosts", "", `{"globalLimit":null,"hosts":[]}`, nil},
		{"missing host match", "host_missing", `{"globalLimit":null,"hosts":[{"id":"host_example123","status":"connected","effectiveLimit":8}]}`, nil},
		{"zero effectiveLimit", "", `{"globalLimit":null,"hosts":[{"id":"host_example123","status":"connected","effectiveLimit":0}]}`, nil},
		{"negative effectiveLimit", "", `{"globalLimit":null,"hosts":[{"id":"host_example123","status":"connected","effectiveLimit":-2}]}`, nil},
		{"quoted effectiveLimit", "", `{"globalLimit":null,"hosts":[{"id":"host_example123","status":"connected","effectiveLimit":"8"}]}`, nil},
		{"invalid globalLimit", "", `{"globalLimit":0,"hosts":[{"id":"host_example123","status":"connected","effectiveLimit":8}]}`, nil},
		{"oversized payload", "", strings.Repeat(" ", concurrencyLimitMaxOutput+1), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotArgs []string
			a := NewWithRunner(config.BB{CLI: "bb"}, func(_ context.Context, stdin string, args ...string) ([]byte, error) {
				if stdin != "" {
					t.Fatalf("expected empty stdin, got %q", stdin)
				}
				gotArgs = args
				return []byte(tc.out), tc.err
			})
			if _, err := a.ReadConcurrencyLimit(context.Background(), tc.hostID); !errors.Is(err, errConcurrencyLimitUnavailable) {
				t.Fatalf("expected errConcurrencyLimitUnavailable, got %v", err)
			}
			wantArgs := []string{"concurrency-limit", "status", "--json"}
			if !reflect.DeepEqual(gotArgs, wantArgs) {
				t.Fatalf("args: got %v, want %v", gotArgs, wantArgs)
			}
		})
	}
}

func TestReadThreadHostID(t *testing.T) {
	a := NewWithRunner(config.BB{CLI: "bb"}, func(_ context.Context, _ string, args ...string) ([]byte, error) {
		want := []string{"thread", "show", "thr_example123", "--json"}
		if !reflect.DeepEqual(args, want) {
			t.Fatalf("args: got %v, want %v", args, want)
		}
		return []byte(`{"thread":{"id":"thr_example123"},"environment":{"id":"env_example","hostId":"host_example123"}}`), nil
	})
	id, err := a.ReadThreadHostID(context.Background(), "thr_example123")
	if err != nil || id != "host_example123" {
		t.Fatalf("got id=%q err=%v", id, err)
	}
}

func TestSafeHostTokenAllowlistClearsUnsafeIDAndStatus(t *testing.T) {
	unsafeTokens := []string{
		"host_a; rm -rf ~",
		"$(whoami)",
		"host with spaces",
		"host\nnewline",
		"\x1b[31mred",
		"-leading-dash",
		" host_leading_space",
		strings.Repeat("a", 65),
	}
	for _, bad := range unsafeTokens {
		showRaw, _ := json.Marshal(map[string]any{
			"thread":      map[string]any{"id": "thr_example123"},
			"environment": map[string]any{"id": "env_example", "hostId": bad},
		})
		if got := ParseThreadHostID(showRaw); got != "" {
			t.Fatalf("ParseThreadHostID(%q) = %q, want empty", bad, got)
		}

		statusRaw, _ := json.Marshal(map[string]any{
			"globalLimit": nil,
			"hosts": []map[string]any{{
				"id":             bad,
				"status":         bad,
				"effectiveLimit": 8,
				"automaticLimit": 8,
			}},
		})
		lim, err := ParseConcurrencyLimit(statusRaw, "")
		if err != nil {
			t.Fatalf("ParseConcurrencyLimit(%q): unexpected error: %v", bad, err)
		}
		if lim.HostID != "" || lim.HostStatus != "" || lim.EffectiveLimit != 8 {
			t.Fatalf("ParseConcurrencyLimit(%q) leaked unsafe token: %+v", bad, lim)
		}
	}
}
