//go:build unix

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

const ownSwitchAtRoutes = `  - id: own-exact-secret
    adapter: bb
    provider: codex
    group: grp-own-exact
    switch_at: 0.855
    bb:
      thread: thr_example_own_secret
      model: gpt-5-codex-mini
  - id: own-off-secret
    adapter: bb
    provider: claude-code
    group: grp-own-off
    switch_at: 0.6
    disabled: true
    bb:
      thread: thr_example_own_secret
      model: claude-haiku-4-5
`

func TestPinnedStudioSetsAndClearsSwitchAtOnALoopsOwnList(t *testing.T) {
	node, jsdom := studioPageTools(t)
	fx := setupStudioRoutesFixture(t, true, false, true)
	listPath := filepath.Join(filepath.Dir(fx.ownCfgPath), "fallbacks.yaml")
	read := func(path string) string {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if err := os.WriteFile(listPath, []byte(read(listPath)+ownSwitchAtRoutes), 0o600); err != nil {
		t.Fatal(err)
	}
	loopConfig, standard := read(fx.ownCfgPath), read(fx.routesPath)
	base := fx.w.h.state.pagePath()

	for _, step := range []struct {
		typed, switchAt, summary string
		saved                    []string
		want                     float64
	}{
		{"70", `{"own-backup-secret":0.7,"own-exact-secret":0.855,"own-off-secret":0.6}`, "75% → 70%.", []string{"75", "86", "60"}, 0.7},
		{"", `{"own-exact-secret":0.855,"own-off-secret":0.6}`, "70% → no early switch.", []string{"70", "86", "60"}, 0},
	} {
		want, err := config.LoadFallbacks(listPath)
		if err != nil {
			t.Fatal(err)
		}
		want.Candidates[0].SwitchAt = step.want
		served := fx.w.mustGet(t, studioRoutesPath+"?identifiers=1")
		var doc studioRoutes
		if err := json.Unmarshal(served, &doc); err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(doc.Loops, func(l studioLoopRoutes) bool { return l.Key == fx.ownLoopKey })
		if i < 0 {
			t.Fatalf("no loop with its own list: %s", served)
		}
		own := doc.Loops[i]
		prepare := fmt.Sprintf(`{"action":"ladder","loop":%q,"order":[%q,"own-backup-secret","own-exact-secret","own-off-secret"],"disabled":["own-off-secret"],"switchAt":%s,"expectedRevision":%q}`, own.Key, own.First.ID, step.switchAt, own.Revision)
		confirm := fmt.Sprintf(`{"action":"ladder","loop":%q}`, own.Key)
		code, review, raw := studioRoutesPost(fx, "prepare", prepare, studioRoutesInfoForm(t, fx))
		if code != http.StatusOK || review.Preview == nil {
			t.Fatalf("prepare = %d %s", code, raw)
		}
		studioValidateServed(t, "changeReply", []byte(raw))

		args, err := json.Marshal(map[string]any{"loop": own.Key, "rank": own.Routes[0].Rank, "value": step.typed})
		if err != nil {
			t.Fatal(err)
		}
		var shown struct {
			Saved   []string `json:"saved"`
			Summary string   `json:"summary"`
			Posted  []struct {
				Path string          `json:"path"`
				Body json.RawMessage `json:"body"`
			} `json:"posted"`
			Errors []string `json:"errors"`
		}
		runStudioPage(t, node, jsdom, "studio_own_switch_at.mjs", fx.w.pageFixture(t, "routes", fx.now, map[string]json.RawMessage{
			base + studioAPIPrefix:                          fx.w.mustGet(t, studioAPIPrefix),
			base + studioRoutesPath:                         served,
			base + studioPagePrefix + "loops":               fx.w.mustGet(t, studioPagePrefix+"loops"),
			"POST " + base + studioRoutesPrefix + "prepare": json.RawMessage(raw),
		}), &shown, string(args))
		if len(shown.Errors) != 0 {
			t.Fatalf("the pinned Studio page threw: %v", shown.Errors)
		}
		if !slices.Equal(shown.Saved, step.saved) || !strings.Contains(shown.Summary, step.summary) {
			t.Errorf("typing %q: fields %q, review %q; want fields %q, review with %q", step.typed, shown.Saved, shown.Summary, step.saved, step.summary)
		}
		for n, sent := range []struct{ step, body string }{{"prepare", prepare}, {"confirm", confirm}} {
			if len(shown.Posted) != 2 || shown.Posted[n].Path != base+studioRoutesPrefix+sent.step || !sameJSON(t, shown.Posted[n].Body, []byte(sent.body)) {
				t.Fatalf("the page sent %+v, want %s with %s", shown.Posted, sent.step, sent.body)
			}
		}

		code, done, raw := studioRoutesPost(fx, "confirm", confirm, review.Preview.Form)
		if code != http.StatusOK || done.Result == nil || done.Result.Outcome != "done" {
			t.Fatalf("confirm = %d %s", code, raw)
		}
		got, err := config.LoadFallbacks(listPath)
		if err != nil {
			t.Fatal(err)
		}
		if got.Redundancy != want.Redundancy || got.Probe != want.Probe || !reflect.DeepEqual(got.Candidates, want.Candidates) {
			t.Errorf("typing %q must change only the first fallback's switch_at, to %v:\n%s", step.typed, step.want, read(listPath))
		}
		if n := strings.Count(read(listPath), "switch_at:"); step.want == 0 && n != 2 {
			t.Errorf("clearing left %d switch_at lines, want 2:\n%s", n, read(listPath))
		}
		if read(fx.ownCfgPath) != loopConfig || read(fx.routesPath) != standard {
			t.Errorf("typing %q changed looptender.yaml or the standard list", step.typed)
		}
	}
}
