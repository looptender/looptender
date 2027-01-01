//go:build unix

package runner

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func (c *standInClaude) ledgerTurn(t *testing.T, result string, exit int) (cost *float64, input *int64) {
	t.Helper()
	c.turn(t, result, exit)
	u, ok := NewClaude(config.Claude{CLI: c.cli, Workdir: c.bin}, c.dir).LatestLedgerTurnUsage()
	if !ok {
		return nil, nil
	}
	return u.CostUSD, u.Input
}

func wantLedgerCost(t *testing.T, name string, got *float64, want float64) {
	t.Helper()
	switch {
	case want < 0 && got != nil:
		t.Errorf("%s: %v, want no cost", name, *got)
	case want >= 0 && (got == nil || math.Abs(*got-want) > 1e-9):
		t.Errorf("%s: %v, want %v", name, got, want)
	}
}

func TestTheLedgerCountsEachResumedTurnsOwnCostOnEveryRoute(t *testing.T) {
	for _, route := range []struct {
		name, version string
		uncapped      bool
	}{
		{"a route without a ceiling", "2.1.358 (Claude Code)", true},
		{"a version the device check has not covered", "2.1.999 (Claude Code)", true},
		{"a metered route", "2.1.358 (Claude Code)", false},
		{"a metered route on a version not covered", "2.1.999 (Claude Code)", false},
	} {
		c := newStandInClaude(t)
		c.version, c.uncapped = route.version, route.uncapped
		for _, v := range []struct {
			name, result string
			exit         int
			want         float64
		}{
			{"the first turn", standInResult(sessionA, 0.21, 100, listed(100, 0.21)), 0, 0.21},
			{"a running total", standInResult(sessionA, 0.42, 100, listed(200, 0.42)), 0, 0.21},
			{"a stopped turn", "", 143, -1},
			{"the turn after it", standInResult(sessionA, 0.9, 100, listed(400, 0.9)), 0, 0.48},
			{"no usage reported", standInResult(sessionA, 0.9, 0, listed(400, 0.9)), 0, -1},
			{"nothing more spent", standInResult(sessionA, 0.9, 100, listed(500, 0.9)), 0, 0},
			{"a cap crossed at once", capCrossed(sessionA, 1.3, listed(600, 1.3)), 1, 0.4},
			{"a total that went down", standInResult(sessionA, 0.3, 100, listed(100, 0.3)), 0, 0.3},
			{"the turn after that", standInResult(sessionA, 0.5, 100, listed(200, 0.5)), 0, 0.2},
			{"a total that restarted above the last one", standInResult(sessionA, 0.8, 100, listed(100, 0.8)), 0, 0.8},
			{"a fork, which keeps the earlier total", standInResult(sessionB, 1, 100, listed(200, 1)), 0, 0.2},
			{"another session with a total of its own", standInResult(sessionA, 0.25, 100, listed(100, 0.25)), 0, 0.25},
			{"resumed again", standInResult(sessionA, 0.55, 100, listed(200, 0.55)), 0, 0.3},
		} {
			got, input := c.ledgerTurn(t, v.result, v.exit)
			wantLedgerCost(t, route.name+": "+v.name, got, v.want)
			if v.exit == 0 && v.name != "no usage reported" && (input == nil || *input != 100) {
				t.Errorf("%s: %s: input tokens %v, want the turn's own 100", route.name, v.name, input)
			}
		}
	}
}

func TestAnUnknownEarlierTotalIsCountedOnceInTheLedger(t *testing.T) {
	c := newStandInClaude(t)
	c.uncapped = true
	c.ledgerTurn(t, standInResult(sessionA, 2, 100, listed(100, 2)), 0)
	c.ledgerTurn(t, standInResult(sessionA, 3, 100, listed(200, 3)), 0)
	if err := os.Remove(filepath.Join(c.dir, sessionCostFile)); err != nil {
		t.Fatal(err)
	}
	got, _ := c.ledgerTurn(t, standInResult(sessionA, 3.3, 100, listed(300, 3.3)), 0)
	wantLedgerCost(t, "the turn after the finished one is known", got, 0.3)

	if err := os.Remove(filepath.Join(c.dir, sessionCostFile)); err != nil {
		t.Fatal(err)
	}
	again, ok := NewClaude(config.Claude{CLI: c.cli, Workdir: c.bin}, c.dir).LatestLedgerTurnUsage()
	if !ok {
		t.Fatal("no usage")
	}
	wantLedgerCost(t, "no earlier total on disk", again.CostUSD, 3.3)
	got, _ = c.ledgerTurn(t, standInResult(sessionA, 3.7, 100, listed(400, 3.7)), 0)
	wantLedgerCost(t, "the turn after that", got, 0.4)
}

func TestASessionResetStartsTheLedgerCostAgain(t *testing.T) {
	c := newStandInClaude(t)
	c.uncapped = true
	c.ledgerTurn(t, standInResult(sessionA, 2, 100, listed(100, 2)), 0)
	if _, err := NewClaude(config.Claude{CLI: c.cli, Workdir: c.bin}, c.dir).ResetSession(); err != nil {
		t.Fatal(err)
	}
	got, _ := c.ledgerTurn(t, standInResult(sessionB, 2.5, 100, listed(5000, 2.5)), 0)
	wantLedgerCost(t, "a new session", got, 2.5)
}
