//go:build unix

package probe

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
)

const agyModels = "Fetching available models...\ngemini-4-carbon-medium\tGemini 4 Carbon (Medium)\ngemini-4-carbon-high\tGemini 4 Carbon (High)\ngemini-pro-orchestrator\tOrchestrator (Carbon)\nclaude-sonnet-5-5-low\tClaude Sonnet 5.5 (Low)\n"

func agyCandidate(t *testing.T, loginExit int, models string) (config.Candidate, string) {
	t.Helper()
	log := filepath.Join(t.TempDir(), "calls")
	cli := fake(t, `echo "$*" >> '`+log+`'
case "$1" in
login) exit `+string(rune('0'+loginExit))+` ;;
models) printf '%s' '`+models+`' ;;
*) exit 9 ;;
esac`)
	c := config.Candidate{ID: "antigravity-example", Probe: config.Probe{Kind: KindAntigravity}}
	c.Agent = config.Agent{Adapter: "antigravity", Provider: "antigravity", Antigravity: &config.Antigravity{CLI: cli, Workdir: t.TempDir(), Model: "gemini-4-carbon", Effort: "medium"}}
	return c, log
}

func stubUsage(t *testing.T, buckets []runner.AntigravityUsageBucket, err error) *int {
	t.Helper()
	calls := 0
	old := readAntigravityUsage
	readAntigravityUsage = func(context.Context, string, []string, string) ([]runner.AntigravityUsageBucket, error) {
		calls++
		return buckets, err
	}
	t.Cleanup(func() { readAntigravityUsage = old })
	return &calls
}

func TestAntigravityProbeIsModelFree(t *testing.T) {
	reset := time.Now().Add(2 * time.Hour).UTC().Truncate(time.Second)
	room := []runner.AntigravityUsageBucket{{ID: "gemini-5h", Remaining: 0.4, ResetsAt: reset}, {ID: "gemini-weekly", Remaining: 0.7, ResetsAt: reset}, {ID: "3p-5h", Remaining: 0, ResetsAt: reset}}
	spent := []runner.AntigravityUsageBucket{{ID: "gemini-5h", Remaining: 0, ResetsAt: reset}, {ID: "gemini-weekly", Remaining: 0.7, ResetsAt: reset.Add(time.Hour)}}
	for name, tc := range map[string]struct {
		login   int
		models  string
		usage   []runner.AntigravityUsageBucket
		usageEr error
		edit    func(*config.Candidate)
		ok      bool
		class   string
		detail  string
		reads   int
	}{
		"healthy":                  {0, agyModels, room, nil, nil, true, "", "gemini windows have room", 1},
		"signed out":               {1, agyModels, room, nil, nil, false, "auth", "signed out", 0},
		"unexpected login exit":    {3, agyModels, room, nil, nil, false, "unknown", "unexpected exit", 0},
		"model not listed":         {0, "gemini-4-neon-high\tGemini 4 Neon (High)\n", room, nil, nil, false, "unknown", "model not listed", 0},
		"effort not listed":        {0, "gemini-4-carbon-low\tGemini 4 Carbon (Low)\n", room, nil, nil, false, "unknown", "model not listed", 0},
		"spent window":             {0, agyModels, spent, nil, nil, false, "rate_limit", "five_hour spent", 1},
		"usage unavailable":        {0, agyModels, nil, errors.New("fictional"), nil, false, "unknown", "unavailable", 1},
		"no windows for family":    {0, agyModels, []runner.AntigravityUsageBucket{{ID: "3p-5h", Remaining: 1}}, nil, nil, false, "unknown", "no gemini windows", 1},
		"third-party window spent": {0, agyModels, room, nil, func(c *config.Candidate) { c.Antigravity.Model, c.Antigravity.Effort = "claude-sonnet-5-5", "low" }, false, "rate_limit", "five_hour spent", 1},
		"model without levels":     {0, agyModels, room, nil, func(c *config.Candidate) { c.Antigravity.Model = "gemini-pro-orchestrator" }, true, "", "room", 1},
		"opus refused unprobed":    {0, agyModels, room, nil, func(c *config.Candidate) { c.Antigravity.Model = "claude-opus-5-5" }, false, "unknown", "opus refused", 0},
		"no model":                 {0, agyModels, room, nil, func(c *config.Candidate) { c.Antigravity.Model = "" }, false, "unknown", "no model named", 0},
	} {
		t.Run(name, func(t *testing.T) {
			c, log := agyCandidate(t, tc.login, tc.models)
			if tc.edit != nil {
				tc.edit(&c)
			}
			reads := stubUsage(t, tc.usage, tc.usageEr)
			res := Run(context.Background(), c, Exact, 10*time.Second)
			if res.OK != tc.ok || res.ErrorClass != tc.class || !strings.Contains(res.Detail, tc.detail) || *reads != tc.reads {
				t.Fatalf("got %+v reads %d", res, *reads)
			}
			if tc.class == "rate_limit" && (res.ResetsAt == nil || !res.ResetsAt.Equal(reset)) {
				t.Fatalf("reset %v", res.ResetsAt)
			}
			calls, _ := os.ReadFile(log)
			for _, line := range strings.Split(strings.TrimSpace(string(calls)), "\n") {
				if line != "" && line != "login --status" && line != "models" {
					t.Fatalf("probe ran %q", line)
				}
			}
		})
	}
}

func TestAntigravityModelListed(t *testing.T) {
	for _, tc := range []struct {
		model, effort string
		want          bool
	}{
		{"gemini-4-carbon", "", true},
		{"gemini-4-carbon", "high", true},
		{"gemini-4-carbon", "xhigh", false},
		{"gemini-4", "", false},
		{"gemini-pro-orchestrator", "", true},
		{"gemini-pro-orchestrator", "medium", true},
		{"claude-sonnet-5-5", "low", true},
		{"Gemini 4 Carbon (Medium)", "", false},
	} {
		if got := AntigravityModelListed([]byte(agyModels), tc.model, tc.effort); got != tc.want {
			t.Fatalf("%s/%s: %v", tc.model, tc.effort, got)
		}
	}
}
