package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accountuse"
)

type unreachableProbe struct{ countingProbe }

func (p *unreachableProbe) Machine(context.Context, ...string) error {
	p.machine++
	return errors.New("example exit 127")
}

func TestBBSettingsSayWhyTheyWereNotRead(t *testing.T) {
	prevProbe, prevState := newBBSettingsProbe, bbSettingsState.snap
	t.Cleanup(func() { newBBSettingsProbe, bbSettingsState.snap = prevProbe, prevState })
	t0 := time.Date(2030, 6, 10, 12, 0, 0, 0, time.UTC)
	refs := []bbThreadRef{{CLI: "bb", Thread: "thr_example_a"}, {CLI: "/example/other/bb", Thread: "thr_example_b"}, {CLI: "bb", Thread: "thr_example_c"}}

	newBBSettingsProbe = func(bbProgram) bbSettingsProbe { return &unreachableProbe{} }
	bbSettingsState.snap = nil
	got := bbLoginSettingsFromBB(refs, t0, true)
	if got["thr_example_a"].Readable || got["thr_example_a"].Unread != accountuse.ReasonBBUnreachable {
		t.Fatalf("a bb that cannot run: %+v", got["thr_example_a"])
	}
	if got["thr_example_b"].Unread != accountuse.ReasonBBSettingsUnverified {
		t.Fatalf("a thread on another program: %+v", got["thr_example_b"])
	}

	newBBSettingsProbe = func(bbProgram) bbSettingsProbe { return &countingProbe{fail: map[string]bool{"thr_example_c": true}} }
	bbSettingsState.snap = nil
	got = bbLoginSettingsFromBB(refs, t0, false)
	if got["thr_example_a"].Readable || got["thr_example_a"].Unread != accountuse.ReasonBBReadPending {
		t.Fatalf("the first read that does not wait: %+v", got["thr_example_a"])
	}
	waitForBBSettingsRead(t, t0)
	got = bbLoginSettingsFromBB(refs, t0.Add(time.Second), false)
	if !got["thr_example_a"].Readable || got["thr_example_a"].Unread != "" {
		t.Fatalf("after the read lands: %+v", got["thr_example_a"])
	}
	if got["thr_example_c"].Readable || got["thr_example_c"].Unread != "" {
		t.Fatalf("a thread BB did not list stays unverified: %+v", got["thr_example_c"])
	}
}

func TestStudioProviderLineCarriesWhyEachLoopIsUnknown(t *testing.T) {
	now := time.Date(2030, 6, 10, 12, 0, 0, 0, time.UTC)
	out := studioAccounts{Items: []studioAccount{
		{ID: "acct-claude", Label: "Example studio", Provider: "claude-code"},
		{ID: "acct-codex", Label: "Example workshop", Provider: "codex"},
		{ID: "acct-agy", Label: "Example annex", Provider: "antigravity"},
	}}
	unknown := []accountuse.LoopUse{
		{Loop: "loop-b", Provider: "claude-code", Reason: "no_entry"},
		{Loop: "loop-a", Provider: "claude-code", Reason: "no_entry"},
		{Loop: "loop-c", Provider: "claude", Reason: "stale"},
		{Loop: "loop-d", Provider: "codex", Reason: accountuse.ReasonBBUnreachable},
		{Loop: "loop-e", Provider: "codex", Reason: "example_new_reason"},
	}
	studioPlaceAccounts(&out, nil, studioLoopsRead{unknown: unknown, all: true}, nil, now)
	by := map[string]studioProviderUse{}
	for _, pu := range out.Providers {
		by[pu.Provider] = pu
	}
	claude := by["claude-code"]
	if claude.Text != "In use: unknown (no saved account: 2 loops; observation too old: 1 loop). Next: unknown." {
		t.Fatalf("Claude Code line %q", claude.Text)
	}
	if len(claude.Unknown) != 3 || claude.Unknown[0].Loop != "loop-a" || claude.Unknown[0].Reason != "no_entry" || claude.Unknown[0].Label != "no saved account" || claude.Unknown[0].Detail == "" {
		t.Fatalf("Claude Code unknown loops %+v", claude.Unknown)
	}
	codex := by["codex"]
	if !strings.Contains(codex.Text, "BB not read: 1 loop") || !strings.Contains(codex.Text, "example_new_reason: 1 loop") {
		t.Fatalf("Codex line %q", codex.Text)
	}
	if codex.Unknown[1].Reason != "example_new_reason" || codex.Unknown[1].Detail != "" {
		t.Fatalf("an unlabelled reason %+v", codex.Unknown[1])
	}
	for _, pu := range out.Providers {
		body, err := json.Marshal(pu)
		if err != nil {
			t.Fatal(err)
		}
		studioValidateServed(t, "providerUse", body)
	}
	agy := by["antigravity"]
	if !agy.NoLoops || agy.Text != "In use: no loop runs on it. Next: unknown." || len(agy.Unknown) != 0 {
		t.Fatalf("Antigravity %+v", agy)
	}

	out = studioAccounts{Items: []studioAccount{{ID: "acct-agy", Label: "Example annex", Provider: "antigravity"}}}
	studioPlaceAccounts(&out, nil, studioLoopsRead{}, nil, now)
	if pu := out.Providers[0]; pu.NoLoops || pu.Text != "In use: unknown. Next: unknown." {
		t.Fatalf("a read that did not see every loop must not say none runs: %+v", pu)
	}
}

func TestStudioLabelsEveryPlacementReason(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "internal", "accountuse", "accountuse.go"))
	if err != nil {
		t.Fatal(err)
	}
	reasons := regexp.MustCompile(`unknownReason: "([a-z_]+)"`).FindAllStringSubmatch(string(src), -1)
	if len(reasons) < 10 {
		t.Fatalf("found only %d placement reasons", len(reasons))
	}
	for _, reason := range append([]string{accountuse.ReasonBBReadPending, accountuse.ReasonBBUnreachable, accountuse.ReasonBBSettingsUnverified}, func() []string {
		var out []string
		for _, m := range reasons {
			out = append(out, m[1])
		}
		return out
	}()...) {
		if _, ok := studioUnknownReasons[reason]; !ok {
			t.Errorf("%s has no label in Studio", reason)
		}
	}
}
