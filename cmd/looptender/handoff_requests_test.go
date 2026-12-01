//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

func initTestGitRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test User"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("example\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"add", "README.md"},
		{"commit", "-q", "-m", "init"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

func makeFakeBBOnPath(t *testing.T) string {
	t.Helper()
	binDir := t.TempDir()
	bbPath := filepath.Join(binDir, "bb")
	if err := os.WriteFile(bbPath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return bbPath
}

func writePausedPredecessorLoop(t *testing.T, root, project, name, ownerThread string) (cfgPath, stateDir string) {
	t.Helper()
	loopDir := filepath.Join(root, "loops", name)
	stateDir = filepath.Join(loopDir, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath = filepath.Join(loopDir, config.FileName)
	cfgBody := "version: 1\nloop:\n  name: " + name + "\n  adapter: bb\n  provider: codex\n  state_dir: ./state\n  bb:\n    thread: " + ownerThread + "\n  progress:\n    repositories:\n      - " + project + "\n  prompt: Example task\n"
	if err := os.WriteFile(cfgPath, []byte(cfgBody), 0o600); err != nil {
		t.Fatal(err)
	}
	ctl := control.File{
		Enabled: true,
		Paused:  true,
		Ownership: &control.Ownership{
			ThreadID:   ownerThread,
			Generation: 1,
		},
	}
	if err := control.Save(stateDir, ctl); err != nil {
		t.Fatal(err)
	}
	if err := state.Save(stateDir, state.File{}); err != nil {
		t.Fatal(err)
	}
	return cfgPath, stateDir
}

func postHandoffPanel(t *testing.T, w panelChangeWorld, reqID, step, form, body string, edit func(*http.Request)) (*http.Response, panelChangeReply) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, w.page+panelHandoffRequestPrefix+reqID+"/"+step, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", w.origin)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	req.Header.Set("Sec-Fetch-Dest", "empty")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(panelFormHeader, form)
	req.AddCookie(w.cookie)
	if edit != nil {
		edit(req)
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var reply panelChangeReply
	_ = json.NewDecoder(resp.Body).Decode(&reply)
	return resp, reply
}

func TestHandoffRequestStoreBoundsDigestAndTTL(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2030, 5, 1, 12, 0, 0, 0, time.UTC)

	mk := func(n int) handoffRequest {
		id, err := newHandoffRequestID()
		if err != nil {
			t.Fatal(err)
		}
		r := handoffRequest{
			ID:        id,
			Kind:      handoffKindArchive,
			Status:    handoffStatusPending,
			CreatedAt: now,
			ExpiresAt: now.Add(handoffRequestTTL),
			Predecessor: handoffPredecessor{
				Loop:          "example-loop-" + strconv.Itoa(n),
				ConfigPath:    filepath.Join(dir, "cfg-"+strconv.Itoa(n), "looptender.yaml"),
				StateDir:      filepath.Join(dir, "cfg-"+strconv.Itoa(n), "state"),
				ControlDigest: strings.Repeat("a", 64),
			},
			Archive: &handoffArchiveSpec{Note: "Retired #" + strconv.Itoa(n)},
		}
		r.Digest = r.ComputeDigest()
		return r
	}

	first := mk(0)
	if err := addPendingHandoffRequest(dir, first, now); err != nil {
		t.Fatalf("add first: %v", err)
	}
	// Duplicate digest is rejected.
	dup := first
	dup.ID, _ = newHandoffRequestID()
	if err := addPendingHandoffRequest(dir, dup, now); err == nil {
		t.Fatal("expected duplicate digest rejection")
	}
	// Verify private 0600 permissions on Unix.
	info, err := os.Lstat(filepath.Join(dir, handoffRequestFile))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions, got %o", info.Mode().Perm())
	}
	// Fill up to max pending cap (16) and verify 17th is refused.
	for i := 1; i < handoffRequestMaxPending; i++ {
		if err := addPendingHandoffRequest(dir, mk(i), now); err != nil {
			t.Fatalf("add %d: %v", i, err)
		}
	}
	if err := addPendingHandoffRequest(dir, mk(99), now); err == nil {
		t.Fatal("expected cap refusal past handoffRequestMaxPending")
	}
	// Past 24h TTL, pending requests expire and are no longer returned.
	if got := loadPendingHandoffRequests(dir, now.Add(handoffRequestTTL+time.Second)); len(got) != 0 {
		t.Fatalf("expected 0 active requests after TTL, got %d", len(got))
	}
	// Tampering with an immutable field breaks the digest check.
	storePath := filepath.Join(dir, handoffRequestFile)
	raw, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatal(err)
	}
	tampered := strings.Replace(string(raw), "Retired #0", "Tampered #0", 1)
	if err := os.WriteFile(storePath, []byte(tampered), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := findHandoffRequest(dir, first.ID, now); err == nil {
		t.Fatal("expected digest mismatch on tampered request")
	}
}

func TestPanelHandoffApprovalContinueFlow(t *testing.T) {
	makeFakeBBOnPath(t)
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	initTestGitRepo(t, project)
	regDir := filepath.Join(root, "registry")
	panelDir := filepath.Join(panelShortDir(t), "panel")

	predCfg, predState := writePausedPredecessorLoop(t, root, project, "example-prev", "thr_example_prev")
	if _, err := registry.Add(regDir, "example-prev", predCfg, predState); err != nil {
		t.Fatal(err)
	}
	beforeControl, err := os.ReadFile(filepath.Join(predState, control.FileName))
	if err != nil {
		t.Fatal(err)
	}

	// File the continue request from a BB thread (mutates zero loop controls).
	t.Setenv("BB_THREAD_ID", "thr_example_next")
	t.Setenv("LOOPTENDER_REGISTRY_DIR", regDir)
	succDir := filepath.Join(root, "loops", "example-next")
	var out, errBuf bytes.Buffer
	code := handoffRequestCreateCommand(
		env{ctx: context.Background(), stdout: &out, stderr: &errBuf},
		[]string{
			"--kind", "continue",
			"--succeeds", predCfg,
			"--name", "example-next",
			"--project", project,
			"--directory", succDir,
			"--thread", "thr_example_next",
			"--provider", "codex",
			"--task-file", "-",
			"--with-goal",
			"--panel-dir", panelDir,
			"--json",
		},
		strings.NewReader("Continue fictional task"),
		exec.LookPath,
		time.Now,
	)
	if code != exitOK {
		t.Fatalf("create failed (%d): %s", code, errBuf.String())
	}
	// Filing must not mutate predecessor controls or create successor directory.
	afterFilingControl, _ := os.ReadFile(filepath.Join(predState, control.FileName))
	if !bytes.Equal(beforeControl, afterFilingControl) {
		t.Fatal("filing mutated predecessor control.json")
	}
	if _, err := os.Stat(succDir); !os.IsNotExist(err) {
		t.Fatal("filing unexpectedly created successor directory")
	}
	var created struct {
		SchemaVersion int                `json:"schemaVersion"`
		Request       handoffRequestView `json:"request"`
	}
	if err := json.Unmarshal(out.Bytes(), &created); err != nil {
		t.Fatalf("parse create JSON: %v (%s)", err, out.String())
	}
	if created.Request.Status != handoffStatusPending || created.Request.SuccessionHold != "paused" {
		t.Fatalf("unexpected request view: %+v", created.Request)
	}

	// Start the panel server OUTSIDE BB (person authority).
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	done := panelServeAt(t, panelDir, regDir, true)
	t.Cleanup(func() {
		_, _ = panelControl(context.Background(), panelDir, panelRequest{Op: "stop"})
		panelStoppedWithin(t, done, "handoff continue fixture")
	})
	rec, ok := panelLive(context.Background(), panelDir)
	if !ok {
		t.Fatal("panel unavailable")
	}
	page, cookie := panelSession(t, panelDir, rec)
	_, srvBody := dockRequest(t, http.MethodGet, page+dockServerPath, withCookie(cookie))
	var served dockServed
	if err := json.Unmarshal([]byte(srvBody), &served); err != nil {
		t.Fatal(err)
	}
	if !served.HandoffApprovals {
		t.Fatalf("expected HandoffApprovals=true for panel started outside BB: %+v", served)
	}
	w := panelChangeWorld{dir: panelDir, root: root, page: page, rec: rec, cookie: cookie, origin: "http://127.0.0.1:" + strconv.Itoa(rec.Port), form: served.Form}

	// Verify /api/v1/dock includes the pending request and leaks no raw private paths.
	_, dockBody := dockRequest(t, http.MethodGet, page+dockAPIPath, withCookie(cookie))
	if strings.Contains(dockBody, root) {
		t.Fatalf("dock JSON leaked private filesystem path: %s", root)
	}
	var report dockReport
	if err := json.Unmarshal([]byte(dockBody), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.HandoffRequests) != 1 || report.HandoffRequests[0].ID != created.Request.ID || report.AllClear {
		t.Fatalf("expected 1 handoff request and AllClear=false, got %+v (allClear=%v)", report.HandoffRequests, report.AllClear)
	}

	// Cross-site POST or bad anti-forgery header is refused with 403.
	respBad, _ := postHandoffPanel(t, w, created.Request.ID, "prepare", "bad-form", `{"action":"approve"}`, nil)
	if respBad.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for bad form token, got %d", respBad.StatusCode)
	}
	respCross, _ := postHandoffPanel(t, w, created.Request.ID, "prepare", w.form, `{"action":"approve"}`, func(r *http.Request) {
		r.Header.Set("Sec-Fetch-Site", "cross-site")
	})
	if respCross.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site request, got %d", respCross.StatusCode)
	}

	// Two-step prepare + confirm approves and creates the switched-off successor loop.
	respPrep, prep := postHandoffPanel(t, w, created.Request.ID, "prepare", w.form, `{"action":"approve"}`, nil)
	if respPrep.StatusCode != http.StatusOK || prep.Preview == nil || prep.Preview.Form == "" {
		t.Fatalf("prepare failed: status=%d reply=%+v", respPrep.StatusCode, prep)
	}
	respConf, conf := postHandoffPanel(t, w, created.Request.ID, "confirm", prep.Preview.Form, `{"action":"approve"}`, nil)
	if respConf.StatusCode != http.StatusOK || conf.Result == nil || conf.Result.Outcome != "done" {
		t.Fatalf("confirm failed: status=%d reply=%+v", respConf.StatusCode, conf)
	}

	// Verify successor loop exists, starts switched off, and recorded person override.
	succCfgPath := filepath.Join(succDir, config.FileName)
	succCfg, err := config.Load(succCfgPath)
	if err != nil {
		t.Fatalf("load created successor config: %v", err)
	}
	succCtl, err := control.Load(succCfg.Loop.StateDir)
	if err != nil {
		t.Fatalf("load created successor control: %v", err)
	}
	if succCtl.Enabled {
		t.Fatal("approved successor loop must start switched off")
	}
	cf, err := control.LoadSuccession(succCfg.Loop.StateDir)
	if err != nil || cf == nil || cf.Override == nil || cf.Override.By != "person" || cf.Override.Hold != "paused" {
		t.Fatalf("expected person override in continued-from.json, got %+v (err=%v)", cf, err)
	}

	// CLI status reports approved + createdLoop.
	var stOut bytes.Buffer
	if code := handoffRequestStatusCommand(env{ctx: context.Background(), stdout: &stOut, stderr: &bytes.Buffer{}}, []string{"--id", created.Request.ID, "--panel-dir", panelDir, "--json"}, time.Now); code != exitOK {
		t.Fatalf("status command failed: %d", code)
	}
	if !strings.Contains(stOut.String(), `"status":"approved"`) || !strings.Contains(stOut.String(), `"createdLoop":"example-next"`) {
		t.Fatalf("unexpected status JSON: %s", stOut.String())
	}
}

