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
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
)

func TestRouteProfileApprovalKeepsToWhatThePersonReviewed(t *testing.T) {
	makeFakeBBOnPath(t)
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	initTestGitRepo(t, project)
	regDir := filepath.Join(root, "registry")
	panelDir := filepath.Join(panelShortDir(t), "panel")
	list := filepath.Join(root, "user", config.RoutesFileName)
	if err := os.Mkdir(filepath.Dir(list), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.RoutesFileEnv, list)
	write(t, list, routeProfileInitList+"profiles:\n  codex-only: [codex-second]\n  claude-only: [claude-first]\n", 0o600)

	predCfg, predState := writePausedPredecessorLoop(t, root, project, "example-prev", "thr_example_prev")
	base, err := os.ReadFile(predCfg)
	if err != nil {
		t.Fatal(err)
	}
	setProfile := func(profile string) {
		t.Helper()
		lines := "  routes: standard\n"
		if profile != "" {
			lines += "  route_profile: " + profile + "\n"
		}
		write(t, predCfg, string(base)+lines, 0o600)
	}
	setProfile("codex-only")
	if _, err := registry.Add(regDir, "example-prev", predCfg, predState); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BB_THREAD_ID", "thr_example_next")
	t.Setenv("LOOPTENDER_REGISTRY_DIR", regDir)
	succDir := filepath.Join(root, "loops", "example-next")
	var out, errOut bytes.Buffer
	if code := handoffRequestCreateCommand(env{ctx: context.Background(), stdout: &out, stderr: &errOut}, []string{
		"--kind", "continue", "--succeeds", predCfg, "--name", "example-next", "--project", project,
		"--directory", succDir, "--thread", "thr_example_next", "--provider", "codex", "--routes", "standard",
		"--task", "Continue the fictional example task.", "--panel-dir", panelDir, "--json",
	}, nil, exec.LookPath, time.Now); code != exitOK {
		t.Fatalf("create: %d %s", code, errOut.String())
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
		panelStoppedWithin(t, done, "handoff route profile fixture")
	})
	rec, ok := panelLive(context.Background(), panelDir)
	if !ok {
		t.Fatal("panel unavailable")
	}
	page, cookie := panelSession(t, panelDir, rec)
	_, body := dockRequest(t, http.MethodGet, page+dockServerPath, withCookie(cookie))
	var served dockServed
	if err := json.Unmarshal([]byte(body), &served); err != nil {
		t.Fatal(err)
	}
	w := panelChangeWorld{dir: panelDir, root: root, page: page, rec: rec, cookie: cookie, origin: "http://127.0.0.1:" + strconv.Itoa(rec.Port), form: served.Form}

	review := func(line string) string {
		t.Helper()
		_, prep := postHandoffPanel(t, w, created.Request.ID, "prepare", w.form, `{"action":"approve"}`, nil)
		if prep.Preview == nil {
			t.Fatalf("no review: %+v", prep)
		}
		var shown strings.Builder
		for _, l := range prep.Preview.Lines {
			shown.WriteString(l.render(time.Now()) + "\n")
		}
		if !strings.Contains(shown.String(), line) {
			t.Fatalf("the review does not say %q:\n%s", line, shown.String())
		}
		return prep.Preview.Form
	}
	approve := func(form string) panelResult {
		t.Helper()
		_, conf := postHandoffPanel(t, w, created.Request.ID, "confirm", form, `{"action":"approve"}`, nil)
		if conf.Result == nil {
			t.Fatalf("no result: %+v", conf)
		}
		return *conf.Result
	}
	notCreated := func(step string) {
		t.Helper()
		if _, err := os.Stat(succDir); !os.IsNotExist(err) {
			t.Fatalf("%s: the new loop was created: %v", step, err)
		}
	}

	const codexLine = "route profile codex-only"
	for _, changed := range []string{"claude-only", "", "not-in-the-list"} {
		setProfile("codex-only")
		form := review(codexLine)
		setProfile(changed)
		if res := approve(form); res.Outcome != "review_again" || !strings.Contains(res.Text, "route profile changed after you reviewed") {
			t.Fatalf("profile changed to %q after the review: %+v", changed, res)
		}
		notCreated("changed to " + changed)
	}

	setProfile("")
	form := review("Routes: follows the standard route list.")
	setProfile("codex-only")
	if res := approve(form); res.Outcome != "review_again" {
		t.Fatalf("profile added after the review: %+v", res)
	}
	notCreated("profile added")

	form = review(codexLine)
	write(t, list, routeProfileInitList, 0o600)
	if res := approve(form); res.Outcome != "refused" || !strings.Contains(res.Text, "route profile codex-only, which is not in the standard route list") || strings.Contains(res.Text, root) {
		t.Fatalf("profile missing from the list: %+v", res)
	}
	notCreated("profile missing")

	write(t, list, routeProfileInitList+routeProfileInitProfile, 0o600)
	if res := approve(review(codexLine)); res.Outcome != "done" {
		t.Fatalf("unchanged profile: %+v", res)
	}
	if cfg := loadRouteProfileConfig(t, filepath.Join(succDir, config.FileName)); cfg.Loop.RouteProfile != "codex-only" {
		t.Fatalf("the new loop keeps to %q", cfg.Loop.RouteProfile)
	}
}
