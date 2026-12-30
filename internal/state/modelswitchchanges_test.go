package state

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

func TestModelSwitchChangesKeepTheLastTwenty(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 3, 6, 9, 0, 0, 0, time.UTC)
	for i := range ModelSwitchChangesLimit + 3 {
		if err := RecordModelSwitchChange(dir, ModelSwitchChange{At: at.Add(time.Duration(i) * time.Minute), ID: fmt.Sprintf("ms-%d", i), State: decide.SwitchInForce, Model: "example-large"}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := LoadModelSwitchChanges(dir)
	if err != nil || len(got) != ModelSwitchChangesLimit || got[0].ID != "ms-3" {
		t.Fatalf("%d %v", len(got), err)
	}
	if err := os.WriteFile(filepath.Join(dir, ModelSwitchChangesName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadModelSwitchChanges(dir); err == nil {
		t.Fatal("a damaged list was read")
	}
}

func TestAReplacementKeepsTheFirstBeforeValue(t *testing.T) {
	at := time.Date(2026, 3, 6, 9, 0, 0, 0, time.UTC)
	terms := func(id, model string, from time.Time) ModelSwitchTerms {
		return ModelSwitchTerms{Version: 1, ID: id, Route: Primary, Provider: "claude-code", Set: ModelSwitchValues{Model: model}, By: ModelSwitchByCommand, ConfirmedAt: from, EndsAt: from.Add(time.Hour)}
	}
	first := ModelSwitch{ModelSwitchTerms: terms("ms-1", "example-large", at), State: decide.SwitchInForce, AppliedAt: at,
		BeforeModel: &ModelSwitchBefore{Value: "example-medium", Source: SwitchBeforeObserved}}
	next := first.ReplacedBy(ModelSwitchRequest{terms("ms-2", "example-small", at.Add(time.Minute))})
	if !next.valid() || next.State != decide.SwitchPending || next.ReplacedModel != "example-large" || next.BeforeModel == nil || next.BeforeModel.Value != "example-medium" {
		t.Fatalf("%+v", next)
	}
	dir := t.TempDir()
	if err := SaveModelSwitch(dir, next); err != nil {
		t.Fatal(err)
	}
	if !ModelSwitchClaims(dir, Primary) || ModelSwitchClaims(dir, "elsewhere") {
		t.Fatal("claims the wrong route")
	}
	if err := os.WriteFile(filepath.Join(dir, ModelSwitchName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !ModelSwitchClaims(dir, "elsewhere") {
		t.Fatal("an unreadable record was read as no switch")
	}
}
