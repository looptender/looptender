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
	dir := filepath.Join(t.TempDir(), "panel")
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
	// Duplicate request content with distinct ID/digest is also rejected.
	dup := first
	dup.ID, _ = newHandoffRequestID()
	dup.Digest = dup.ComputeDigest()
	if err := addPendingHandoffRequest(dir, dup, now); err == nil {
		t.Fatal("expected duplicate request rejection")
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
	// Tampering with metadata (ExpiresAt / RequestedBy) or note breaks the digest check.
	storePath := filepath.Join(dir, handoffRequestFile)
	raw, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatal(err)
	}
	tamperedTTL := strings.Replace(string(raw), first.ExpiresAt.Format(time.RFC3339Nano), first.ExpiresAt.Add(time.Hour).Format(time.RFC3339Nano), 1)
	if tamperedTTL == string(raw) {
		tamperedTTL = strings.Replace(string(raw), first.ExpiresAt.Format(time.RFC3339), first.ExpiresAt.Add(time.Hour).Format(time.RFC3339), 1)
	}
	if err := os.WriteFile(storePath, []byte(tamperedTTL), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := findHandoffRequest(dir, first.ID, now); err == nil {
		t.Fatal("expected digest mismatch when expiresAt is tampered")
	}
	tamperedNote := strings.Replace(string(raw), "Retired #0", "Tampered #0", 1)
	if err := os.WriteFile(storePath, []byte(tamperedNote), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := findHandoffRequest(dir, first.ID, now); err == nil {
		t.Fatal("expected digest mismatch on tampered request")
	}
	// Symlink handoff-requests.json is refused.
	if err := os.WriteFile(filepath.Join(dir, "other.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(storePath)
	if err := os.Symlink(filepath.Join(dir, "other.json"), storePath); err == nil {
		if _, err := readHandoffRequestFile(dir); err == nil {
			t.Fatal("expected symlink handoff-requests.json to be refused")
		}
		_ = os.Remove(storePath)
	}
	// Approving/rejecting a continue request strips bulky Continue.Task and shrinks the store.
	largeDir := filepath.Join(t.TempDir(), "panel-large")
	bigTask := strings.Repeat("x", 30<<10)
	var bigIDs []string
	for i := 0; i < 15; i++ {
		id, _ := newHandoffRequestID()
		r := handoffRequest{
			ID: id, Kind: handoffKindContinue, Status: handoffStatusPending,
			CreatedAt: now, ExpiresAt: now.Add(handoffRequestTTL), RequestedBy: "thr_req",
			Predecessor: handoffPredecessor{
				Loop: "example-big-" + strconv.Itoa(i), ConfigPath: filepath.Join(dir, "c"+strconv.Itoa(i), "looptender.yaml"),
				StateDir: filepath.Join(dir, "c"+strconv.Itoa(i), "state"), ControlDigest: strings.Repeat("b", 64), SuccessionHold: "paused",
			},
			Continue: &handoffContinueSpec{
				Name: "next-" + strconv.Itoa(i), Project: filepath.Join(dir, "p"), Directory: filepath.Join(dir, "l"+strconv.Itoa(i)),
				ThreadID: "thr_" + strconv.Itoa(i), Provider: "codex", Task: bigTask,
			},
		}
		r.Digest = r.ComputeDigest()
		if err := addPendingHandoffRequest(largeDir, r, now); err != nil {
			t.Fatalf("add large %d: %v", i, err)
		}
		bigIDs = append(bigIDs, id)
	}
	if err := resolveHandoffRequest(largeDir, bigIDs[0], "", handoffStatusRejected, "", "", "", now.Add(time.Minute)); err != nil {
		t.Fatalf("resolve large request: %v", err)
	}
	stResolved, statusStr, err := findHandoffRequest(largeDir, bigIDs[0], now.Add(time.Minute))
	if err != nil || statusStr != handoffStatusRejected || stResolved.Continue.Task != "" {
		t.Fatalf("expected stripped resolved receipt, got status=%q err=%v taskLen=%d", statusStr, err, len(stResolved.Continue.Task))
	}
	if _, agedStr, agedErr := findHandoffRequest(largeDir, bigIDs[0], now.Add(time.Minute+handoffRequestResolvedTTL)); agedErr != nil || agedStr != "not_found" {
		t.Fatalf("expected aged-out resolved receipt to report not_found, got %q (%v)", agedStr, agedErr)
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

func TestHandoffRequestSpoofedPredecessorRefused(t *testing.T) {
	makeFakeBBOnPath(t)
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	initTestGitRepo(t, project)
	regDir := filepath.Join(root, "registry")
	panelDir := filepath.Join(panelShortDir(t), "panel")

	realCfgPath, realState := writePausedPredecessorLoop(t, root, project, "example-real", "thr_example_real")
	if _, err := registry.Add(regDir, "example-real", realCfgPath, realState); err != nil {
		t.Fatal(err)
	}

	// Write a spoofed config pointing at the real loop's state directory.
	spoofDir := filepath.Join(root, "spoof")
	if err := os.MkdirAll(spoofDir, 0o700); err != nil {
		t.Fatal(err)
	}
	rawYAML, err := os.ReadFile(realCfgPath)
	if err != nil {
		t.Fatal(err)
	}
	spoofYAML := strings.Replace(string(rawYAML), "name: example-real", "name: spoofed-name", 1)
	if spoofYAML == string(rawYAML) {
		t.Fatalf("unexpected config text in %s:\n%s", realCfgPath, rawYAML)
	}
	spoofCfgPath := filepath.Join(spoofDir, config.FileName)
	if err := os.WriteFile(spoofCfgPath, []byte(spoofYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("LOOPTENDER_REGISTRY_DIR", regDir)
	t.Setenv("BB_THREAD_ID", "thr_example_caller")

	// 1. Create refuses spoofed unregistered config pointing at real state_dir.
	var errBuf bytes.Buffer
	code := handoffRequestCreateCommand(
		env{ctx: context.Background(), stdout: &bytes.Buffer{}, stderr: &errBuf},
		[]string{
			"--kind", "continue",
			"--succeeds", spoofCfgPath,
			"--name", "example-next",
			"--project", project,
			"--directory", filepath.Join(root, "loops", "example-next"),
			"--thread", "thr_example_caller",
			"--provider", "codex",
			"--task", "Continue task",
			"--panel-dir", panelDir,
		},
		nil, exec.LookPath, time.Now,
	)
	if code == exitOK {
		t.Fatal("expected spoofed predecessor config to be refused at create")
	}

	// 2. Even if injected into handoff-requests.json with a valid digest, dock derives
	// unregistered label (never spoofed DisplayName) and prepare refuses approve.
	now := time.Now().UTC()
	reqID, _ := newHandoffRequestID()
	ctl, err := control.Load(realState)
	if err != nil {
		t.Fatal(err)
	}
	injected := handoffRequest{
		ID: reqID, Kind: handoffKindArchive, Status: handoffStatusPending,
		CreatedAt: now, ExpiresAt: now.Add(handoffRequestTTL),
		Predecessor: handoffPredecessor{
			Loop: "spoofed-name", DisplayName: "ATTACKER SPOOF LABEL",
			ConfigPath: spoofCfgPath, StateDir: realState, ControlDigest: controlDigest(ctl),
		},
		Archive: &handoffArchiveSpec{Note: "Spoof archive"},
	}
	injected.Digest = injected.ComputeDigest()
	if err := addPendingHandoffRequest(panelDir, injected, now); err != nil {
		t.Fatal(err)
	}
	regFile, err := registry.Load(regDir)
	if err != nil {
		t.Fatal(err)
	}
	projected := projectDockHandoffRequests(panelDir, regFile.Entries, true, now)
	if len(projected) != 1 || strings.Contains(projected[0].Predecessor, "ATTACKER SPOOF") || projected[0].PredecessorSlug == "spoofed-name" {
		t.Fatalf("dock must not trust spoofed req.Predecessor label: %+v", projected)
	}

	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	done := panelServeAt(t, panelDir, regDir, true)
	t.Cleanup(func() {
		_, _ = panelControl(context.Background(), panelDir, panelRequest{Op: "stop"})
		panelStoppedWithin(t, done, "spoof cleanup")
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

	_, prep := postHandoffPanel(t, w, reqID, "prepare", w.form, `{"action":"approve"}`, nil)
	if prep.Result == nil || prep.Result.Outcome != "refused" {
		t.Fatalf("expected prepare approve refusal for spoofed config, got %+v", prep)
	}
}

func TestPanelHandoffApprovalPreviewAndPathFreeRefusals(t *testing.T) {
	makeFakeBBOnPath(t)
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	initTestGitRepo(t, project)
	extraRepo := filepath.Join(root, "extra-repo")
	initTestGitRepo(t, extraRepo)
	regDir := filepath.Join(root, "registry")
	panelDir := filepath.Join(panelShortDir(t), "panel")

	predCfg, predState := writePausedPredecessorLoop(t, root, project, "example-prev", "thr_example_prev")
	if _, err := registry.Add(regDir, "example-prev", predCfg, predState); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOOPTENDER_REGISTRY_DIR", regDir)

	// Invalid --display-name (control chars only) is rejected cleanly.
	codeBadName := handoffRequestCreateCommand(
		env{ctx: context.Background(), stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}},
		[]string{
			"--kind", "continue",
			"--succeeds", predCfg,
			"--name", "example-bad-dn",
			"--display-name", "\x07\t\n",
			"--project", project,
			"--directory", filepath.Join(root, "loops", "example-bad-dn"),
			"--thread", "thr_example_next",
			"--provider", "codex",
			"--task", "Task",
			"--panel-dir", panelDir,
		},
		nil, exec.LookPath, time.Now,
	)
	if codeBadName != exitUsage {
		t.Fatalf("expected exitUsage for invalid display-name, got %d", codeBadName)
	}

	resolvedRoot := root
	if r, err := filepath.EvalSymlinks(root); err == nil {
		resolvedRoot = r
	}
	decisionsPath := filepath.Join(resolvedRoot, "outside-decisions.md")
	succDir := filepath.Join(root, "custom-loops", "example-full")
	var out, errBuf bytes.Buffer
	code := handoffRequestCreateCommand(
		env{ctx: context.Background(), stdout: &out, stderr: &errBuf},
		[]string{
			"--kind", "continue",
			"--succeeds", predCfg,
			"--name", "example-full",
			"--display-name", "Example Full\tName",
			"--project", project,
			"--repository", extraRepo,
			"--directory", succDir,
			"--thread", "thr_example_full",
			"--provider", "codex",
			"--task", "Check everything safely\nand summarize",
			"--with-goal",
			"--no-idle-spacing",
			"--new-thread-provider", "claude-code",
			"--new-thread-model", "claude-sonnet-4-6",
			"--decisions-record", decisionsPath,
			"--create-decisions-record",
			"--panel-dir", panelDir,
			"--json",
		},
		nil, exec.LookPath, time.Now,
	)
	if code != exitOK {
		t.Fatalf("create failed (%d): %s", code, errBuf.String())
	}
	var created struct {
		Request handoffRequestView `json:"request"`
	}
	if err := json.Unmarshal(out.Bytes(), &created); err != nil {
		t.Fatal(err)
	}

	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	done := panelServeAt(t, panelDir, regDir, true)
	t.Cleanup(func() {
		_, _ = panelControl(context.Background(), panelDir, panelRequest{Op: "stop"})
		panelStoppedWithin(t, done, "full preview fixture")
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
	rawPrepJSON, _ := json.Marshal(prep)
	if strings.Contains(string(rawPrepJSON), root) {
		t.Fatalf("preview JSON leaked raw filesystem path %s: %s", root, rawPrepJSON)
	}
	var previewJoined strings.Builder
	for _, line := range prep.Preview.Lines {
		previewJoined.WriteString(line.render(time.Now()))
		previewJoined.WriteByte('\n')
	}
	pt := previewJoined.String()
	for _, want := range []string{
		"thr_example_full",
		"bb.new_thread",
		"claude-code",
		"claude-sonnet-4-6",
		"Idle wake spacing: off",
		"Goal recording: enabled",
		"creates a new empty private file",
		"1 extra repository",
		"non-default custom directory",
		"Check everything safely and summarize",
	} {
		if !strings.Contains(pt, want) {
			t.Fatalf("preview missing %q in:\n%s", want, pt)
		}
	}

	// Create succDir between prepare and confirm so planInit fails; verify path-free refusal.
	if err := os.MkdirAll(succDir, 0o700); err != nil {
		t.Fatal(err)
	}
	_, conf := postHandoffPanel(t, w, created.Request.ID, "confirm", prep.Preview.Form, `{"action":"approve"}`, nil)
	if conf.Result == nil || conf.Result.Outcome != "refused" {
		t.Fatalf("expected refused outcome, got %+v", conf)
	}
	if strings.Contains(conf.Result.Text, root) || strings.Contains(conf.Result.Text, succDir) {
		t.Fatalf("refusal leaked raw filesystem path: %s", conf.Result.Text)
	}
}

func TestPanelHandoffArchivePauseThenFailDoesNotClaimNoChange(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	initTestGitRepo(t, project)
	regDir := filepath.Join(root, "registry")
	panelDir := filepath.Join(panelShortDir(t), "panel")

	cfgPath, stateDir := writePausedPredecessorLoop(t, root, project, "example-live", "thr_example_live")
	// Enabled supervising loop so executeHandoffArchive pauses it first.
	ctl := control.File{Enabled: true}
	if err := control.Save(stateDir, ctl); err != nil {
		t.Fatal(err)
	}
	ctl, err := control.Load(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Add(regDir, "example-live", cfgPath, stateDir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOOPTENDER_REGISTRY_DIR", regDir)

	now := time.Now().UTC()
	reqID, _ := newHandoffRequestID()
	req := handoffRequest{
		ID: reqID, Kind: handoffKindArchive, Status: handoffStatusPending,
		CreatedAt: now, ExpiresAt: now.Add(handoffRequestTTL),
		Predecessor: handoffPredecessor{
			Loop: "example-live", ConfigPath: cfgPath, StateDir: stateDir, ControlDigest: controlDigest(ctl),
		},
		Archive: &handoffArchiveSpec{Note: strings.Repeat("x", control.ArchiveNoteLimit+1)},
	}
	req.Digest = req.ComputeDigest()
	if err := addPendingHandoffRequest(panelDir, req, now); err != nil {
		t.Fatal(err)
	}

	c := &panelChanges{
		ctx:      context.Background(),
		registry: regDir,
		reader:   &dockReader{panelDir: panelDir},
		now:      time.Now,
	}
	res := c.executeHandoffArchive(context.Background(), panelDir, req, &panelHandoffReview{
		ID:            reqID,
		Kind:          handoffKindArchive,
		RequestDigest: req.Digest,
		ControlDigest: controlDigest(ctl),
	}, now)
	if res.Outcome != "uncertain" {
		t.Fatalf("expected uncertain outcome when pause succeeded before archive failed, got %+v", res)
	}
	if strings.Contains(res.Text, "Nothing was changed") {
		t.Fatalf("must never claim Nothing was changed after pause write: %s", res.Text)
	}
	afterCtl, err := control.Load(stateDir)
	if err != nil || !afterCtl.Paused {
		t.Fatalf("expected loop to remain paused on disk, got %+v (%v)", afterCtl, err)
	}
}

func TestPanelHandoffContinuePrecheckAlreadyContinued(t *testing.T) {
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
	now := time.Now().UTC()
	if _, _, err := control.ArchiveLoopFor(predState, "", now, nil, &control.LoopRef{
		Loop: "example-other", StateDir: filepath.Join(root, "other-state"),
	}); err != nil {
		t.Fatal(err)
	}
	ctl, err := control.Load(predState)
	if err != nil {
		t.Fatal(err)
	}
	succDir := filepath.Join(root, "loops", "example-new")
	reqID, _ := newHandoffRequestID()
	req := handoffRequest{
		ID: reqID, Kind: handoffKindContinue, Status: handoffStatusPending,
		CreatedAt: now, ExpiresAt: now.Add(handoffRequestTTL),
		Predecessor: handoffPredecessor{
			Loop: "example-prev", ConfigPath: predCfg, StateDir: predState,
			ControlDigest: controlDigest(ctl), SuccessionHold: "paused",
		},
		Continue: &handoffContinueSpec{
			Name: "example-new", Project: project, Directory: succDir,
			ThreadID: "thr_example_new", Provider: "codex", Task: "Continue task",
		},
	}
	req.Digest = req.ComputeDigest()
	if err := addPendingHandoffRequest(panelDir, req, now); err != nil {
		t.Fatal(err)
	}
	c := &panelChanges{
		ctx:      context.Background(),
		registry: regDir,
		reader:   &dockReader{panelDir: panelDir},
		now:      time.Now,
	}
	res := c.executeHandoffContinue(context.Background(), panelDir, req, &panelHandoffReview{
		ID: reqID, Kind: handoffKindContinue, RequestDigest: req.Digest,
		ControlDigest: controlDigest(ctl), SuccessionHold: "paused",
	}, now)
	if res.Outcome != "refused" {
		t.Fatalf("expected refused when predecessor already continued elsewhere, got %+v", res)
	}
	if _, statErr := os.Stat(succDir); !os.IsNotExist(statErr) {
		t.Fatalf("expected precheck to refuse before writing %s", succDir)
	}
}
