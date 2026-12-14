package health

import (
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/probe"
)

func TestAMeteredCandidateIsAvailableUnprobedUntilATurnFails(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	fb, err := config.ParseFallbacks([]byte(`version: 1
redundancy: {min_healthy: 1}
probe: {every: 30m, ttl: 1h}
candidates:
  - id: example-gateway
    adapter: claude
    provider: claude-code
    group: example-gateway
    billing: metered
    claude: {workdir: /private/example/app, env: {CLAUDE_CONFIG_DIR: /private/example/accounts/example-gateway}}
  - id: example-subscription
    adapter: claude
    provider: claude-code
    group: example-subscription
    claude: {workdir: /private/example/app}
`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		last *probe.Result
		want bool
	}{
		{"never used", nil, true},
		{"a turn failed just now", &probe.Result{At: now.Add(-time.Minute)}, false},
		{"a turn failed long ago", &probe.Result{At: now.Add(-2 * time.Hour)}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &Registry{Candidates: map[string]*Entry{}}
			if tc.last != nil {
				r.Record("example-gateway", *tc.last)
			}
			s := Evaluate(fb, r, now, "primary", "example")
			if (len(s.Healthy) == 1) != tc.want || s.Meets != tc.want {
				t.Fatalf("%+v", s)
			}
		})
	}
}