func TestPanelHandoffApprovalArchiveDeadPredecessor(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	initTestGitRepo(t, project)
	regDir := filepath.Join(root, "registry")
	panelDir := filepath.Join(panelShortDir(t), "panel")

	predCfg, predState := writePausedPredecessorLoop(t, root, project, "example-dead", "thr_example_dead")
	if _, err := registry.Add(regDir, "example-dead", predCfg, predState); err != nil {
		t.Fatal(err)
	}

	// A different BB thread (successor) files an archive request for the dead predecessor.
	t.Setenv("BB_THREAD_ID", "thr_example_successor")
	t.Setenv("LOOPTENDER_REGISTRY_DIR", regDir)
	var out, errBuf bytes.Buffer
	code := handoffRequestCreateCommand(
		env{ctx: context.Background(), stdout: &out, stderr: &errBuf},
		[]string{"--kind", "archive", "-c", predCfg, "--note", "Replaced by successor thread", "--panel-dir", panelDir, "--json"},
		strings.NewReader(""),
		exec.LookPath,
		time.Now,
	)
	if code != exitOK {
		t.Fatalf("archive request create failed (%d): %s", code, errBuf.String())
	}
	if arch, _ := control.LoadArchive(predState); arch != nil {
		t.Fatal("filing an archive request must not archive the loop")
	}
	var created struct {
		Request handoffRequestView `json:"request"`
	}
	if err := json.Unmarshal(out.Bytes(), &created); err != nil {
		t.Fatal(err)
	}

	// Panel started outside BB approves the archive with person authority.
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	done := panelServeAt(t, panelDir, regDir, true)
	t.Cleanup(func() {
		_, _ = panelControl(context.Background(), panelDir, panelRequest{Op: "stop"})
		panelStoppedWithin(t, done, "handoff archive fixture")
	})
	rec, ok := panelLive(context.Background(), panelDir)
	if !ok {
		t.Fatal("panel unavailable")
	}
	page, cookie := panelSession(t, panelDir, rec)
	_, srvBody := dockRequest(t, http.MethodGet, page+dockServerPath, withCookie(cookie))
	var served dockServed
	_ = json.Unmarshal([]byte(srvBody), &served)
	w := panelChangeWorld{dir: panelDir, root: root, page: page, rec: rec, cookie: cookie, origin: "http://127.0.0.1:" + strconv.Itoa(rec.Port), form: served.Form}

	_, prep := postHandoffPanel(t, w, created.Request.ID, "prepare", w.form, `{"action":"approve"}`, nil)
	if prep.Preview == nil {
		t.Fatalf("expected archive preview, got %+v", prep)
	}
	_, conf := postHandoffPanel(t, w, created.Request.ID, "confirm", prep.Preview.Form, `{"action":"approve"}`, nil)
	if conf.Result == nil || conf.Result.Outcome != "done" {
		t.Fatalf("archive confirm failed: %+v", conf)
	}
	arch, err := control.LoadArchive(predState)
	if err != nil || arch == nil || arch.Note != "Replaced by successor thread" {
		t.Fatalf("expected predecessor archived with note, got %+v (err=%v)", arch, err)
	}
}

