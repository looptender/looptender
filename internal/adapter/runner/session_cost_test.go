//go:build unix

package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/testexec"
)

func claudeResultWith(session, cost string, turnTokens, sessionTokens int) string {
	return fmt.Sprintf(`{"type":"result","subtype":"success","is_error":false,"session_id":%q%s,"usage":{"input_tokens":%d},"modelUsage":{"example-model":{"inputTokens":%d}}}`, session, cost, turnTokens, sessionTokens)
}

type standInModel struct {
	name   string
	tokens int
	usd    float64
	basis  string
}

func standInResult(session string, total float64, turnTokens int, models ...standInModel) string {
	var entries []string
	for _, m := range models {
		basis := ""
		if m.basis != "" {
			basis = fmt.Sprintf(`,"costBasis":%q`, m.basis)
		}
		entries = append(entries, fmt.Sprintf(`%q:{"inputTokens":%d,"costUSD":%v%s}`, m.name, m.tokens, m.usd, basis))
	}
	return fmt.Sprintf(`{"type":"result","subtype":"success","session_id":%q,"total_cost_usd":%v,"usage":{"input_tokens":%d},"modelUsage":{%s}}`, session, total, turnTokens, strings.Join(entries, ","))
}

type standInClaude struct {
	cli, bin, dir string
	version       string
	uncapped      bool
}

func newStandInClaude(t *testing.T) *standInClaude {
	t.Helper()
	c := &standInClaude{bin: t.TempDir(), dir: t.TempDir(), version: "2.1.346 (Claude Code)"}
	c.cli = filepath.Join(c.bin, "claude")
	testexec.Script(t, c.cli, "#!/bin/sh\nif [ \"$1\" = --version ]; then\n  cat '"+c.bin+"/version'\n  exit $(cat '"+c.bin+"/code')\nfi\ncat > /dev/null\ncat '"+c.bin+"/answer'\nexit $(cat '"+c.bin+"/exit')\n")
	return c
}

