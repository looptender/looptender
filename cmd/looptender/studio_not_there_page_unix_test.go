//go:build darwin || linux

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender-studio/studio"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/nativelane"
)

func TestPinnedStudioMemoryPageDropsAStoreAPersonUnlinked(t *testing.T) {
	const (
		decision = `<span class="decision-title">`
		badge    = `data-badge="due" hidden>`
		none     = "There is no memory store."
		noAlpha  = "There is no memory store named alpha-project."
	)
	x := newNotThereFixture(t)
	dir := x.link(t, 0, "alpha-project")
	x.link(t, 1, "beta-project")
	m := newStudioMemory(x.registryDir, nil)
	pages := studio.New(unreadPageBackend{m})
	page := func(path string) string {
		t.Helper()
		m.at = time.Time{}
		return unreadPageFrom(t, pages, path)
	}
	unlink := func(loop int) {
		t.Helper()
		if err := control.ClearMemoryDir(x.entries[loop].StateDir); err != nil {
			t.Fatal(err)
		}
	}
	const alpha = "/memory?project=alpha-project"
	gone := map[string]int{decision: 0, "Not current": 0, "Try again": 0, `role="alert"`: 0}

	unreadPageHas(t, page(alpha), map[string]int{decision: 1, "Not current": 0, noAlpha: 0})
	notThereMove(t, dir)
	unreadPageHas(t, page(alpha), map[string]int{decision: 1, "Can't read decisions. Not current; last read": 1, noAlpha: 0})

	unlink(0)
	body := page(alpha)
	unreadPageHas(t, body, gone)
	unreadPageHas(t, body, map[string]int{noAlpha: 1, "Open Memory": 1})
	unreadPageHas(t, page("/memory?project=beta-project"), map[string]int{decision: 1, "Not current": 0})

	unlink(1)
	for _, path := range []string{"/memory", alpha, "/memory?project=beta-project"} {
		body := page(path)
		unreadPageHas(t, body, gone)
		unreadPageHas(t, body, map[string]int{none: 1, "Open Memory": 0, badge: 1})
	}
}

func TestPinnedStudioSaysThereIsNoSharedRulesFile(t *testing.T) {
	const (
		missing = "There is no shared rules file."
		title   = "Shared rules — example projects"
	)
	root, cortex := studioSharedTestRoot(t)
	registryDir := dockScratch(t, root, dockNow)
	file := filepath.Join(cortex, "shared", "memory", "RULES.md")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	notThereWrite(t, file, studioSharedRulesFixture)
	pages := studio.New(unreadPageBackend{newStudioMemory(registryDir, nil)})
	if body := unreadPageFrom(t, pages, "/memory?shared=1"); strings.Count(body, title) == 0 || strings.Count(body, missing) != 0 {
		t.Fatalf("the shared rules are not shown: %s", body)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	unreadPageHas(t, unreadPageFrom(t, pages, "/memory?shared=1"), map[string]int{missing: 1, title: 0, "Not current": 0, "Try again": 0})
}

type frozenWorkBackend struct {
	remoteStudioBackend
	snap json.RawMessage
}

func (b frozenWorkBackend) Snapshot(context.Context) (json.RawMessage, error) { return b.snap, nil }

func TestPinnedStudioSaysALaneIsGoneOnlyWhenCoreHasNoRecordOfIt(t *testing.T) {
	const (
		gone   = "Looptender has no record of this lane now."
		report = "Opened a fictional pull request."
	)
	x := newNotThereFixture(t)
	entry := x.entries[0]
	writeStudioLanes(t, entry.StateDir, []nativelane.Lane{{ID: "docs-page", Loop: entry.Loop, Route: "claude-b", Adapter: "claude-code",
		Backend: nativelane.BackendHeadless, Repo: "/private/example/app", Base: "origin/main", Branch: "lt/docs-page", Worktree: "/private/example/wt",
		SpawnedAt: dockNow, State: nativelane.Settled, Outcome: "complete", SettledAt: &dockNow}})
	writeStudioLaneFile(t, entry.StateDir, "docs-page", nativelane.PromptName, "Fictional brief.\n")
	writeStudioLaneFile(t, entry.StateDir, "docs-page", nativelane.ReportName, report+"\n")

	api := &studioAPI{work: newStudioWorkReader(x.registryDir, func() time.Time { return dockNow }), memory: newStudioMemory(x.registryDir, nil)}
	key := dockKey(entry.ID)
	loops := dockReport{Loops: []dockLoop{{Key: key, Name: entry.Loop, Lanes: dockLanes{Availability: "available"}}}}
	snap := buildStudioSnapshot(loops, "test")
	snap.Work = buildStudioWork(loops, readStudioNativeLanes(x.registryDir))
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	pages := studio.New(frozenWorkBackend{remoteStudioBackend{studioMemory: api.memory, api: api}, raw})
	path := "/work?loop=" + key + "&lane=docs-page&report=1"
	records := filepath.Join(nativelane.Dir(entry.StateDir), "lanes.json")
	good, err := os.ReadFile(records)
	if err != nil {
		t.Fatal(err)
	}

	unreadPageHas(t, unreadPageFrom(t, pages, path), map[string]int{report: 1, gone: 0})
	notThereWrite(t, records, "{")
	unreadPageHas(t, unreadPageFrom(t, pages, path), map[string]int{gone: 0, "The lane record could not be read.": 1})
	notThereWrite(t, records, string(good))
	writeStudioLanes(t, entry.StateDir, nil)
	unreadPageHas(t, unreadPageFrom(t, pages, path), map[string]int{gone: 1, report: 0, "Not current": 0, "The lane record could not be read.": 0})
}
