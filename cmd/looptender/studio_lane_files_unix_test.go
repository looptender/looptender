//go:build darwin || linux

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/worklog"
)

const (
	wantNoReport     = "This lane has no report.md yet."
	wantReportUnread = "This lane's report.md cannot be read."
	wantEventsUnread = "This lane's event log could not be read."
	wantNoTranscript = "This lane has no recorded transcript, so nothing sent from Studio would reach its session. Nothing was recorded."
	laneFileText     = "Fictional report from the docs lane.\n"
)

type laneFilesFixture struct {
	notThereFixture
	api          *studioAPI
	stateDir     string
	folder, base string
}

func newLaneFilesFixture(t *testing.T) laneFilesFixture {
	t.Helper()
	x := laneFilesFixture{notThereFixture: newNotThereFixture(t)}
	x.stateDir = x.entries[0].StateDir
	writeStudioLanes(t, x.stateDir, []nativelane.Lane{{ID: "docs-page", Loop: x.entries[0].Loop, Route: "claude-b", Adapter: "claude-code",
		Backend: nativelane.BackendHeadless, Repo: "/private/example/app", Base: "origin/main", Branch: "lt/docs-page", Worktree: "/private/example/wt",
		SpawnedAt: dockNow, State: nativelane.Settled}})
	x.folder = nativelane.LaneDir(x.stateDir, "docs-page")
	x.base = "api/v2/work/" + dockKey(x.entries[0].ID) + "/lanes/docs-page"
	x.api = &studioAPI{work: newStudioWorkReader(x.registryDir, func() time.Time { return dockNow })}
	return x
}

func (x laneFilesFixture) mkdir(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(x.folder, name)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func laneFilesSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func laneFilesNoAccess(t *testing.T, path string) {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("root reads every file")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, info.Mode().Perm()) })
}

func (x laneFilesFixture) get(t *testing.T, leaf, text string, status int) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rec := httptest.NewRecorder()
	handled := x.api.serveWork(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/"+x.base+leaf, nil), nil, "", x.base+leaf, true)
	body := notThereAnswer(t, rec, handled, "lane"+leaf, text, status)
	if strings.Contains(body, x.root) || strings.Contains(body, "permission denied") || strings.Contains(body, "no such file") {
		t.Errorf("lane%s shows a path or a system error to a remote device: %s", leaf, body)
	}
	return body
}

