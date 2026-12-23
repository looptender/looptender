//go:build unix

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/registry"
)

type reviewAtLimitLoop struct {
	key, cfgPath, stateDir string
}

func addReviewAtLimitLoop(t *testing.T, fx studioRoutesFixture, name, extra string) reviewAtLimitLoop {
	t.Helper()
	base := filepath.Dir(fx.routesPath)
	dir := filepath.Join(base, "loop-"+name)
	stateDir := filepath.Join(dir, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "looptender.yaml")
	body := fmt.Sprintf("version: 1\nloop:\n  name: %s\n  state_dir: %q\n  routes: standard\n  prompt: Continue the fictional task.\n%s", name, stateDir, strings.ReplaceAll(extra, "BASE", base))
	if err := os.WriteFile(cfgPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := control.Save(stateDir, control.File{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	entry, err := registry.Add(fx.regDir, name, cfgPath, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	return reviewAtLimitLoop{key: dockKey(entry.ID), cfgPath: cfgPath, stateDir: stateDir}
}

const (
	reviewClaudeLoop = "  adapter: claude\n  provider: claude-code\n  group: grp-claude-first\n  errors:\n    failover_on: [rate_limit]\n  claude:\n    cli: BASE/fixture-cli\n    workdir: BASE\n    model: claude-sonnet-4-5\n    env:\n      CLAUDE_CONFIG_DIR: BASE/acct-1\n"
	reviewCodexLoop  = "  adapter: codex\n  provider: codex\n  group: grp-codex-first\n  errors:\n    failover_on: [rate_limit]\n  codex:\n    cli: BASE/fixture-cli\n    workdir: BASE\n    model: gpt-5-codex\n"
)

func addCheckedHeadlessRoute(t *testing.T, fx studioRoutesFixture, group string, loops ...reviewAtLimitLoop) {
	t.Helper()
	raw, err := os.ReadFile(fx.routesPath)
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw, []byte("  - id: std-headless-secret\n    provider: codex\n    model: example-checked-model\n    group: "+group+"\n    account_dir: "+filepath.Join(filepath.Dir(fx.routesPath), "acct-2")+"\n    enter: headless\n")...)
	if err := os.WriteFile(fx.routesPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, l := range loops {
		reg := &health.Registry{Candidates: map[string]*health.Entry{"std-headless-secret": {Last: &probe.Result{At: fx.now.Add(-time.Minute), OK: true}}}}
		if err := reg.Save(l.stateDir); err != nil {
			t.Fatal(err)
		}
	}
}

func prepareStandardAdd(t *testing.T, fx studioRoutesFixture) (map[string]studioReviewAtLimit, panelChangeReply, string) {
	t.Helper()
	body := fmt.Sprintf(`{"action":"add","account":%q,"model":"example-codex-model","limit":"grp-codex-added","behavior":"headless","at":1}`, studioRoutesHandle(t, fx, "codex"))
	code, prep, raw := studioRoutesPost(fx, "prepare", body, studioRoutesInfoForm(t, fx))
	if code != http.StatusOK || prep.Preview == nil {
		t.Fatalf("prepare = %d %s", code, raw)
	}
	rows := map[string]studioReviewAtLimit{}
	for _, r := range prep.Preview.LoopsAtLimit {
		if (r.AtLimit == nil) == (r.Problem == "") || (r.Problem == "") != (r.Text == "") {
			t.Fatalf("a row must carry a line or a problem with its text: %+v", r)
		}
		rows[r.Key] = r
	}
	if len(rows) != len(prep.Preview.LoopsAtLimit) {
		t.Fatalf("a loop is listed twice: %s", raw)
	}
	return rows, prep, raw
}

func snapshotAtLimit(t *testing.T, fx studioRoutesFixture) map[string]*studioAtLimit {
	t.Helper()
	rec := fx.w.request(http.MethodGet, studioSnapshotPath, "", nil)
	var snap studioSnapshot
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &snap) != nil {
		t.Fatalf("snapshot = %d %s", rec.Code, rec.Body)
	}
	out := map[string]*studioAtLimit{}
	for _, l := range snap.Loops {
		out[l.Key] = l.AtLimit
	}
	return out
}

func TestStudioRoutesAddReviewServesEachLoopsNewAtLimitLine(t *testing.T) {
	fx := setupStudioRoutesFixture(t, true, false, true)
	moves := addReviewAtLimitLoop(t, fx, "example-moves", reviewClaudeLoop)
	first := addReviewAtLimitLoop(t, fx, "example-first-route", strings.Replace(reviewCodexLoop, "grp-codex-first", "grp-checked", 1))
	off := addReviewAtLimitLoop(t, fx, "example-handoff-off", strings.Replace(reviewClaudeLoop, "[rate_limit]", "[]", 1))
	paused := addReviewAtLimitLoop(t, fx, "example-paused", reviewClaudeLoop)
	same := addReviewAtLimitLoop(t, fx, "example-same-limit", strings.Replace(reviewClaudeLoop, "grp-claude-first", "grp-codex-added", 1))
	if err := control.Save(paused.stateDir, control.File{Enabled: true, Paused: true}); err != nil {
		t.Fatal(err)
	}
	addCheckedHeadlessRoute(t, fx, "grp-checked", moves, off)

	rows, prep, raw := prepareStandardAdd(t, fx)
	if len(rows) != 4 {
		t.Fatalf("review lists %d loops, want the four that gain the route: %s", len(rows), raw)
	}
	for _, key := range []string{same.key, fx.stdLoopKey, fx.ownLoopKey} {
		if _, ok := rows[key]; ok {
			t.Fatalf("a loop that does not gain the route is listed: %s", raw)
		}
	}
	for key, want := range map[string]struct{ text, why string }{
		moves.key:  {"next: Codex · example-checked-model · other provider", ""},
		first.key:  {"waits for reset · none ready", decide.AtLimitWhyNoneReady},
		off.key:    {"waits for reset · handoff off", decide.AtLimitWhyHandoffOff},
		paused.key: {"held · no move until resumed", ""},
	} {
		if got := rows[key].AtLimit; got == nil || got.Text != want.text || got.Why != want.why {
			t.Fatalf("%s = %+v, want %+v", rows[key].Loop, got, want)
		}
	}
	if strings.Contains(raw, "secret") || strings.Contains(raw, "route-") || strings.Contains(raw, "routeId") {
		t.Fatalf("review carries route ids: %s", raw)
	}
	if !strings.Contains(strings.Join(studioAddLines(prep), "\n"), "gain this route at their next check: 4.") {
		t.Fatalf("count line: %q", studioAddLines(prep))
	}
	if got := snapshotAtLimit(t, fx)[first.key]; got == nil || got.Why != decide.AtLimitWhySameGroup {
		t.Fatalf("prepare must change nothing: %+v", got)
	}
	if code, conf, raw := studioRoutesPost(fx, "confirm", `{"action":"add"}`, prep.Preview.Form); code != http.StatusOK || conf.Result == nil || conf.Result.Outcome != "done" {
		t.Fatalf("confirm = %d %s", code, raw)
	}
	served := snapshotAtLimit(t, fx)
	for key, row := range rows {
		if !reflect.DeepEqual(served[key], row.AtLimit) {
			t.Fatalf("%s: review said %+v, the saved route gives %+v", row.Loop, row.AtLimit, served[key])
		}
	}
}

func TestStudioRoutesAddReviewSaysWhenALoopCannotBeRead(t *testing.T) {
	fx := setupStudioRoutesFixture(t, true, false, true)
	config := addReviewAtLimitLoop(t, fx, "example-config", reviewClaudeLoop)
	controls := addReviewAtLimitLoop(t, fx, "example-controls", reviewClaudeLoop)
	moving := addReviewAtLimitLoop(t, fx, "example-moving", reviewClaudeLoop)
	fine := addReviewAtLimitLoop(t, fx, "example-fine", reviewClaudeLoop)
	for path, body := range map[string]string{
		config.cfgPath: "version: 1\nloop: [",
		filepath.Join(controls.stateDir, control.FileName): "{",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := control.Save(moving.stateDir, control.File{Enabled: true, PendingTransfer: &control.PendingBBTransfer{}}); err != nil {
		t.Fatal(err)
	}
	rows, prep, raw := prepareStandardAdd(t, fx)
	if len(rows) != 4 || rows[fine.key].AtLimit == nil {
		t.Fatalf("rows = %s", raw)
	}
	for key, want := range map[string]string{config.key: studioReviewLoopUnread, controls.key: studioReviewRecordsUnread, moving.key: studioReviewRecordsUnread} {
		if got := rows[key]; got.Problem != want || got.AtLimit != nil || !strings.Contains(got.Text, "cannot be read") {
			t.Fatalf("%s = %+v, want %s", got.Loop, got, want)
		}
	}
	joined := strings.Join(studioAddLines(prep), "\n")
	if !strings.Contains(joined, "gain this route at their next check: 3.") || !strings.Contains(joined, "not known whether they gain this route: 1.") {
		t.Fatalf("lines = %q", joined)
	}
}

func TestStudioRoutesAddReviewDoesNotCountLoopsItCouldNotRead(t *testing.T) {
	if got := studioAddLoopLines(routeChangeOut{loopsUnknown: true}); len(got) != 1 || strings.Contains(got[0], "0") || !strings.Contains(got[0], "cannot be read") {
		t.Fatalf("lines = %q", got)
	}
}

func TestStudioRoutesAddReviewAtLimitNamesTheRouterForItsFolder(t *testing.T) {
	fx := setupStudioRoutesFixture(t, true, false, true)
	base := filepath.Dir(fx.routesPath)
	claude := addReviewAtLimitLoop(t, fx, "example-claude", reviewClaudeLoop)
	codex := addReviewAtLimitLoop(t, fx, "example-codex", reviewCodexLoop)
	routerDir := filepath.Join(base, "router")
	if err := os.MkdirAll(routerDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(filepath.Join(routerDir, routerStateFileName), routerStateFile{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(filepath.Join(routerDir, pointerStateFileName), pointerStateFile{Entries: map[string]pointerEntry{"default": {ClientID: "client-default", Path: filepath.Join(base, "acct-1", "settings.json")}}}); err != nil {
		t.Fatal(err)
	}
	fx.w.h.changes.reader.routerDir = routerDir
	rows, _, raw := prepareStandardAdd(t, fx)
	if a, b := rows[claude.key].AtLimit, rows[codex.key].AtLimit; a == nil || b == nil || !a.Router || b.Router {
		t.Fatalf("router = %s", raw)
	}
}

func TestStudioRoutesAddToLoopReviewServesItsNewAtLimitLine(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(map[bool]string{false: "new_list", true: "existing_list"}[existing], func(t *testing.T) {
			w := newPanelAddWorld(t, "claude-code", "explicit_directory", existing)
			f, err := accounts.Load(w.c.routeCatalog)
			if err != nil {
				t.Fatal(err)
			}
			if err := control.Save(loadFixture(t, w.f.cfg).Loop.StateDir, control.File{Enabled: true}); err != nil {
				t.Fatal(err)
			}
			body := fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"example-added-model","limit":"pool-added","behavior":"headless"}`, w.key, f.Handle(w.a.ID))
			reply, _ := w.c.prepareStudioRoute("page", studioLoopAddRequest(t, w, body, true))
			if reply.Preview == nil || len(reply.Preview.LoopsAtLimit) != 1 {
				t.Fatalf("prepare = %+v", reply)
			}
			row := reply.Preview.LoopsAtLimit[0]
			want := map[bool]string{false: "waits for reset · handoff off", true: "waits for reset · none ready"}[existing]
			if row.Key != w.key || row.AtLimit == nil || row.AtLimit.Text != want {
				t.Fatalf("row = %+v %+v", row, row.AtLimit)
			}
			confirm := studioLoopAddRequest(t, w, fmt.Sprintf(`{"action":"add","loop":%q}`, w.key), false)
			if out, _ := w.c.confirmStudioRoute("page", confirm, reply.Preview.Form); out.Result == nil || out.Result.Outcome != "done" {
				t.Fatalf("confirm = %+v", out.Result)
			}
			entry, ok := panelRouteEntry(w.c.registry, w.key)
			if !ok {
				t.Fatal("no registration")
			}
			saved := studioAtLimitOf(atLimitFactsRead(entry, loadFixture(t, w.f.cfg), time.Now()), nil, false)
			if !reflect.DeepEqual(saved, row.AtLimit) {
				t.Fatalf("review said %+v, the saved list gives %+v", row.AtLimit, saved)
			}
		})
	}
}

func TestStudioRoutesAddToLoopReviewSaysWhenItsChecksCannotBeRead(t *testing.T) {
	w := newPanelAddWorld(t, "claude-code", "explicit_directory", true)
	f, err := accounts.Load(w.c.routeCatalog)
	if err != nil {
		t.Fatal(err)
	}
	stateDir := loadFixture(t, w.f.cfg).Loop.StateDir
	if err := control.Save(stateDir, control.File{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, health.FileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"example-added-model","limit":"pool-added","behavior":"headless"}`, w.key, f.Handle(w.a.ID))
	reply, _ := w.c.prepareStudioRoute("page", studioLoopAddRequest(t, w, body, true))
	if reply.Preview == nil || len(reply.Preview.LoopsAtLimit) != 1 {
		t.Fatalf("prepare = %+v", reply)
	}
	if row := reply.Preview.LoopsAtLimit[0]; row.AtLimit != nil || row.Problem != studioReviewRecordsUnread || row.Text == "" {
		t.Fatalf("row = %+v", row)
	}
}