func (c *standInClaude) turn(t *testing.T, result string, exit int) adapter.TurnSpend {
	t.Helper()
	code := "0"
	if strings.HasPrefix(c.version, "fails ") {
		code = "1"
	}
	for name, text := range map[string]string{"answer": result + "\n", "version": strings.TrimPrefix(c.version, "fails ") + "\n", "code": code, "exit": fmt.Sprint(exit)} {
		if err := os.WriteFile(filepath.Join(c.bin, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h := NewClaude(config.Claude{CLI: c.cli, Workdir: c.bin}, c.dir)
	if !c.uncapped {
		h.CapTurn(5)
	}
	if err := h.Send(context.Background(), "example", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	waitForTurn(t, h)
	s, ok := NewClaude(config.Claude{CLI: c.cli, Workdir: c.bin}, c.dir).LatestTurnSpend()
	if !ok {
		t.Fatal("no spend reading")
	}
	return s
}

func wantSpend(t *testing.T, name string, s adapter.TurnSpend, cost float64, basis, counted string) {
	t.Helper()
	if s.CostUSD == nil {
		t.Errorf("%s: no cost", name)
		return
	}
	if math.Abs(*s.CostUSD-cost) > 1e-9 || s.Basis != basis || s.Counted != counted {
		t.Errorf("%s: %v %s %s, want %v %s %s", name, *s.CostUSD, s.Basis, s.Counted, cost, basis, counted)
	}
}

const (
	sessionA = "00000000-0000-4000-8000-000000000001"
	sessionB = "00000000-0000-4000-8000-000000000002"
)

func listed(tokens int, usd float64) standInModel {
	return standInModel{"example-model", tokens, usd, "list"}
}

func TestAResumedTurnCountsOnlyItsOwnCost(t *testing.T) {
	c := newStandInClaude(t)
	for _, v := range []struct {
		name, result string
		want         float64
		basis        string
		counted      string
	}{
		{"the first turn", standInResult(sessionA, 0.21, 100, listed(100, 0.21)), 0.21, decide.PriceListed, decide.CountedFirstTurn},
		{"a running total", standInResult(sessionA, 0.42, 100, listed(200, 0.42)), 0.21, decide.PriceListed, decide.CountedDifference},
		{"no cost reported", claudeResultWith(sessionA, ``, 100, 300), -1, "", ""},
		{"after an unknown turn", standInResult(sessionA, 0.9, 100, listed(400, 0.9)), 0.48, decide.PriceListed, decide.CountedDifference},
		{"nothing more spent", standInResult(sessionA, 0.9, 100, listed(500, 0.9)), 0, decide.PriceListed, decide.CountedDifference},
		{"a higher cost of its own, with tokens that do not add up", standInResult(sessionA, 1.5, 300, listed(700, 1.5)), 1.5, decide.PriceListed, decide.CountedTotalNotConfirmed},
		{"less than before", standInResult(sessionA, 0.3, 100, listed(900, 0.3)), 0.3, decide.PriceListed, decide.CountedTotalNotConfirmed},
		{"another session", standInResult(sessionB, 5, 100, listed(2000, 5)), 5, decide.PriceListed, decide.CountedTotalNotConfirmed},
		{"no models", `{"type":"result","subtype":"success","session_id":"` + sessionB + `","total_cost_usd":6,"usage":{"input_tokens":100}}`, 6, decide.PriceNotReported, decide.CountedTotalNotConfirmed},
		{"after no token counts", standInResult(sessionB, 7, 100, listed(3000, 7)), 7, decide.PriceListed, decide.CountedTotalNotConfirmed},
	} {
		s := c.turn(t, v.result, 0)
		if v.want < 0 {
			if s.CostUSD != nil || s.Basis != "" || s.Counted != "" {
				t.Errorf("%s: %+v", v.name, s)
			}
			continue
		}
		wantSpend(t, v.name, s, v.want, v.basis, v.counted)
	}
}

func TestATurnTheEndpointReportsNoUsageForHasAnUnknownCost(t *testing.T) {
	for _, v := range []struct {
		name, fields string
		noUsage      string
	}{
		{"no tokens, guessed price", `"subtype":"success","total_cost_usd":0,"usage":{"input_tokens":0,"output_tokens":0},"modelUsage":{"example-model":{"costUSD":0,"costBasis":"unknown"}}`, decide.NoUsage},
		{"no tokens, listed price", `"subtype":"success","total_cost_usd":0,"usage":{"input_tokens":0},"modelUsage":{"example-model":{"costUSD":0,"costBasis":"list"}}`, decide.NoUsage},
		{"no usage block", `"subtype":"success","total_cost_usd":0`, decide.NoUsage},
		{"a refusal without tokens", `"subtype":"success","stop_reason":"refusal","total_cost_usd":0,"usage":{"input_tokens":0}`, decide.NoUsage},
		{"tokens at a guessed zero", `"subtype":"success","total_cost_usd":0,"usage":{"input_tokens":1},"modelUsage":{"example-model":{"inputTokens":1,"costUSD":0,"costBasis":"unknown"}}`, ""},
		{"only output tokens", `"subtype":"success","total_cost_usd":0,"usage":{"output_tokens":1}`, ""},
		{"only cached tokens", `"subtype":"success","total_cost_usd":0,"usage":{"cache_read_input_tokens":1}`, ""},
		{"429 after answered requests", `"subtype":"success","is_error":true,"api_error_status":429,"total_cost_usd":0,"usage":{"input_tokens":0},"modelUsage":{"example-model":{"costUSD":0,"costBasis":"list"}}`, decide.NoUsageAfterError},
		{"turn limit after answered requests", `"subtype":"error_max_turns","is_error":true,"total_cost_usd":0,"usage":{"input_tokens":0},"modelUsage":{"example-model":{"costUSD":0,"costBasis":"unknown"}}`, decide.NoUsageAfterError},
		{"429 after requests with tokens", `"subtype":"success","is_error":true,"api_error_status":429,"total_cost_usd":0.1,"usage":{"input_tokens":100},"modelUsage":{"example-model":{"inputTokens":100,"costUSD":0.1,"costBasis":"list"}}`, ""},
		{"402 listing an earlier model", `"subtype":"success","is_error":true,"api_error_status":402,"total_cost_usd":0,"usage":{"input_tokens":0},"modelUsage":{"example-model":{"costUSD":0.2}}`, ""},
		{"402", `"subtype":"success","is_error":true,"api_error_status":402,"total_cost_usd":0,"usage":{"input_tokens":0},"modelUsage":{}`, ""},
		{"429", `"subtype":"success","is_error":true,"api_error_status":429,"total_cost_usd":0,"usage":{"input_tokens":0},"modelUsage":{}`, ""},
	} {
		s := newStandInClaude(t).turn(t, `{"type":"result","session_id":"`+sessionA+`",`+v.fields+`}`, 0)
		if s.NoUsage != v.noUsage || (s.CostUSD == nil) != (v.noUsage != "") {
			t.Errorf("%s: %+v", v.name, s)
		}
	}
	wantSpend(t, "tokens at zero without models", newStandInClaude(t).turn(t, `{"type":"result","subtype":"success","session_id":"`+sessionA+`","total_cost_usd":0,"usage":{"input_tokens":1},"modelUsage":null}`, 0), 0, decide.PriceNotReported, decide.CountedFirstTurn)
	c := newStandInClaude(t)
	c.turn(t, standInResult(sessionA, 0.2, 100, listed(100, 0.2)), 0)
	if s := c.turn(t, standInResult(sessionA, 0.2, 0, listed(100, 0.2)), 0); s.NoUsage != decide.NoUsage || s.CostUSD != nil {
		t.Errorf("a resumed turn without tokens: %+v", s)
	}
	wantSpend(t, "the turn after it", c.turn(t, standInResult(sessionA, 0.5, 100, listed(200, 0.5)), 0), 0.3, decide.PriceListed, decide.CountedDifference)
}

func TestAStoppedTurnsCostIsNotLostWhenTheNextTurnReportsNoUsage(t *testing.T) {
	c := newStandInClaude(t)
	c.turn(t, standInResult(sessionA, 0.2, 100, listed(100, 0.2)), 0)
	c.turn(t, "", 143)
	if s := c.turn(t, standInResult(sessionA, 0.5, 0, listed(200, 0.5)), 0); s.NoUsage != decide.NoUsage {
		t.Fatalf("%+v", s)
	}
	wantSpend(t, "the turn after both", c.turn(t, standInResult(sessionA, 0.6, 100, listed(300, 0.6)), 0), 0.4, decide.PriceListed, decide.CountedDifference)
}

func TestAVersionTheDeviceCheckHasNotCoveredIsCountedInFull(t *testing.T) {
	for _, version := range []string{"2.1.347 (Claude Code)", "2.1.3460 (Claude Code)", "2.1.346", "example 2.1.346 (Claude Code)", "fails 2.1.346 (Claude Code)", "", strings.Repeat("2.1.346 (Claude Code)\n", 20)} {
		c := newStandInClaude(t)
		c.version = version
		c.turn(t, standInResult(sessionA, 0.21, 100, listed(100, 0.21)), 0)
		s := c.turn(t, standInResult(sessionA, 0.42, 100, listed(1100, 0.42)), 0)
		wantSpend(t, fmt.Sprintf("version %.40q", version), s, 0.42, decide.PriceListed, decide.CountedVersionNotChecked)
	}
	c := newStandInClaude(t)
	c.uncapped = true
	c.turn(t, standInResult(sessionA, 0.21, 100, listed(100, 0.21)), 0)
	wantSpend(t, "no version read", c.turn(t, standInResult(sessionA, 0.42, 100, listed(200, 0.42)), 0), 0.42, decide.PriceListed, decide.CountedVersionNotChecked)
}

func TestAStoppedTurnsGuessStaysMarkedWhenItsCostArrivesWithTheNextTurn(t *testing.T) {
	const next = "example-next"
	for _, v := range []struct {
		name    string
		version string
		before  standInModel
		stopped standInModel
		counted string
		cost    float64
		want    string
	}{
		{"a model already known to be guessed", "", standInModel{"example-guessed", 100, 0.2, "unknown"}, standInModel{"example-guessed", 200, 0.4, ""}, decide.CountedDifference, 0.5, decide.PriceGuessed},
		{"the same, counted in full", "2.1.347 (Claude Code)", standInModel{"example-guessed", 100, 0.2, "unknown"}, standInModel{"example-guessed", 200, 0.4, ""}, decide.CountedVersionNotChecked, 0.7, decide.PriceGuessed},
		{"a model first used by the stopped turn", "", listed(100, 0.2), standInModel{"example-guessed", 100, 0.2, ""}, decide.CountedDifference, 0.5, decide.PriceNotReported},
		{"a listed model", "", listed(100, 0.2), standInModel{"example-model", 200, 0.4, ""}, decide.CountedDifference, 0.5, decide.PriceListed},
	} {
		c := newStandInClaude(t)
		if v.version != "" {
			c.version = v.version
		}
		c.turn(t, standInResult(sessionA, 0.2, 100, v.before), 0)
		if s := c.turn(t, "", 143); s.CostUSD != nil {
			t.Fatalf("%s: a stopped turn has a cost: %+v", v.name, s)
		}
		models, total := []standInModel{v.stopped, {next, 100, 0.3, "list"}}, v.stopped.usd+0.3
		if v.stopped.name != v.before.name {
			models, total = append(models, standInModel{v.before.name, 100, 0.2, ""}), total+0.2
		}
		wantSpend(t, v.name, c.turn(t, standInResult(sessionA, total, 100, models...), 0), v.cost, v.want, v.counted)
	}
}

func TestAnEarlierModelsGuessDoesNotMarkALaterTurnThatDidNotUseIt(t *testing.T) {
	c := newStandInClaude(t)
	guessed := standInModel{"example-guessed", 100, 0.2, "unknown"}
	wantSpend(t, "guessed", c.turn(t, standInResult(sessionA, 0.2, 100, guessed), 0), 0.2, decide.PriceGuessed, decide.CountedFirstTurn)
	guessed.basis = ""
	wantSpend(t, "listed", c.turn(t, standInResult(sessionA, 0.5, 100, guessed, standInModel{"example-next", 100, 0.3, "list"}), 0), 0.3, decide.PriceListed, decide.CountedDifference)
}

func TestAModelsGuessIsRememberedAcrossTurnsThatDidNotUseIt(t *testing.T) {
	c := newStandInClaude(t)
	guessed := standInModel{"example-guessed", 100, 0.2, "unknown"}
	c.turn(t, standInResult(sessionA, 0.2, 100, guessed), 0)
	guessed.basis = ""
	c.turn(t, standInResult(sessionA, 0.5, 100, guessed, listed(100, 0.3)), 0)
	c.turn(t, "", 143)
	guessed.tokens, guessed.usd = 200, 0.4
	wantSpend(t, "after a stopped turn", c.turn(t, standInResult(sessionA, 1, 100, guessed, listed(200, 0.6)), 0), 0.5, decide.PriceGuessed, decide.CountedDifference)
}

func TestAnEarlierTurnsVersionDoesNotVouchForTheNext(t *testing.T) {
	c := newStandInClaude(t)
	c.turn(t, standInResult(sessionA, 0.2, 100, listed(100, 0.2)), 0)
	c.turn(t, "", 143)
	c.uncapped = true
	wantSpend(t, "uncapped", c.turn(t, standInResult(sessionA, 0.5, 100, listed(200, 0.5)), 0), 0.5, decide.PriceListed, decide.CountedVersionNotChecked)
}

func TestAZeroCostKeepsItsPriceBasis(t *testing.T) {
	model := func(basis string) map[string]ModelCost { return map[string]ModelCost{"example-model": {Basis: basis}} }
	earlier := map[string]ModelCost{"example-earlier": {USD: 0.2, Basis: decide.PriceGuessed}}
	for _, c := range []struct {
		name          string
		models, known map[string]ModelCost
		want          string
	}{
		{"guessed", model(decide.PriceGuessed), nil, decide.PriceGuessed},
		{"no basis", model(""), nil, decide.PriceNotReported},
		{"listed", model(decide.PriceListed), nil, decide.PriceListed},
		{"no model used", map[string]ModelCost{}, nil, decide.PriceListed},
		{"models not reported", nil, nil, decide.PriceNotReported},
		{"resumed, guessed before", map[string]ModelCost{"example-earlier": {USD: 0.2}}, earlier, decide.PriceGuessed},
		{"resumed, no basis before", map[string]ModelCost{"example-model": {USD: 0.2}}, map[string]ModelCost{"example-model": {USD: 0.2}}, decide.PriceNotReported},
		{"resumed, another listed model now", map[string]ModelCost{"example-earlier": {USD: 0.2}, "example-model": {Basis: decide.PriceListed}}, earlier, decide.PriceListed},
		{"resumed, a new model without a basis", map[string]ModelCost{"example-earlier": {USD: 0.2, Basis: decide.PriceListed}, "example-model": {}}, map[string]ModelCost{"example-earlier": {USD: 0.2, Basis: decide.PriceListed}}, decide.PriceNotReported},
	} {
		if got := priceBasis(0, c.models, c.known, c.known); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestThePriceBasisOfATurnsOwnModels(t *testing.T) {
	for _, c := range []struct{ models, want string }{
		{`{"example-model":{"costUSD":0.2,"costBasis":"list"}}`, decide.PriceListed},
		{`{"example-model":{"costUSD":0.2,"costBasis":"unknown"}}`, decide.PriceGuessed},
		{`{"example-model":{"costUSD":0.1,"costBasis":"list"},"example-other":{"costUSD":0.1,"costBasis":"unknown"}}`, decide.PriceGuessed},
		{`{"example-model":{"costUSD":0.1,"costBasis":"list"},"example-other":{"costUSD":0.1}}`, decide.PriceNotReported},
		{`{"example-model":{"costUSD":0.2}}`, decide.PriceNotReported},
		{`{"example-model":{"costUSD":0.2,"costBasis":"example-new-basis"}}`, decide.PriceNotReported},
		{`{"example-model":{"costBasis":"list"}}`, decide.PriceNotReported},
		{`{"example-model":{"costUSD":0.1,"costBasis":"list"}}`, decide.PriceNotReported},
		{`{}`, decide.PriceNotReported},
		{`null`, decide.PriceNotReported},
		{`"unreadable"`, decide.PriceNotReported},
	} {
		r := claudeSpec.Read(Status{Phase: Finished, Stdout: []byte(`{"type":"result","subtype":"success","session_id":"example","total_cost_usd":0.2,"usage":{"input_tokens":100},"modelUsage":` + c.models + `}`)})
		if cost, basis, counted := (sessionCost{New: true}).turnCost(r, nil); cost == nil || *cost != 0.2 || basis != c.want || counted != decide.CountedFirstTurn {
			t.Errorf("%s: %v %s %s", c.models, cost, basis, counted)
		}
	}
}

func TestASendThatDoesNotStartLeavesTheLastTurnsCostAlone(t *testing.T) {
	c := newStandInClaude(t)
	for i := 1; i <= 2; i++ {
		c.turn(t, standInResult(sessionA, float64(i), 100, listed(100*i, float64(i))), 0)
	}
	h := NewClaude(config.Claude{CLI: c.cli, Workdir: c.bin}, c.dir)
	for i := 1; i <= 2; i++ {
		broken := NewClaude(config.Claude{CLI: c.cli, Workdir: filepath.Join(c.bin, "absent")}, c.dir)
		if err := broken.Send(context.Background(), "example", adapter.ModeAuto); err == nil {
			t.Fatal("a turn started in a folder that does not exist")
		}
		s, _ := h.LatestTurnSpend()
		wantSpend(t, fmt.Sprintf("after failed send %d", i), s, 1, decide.PriceListed, decide.CountedDifference)
	}
	b, err := os.ReadFile(filepath.Join(c.dir, sessionCostFile))
	var kept []sessionCost
	if err != nil || json.Unmarshal(b, &kept) != nil || len(kept) != 2 {
		t.Fatalf("%v %s", err, b)
	}
}

func waitForTurn(t *testing.T, h *Headless) {
	t.Helper()
	for until := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if running, err := h.TurnRunning(); err == nil && !running {
			return
		}
		if time.Now().After(until) {
			t.Fatal("the turn did not finish")
		}
	}
}

func capCrossed(session string, total float64, models ...standInModel) string {
	return strings.Replace(standInResult(session, total, 0, models...), `"subtype":"success"`, `"subtype":"error_max_budget_usd","is_error":true,"terminal_reason":"budget_exhausted"`, 1)
}

func TestATurnWhoseFirstRequestCrossesItsCapCountsItsCost(t *testing.T) {
	c := newStandInClaude(t)
	wantSpend(t, "a new session", c.turn(t, capCrossed(sessionA, 0.4, listed(1200, 0.4)), 1), 0.4, decide.PriceListed, decide.CountedFirstTurn)
	wantSpend(t, "the turn after it", c.turn(t, standInResult(sessionA, 0.61, 100, listed(1300, 0.61)), 0), 0.21, decide.PriceListed, decide.CountedDifference)
	wantSpend(t, "a resumed session", c.turn(t, capCrossed(sessionA, 1.01, listed(2500, 1.01)), 1), 0.4, decide.PriceListed, decide.CountedDifference)
	wantSpend(t, "a total that did not grow", c.turn(t, capCrossed(sessionA, 1.01, listed(2500, 1.01)), 1), 1.01, decide.PriceListed, decide.CountedTotalNotConfirmed)
	wantSpend(t, "tokens that did not grow", c.turn(t, capCrossed(sessionA, 1.5, listed(2500, 1.5)), 1), 1.5, decide.PriceListed, decide.CountedTotalNotConfirmed)
	wantSpend(t, "another session", c.turn(t, capCrossed(sessionB, 0.4, listed(9000, 0.4)), 1), 0.4, decide.PriceListed, decide.CountedTotalNotConfirmed)
	c.version = "2.1.347 (Claude Code)"
	wantSpend(t, "a version not checked", c.turn(t, capCrossed(sessionB, 0.8, listed(9900, 0.8)), 1), 0.8, decide.PriceListed, decide.CountedVersionNotChecked)
	wantSpend(t, "a guessed price", newStandInClaude(t).turn(t, capCrossed(sessionA, 0.4, standInModel{"example-model", 1200, 0.4, "unknown"}), 1), 0.4, decide.PriceGuessed, decide.CountedFirstTurn)
	for name, result := range map[string]string{
		"no token counts at all": capCrossed(sessionA, 0.4, listed(0, 0.4)),
		"no cost":                capCrossed(sessionA, 0, listed(1200, 0)),
		"another ending":         strings.Replace(capCrossed(sessionA, 0.4, listed(1200, 0.4)), "error_max_budget_usd", "error_max_turns", 1),
	} {
		if s := newStandInClaude(t).turn(t, result, 1); s.CostUSD != nil || s.NoUsage != decide.NoUsageAfterError {
			t.Errorf("%s: %+v", name, s)
		}
	}
}

func TestAnAccountWithoutCreditReadsLikeAnyOtherBadRequest(t *testing.T) {
	answer := func(text string) Reading {
		return claudeSpec.Read(Status{ExitCode: 1, Stdout: []byte(`{"type":"result","subtype":"success","is_error":true,"api_error_status":400,"api_error_type":"invalid_request_error","terminal_reason":"api_error","stop_reason":"stop_sequence","session_id":"` + sessionA + `","total_cost_usd":0,"usage":{"input_tokens":0},"modelUsage":{},"result":"` + text + `"}`)})
	}
	for _, text := range []string{"Credit balance is too low", "API Error: 400 example message"} {
		if r := answer(text); r.Class != decide.ErrUnknown || r.Completed || r.NoUsage != "" || r.CostUSD == nil || *r.CostUSD != 0 {
			t.Errorf("%q: %+v", text, r)
		}
	}
}
