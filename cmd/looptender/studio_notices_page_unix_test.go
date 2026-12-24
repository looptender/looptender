//go:build unix

package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
)

func TestPinnedStudioShowsTheServedNotices(t *testing.T) {
	node, jsdom := studioPageTools(t)
	w, d := newStudioWorld(t, "")
	first := w.pageFixture(t, "settings", dockNow, nil)
	before := noticesIn(t, w.mustGet(t, studioSnapshotPath))

	f, err := registry.Load(d.directory)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(f.Entries, func(e registry.Entry) bool { return e.Loop == "docs-site-refresh" })
	if i < 0 {
		t.Fatal("no loop to hold")
	}
	if _, err := control.Update(f.Entries[i].StateDir, func(c *control.File) { c.AwaitingUser = true }); err != nil {
		t.Fatal(err)
	}
	w.h.studio.forget()
	served := w.mustGet(t, studioSnapshotPath)
	var fresh []studioNotice
	for _, n := range noticesIn(t, served) {
		if !slices.ContainsFunc(before, func(b studioNotice) bool { return b.ID == n.ID }) {
			fresh = append(fresh, n)
		}
	}
	if len(fresh) != 1 || fresh[0].Kind != noticeNeedsYou {
		t.Fatalf("holding the loop makes %+v", fresh)
	}

	var settings map[string]any
	if err := json.Unmarshal(w.mustGet(t, studioSettingsPath), &settings); err != nil {
		t.Fatal(err)
	}
	settings["notifications"].(map[string]any)["browser"] = true
	settingsRaw, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	base := w.h.state.pagePath()
	first["replies"] = map[string]json.RawMessage{base + studioSnapshotPath: served, base + studioSettingsPath: settingsRaw}
	first["later"] = string(w.mustGet(t, studioPagePrefix+"settings"))
	var shown struct {
		Before int      `json:"before"`
		Posted []string `json:"posted"`
		Recent []string `json:"recent"`
		Errors []string `json:"errors"`
	}
	runStudioPage(t, node, jsdom, "studio_notices.mjs", first, &shown)
	if len(shown.Errors) != 0 {
		t.Fatalf("the pinned Studio page threw: %v", shown.Errors)
	}
	if shown.Before != 0 || !slices.Equal(shown.Posted, []string{fresh[0].Text}) {
		t.Errorf("%d notifications at load, then %q; want none, then %q", shown.Before, shown.Posted, fresh[0].Text)
	}
	var want []string
	for _, n := range noticesIn(t, served) {
		want = append(want, n.Text)
	}
	slices.Sort(want)
	slices.Sort(shown.Recent)
	if !slices.Equal(shown.Recent, want) {
		t.Errorf("recent notices %q, want %q", shown.Recent, want)
	}
	if strings.Contains(strings.Join(append(shown.Recent, shown.Posted...), " "), "docs-site-refresh") {
		t.Error("a notice names a loop with identifiers hidden")
	}
}