func (x laneFilesFixture) doc(t *testing.T) studioLaneDoc {
	t.Helper()
	var doc studioLaneDoc
	if err := json.Unmarshal([]byte(x.get(t, "", "", http.StatusOK)), &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func (x laneFilesFixture) report(t *testing.T, state, text string, status int) {
	t.Helper()
	if got := x.doc(t).Report; got.State != state || (state != "available" && got.Bytes != 0) {
		t.Errorf("report state = %+v, want %s", got, state)
	}
	x.get(t, "/report", text, status)
}

func TestStudioSaysALaneHasNoReportOnlyWhenTheFileIsNotThere(t *testing.T) {
	write := func(t *testing.T, parts ...string) string {
		path := filepath.Join(parts...)
		notThereWrite(t, path, laneFileText)
		return path
	}
	for name, c := range map[string]struct {
		setup  func(*testing.T, laneFilesFixture)
		state  string
		text   string
		status int
	}{
		"no handoff folder": {func(*testing.T, laneFilesFixture) {}, "missing", wantNoReport, http.StatusNotFound},
		"empty handoff folder": {func(t *testing.T, x laneFilesFixture) {
			x.mkdir(t, "out")
		}, "missing", wantNoReport, http.StatusNotFound},
		"in the handoff folder": {func(t *testing.T, x laneFilesFixture) {
			write(t, x.mkdir(t, "out"), "report.md")
		}, "available", "", http.StatusOK},
		"in the lane folder": {func(t *testing.T, x laneFilesFixture) {
			x.mkdir(t, "out")
			write(t, x.folder, "report.md")
		}, "available", "", http.StatusOK},
		"no access to the file": {func(t *testing.T, x laneFilesFixture) {
			laneFilesNoAccess(t, write(t, x.mkdir(t, "out"), "report.md"))
		}, "unreadable", wantReportUnread, http.StatusServiceUnavailable},
		"no access to the handoff folder": {func(t *testing.T, x laneFilesFixture) {
			write(t, x.folder, "report.md")
			laneFilesNoAccess(t, x.mkdir(t, "out"))
		}, "unreadable", wantReportUnread, http.StatusServiceUnavailable},
		"no access to the lane folder": {func(t *testing.T, x laneFilesFixture) {
			laneFilesNoAccess(t, x.folder)
		}, "unreadable", wantReportUnread, http.StatusServiceUnavailable},
		"a folder": {func(t *testing.T, x laneFilesFixture) {
			x.mkdir(t, "report.md")
		}, "unreadable", wantReportUnread, http.StatusServiceUnavailable},
		"a link to a file that is gone": {func(t *testing.T, x laneFilesFixture) {
			laneFilesSymlink(t, filepath.Join(x.root, "gone.md"), filepath.Join(x.mkdir(t, "out"), "report.md"))
		}, "unreadable", wantReportUnread, http.StatusServiceUnavailable},
		"the handoff folder is a link to one that is gone": {func(t *testing.T, x laneFilesFixture) {
			laneFilesSymlink(t, "example-disk", filepath.Join(x.folder, "out"))
		}, "unreadable", wantReportUnread, http.StatusServiceUnavailable},
		"the handoff folder is a link to another folder": {func(t *testing.T, x laneFilesFixture) {
			write(t, x.mkdir(t, "elsewhere"), "report.md")
			laneFilesSymlink(t, "elsewhere", filepath.Join(x.folder, "out"))
		}, "unreadable", wantReportUnread, http.StatusServiceUnavailable},
		"the lane folder is gone": {func(t *testing.T, x laneFilesFixture) {
			notThereMove(t, x.folder)
		}, "unreadable", wantReportUnread, http.StatusServiceUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			x := newLaneFilesFixture(t)
			c.setup(t, x)
			x.report(t, c.state, c.text, c.status)
		})
	}
	t.Run("too large is cut, not refused", func(t *testing.T) {
		x := newLaneFilesFixture(t)
		notThereWrite(t, filepath.Join(x.folder, "report.md"), strings.Repeat("a", studioReportMax+1))
		if got := x.doc(t).Report; got.State != "available" || got.Bytes != studioReportMax+1 {
			t.Errorf("report state = %+v", got)
		}
		if body := x.get(t, "/report", "", http.StatusOK); !strings.Contains(body, `"truncated":true`) {
			t.Error("a report over the limit is not marked as cut")
		}
	})
}

func TestStudioLaneBriefStateSeparatesMissingUnreadableAndTooLarge(t *testing.T) {
	x := newLaneFilesFixture(t)
	brief := func(state string, bytes int64) {
		t.Helper()
		if got := x.doc(t).Brief; got.State != state || got.Bytes != bytes || (got.Digest != "") != (state == "available") {
			t.Errorf("brief = %+v, want %s with %d bytes", got, state, bytes)
		}
	}
	path := filepath.Join(x.folder, nativelane.PromptName)
	brief("missing", 0)
	notThereWrite(t, path, laneFileText)
	brief("available", int64(len(laneFileText)))
	notThereWrite(t, path, strings.Repeat("a", nativelane.MaxPrompt+1))
	brief("unreadable", nativelane.MaxPrompt+1)
	laneFilesNoAccess(t, path)
	brief("unreadable", 0)
}

func (x laneFilesFixture) transcript(t *testing.T, state, eventsText, actionText string) {
	t.Helper()
	if got := x.doc(t).Transcript.State; got != state {
		t.Errorf("transcript state = %s, want %s", got, state)
	}
	x.get(t, "/events", eventsText, http.StatusServiceUnavailable)
	if eventsText != "" {
		x.get(t, "/events/stream", eventsText, http.StatusServiceUnavailable)
	}
	key := dockKey(x.entries[0].ID)
	_, err := x.api.work.prepareAction(key, "docs-page", studioWorkPrepareRequest{Action: worklog.ActionInterrupt})
	if got := errorText(err); got != actionText {
		t.Errorf("prepare = %q, want %q", got, actionText)
	}
	if _, err := x.api.work.confirmAction(key, "docs-page", studioWorkForm{action: worklog.ActionInterrupt}, panelChangeOrigin, ""); actionText != "" && errorText(err) != actionText {
		t.Errorf("confirm = %q, want %q", errorText(err), actionText)
	}
	meta := x.doc(t).Checkpoint
	if meta == nil || (meta.BoundaryReason == "event_log_unreadable") != (eventsText != "") {
		t.Errorf("checkpoint = %+v", meta)
	}
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestStudioLaneTranscriptReadersAgree(t *testing.T) {
	record := func(t *testing.T, x laneFilesFixture) string {
		t.Helper()
		store := worklog.NewStore(x.folder, func() time.Time { return dockNow })
		if _, err := store.Append(worklog.Event{Kind: worklog.KindTurnStarted, TurnID: "turn-1"}); err != nil {
			t.Fatal(err)
		}
		return store.Path()
	}
	t.Run("missing", func(t *testing.T) {
		newLaneFilesFixture(t).transcript(t, "missing", "", wantNoTranscript)
	})
	t.Run("available", func(t *testing.T) {
		x := newLaneFilesFixture(t)
		record(t, x)
		x.transcript(t, "available", "", "")
	})
	for name, damage := range map[string]func(*testing.T, laneFilesFixture){
		"no access": func(t *testing.T, x laneFilesFixture) { laneFilesNoAccess(t, record(t, x)) },
		"a link": func(t *testing.T, x laneFilesFixture) {
			path := record(t, x)
			notThereMove(t, path)
			laneFilesSymlink(t, filepath.Base(path)+"-moved", path)
		},
		"too large": func(t *testing.T, x laneFilesFixture) {
			if err := os.Truncate(record(t, x), worklog.MaxReadBytes+1); err != nil {
				t.Fatal(err)
			}
		},
		"the lane folder is gone": func(t *testing.T, x laneFilesFixture) { notThereMove(t, x.folder) },
	} {
		t.Run(name, func(t *testing.T) {
			x := newLaneFilesFixture(t)
			damage(t, x)
			x.transcript(t, "unreadable", wantEventsUnread, wantEventsUnread)
		})
	}
}

func TestStudioLaneDiffSaysUnavailableForAnAbsentWorktree(t *testing.T) {
	x := newLaneFilesFixture(t)
	key := dockKey(x.entries[0].ID)
	writeStudioLanes(t, x.stateDir, []nativelane.Lane{{ID: "docs-page", Loop: x.entries[0].Loop, Route: "claude-b", Adapter: "claude-code",
		Backend: nativelane.BackendHeadless, Repo: "/private/example/app", Base: "origin/main", Branch: "lt/docs-page",
		Worktree: filepath.Join(x.folder, "worktree"), SpawnedAt: dockNow, State: nativelane.Settled}})
	check := func() {
		t.Helper()
		var doc studioLaneDiffDoc
		raw, err := x.api.workDiff(context.Background(), key, "docs-page")
		if err != nil || json.Unmarshal(raw, &doc) != nil || doc.DiffError != "worktree unavailable" || strings.Contains(string(raw), x.root) {
			t.Errorf("diff: %v %s", err, raw)
		}
	}
	check()
	laneFilesNoAccess(t, x.mkdir(t, "worktree"))
	check()
}