func TestPanelHandoffApprovalRefusedInsideBBAndOnControlDrift(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	initTestGitRepo(t, project)
	regDir := filepath.Join(root, "registry")
	panelDir := filepath.Join(panelShortDir(t), "panel")

	predCfg, predState := writePausedPredecessorLoop(t, root, project, "example-drift", "thr_example_dead")
	if _, err := registry.Add(regDir, "example-drift", predCfg, predState); err != nil {
		t.Fatal(err)
	}

	t.Setenv("LOOPTENDER_REGISTRY_DIR", regDir)
	var out bytes.Buffer
	code := handoffRequestCreateCommand(
		env{ctx: context.Background(), stdout: &out, stderr: &bytes.Buffer{}},
		[]string{"--kind", "archive", "-c", predCfg, "--note", "Retire", "--panel-dir", panelDir, "--json"},
		strings.NewReader(""),
		exec.LookPath,
		time.Now,
	)
	if code != exitOK {
		t.Fatalf("create failed: %d", code)
	}
	var created struct {
		Request handoffRequestView `json:"request"`
	}
	_ = json.Unmarshal(out.Bytes(), &created)

	// 1. Panel started INSIDE a BB thread refuses handoff approvals.
	t.Run("inside-bb-refused", func(t *testing.T) {
		t.Setenv("BB_THREAD_ID", "thr_example_agent")
		bbPanelDir := filepath.Join(panelShortDir(t), "panel-bb")
		if err := os.MkdirAll(bbPanelDir, 0o700); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(panelDir, handoffRequestFile))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bbPanelDir, handoffRequestFile), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		done := panelServeAt(t, bbPanelDir, regDir, true)
		t.Cleanup(func() {
			_, _ = panelControl(context.Background(), bbPanelDir, panelRequest{Op: "stop"})
			panelStoppedWithin(t, done, "bb panel fixture")
		})
		rec, ok := panelLive(context.Background(), bbPanelDir)
		if !ok {
			t.Fatal("panel unavailable")
		}
		page, cookie := panelSession(t, bbPanelDir, rec)
		_, srvBody := dockRequest(t, http.MethodGet, page+dockServerPath, withCookie(cookie))
		var served dockServed
		_ = json.Unmarshal([]byte(srvBody), &served)
		if served.HandoffApprovals {
			t.Fatal("expected HandoffApprovals=false when panel started inside BB")
		}
		w := panelChangeWorld{dir: bbPanelDir, root: root, page: page, rec: rec, cookie: cookie, origin: "http://127.0.0.1:" + strconv.Itoa(rec.Port), form: served.Form}
		_, prep := postHandoffPanel(t, w, created.Request.ID, "prepare", w.form, `{"action":"approve"}`, nil)
		if prep.Preview != nil || prep.Result == nil || prep.Result.Outcome != "refused" {
			t.Fatalf("expected refusal inside BB, got %+v", prep)
		}
	})

	// 2. Control drift between prepare and confirm refuses approval, and reject still works cleanly.
	t.Run("control-drift-and-reject", func(t *testing.T) {
		t.Setenv("BB_THREAD_ID", "")
		t.Setenv(control.SupervisedLoopVar, "")
		done := panelServeAt(t, panelDir, regDir, true)
		t.Cleanup(func() {
			_, _ = panelControl(context.Background(), panelDir, panelRequest{Op: "stop"})
			panelStoppedWithin(t, done, "drift fixture")
		})
		rec, ok := panelLive(context.Background(), panelDir)
		if !ok {
			t.Fatal("panel unavailable")
		}
		page, cookie := panelSession(t, panelDir, rec)
		_, srvBody := dockRequest(t, http.MethodGet, page+dockServerPath, withCookie(cookie))
		var served dockServed
		_ = json.Unmarshal([]byte(srvBody), &served)
		w := panelChangeWorld{dir: panelDir, root: root, page: page, rec: rec, cookie: cookie, origin: "http://127.0.0.1:" + strconv.Itoa(rec.Port), form: served.Form}

		_, prep := postHandoffPanel(t, w, created.Request.ID, "prepare", w.form, `{"action":"approve"}`, nil)
		if prep.Preview == nil {
			t.Fatalf("expected preview, got %+v", prep)
		}
		// Mutate predecessor controls after prepare!
		if _, err := control.Update(predState, func(c *control.File) { c.Note = "changed externally" }); err != nil {
			t.Fatal(err)
		}
		_, conf := postHandoffPanel(t, w, created.Request.ID, "confirm", prep.Preview.Form, `{"action":"approve"}`, nil)
		if conf.Result == nil || conf.Result.Outcome != "refused" {
			t.Fatalf("expected control-drift refusal, got %+v", conf)
		}
		if arch, _ := control.LoadArchive(predState); arch != nil {
			t.Fatal("loop must not be archived after control drift")
		}

		// Reject succeeds cleanly with zero loop mutation.
		_, prepRej := postHandoffPanel(t, w, created.Request.ID, "prepare", w.form, `{"action":"reject"}`, nil)
		if prepRej.Preview == nil {
			t.Fatalf("expected reject preview, got %+v", prepRej)
		}
		_, confRej := postHandoffPanel(t, w, created.Request.ID, "confirm", prepRej.Preview.Form, `{"action":"reject"}`, nil)
		if confRej.Result == nil || confRej.Result.Outcome != "done" {
			t.Fatalf("reject confirm failed: %+v", confRej)
		}
		_, st, err := findHandoffRequest(panelDir, created.Request.ID, time.Now())
		if err != nil || st != handoffStatusRejected {
			t.Fatalf("expected rejected status, got %q (%v)", st, err)
		}
	})
}
