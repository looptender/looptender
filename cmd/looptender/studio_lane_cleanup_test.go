package main

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/registry"
)

func studioCleanupWorld(t *testing.T, person bool) (*lanesFixture, studioWorld, string, string) {
	t.Helper()
	f, _ := newCleanupFixture(t)
	w, d, form := newStudioApprovalsWorld(t, true, person, studioFakePresence{})
	cfg, err := config.Load(f.config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Add(d.directory, cfg.Loop.Name, f.config, cfg.Loop.StateDir); err != nil {
		t.Fatal(err)
	}
	d.now = time.Now
	w.h.changes.now = time.Now
	w.h.changes.laneRun = f.runner(t, f.prs(), nil)
	id := fileCleanup(t, f, d.panelDir)
	studioApprovalsAsPerson(t)
	return f, w, form, id
}

func TestStudioApprovesALaneCleanupLikeTheClassicPage(t *testing.T) {
	f, w, form, id := studioCleanupWorld(t, true)
	gocache := filepath.Join(f.storage, "thr_lane_b", "gocache")

	list := w.request(http.MethodGet, studioApprovalsPath, "", nil)
	var doc studioApprovalsDocument
	if list.Code != http.StatusOK || json.Unmarshal(list.Body.Bytes(), &doc) != nil {
		t.Fatalf("approvals: %d %s", list.Code, list.Body)
	}
	i := slices.IndexFunc(doc.Items, func(item studioApprovalItem) bool { return item.ID == id })
	if i < 0 || !doc.CanApprove {
		t.Fatalf("the cleanup request is not offered: %+v", doc)
	}
	item := doc.Items[i]
	if item.Kind != studioApprovalKindHandoff || item.Subkind != handoffKindLaneCleanup || item.RequiresPresence || !strings.Contains(item.Summary, "1 worktrees, 2 caches") {
		t.Fatalf("%+v", item)
	}
	if strings.Contains(list.Body.String(), f.storage) || strings.Contains(list.Body.String(), "thr_target") {
		t.Error("the list shows a path or a thread with identifiers hidden")
	}
	page := w.request(http.MethodGet, "studio/", "", nil)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `data-approval-id="`+id+`"`) || !strings.Contains(page.Body.String(), `data-approval-subkind="lane-cleanup"`) {
		t.Fatalf("the pinned Studio does not list the request: %d", page.Code)
	}

	classic := w.request(http.MethodPost, panelHandoffRequestPrefix+id+"/prepare", `{"action":"approve"}`, func(r *http.Request) { r.Header.Set(panelFormHeader, form) })
	var classicReply panelChangeReply
	if classic.Code != http.StatusOK || json.Unmarshal(classic.Body.Bytes(), &classicReply) != nil || classicReply.Preview == nil {
		t.Fatalf("classic review: %d %s", classic.Code, classic.Body)
	}
	body := studioApprovalRequest{Kind: item.Kind, Action: panelHandoffApprove, ID: id, Digest: item.Digest}
	code, prep, raw := studioPostApproval(t, w, "prepare", form, body)
	if code != http.StatusOK || prep.Preview == nil {
		t.Fatalf("Studio review: %d %s", code, raw)
	}
	review := func(p *panelPreview) string {
		lines, err := json.Marshal(p.Lines)
		if err != nil {
			t.Fatal(err)
		}
		return p.Title + "\n" + p.Confirm + "\n" + string(lines)
	}
	if review(prep.Preview) != review(classicReply.Preview) || !strings.Contains(review(prep.Preview), "never forced") {
		t.Errorf("Studio review %s\nclassic review %s", review(prep.Preview), review(classicReply.Preview))
	}
	if !exists(f.laneB) || !exists(gocache) {
		t.Fatal("a review removed something")
	}

	code, done, raw := studioPostApproval(t, w, "confirm", prep.Preview.Form, body)
	if code != http.StatusOK || done.Result == nil || done.Result.Outcome != "done" || !strings.Contains(done.Result.Text, "1 worktrees and 2 caches") {
		t.Fatalf("Studio confirm: %d %s", code, raw)
	}
	if exists(f.laneB) || exists(gocache) {
		t.Error("an approved item was not freed")
	}
	for _, kept := range []string{f.laneA, f.repo, filepath.Join(f.storage, "thr_lane_b", "notes", "report.md")} {
		if !exists(kept) {
			t.Errorf("%s was removed", kept)
		}
	}
	if code, again, raw := studioPostApproval(t, w, "confirm", prep.Preview.Form, body); code != http.StatusOK || again.Result == nil || again.Result.Outcome == "done" {
		t.Errorf("a used review ran again: %d %s", code, raw)
	}
}

func TestStudioLaneCleanupNeedsAPersonsSession(t *testing.T) {
	f, w, form, id := studioCleanupWorld(t, false)
	code, reply, _ := studioPostApproval(t, w, "prepare", form, studioApprovalRequest{Kind: studioApprovalKindHandoff, Action: panelHandoffApprove, ID: id})
	if code != http.StatusForbidden || reply.Preview != nil {
		t.Fatalf("%d %+v", code, reply)
	}
	if !exists(f.laneB) || !exists(filepath.Join(f.storage, "thr_lane_b", "gocache")) {
		t.Fatal("removed without a person")
	}
}
