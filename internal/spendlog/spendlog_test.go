package spendlog

import (
	"errors"
	"github.com/looptender/looptender/internal/adapter"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

var at = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

func usd(v float64) *float64 { return &v }

func edit(t *testing.T, dir string, change func(*File) error) File {
	t.Helper()
	f, err := Update(dir, change)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestSettleCountsATurnOnce(t *testing.T) {
	dir := t.TempDir()
	var id string
	edit(t, dir, func(f *File) (err error) { id, err = f.Begin("example-gateway", at); return err })
	for range 3 {
		edit(t, dir, func(f *File) error {
			return f.Settle("example-gateway", spentTurn("a", at.Add(time.Minute), usd(1.5)), at.Add(time.Hour))
		})
	}
	f, err := Load(dir)
	if err != nil || len(f.Turns) != 1 || f.Turns[0].ID != id || f.Turns[0].Open || !f.Turns[0].At.Equal(at.Add(time.Minute)) {
		t.Fatalf("%+v %v", f, err)
	}
	if d := decide.SumSpend(f.Records(""), at.Add(time.Hour)); d.Loop != 1.5 || len(d.Unknown) != 0 || d.ClockBehind {
		t.Fatalf("%+v", d)
	}
}

func TestSettleNeverDatesATurnAfterTheCheck(t *testing.T) {
	f := File{Version: 1}
	f.Settle("example-gateway", spentTurn("a", at.Add(time.Second), usd(1)), at)
	if decide.SumSpend(f.Records(""), at).ClockBehind {
		t.Fatalf("%+v", f)
	}
}

func TestAnEarlierTurnDoesNotSettleALostOne(t *testing.T) {
	f := File{Version: 1}
	f.Settle("example-gateway", spentTurn("a", at, usd(1)), at)
	f.Begin("example-gateway", at.Add(time.Minute))
	f.Settle("example-gateway", spentTurn("a", at, usd(1)), at.Add(time.Hour))
	if d := decide.SumSpend(f.Records(""), at.Add(time.Hour)); !d.Unknown["example-gateway"] || d.Loop != 1 {
		t.Fatalf("%+v", d)
	}
}

func TestClearAnswersOneUnknownTurn(t *testing.T) {
	f := File{Version: 1}
	f.Settle("example-gateway", spentTurn("a", at, nil), at)
	f.Settle("example-gateway", spentTurn("b", at, nil), at)
	f.Settle("example-gateway", spentTurn("c", at, usd(2)), at)
	if _, err := f.Clear(f.Turns[2].ID, at); !errors.Is(err, ErrNoUnknownTurn) {
		t.Fatalf("a known turn was cleared: %v", err)
	}
	if _, err := f.Clear(f.Turns[0].ID, at); err != nil {
		t.Fatal(err)
	}
	if u := f.Unanswered(at.AddDate(0, 1, 0)); len(u) != 1 || u[0].Turn != "b" || !decide.SumSpend(f.Records(""), at).Unknown["example-gateway"] {
		t.Fatalf("%+v", u)
	}
	f.Clear(f.Turns[1].ID, at)
	if decide.SumSpend(f.Records(""), at).Unknown["example-gateway"] {
		t.Fatal("still unknown")
	}
}

func TestOnlyTheRunningRoutesOpenTurnIsSetAside(t *testing.T) {
	f := File{Version: 1}
	f.Begin("example-gateway", at)
	f.Begin("example-anthropic-key", at)
	d := decide.SumSpend(f.Records(f.RunningTurn("example-gateway", "")), at)
	if d.Unknown["example-gateway"] || !d.Unknown["example-anthropic-key"] {
		t.Fatalf("%+v", d)
	}
}

func TestAGuessedPriceStaysInTheRecordAndStillCounts(t *testing.T) {
	dir := t.TempDir()
	edit(t, dir, func(f *File) error { return f.Settle("example-gateway", guessedTurn("a", at, usd(1), true), at) })
	edit(t, dir, func(f *File) error { return f.Settle("example-gateway", guessedTurn("b", at, nil, true), at) })
	f, err := Load(dir)
	if err != nil || f.Turns[0].Basis != decide.PriceGuessed || f.Turns[0].Counted != decide.CountedFirstTurn || f.Turns[1].Basis != "" || f.Turns[1].Counted != "" {
		t.Fatalf("%+v %v", f, err)
	}
	if d := decide.SumSpend(f.Records(""), at); d.Loop != 1 {
		t.Fatalf("%+v", d)
	}
}

func TestAnOlderLostTurnIsNotSetAsideWithTheRunningOne(t *testing.T) {
	f := File{Version: 1}
	lost, _ := f.Begin("example-gateway", at)
	tagged, _ := f.Begin("example-gateway", at.Add(time.Hour))
	f.Tag(tagged, "example-turn")
	untagged, _ := f.Begin("example-gateway", at.Add(2*time.Hour))
	for turn, want := range map[string]string{"example-turn": tagged, "another-turn": untagged, "": untagged} {
		if got := f.RunningTurn("example-gateway", turn); got != want {
			t.Errorf("running %q: %s, want %s", turn, got, want)
		}
	}
	f.Drop(untagged)
	if d := decide.SumSpend(f.Records(f.RunningTurn("example-gateway", "example-turn")), at); !d.Unknown["example-gateway"] {
		t.Fatal("the lost turn is hidden by the running one")
	}
	f.Clear(lost, at)
	if d := decide.SumSpend(f.Records(f.RunningTurn("example-gateway", "example-turn")), at); d.Unknown["example-gateway"] {
		t.Fatal("the running turn is not set aside")
	}
}

func TestOldTurnsArePruned(t *testing.T) {
	defer func(n int) { keepTurns = n }(keepTurns)
	keepTurns = 1
	dir := t.TempDir()
	edit(t, dir, func(f *File) error {
		return f.Settle("example-gateway", spentTurn("a", at.Add(-keepFor-time.Hour), usd(1)), at)
	})
	f := edit(t, dir, func(f *File) error { return f.Settle("example-gateway", spentTurn("b", at, usd(1)), at) })
	if len(f.Turns) != 1 || f.Turns[0].Turn != "b" {
		t.Fatalf("%+v", f)
	}
}

func TestATurnThatEndedBeforeALostOneStartedNeverSettlesIt(t *testing.T) {
	f := File{Version: 1}
	f.Begin("example-gateway", at)
	f.Settle("example-gateway", spentTurn("older", at.Add(-time.Minute), usd(0)), at.Add(time.Hour))
	if d := decide.SumSpend(f.Records(""), at.Add(time.Hour)); !d.Unknown["example-gateway"] || len(f.Turns) != 2 {
		t.Fatalf("%+v", f)
	}
}

func TestATurnWithNoEndTimeKeepsTheRecordReadable(t *testing.T) {
	dir := t.TempDir()
	edit(t, dir, func(f *File) error { return f.Settle("example-gateway", spentTurn("a", time.Time{}, usd(1)), at) })
	if f, err := Load(dir); err != nil || !f.Turns[0].At.Equal(at) {
		t.Fatalf("%+v %v", f, err)
	}
}

func TestAClearedTurnStillCountsItsCostWhenItArrives(t *testing.T) {
	f := File{Version: 1}
	id, _ := f.Begin("example-gateway", at)
	f.Tag(id, "a")
	if _, err := f.Clear(id, at); err != nil {
		t.Fatal(err)
	}
	f.Settle("example-gateway", spentTurn("a", at.Add(time.Minute), usd(3)), at.Add(time.Hour))
	if d := decide.SumSpend(f.Records(""), at.Add(time.Hour)); d.Loop != 3 || len(d.Unknown) != 0 {
		t.Fatalf("%+v", d)
	}
}

func TestLoadRefusesARecordItCannotTrust(t *testing.T) {
	for name, body := range map[string]string{
		"not JSON":      `{`,
		"newer version": `{"version":2,"turns":[]}`,
		"unknown field": `{"version":1,"turns":[],"extra":1}`,
		"negative cost": `{"version":1,"turns":[{"id":"a","route":"r","at":"2026-12-14T00:00:00Z","estimatedCostUsd":-5}]}`,
		"repeated ID":   `{"version":1,"turns":[{"id":"a","route":"r","at":"2026-12-14T00:00:00Z"},{"id":"a","route":"r","at":"2026-12-14T00:00:00Z"}]}`,
		"no time":       `{"version":1,"turns":[{"id":"a","route":"r"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, FileName), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(dir); !errors.Is(err, ErrUnreadable) {
				t.Fatalf("err %v", err)
			}
			if _, err := Update(dir, func(*File) error { return nil }); !errors.Is(err, ErrUnreadable) {
				t.Fatalf("an unreadable record was replaced: %v", err)
			}
		})
	}
}

func TestAnUnknownTurnIsNeverPruned(t *testing.T) {
	defer func(n int) { keepTurns = n }(keepTurns)
	keepTurns = 1
	dir := t.TempDir()
	edit(t, dir, func(f *File) error {
		return f.Settle("example-gateway", spentTurn("a", at.Add(-keepFor-time.Hour), nil), at)
	})
	f := edit(t, dir, func(f *File) error { return f.Settle("example-gateway", spentTurn("b", at, usd(1)), at) })
	if len(f.Turns) != 2 || len(f.Unanswered(at)) != 1 {
		t.Fatalf("%+v", f)
	}
}

func TestATurnDatedAheadKeepsTodaysSpendAndCanBeAnswered(t *testing.T) {
	for _, cost := range []*float64{usd(0.05), nil} {
		dir := t.TempDir()
		edit(t, dir, func(f *File) error { return f.Settle("example-gateway", spentTurn("today", at, usd(4.9)), at) })
		ahead := at.AddDate(0, 0, 400)
		f := edit(t, dir, func(f *File) error { return f.Settle("example-gateway", spentTurn("ahead", ahead, cost), ahead) })
		now := at.Add(time.Hour)
		if d := decide.SumSpend(f.Records(""), now); !d.ClockBehind || len(f.Turns) != 2 {
			t.Fatalf("%+v", f)
		}
		open := f.Unanswered(now)
		if len(open) != 1 || open[0].Turn != "ahead" {
			t.Fatalf("%+v", open)
		}
		f = edit(t, dir, func(f *File) error { _, err := f.Clear(open[0].ID, now); return err })
		want := 4.9
		if cost != nil {
			want += *cost
		}
		if d := decide.SumSpend(f.Records(""), now); d.ClockBehind || d.Day != "2026-12-14" || d.Loop != want || len(d.Unknown) != 0 {
			t.Fatalf("%+v", d)
		}
	}
}

func TestAClearingIsDroppedWhenTheTurnThenEndsWithNoCost(t *testing.T) {
	f := File{Version: 1}
	id, _ := f.Begin("example-gateway", at)
	f.Tag(id, "a")
	f.Clear(id, at)
	f.Settle("example-gateway", spentTurn("a", at.Add(time.Minute), nil), at.Add(time.Hour))
	if !decide.SumSpend(f.Records(""), at.Add(time.Hour)).Unknown["example-gateway"] {
		t.Fatalf("%+v", f)
	}
}

func TestAClearedLostTurnIsNotSettledByALaterOne(t *testing.T) {
	f := File{Version: 1}
	id, _ := f.Begin("example-gateway", at)
	f.Clear(id, at)
	f.Settle("example-gateway", spentTurn("later", at.Add(time.Hour), nil), at.Add(time.Hour))
	if len(f.Turns) != 2 || f.Turns[0].Turn != "" {
		t.Fatalf("%+v", f)
	}
}

func spentTurn(id string, ended time.Time, cost *float64) adapter.TurnSpend {
	return adapter.TurnSpend{ID: id, EndedAt: ended, CostUSD: cost, Basis: decide.PriceListed, Counted: decide.CountedFirstTurn}
}

func guessedTurn(id string, ended time.Time, cost *float64, guessed bool) adapter.TurnSpend {
	s := spentTurn(id, ended, cost)
	if guessed {
		s.Basis = decide.PriceGuessed
	}
	return s
}
