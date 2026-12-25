package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

type studioWorkTestEnv struct {
	t             *testing.T
	root          string
	repo          string
	otherRepo     string
	registryDir   string
	accountsDir   string
	routesPath    string
	entry         registry.Entry
	parentKey     string
	handler       *panelHandler
	session       string
	now           time.Time
	mu            sync.Mutex
	gitCalls      int
	startCalls    int
	startedAgents []config.Agent
	startErr      error
}

func newStudioWorkTestEnv(t *testing.T, parentModel, parentEffort string, maxActive, maxPerDay int) *studioWorkTestEnv {
	t.Helper()
	root := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	isolateTestUserDir(t, filepath.Join(root, "user"))
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")

	repo := filepath.Join(root, "example-repo")
	otherRepo := filepath.Join(root, "other-repo")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(otherRepo, 0o700); err != nil {
		t.Fatal(err)
	}

	stateDir := filepath.Join(root, "state", "example-coord")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := control.Save(stateDir, control.File{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if maxActive > 0 && maxPerDay > 0 {
		if err := nativelane.Enable(stateDir, maxActive, maxPerDay, "claude-code"); err != nil {
			t.Fatal(err)
		}
	}

	cliPath := filepath.Join(root, "claude-cli")
	if err := os.WriteFile(cliPath, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(root, "cfg", "looptender.yaml")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	cfgYAML := fmt.Sprintf(`version: 1
loop:
  name: example-coord
  state_dir: %q
  adapter: claude
  provider: claude-code
  group: primary-limit
  claude:
    cli: %q
    workdir: %q
    model: %q
    effort: %q
  progress:
    repositories:
      - %q
  prompt: "Fictional coordinator prompt."
`, stateDir, cliPath, repo, parentModel, parentEffort, repo)
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(cfgPath); err != nil {
		t.Fatalf("test config invalid: %v", err)
	}

	regDir := filepath.Join(root, "registry")
	entry, err := registry.Add(regDir, "example-coord", cfgPath, stateDir)
	if err != nil {
		t.Fatal(err)
	}

	accountsDir := filepath.Join(root, "accounts")
	if err := os.MkdirAll(accountsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	routesPath := filepath.Join(root, "routes.yaml")
	routesYAML := `version: 1
routes:
  - id: claude-sonnet-a
    provider: claude-code
    model: claude-sonnet-5-5
    effort: medium
    group: acct-a
    account: 0000000000000000000000000000000a
    enter: headless
  - id: claude-opus-b
    provider: claude-code
    model: claude-opus-5-5
    effort: high
    group: acct-b
    account: 0000000000000000000000000000000b
    enter: headless
  - id: claude-haiku-c
    provider: claude-code
    model: claude-haiku-5-5
    effort: low
    group: acct-c
    account: 0000000000000000000000000000000c
    enter: headless
`
	if err := os.WriteFile(routesPath, []byte(routesYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOOPTENDER_ROUTES_FILE", routesPath)
	if _, err := config.LoadRoutes(routesPath); err != nil {
		t.Fatalf("test routes.yaml invalid: %v", err)
	}

	env := &studioWorkTestEnv{
		t:           t,
		root:        root,
		repo:        repo,
		otherRepo:   otherRepo,
		registryDir: regDir,
		accountsDir: accountsDir,
		routesPath:  routesPath,
		entry:       entry,
		parentKey:   dockKey(entry.ID),
		now:         dockNow,
	}

	oldDeps := lanesNativeDeps
	oldAdmit := lanesAdmitted
	lanesNativeDeps = nativelane.Deps{
		Now: func() time.Time { return env.now },
		Git: func(_ context.Context, _ string, args ...string) error {
			env.mu.Lock()
			env.gitCalls++
			env.mu.Unlock()
			if len(args) >= 6 && args[0] == "worktree" && args[1] == "add" {
				return os.MkdirAll(args[5], 0o700)
			}
			return nil
		},
		Start: func(_ context.Context, agent config.Agent, _, _ string) error {
			env.mu.Lock()
			env.startCalls++
			env.startedAgents = append(env.startedAgents, agent)
			err := env.startErr
			env.mu.Unlock()
			return err
		},
	}
	lanesAdmitted = func() (bool, string) { return true, "" }
	t.Cleanup(func() {
		lanesNativeDeps = oldDeps
		lanesAdmitted = oldAdmit
	})

	ps, err := newPanelState(47777, time.Hour, func() time.Time { return env.now })
	if err != nil {
		t.Fatal(err)
	}
	sess, err := ps.newSessionFor(true)
	if err != nil {
		t.Fatal(err)
	}
	reader := &dockReader{
		ctx:         context.Background(),
		directory:   regDir,
		accountsDir: accountsDir,
		refresh:     dockDefaultRefresh,
		staleAfter:  defaultStaleAfter,
		query:       inspectDaemon,
	}
	changes, err := newPanelChanges(context.Background(), regDir, reader, env.now, func() time.Time { return env.now })
	if err != nil {
		t.Fatal(err)
	}
	changes.controlsOnly = true
	changes.personSession = ps.personSession
	api, err := newStudioAPI(reader, dockDefaultRefresh, "")
	if err != nil {
		t.Fatal(err)
	}
	api.work = newStudioWorkReader(regDir, func() time.Time { return env.now })

	env.handler = &panelHandler{
		state:   ps,
		guard:   newDockGuard(47777),
		changes: changes,
		studio:  api,
	}
	env.session = sess
	return env
}

func (e *studioWorkTestEnv) post(path string, body any, form, session string) *httptest.ResponseRecorder {
	e.t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		e.t.Fatal(err)
	}
	host := "127.0.0.1:47777"
	r := httptest.NewRequest(http.MethodPost, "http://"+host+e.handler.state.pagePath()+path, bytes.NewReader(b))
	r.Host = host
	r.Header.Set("Origin", "http://"+host)
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.Header.Set("Sec-Fetch-Mode", "cors")
	r.Header.Set("Sec-Fetch-Dest", "empty")
	r.Header.Set("Content-Type", "application/json")
	if form != "" {
		r.Header.Set(panelFormHeader, form)
	}
	if session != "" {
		r.AddCookie(&http.Cookie{Name: panelCookieName, Value: session})
	}
	w := httptest.NewRecorder()
	e.handler.ServeHTTP(w, r)
	return w
}

func (e *studioWorkTestEnv) formToken() string {
	return e.handler.changes.prepareValue(e.session)
}

func TestStudioWorkNewPrepareAndConfirmHappyPathAndAccountsOrder(t *testing.T) {
	carriesAgreement := expectLaneAgreement(t)
	env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)

	dirA := filepath.Join(env.root, "acct-dir-a")
	dirC := filepath.Join(env.root, "acct-dir-c")
	cli := filepath.Join(env.root, "claude-cli")
	for _, d := range []string{dirA, dirC} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	var idA, idC string
	who := accounts.ReserveChanger{By: "person", Caller: "person", Via: "panel"}
	if err := accounts.Update(env.accountsDir, func(f *accounts.File) error {
		eA := accounts.NewEntry(*f, accounts.Entry{Label: "Example A", Provider: "claude-code", Mode: "explicit_directory", Directory: dirA, CLI: cli, Workdir: env.repo}, "person", env.now, []string{"HOME=/example"})
		eC := accounts.NewEntry(*f, accounts.Entry{Label: "Example C", Provider: "claude-code", Mode: "explicit_directory", Directory: dirC, CLI: cli, Workdir: env.repo}, "person", env.now, []string{"HOME=/example"})
		f.Entries = append(f.Entries, eA, eC)
		idA, idC = eA.ID, eC.ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	routesYAML := fmt.Sprintf(`version: 1
routes:
  - id: claude-sonnet-a
    provider: claude-code
    model: claude-sonnet-5-5
    effort: medium
    group: acct-a
    account: %s
    account_dir: %s
    enter: headless
  - id: claude-haiku-c
    provider: claude-code
    model: claude-haiku-5-5
    effort: low
    group: acct-c
    account: %s
    account_dir: %s
    enter: headless
`, idA, dirA, idC, dirC)
	if err := os.WriteFile(env.routesPath, []byte(routesYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.SetOrder(env.accountsDir, []string{idC, idA}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := accounts.SetDefaultRouteOrder(env.accountsDir, true, who, env.now); err != nil {
		t.Fatal(err)
	}

	w := env.post(studioWorkNewPrepare, studioWorkNewPrepareRequest{
		Parent: env.parentKey,
		ID:     "docs-lane",
		Repo:   env.repo,
		Base:   "origin/main",
		Branch: "cb/docs-lane",
		Brief:  "Write fictional API docs for Studio Work.",
	}, env.formToken(), env.session)
	if w.Code != http.StatusOK {
		t.Fatalf("prepare status=%d body=%s", w.Code, w.Body.String())
	}
	var prep studioWorkNewReply
	if err := json.Unmarshal(w.Body.Bytes(), &prep); err != nil {
		t.Fatal(err)
	}
	if prep.SchemaVersion != 2 || prep.Preview == nil {
		t.Fatalf("unexpected prepare reply: %+v", prep)
	}
	if prep.Preview.Route != "claude-haiku-c" || prep.Preview.RouteSource != "standard" {
		t.Fatalf("expected Accounts standard order to pick claude-haiku-c, got route=%q source=%q", prep.Preview.Route, prep.Preview.RouteSource)
	}
	if prep.Preview.StrongerRoute || prep.Preview.StrongerRouteWarning != "" {
		t.Fatalf("unexpected stronger route warning for haiku under opus: %+v", prep.Preview)
	}
	if prep.Preview.Caps.MaxActive != 2 || prep.Preview.Caps.MaxPerDay != 6 || prep.Preview.Caps.Running != 0 {
		t.Fatalf("unexpected caps: %+v", prep.Preview.Caps)
	}
	if !strings.HasPrefix(prep.Preview.BriefDigest, "sha256:") {
		t.Fatalf("expected sha256 brief digest, got %q", prep.Preview.BriefDigest)
	}

	w = env.post(studioWorkNewConfirm, studioWorkNewConfirmRequest{
		Action: studioWorkNewAction,
	}, prep.Preview.Form, env.session)
	if w.Code != http.StatusOK {
		t.Fatalf("confirm status=%d body=%s", w.Code, w.Body.String())
	}
	var conf studioWorkNewReply
	if err := json.Unmarshal(w.Body.Bytes(), &conf); err != nil {
		t.Fatal(err)
	}
	if conf.Result == nil || conf.Result.Outcome != "done" || conf.Result.Lane == nil {
		t.Fatalf("unexpected confirm reply: %+v", conf)
	}
	if conf.Result.Lane.ID != "docs-lane" || conf.Result.Lane.State != nativelane.Running || conf.Result.Lane.Route != "claude-haiku-c" {
		t.Fatalf("unexpected lane: %+v", conf.Result.Lane)
	}
	if len(env.startedAgents) != 1 || env.startedAgents[0].Claude == nil || env.startedAgents[0].Claude.CLI == "" {
		t.Fatalf("standard route launch must set Claude.CLI, got %+v", env.startedAgents)
	}
	carriesAgreement(env.entry.StateDir, "docs-lane")

	w2 := env.post(studioWorkNewConfirm, studioWorkNewConfirmRequest{
		Action: studioWorkNewAction,
	}, prep.Preview.Form, env.session)
	var replay studioWorkNewReply
	if err := json.Unmarshal(w2.Body.Bytes(), &replay); err != nil || replay.Result == nil || replay.Result.Outcome != "review_again" || !replay.Result.Retry {
		t.Fatalf("reused confirm token must return review_again, got %d %s", w2.Code, w2.Body.String())
	}

	rawAudit, err := os.ReadFile(filepath.Join(nativelane.Dir(env.entry.StateDir), studioWorkAuditFileName))
	if err != nil {
		t.Fatalf("audit file missing: %v", err)
	}
	if strings.Contains(string(rawAudit), env.session) || strings.Contains(string(rawAudit), "Write fictional API docs") {
		t.Fatalf("audit file leaked session token or brief text: %s", rawAudit)
	}
	var af studioWorkAuditFile
	if err := json.Unmarshal(rawAudit, &af); err != nil || af.Version != 1 || len(af.Entries) != 1 || af.Entries[0].Outcome != "started" {
		t.Fatalf("unexpected audit file: %v %+v", err, af)
	}
}

func TestStudioWorkNewFableUnrecognisedAndUnnamedLanesAsk(t *testing.T) {
	for _, tc := range []struct {
		name, model, parent, warning string
	}{
		{"fable_under_opus", "claude-fable-5-2", "claude-opus-5-6", "stronger model"},
		{"fable_under_sonnet", "claude-fable-5-2", "claude-sonnet-5-6", "stronger model"},
		{"fable_under_haiku", "claude-fable-5-2", "claude-haiku-5-5", "stronger model"},
		{"unrecognised_under_opus", "claude-example-9", "claude-opus-5-6", "does not recognise claude-example-9"},
		{"named_under_unnamed", "claude-opus-5-6", "", "because the parent loop names no model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newStudioWorkTestEnv(t, tc.parent, "high", 2, 6)
			raw, err := os.ReadFile(env.routesPath)
			if err != nil {
				t.Fatal(err)
			}
			routes := strings.Replace(string(raw), "model: claude-opus-5-5", "model: "+tc.model, 1)
			if err := os.WriteFile(env.routesPath, []byte(routes), 0o600); err != nil {
				t.Fatal(err)
			}
			for _, confirmed := range []bool{false, true} {
				w := env.post(studioWorkNewPrepare, studioWorkNewPrepareRequest{
					Parent: env.parentKey, ID: "example-lane", Repo: env.repo, Branch: "cb/example-lane", Route: "claude-opus-b", Brief: "Fictional brief.",
				}, env.formToken(), env.session)
				var prep studioWorkNewReply
				if err := json.Unmarshal(w.Body.Bytes(), &prep); err != nil || prep.Preview == nil {
					t.Fatalf("prepare: %v %s", err, w.Body.String())
				}
				if !prep.Preview.StrongerRoute || !strings.Contains(prep.Preview.StrongerRouteWarning, tc.warning) {
					t.Fatalf("expected a warning containing %q, got %+v", tc.warning, prep.Preview)
				}
				w = env.post(studioWorkNewConfirm, studioWorkNewConfirmRequest{Action: studioWorkNewAction, ConfirmStrongerRoute: confirmed}, prep.Preview.Form, env.session)
				var reply studioWorkNewReply
				if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil || reply.Result == nil {
					t.Fatalf("confirm: %v %s", err, w.Body.String())
				}
				want, starts := "refused", 0
				if confirmed {
					want, starts = "done", 1
				}
				if reply.Result.Outcome != want || env.startCalls != starts {
					t.Fatalf("confirmed=%v: outcome %q with %d starts, want %q with %d", confirmed, reply.Result.Outcome, env.startCalls, want, starts)
				}
			}
		})
	}
}

func TestStudioWorkNewStrongerRouteWarningAndExplicitConfirm(t *testing.T) {
	env := newStudioWorkTestEnv(t, "claude-sonnet-5-5", "medium", 2, 6)

	req := studioWorkNewPrepareRequest{
		Parent: env.parentKey,
		ID:     "opus-lane",
		Repo:   env.repo,
		Branch: "cb/opus-lane",
		Route:  "claude-opus-b",
		Brief:  "Fictional complex task requiring explicit confirmation.",
	}
	w := env.post(studioWorkNewPrepare, req, env.formToken(), env.session)
	if w.Code != http.StatusOK {
		t.Fatalf("prepare status=%d body=%s", w.Code, w.Body.String())
	}
	var prep studioWorkNewReply
	if err := json.Unmarshal(w.Body.Bytes(), &prep); err != nil || prep.Preview == nil {
		t.Fatalf("decode prepare: %v %s", err, w.Body.String())
	}
	if !prep.Preview.StrongerRoute || prep.Preview.StrongerRouteWarning == "" || len(prep.Preview.Warnings) == 0 {
		t.Fatalf("expected strongerRoute warning in preview, got %+v", prep.Preview)
	}

	wRefuse := env.post(studioWorkNewConfirm, studioWorkNewConfirmRequest{
		Action:               studioWorkNewAction,
		ConfirmStrongerRoute: false,
	}, prep.Preview.Form, env.session)
	var refused studioWorkNewReply
	if err := json.Unmarshal(wRefuse.Body.Bytes(), &refused); err != nil || refused.Result == nil || refused.Result.Outcome != "refused" {
		t.Fatalf("confirm without confirmStrongerRoute must refuse, got %d %s", wRefuse.Code, wRefuse.Body.String())
	}
	if env.startCalls != 0 {
		t.Fatalf("lane must not start when confirmStrongerRoute is false")
	}

	w2 := env.post(studioWorkNewPrepare, req, env.formToken(), env.session)
	var prep2 studioWorkNewReply
	if err := json.Unmarshal(w2.Body.Bytes(), &prep2); err != nil || prep2.Preview == nil {
		t.Fatalf("second prepare failed: %v %s", err, w2.Body.String())
	}
	wOK := env.post(studioWorkNewConfirm, studioWorkNewConfirmRequest{
		Action:               studioWorkNewAction,
		ConfirmStrongerRoute: true,
	}, prep2.Preview.Form, env.session)
	var okReply studioWorkNewReply
	if err := json.Unmarshal(wOK.Body.Bytes(), &okReply); err != nil || okReply.Result == nil || okReply.Result.Outcome != "done" {
		t.Fatalf("confirm with confirmStrongerRoute=true must succeed, got %d %s", wOK.Code, wOK.Body.String())
	}
	if env.startCalls != 1 {
		t.Fatalf("expected 1 start call, got %d", env.startCalls)
	}
}

func TestStudioWorkNewNonPersonAndCSRFControlsReturn403(t *testing.T) {
	req := studioWorkNewPrepareRequest{
		Parent: "l000000000001",
		ID:     "blocked-lane",
		Repo:   "/tmp/example",
		Branch: "cb/blocked",
		Brief:  "Fictional brief.",
	}

	t.Run("bb_caller_panel_403", func(t *testing.T) {
		env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)
		env.handler.changes.caller = "thr_example0001"
		req.Parent, req.Repo = env.parentKey, env.repo
		w := env.post(studioWorkNewPrepare, req, env.formToken(), env.session)
		if w.Code != http.StatusForbidden {
			t.Fatalf("BB caller panel must return 403 on prepare, got %d %s", w.Code, w.Body.String())
		}
		wc := env.post(studioWorkNewConfirm, studioWorkNewConfirmRequest{Action: studioWorkNewAction}, env.formToken(), env.session)
		if wc.Code != http.StatusForbidden {
			t.Fatalf("BB caller panel must return 403 on confirm, got %d %s", wc.Code, wc.Body.String())
		}
	})

	t.Run("supervised_panel_403", func(t *testing.T) {
		env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)
		env.handler.changes.supervised = true
		req.Parent, req.Repo = env.parentKey, env.repo
		w := env.post(studioWorkNewPrepare, req, env.formToken(), env.session)
		if w.Code != http.StatusForbidden {
			t.Fatalf("supervised panel must return 403 on prepare, got %d %s", w.Code, w.Body.String())
		}
		wc := env.post(studioWorkNewConfirm, studioWorkNewConfirmRequest{Action: studioWorkNewAction}, env.formToken(), env.session)
		if wc.Code != http.StatusForbidden {
			t.Fatalf("supervised panel must return 403 on confirm, got %d %s", wc.Code, wc.Body.String())
		}
	})

	t.Run("non_person_session_403", func(t *testing.T) {
		env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)
		nonPersonSess, err := env.handler.state.newSessionFor(false)
		if err != nil {
			t.Fatal(err)
		}
		req.Parent, req.Repo = env.parentKey, env.repo
		tok := env.handler.changes.prepareValue(nonPersonSess)
		w := env.post(studioWorkNewPrepare, req, tok, nonPersonSess)
		if w.Code != http.StatusForbidden {
			t.Fatalf("non-person session must return 403 on prepare, got %d %s", w.Code, w.Body.String())
		}
		wc := env.post(studioWorkNewConfirm, studioWorkNewConfirmRequest{Action: studioWorkNewAction}, tok, nonPersonSess)
		if wc.Code != http.StatusForbidden {
			t.Fatalf("non-person session must return 403 on confirm, got %d %s", wc.Code, wc.Body.String())
		}
	})

	t.Run("studio_dir_files_served_403", func(t *testing.T) {
		env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)
		env.handler.state.filesServed = true
		req.Parent, req.Repo = env.parentKey, env.repo
		w := env.post(studioWorkNewPrepare, req, env.formToken(), env.session)
		if w.Code != http.StatusForbidden {
			t.Fatalf("studio-dir panel must return 403 on prepare, got %d %s", w.Code, w.Body.String())
		}
		wc := env.post(studioWorkNewConfirm, studioWorkNewConfirmRequest{Action: studioWorkNewAction}, env.formToken(), env.session)
		if wc.Code != http.StatusForbidden {
			t.Fatalf("studio-dir panel must return 403 on confirm, got %d %s", wc.Code, wc.Body.String())
		}
	})

	t.Run("read_only_panel_403", func(t *testing.T) {
		env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)
		token := env.formToken()
		env.handler.changes = nil
		req.Parent, req.Repo = env.parentKey, env.repo
		w := env.post(studioWorkNewPrepare, req, token, env.session)
		if w.Code != http.StatusForbidden {
			t.Fatalf("read-only panel must return 403 on prepare, got %d %s", w.Code, w.Body.String())
		}
		wc := env.post(studioWorkNewConfirm, studioWorkNewConfirmRequest{Action: studioWorkNewAction}, token, env.session)
		if wc.Code != http.StatusForbidden {
			t.Fatalf("read-only panel must return 403 on confirm, got %d %s", wc.Code, wc.Body.String())
		}
	})

	t.Run("csrf_token_mismatch_403", func(t *testing.T) {
		env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)
		req.Parent, req.Repo = env.parentKey, env.repo
		w := env.post(studioWorkNewPrepare, req, "wrong-csrf-token", env.session)
		if w.Code != http.StatusForbidden {
			t.Fatalf("mismatched X-Keepgoing-Form must return 403, got %d %s", w.Code, w.Body.String())
		}
		wMissing := env.post(studioWorkNewPrepare, req, "", env.session)
		if wMissing.Code != http.StatusForbidden {
			t.Fatalf("missing X-Keepgoing-Form must return 403, got %d %s", wMissing.Code, wMissing.Body.String())
		}
	})
}

func TestStudioWorkNewRemoteServerReturns403(t *testing.T) {
	h := newRemoteHarness(t)
	h.pairAndSignIn()
	for _, path := range []string{"/api/v2/work/new/prepare", "/api/v2/work/new/confirm"} {
		w := h.do(http.MethodPost, path, map[string]string{"parent": "l000000000001"}, nil)
		if w.Code != http.StatusForbidden {
			t.Fatalf("remote POST %s must return 403, got %d %s", path, w.Code, w.Body.String())
		}
	}
}

func TestStudioWorkNewBoundsHoldsDriftAndUnknownOutcome(t *testing.T) {
	t.Run("lanes_disabled_refused", func(t *testing.T) {
		env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 0, 0)
		w := env.post(studioWorkNewPrepare, studioWorkNewPrepareRequest{
			Parent: env.parentKey, ID: "l1", Repo: env.repo, Branch: "cb/l1", Brief: "Fictional brief.",
		}, env.formToken(), env.session)
		var rep studioWorkNewReply
		if err := json.Unmarshal(w.Body.Bytes(), &rep); err != nil || rep.Result == nil || rep.Result.Outcome != "refused" || rep.Result.Field != "parent" || !strings.Contains(rep.Result.Text, "not turned on") {
			t.Fatalf("expected disabled refusal, got %d %s", w.Code, w.Body.String())
		}
	})

	t.Run("cap_exceeded_refused", func(t *testing.T) {
		env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 1, 5)
		w1 := env.post(studioWorkNewPrepare, studioWorkNewPrepareRequest{
			Parent: env.parentKey, ID: "first-lane", Repo: env.repo, Branch: "cb/first", Brief: "Fictional brief 1.",
		}, env.formToken(), env.session)
		var p1 studioWorkNewReply
		_ = json.Unmarshal(w1.Body.Bytes(), &p1)
		env.post(studioWorkNewConfirm, studioWorkNewConfirmRequest{Action: studioWorkNewAction}, p1.Preview.Form, env.session)

		w2 := env.post(studioWorkNewPrepare, studioWorkNewPrepareRequest{
			Parent: env.parentKey, ID: "second-lane", Repo: env.repo, Branch: "cb/second", Brief: "Fictional brief 2.",
		}, env.formToken(), env.session)
		var rep studioWorkNewReply
		if err := json.Unmarshal(w2.Body.Bytes(), &rep); err != nil || rep.Result == nil || rep.Result.Outcome != "refused" || !strings.Contains(rep.Result.Text, "Cap reached") {
			t.Fatalf("expected cap refusal, got %d %s", w2.Code, w2.Body.String())
		}
	})

	t.Run("cross_project_repo_refused", func(t *testing.T) {
		env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)
		w := env.post(studioWorkNewPrepare, studioWorkNewPrepareRequest{
			Parent: env.parentKey, ID: "xproj", Repo: env.otherRepo, Branch: "cb/xproj", Brief: "Fictional brief.",
		}, env.formToken(), env.session)
		var rep studioWorkNewReply
		if err := json.Unmarshal(w.Body.Bytes(), &rep); err != nil || rep.Result == nil || rep.Result.Outcome != "refused" || rep.Result.Field != "repo" || !strings.Contains(rep.Result.Text, "another project's repository") {
			t.Fatalf("expected cross-project refusal, got %d %s", w.Code, w.Body.String())
		}
	})

	t.Run("parent_paused_refused", func(t *testing.T) {
		env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)
		if err := control.Save(env.entry.StateDir, control.File{Enabled: true, Paused: true}); err != nil {
			t.Fatal(err)
		}
		w := env.post(studioWorkNewPrepare, studioWorkNewPrepareRequest{
			Parent: env.parentKey, ID: "paused-lane", Repo: env.repo, Branch: "cb/paused", Brief: "Fictional brief.",
		}, env.formToken(), env.session)
		var rep studioWorkNewReply
		if err := json.Unmarshal(w.Body.Bytes(), &rep); err != nil || rep.Result == nil || rep.Result.Outcome != "refused" || !strings.Contains(rep.Result.Text, "paused") {
			t.Fatalf("expected paused refusal, got %d %s", w.Code, w.Body.String())
		}
	})

	t.Run("control_changed_between_prepare_and_confirm", func(t *testing.T) {
		env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)
		w := env.post(studioWorkNewPrepare, studioWorkNewPrepareRequest{
			Parent: env.parentKey, ID: "drift-lane", Repo: env.repo, Branch: "cb/drift", Brief: "Fictional brief.",
		}, env.formToken(), env.session)
		var prep studioWorkNewReply
		_ = json.Unmarshal(w.Body.Bytes(), &prep)
		if err := control.Save(env.entry.StateDir, control.File{Enabled: true, Note: "changed"}); err != nil {
			t.Fatal(err)
		}
		wc := env.post(studioWorkNewConfirm, studioWorkNewConfirmRequest{Action: studioWorkNewAction}, prep.Preview.Form, env.session)
		var conf studioWorkNewReply
		if err := json.Unmarshal(wc.Body.Bytes(), &conf); err != nil || conf.Result == nil || conf.Result.Outcome != "review_again" {
			t.Fatalf("expected review_again on control drift, got %d %s", wc.Code, wc.Body.String())
		}
	})

	t.Run("damaged_usage_limit_refused", func(t *testing.T) {
		env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)
		w := env.post(studioWorkNewPrepare, studioWorkNewPrepareRequest{
			Parent: env.parentKey, ID: "limit-lane", Repo: env.repo, Branch: "cb/limit", Brief: "Fictional brief.",
		}, env.formToken(), env.session)
		var prep studioWorkNewReply
		_ = json.Unmarshal(w.Body.Bytes(), &prep)
		path := filepath.Join(env.entry.StateDir, state.UsageLimitFileName)
		if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		wc := env.post(studioWorkNewConfirm, studioWorkNewConfirmRequest{Action: studioWorkNewAction}, prep.Preview.Form, env.session)
		var conf studioWorkNewReply
		if err := json.Unmarshal(wc.Body.Bytes(), &conf); err != nil || conf.Result == nil || conf.Result.Outcome != "refused" || !strings.Contains(conf.Result.Text, state.UsageLimitFileName) {
			t.Fatalf("expected a refusal naming the record, got %d %s", wc.Code, wc.Body.String())
		}
		f, _, err := nativelane.Load(env.entry.StateDir)
		if kept, rerr := os.ReadFile(path); err != nil || len(f.Lanes) != 0 || rerr != nil || string(kept) != "{" {
			t.Fatalf("lanes %+v %v, record %q %v", f.Lanes, err, kept, rerr)
		}
	})

	t.Run("unknown_outcome_holds_slot", func(t *testing.T) {
		env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 1, 6)
		env.startErr = errors.New("runner start failed")
		w := env.post(studioWorkNewPrepare, studioWorkNewPrepareRequest{
			Parent: env.parentKey, ID: "unknown-lane", Repo: env.repo, Branch: "cb/unknown", Brief: "Fictional brief.",
		}, env.formToken(), env.session)
		var prep studioWorkNewReply
		_ = json.Unmarshal(w.Body.Bytes(), &prep)
		wc := env.post(studioWorkNewConfirm, studioWorkNewConfirmRequest{Action: studioWorkNewAction}, prep.Preview.Form, env.session)
		var conf studioWorkNewReply
		if err := json.Unmarshal(wc.Body.Bytes(), &conf); err != nil || conf.Result == nil || conf.Result.Outcome != "uncertain" || conf.Result.Lane == nil || conf.Result.Lane.State != nativelane.Unknown {
			t.Fatalf("expected uncertain unknown lane, got %d %s", wc.Code, wc.Body.String())
		}

		w2 := env.post(studioWorkNewPrepare, studioWorkNewPrepareRequest{
			Parent: env.parentKey, ID: "after-unknown", Repo: env.repo, Branch: "cb/after-unknown", Brief: "Fictional brief 2.",
		}, env.formToken(), env.session)
		var rep2 studioWorkNewReply
		if err := json.Unmarshal(w2.Body.Bytes(), &rep2); err != nil || rep2.Result == nil || rep2.Result.Outcome != "refused" || !strings.Contains(rep2.Result.Text, "Cap reached") {
			t.Fatalf("unknown lane must hold its max-active slot, got %d %s", w2.Code, w2.Body.String())
		}
	})

	t.Run("coordinator_kind_refused", func(t *testing.T) {
		env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)
		w := env.post(studioWorkNewPrepare, studioWorkNewPrepareRequest{
			Kind: "coordinator", Parent: env.parentKey, Repo: env.repo, Branch: "cb/c", Brief: "Fictional brief.",
		}, env.formToken(), env.session)
		var rep studioWorkNewReply
		if err := json.Unmarshal(w.Body.Bytes(), &rep); err != nil || rep.Result == nil || rep.Result.Outcome != "refused" {
			t.Fatalf("expected coordinator refusal, got %d %s", w.Code, w.Body.String())
		}
	})
}

func TestStudioWorkNewConcurrentConfirmRespectsCapRace(t *testing.T) {
	env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 1, 5)
	forms := make([]string, 2)
	for i := 0; i < 2; i++ {
		w := env.post(studioWorkNewPrepare, studioWorkNewPrepareRequest{
			Parent: env.parentKey,
			ID:     fmt.Sprintf("race-lane-%d", i+1),
			Repo:   env.repo,
			Branch: fmt.Sprintf("cb/race-%d", i+1),
			Brief:  fmt.Sprintf("Fictional concurrent brief %d.", i+1),
		}, env.formToken(), env.session)
		var prep studioWorkNewReply
		if err := json.Unmarshal(w.Body.Bytes(), &prep); err != nil || prep.Preview == nil {
			t.Fatalf("prepare %d failed: %d %s", i, w.Code, w.Body.String())
		}
		forms[i] = prep.Preview.Form
	}

	var started, refused atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		form := forms[i]
		go func() {
			defer wg.Done()
			w := env.post(studioWorkNewConfirm, studioWorkNewConfirmRequest{Action: studioWorkNewAction}, form, env.session)
			var conf studioWorkNewReply
			if json.Unmarshal(w.Body.Bytes(), &conf) == nil && conf.Result != nil {
				switch conf.Result.Outcome {
				case "done":
					started.Add(1)
				case "refused":
					refused.Add(1)
				}
			}
		}()
	}
	wg.Wait()
	if started.Load() != 1 || refused.Load() != 1 {
		t.Fatalf("concurrent cap race: started=%d refused=%d, want 1 and 1", started.Load(), refused.Load())
	}
}

func TestStudioRouteStrongerThan(t *testing.T) {
	cases := []struct {
		name   string
		lane   studioRouteSpec
		parent studioRouteSpec
		want   bool
	}{
		{"opus_over_sonnet", studioRouteSpec{Model: "claude-opus-5-5", Effort: "medium"}, studioRouteSpec{Model: "claude-sonnet-5-5", Effort: "high"}, true},
		{"sonnet_under_opus", studioRouteSpec{Model: "claude-sonnet-5-5", Effort: "high"}, studioRouteSpec{Model: "claude-opus-5-5", Effort: "medium"}, false},
		{"same_model_higher_effort", studioRouteSpec{Model: "claude-sonnet-5-5", Effort: "high"}, studioRouteSpec{Model: "claude-sonnet-5-5", Effort: "medium"}, true},
		{"same_model_equal_effort", studioRouteSpec{Model: "claude-sonnet-5-5", Effort: "medium"}, studioRouteSpec{Model: "claude-sonnet-5-5", Effort: "medium"}, false},
		{"same_model_lower_effort", studioRouteSpec{Model: "claude-sonnet-5-5", Effort: "low"}, studioRouteSpec{Model: "claude-sonnet-5-5", Effort: "medium"}, false},
		{"haiku_under_sonnet", studioRouteSpec{Model: "claude-haiku-5-5", Effort: "high"}, studioRouteSpec{Model: "claude-sonnet-5-5", Effort: "low"}, false},
		{"fable_over_opus", studioRouteSpec{Model: "claude-fable-5-2", Effort: "low"}, studioRouteSpec{Model: "claude-opus-5-6", Effort: "high"}, true},
		{"fable_over_sonnet", studioRouteSpec{Model: "claude-fable-5-2", Effort: "medium"}, studioRouteSpec{Model: "claude-sonnet-5-6", Effort: "medium"}, true},
		{"fable_over_haiku", studioRouteSpec{Model: "fable", Effort: "medium"}, studioRouteSpec{Model: "haiku", Effort: "medium"}, true},
		{"opus_under_fable", studioRouteSpec{Model: "claude-opus-5-6", Effort: "high"}, studioRouteSpec{Model: "claude-fable-5-2", Effort: "low"}, false},
		{"fable_under_fable", studioRouteSpec{Model: "claude-fable-5-2", Effort: "medium"}, studioRouteSpec{Model: "claude-fable-5-1", Effort: "medium"}, false},
		{"fable_higher_effort", studioRouteSpec{Model: "claude-fable-5-2", Effort: "high"}, studioRouteSpec{Model: "claude-fable-5-2", Effort: "medium"}, true},
		{"unrecognised_lane", studioRouteSpec{Model: "claude-example-9", Effort: "low"}, studioRouteSpec{Model: "claude-opus-5-6", Effort: "high"}, true},
		{"unrecognised_lane_by_provider", studioRouteSpec{Provider: "claude-code", Model: "example-9"}, studioRouteSpec{Provider: "claude-code", Model: "claude-opus-5-6"}, true},
		{"unrecognised_lane_with_another_family_word", studioRouteSpec{Model: "claude-mini-9"}, studioRouteSpec{Model: "claude-haiku-5-5"}, true},
		{"unrecognised_parent", studioRouteSpec{Model: "claude-opus-5-6"}, studioRouteSpec{Model: "claude-example-9"}, true},
		{"unrecognised_equal", studioRouteSpec{Model: "claude-example-9", Effort: "medium"}, studioRouteSpec{Model: "Claude-Example-9", Effort: "medium"}, false},
		{"unrecognised_equal_higher_effort", studioRouteSpec{Model: "claude-example-9", Effort: "high"}, studioRouteSpec{Model: "claude-example-9", Effort: "medium"}, true},
		{"unnamed_lane_model", studioRouteSpec{Provider: "claude-code"}, studioRouteSpec{Provider: "claude-code", Model: "claude-opus-5-6"}, true},
		{"unnamed_parent_model", studioRouteSpec{Provider: "claude-code", Model: "claude-haiku-5-5", Effort: "low"}, studioRouteSpec{Provider: "claude-code", Effort: "high"}, true},
		{"unnamed_parent_model_codex", studioRouteSpec{Provider: "codex", Model: "gpt-example"}, studioRouteSpec{Provider: "codex"}, true},
		{"both_unnamed_same_route", studioRouteSpec{Provider: "claude-code", Effort: "high"}, studioRouteSpec{Provider: "claude-code", Effort: "high"}, false},
		{"both_unnamed_without_effort", studioRouteSpec{Provider: "codex"}, studioRouteSpec{Provider: "codex"}, false},
		{"both_unnamed_higher_effort", studioRouteSpec{Provider: "claude-code", Effort: "high"}, studioRouteSpec{Provider: "claude-code", Effort: "medium"}, true},
		{"both_unnamed_lower_effort", studioRouteSpec{Provider: "claude-code", Effort: "low"}, studioRouteSpec{Provider: "claude-code", Effort: "medium"}, false},
		{"unnamed_lane_other_provider", studioRouteSpec{Provider: "codex"}, studioRouteSpec{Provider: "claude-code", Model: "claude-opus-5-6"}, false},
		{"unnamed_parent_other_provider", studioRouteSpec{Provider: "claude-code", Model: "claude-opus-5-6"}, studioRouteSpec{Provider: "codex"}, false},
		{"both_unnamed_other_provider", studioRouteSpec{Provider: "claude-code", Effort: "high"}, studioRouteSpec{Provider: "codex", Effort: "low"}, false},
		{"unnamed_parent_unknown_provider", studioRouteSpec{Provider: "claude-code", Model: "claude-opus-5-6"}, studioRouteSpec{}, false},
		{"codex_higher_effort", studioRouteSpec{Provider: "codex", Model: "gpt-example", Effort: "high"}, studioRouteSpec{Provider: "codex", Model: "gpt-example", Effort: "medium"}, true},
		{"codex_lower_effort", studioRouteSpec{Provider: "codex", Model: "gpt-example", Effort: "low"}, studioRouteSpec{Provider: "codex", Model: "gpt-example", Effort: "medium"}, false},
		{"codex_equal_effort", studioRouteSpec{Provider: "codex", Model: "gpt-example", Effort: "high"}, studioRouteSpec{Provider: "codex", Model: "gpt-example", Effort: "high"}, false},
		{"codex_equal_effort_off_the_scale", studioRouteSpec{Provider: "codex", Model: "gpt-example", Effort: "ultra"}, studioRouteSpec{Provider: "codex", Model: "gpt-example", Effort: "ultra"}, false},
		{"codex_effort_off_the_scale", studioRouteSpec{Provider: "codex", Model: "gpt-example", Effort: "ultra"}, studioRouteSpec{Provider: "codex", Model: "gpt-example", Effort: "high"}, true},
		{"codex_unstated_lane_effort", studioRouteSpec{Provider: "codex", Model: "gpt-example"}, studioRouteSpec{Provider: "codex", Model: "gpt-example", Effort: "high"}, true},
		{"codex_unstated_parent_effort", studioRouteSpec{Provider: "codex", Model: "gpt-example", Effort: "low"}, studioRouteSpec{Provider: "codex", Model: "gpt-example"}, true},
		{"codex_both_efforts_unstated", studioRouteSpec{Provider: "codex", Model: "gpt-example"}, studioRouteSpec{Provider: "codex", Model: "gpt-example"}, false},
		{"codex_unread_lane_effort", studioRouteSpec{Provider: "codex", Model: "gpt-example", Effort: "low", Unread: "a"}, studioRouteSpec{Provider: "codex", Model: "gpt-example", Effort: "high"}, true},
		{"codex_same_unread_effort", studioRouteSpec{Provider: "codex", Model: "gpt-example", Unread: "a"}, studioRouteSpec{Provider: "codex", Model: "gpt-example", Unread: "a"}, false},
		{"codex_different_unread_efforts", studioRouteSpec{Provider: "codex", Model: "gpt-example", Unread: "a"}, studioRouteSpec{Provider: "codex", Model: "gpt-example", Unread: "b"}, true},
		{"codex_weaker_model", studioRouteSpec{Provider: "codex", Model: "gpt-example-mini", Effort: "high"}, studioRouteSpec{Provider: "codex", Model: "gpt-example", Effort: "low"}, false},
		{"claude_unstated_parent_effort", studioRouteSpec{Provider: "claude-code", Model: "claude-opus-5-6", Effort: "high"}, studioRouteSpec{Provider: "claude-code", Model: "claude-opus-5-6"}, false},
		{"other_provider_parent", studioRouteSpec{Model: "claude-example-9"}, studioRouteSpec{Provider: "codex", Model: "gpt-example"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, msg := studioRouteStrongerThan(tc.lane, tc.parent)
			if got != tc.want {
				t.Fatalf("studioRouteStrongerThan(%+v, %+v) = %v (%q), want %v", tc.lane, tc.parent, got, msg, tc.want)
			}
			if got && msg == "" {
				t.Fatalf("expected non-empty warning when stronger")
			}
		})
	}
}

func TestStudioWorkNewStandardRouteCLIEnterAndFollowsStandardConfirm(t *testing.T) {
	t.Run("rejects_non_headless_enter_and_skips_in_default_scan", func(t *testing.T) {
		env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)
		routesYAML := `version: 1
routes:
  - id: claude-bb-new
    provider: claude-code
    model: claude-sonnet-5-5
    effort: medium
    group: acct-bb
    account: 0000000000000000000000000000000d
    enter: new_conversation
    permission_mode: accept-edits
  - id: claude-headless-ok
    provider: claude-code
    model: claude-sonnet-5-5
    effort: medium
    group: acct-a
    account: 0000000000000000000000000000000a
    enter: headless
`
		if err := os.WriteFile(env.routesPath, []byte(routesYAML), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := config.LoadRoutes(env.routesPath); err != nil {
			t.Fatalf("routes.yaml invalid: %v", err)
		}

		wBad := env.post(studioWorkNewPrepare, studioWorkNewPrepareRequest{
			Parent: env.parentKey, ID: "bb-route-lane", Repo: env.repo, Branch: "cb/bb-route", Route: "claude-bb-new", Brief: "Fictional brief.",
		}, env.formToken(), env.session)
		var bad studioWorkNewReply
		if err := json.Unmarshal(wBad.Body.Bytes(), &bad); err != nil || bad.Result == nil || bad.Result.Outcome != "refused" || !strings.Contains(bad.Result.Text, "headless") {
			t.Fatalf("expected refusal for enter: new_conversation route, got %d %s", wBad.Code, wBad.Body.String())
		}

		wDef := env.post(studioWorkNewPrepare, studioWorkNewPrepareRequest{
			Parent: env.parentKey, ID: "def-headless", Repo: env.repo, Branch: "cb/def-headless", Brief: "Fictional brief.",
		}, env.formToken(), env.session)
		var prep studioWorkNewReply
		if err := json.Unmarshal(wDef.Body.Bytes(), &prep); err != nil || prep.Preview == nil {
			t.Fatalf("default prepare failed: %d %s", wDef.Code, wDef.Body.String())
		}
		if prep.Preview.Route != "claude-headless-ok" {
			t.Fatalf("default scan must skip non-headless route and pick claude-headless-ok, got %q", prep.Preview.Route)
		}
		wConf := env.post(studioWorkNewConfirm, studioWorkNewConfirmRequest{Action: studioWorkNewAction}, prep.Preview.Form, env.session)
		var conf studioWorkNewReply
		if err := json.Unmarshal(wConf.Body.Bytes(), &conf); err != nil || conf.Result == nil || conf.Result.Outcome != "done" {
			t.Fatalf("confirm failed: %d %s", wConf.Code, wConf.Body.String())
		}
		if len(env.startedAgents) != 1 || env.startedAgents[0].Claude == nil {
			t.Fatalf("expected 1 started claude agent, got %+v", env.startedAgents)
		}
		got := env.startedAgents[0].Claude
		if got.CLI != filepath.Join(env.root, "claude-cli") {
			t.Fatalf("expected Claude.CLI inherited from parent (%q), got %q", filepath.Join(env.root, "claude-cli"), got.CLI)
		}
		if got.PermissionMode != "" {
			t.Fatalf("expected empty PermissionMode (never BB permission_mode), got %q", got.PermissionMode)
		}
	})

	t.Run("default_cli_when_parent_has_no_claude_config", func(t *testing.T) {
		a, err := studioWorkAgentFromStandardRoute(nil, config.Route{
			ID: "r1", Provider: "claude-code", Model: "claude-sonnet-5-5", Enter: config.EnterHeadless, Group: "g1",
		}, "/example/repo")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if a.Claude == nil || a.Claude.CLI != "claude" {
			t.Fatalf("expected default CLI \"claude\", got %+v", a.Claude)
		}
	})

	t.Run("loop_following_standard_routes_confirms_without_review_again", func(t *testing.T) {
		env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)
		cliPath := filepath.Join(env.root, "claude-cli")
		cfgYAML := fmt.Sprintf(`version: 1
loop:
  name: example-coord
  routes: standard
  state_dir: %q
  adapter: claude
  provider: claude-code
  group: primary-limit
  claude:
    cli: %q
    workdir: %q
    model: "claude-opus-5-5"
    effort: "high"
  progress:
    repositories:
      - %q
  prompt: "Fictional coordinator prompt."
`, env.entry.StateDir, cliPath, env.repo, env.repo)
		if err := os.WriteFile(env.entry.ConfigPath, []byte(cfgYAML), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := config.Load(env.entry.ConfigPath); err != nil {
			t.Fatalf("config with routes: standard invalid: %v", err)
		}

		wPrep := env.post(studioWorkNewPrepare, studioWorkNewPrepareRequest{
			Parent: env.parentKey, ID: "std-follow", Repo: env.repo, Branch: "cb/std-follow", Brief: "Fictional brief.",
		}, env.formToken(), env.session)
		var prep studioWorkNewReply
		if err := json.Unmarshal(wPrep.Body.Bytes(), &prep); err != nil || prep.Preview == nil {
			t.Fatalf("prepare failed: %d %s", wPrep.Code, wPrep.Body.String())
		}
		if prep.Preview.RouteSource != "standard" || prep.Preview.Route != "claude-sonnet-a" {
			t.Fatalf("expected standard claude-sonnet-a, got %q (%q)", prep.Preview.Route, prep.Preview.RouteSource)
		}

		wConf := env.post(studioWorkNewConfirm, studioWorkNewConfirmRequest{Action: studioWorkNewAction}, prep.Preview.Form, env.session)
		var conf studioWorkNewReply
		if err := json.Unmarshal(wConf.Body.Bytes(), &conf); err != nil || conf.Result == nil || conf.Result.Outcome != "done" {
			t.Fatalf("confirm on routes: standard loop must succeed without review_again, got %d %s", wConf.Code, wConf.Body.String())
		}
	})

	t.Run("parent_model_lowered_between_prepare_and_confirm_requires_review_again", func(t *testing.T) {
		env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)
		wPrep := env.post(studioWorkNewPrepare, studioWorkNewPrepareRequest{
			Parent: env.parentKey, ID: "drift-stronger", Repo: env.repo, Branch: "cb/drift-stronger", Route: "claude-opus-b", Brief: "Fictional brief.",
		}, env.formToken(), env.session)
		var prep studioWorkNewReply
		if err := json.Unmarshal(wPrep.Body.Bytes(), &prep); err != nil || prep.Preview == nil || prep.Preview.StrongerRoute {
			t.Fatalf("expected non-stronger prepare under opus parent, got %d %s", wPrep.Code, wPrep.Body.String())
		}
		cliPath := filepath.Join(env.root, "claude-cli")
		lowerYAML := fmt.Sprintf(`version: 1
loop:
  name: example-coord
  state_dir: %q
  adapter: claude
  provider: claude-code
  group: primary-limit
  claude:
    cli: %q
    workdir: %q
    model: "claude-sonnet-5-5"
    effort: "medium"
  progress:
    repositories:
      - %q
  prompt: "Fictional coordinator prompt."
`, env.entry.StateDir, cliPath, env.repo, env.repo)
		if err := os.WriteFile(env.entry.ConfigPath, []byte(lowerYAML), 0o600); err != nil {
			t.Fatal(err)
		}
		wConf := env.post(studioWorkNewConfirm, studioWorkNewConfirmRequest{Action: studioWorkNewAction}, prep.Preview.Form, env.session)
		var conf studioWorkNewReply
		if err := json.Unmarshal(wConf.Body.Bytes(), &conf); err != nil || conf.Result == nil || conf.Result.Outcome != "review_again" {
			t.Fatalf("expected review_again when parent model lowered, got %d %s", wConf.Code, wConf.Body.String())
		}
		if env.startCalls != 0 {
			t.Fatalf("lane must not start when parent route drift makes it stronger")
		}
	})
}

func TestRouteProfileLimitsStudioNewWork(t *testing.T) {
	env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)
	raw, err := os.ReadFile(env.entry.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	follow := strings.Replace(string(raw), "  name: example-coord\n", "  name: example-coord\n  routes: standard\n  route_profile: example-profile\n", 1)
	if err := os.WriteFile(env.entry.ConfigPath, []byte(follow), 0o600); err != nil {
		t.Fatal(err)
	}
	routes, err := os.ReadFile(env.routesPath)
	if err != nil {
		t.Fatal(err)
	}
	useList := func(profiles string) {
		t.Helper()
		if err := os.WriteFile(env.routesPath, []byte(string(routes)+profiles), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	prepare := func(route string) (studioWorkNewReply, string) {
		t.Helper()
		w := env.post(studioWorkNewPrepare, studioWorkNewPrepareRequest{
			Parent: env.parentKey, ID: "profile-lane", Repo: env.repo, Branch: "cb/profile-lane", Route: route, Brief: "Fictional brief.",
		}, env.formToken(), env.session)
		var reply studioWorkNewReply
		if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		return reply, w.Body.String()
	}

	useList("profiles:\n  example-profile: [claude-haiku-c]\n")
	if reply, body := prepare(""); reply.Preview == nil || reply.Preview.Route != "claude-haiku-c" {
		t.Fatalf("the default must come from the profile: %s", body)
	}
	if reply, body := prepare("claude-sonnet-a"); reply.Result == nil || reply.Result.Outcome != "refused" || !strings.Contains(reply.Result.Text, "example-profile") {
		t.Fatalf("a route outside the profile must be refused by name: %s", body)
	}
	useList("")
	if reply, body := prepare("claude-sonnet-a"); reply.Result == nil || reply.Result.Outcome != "refused" {
		t.Fatalf("a missing profile must not open the whole list: %s", body)
	}
	if reply, body := prepare(""); reply.Preview == nil || reply.Preview.Route != "primary" {
		t.Fatalf("with its profile missing only the loop's first route is left: %s", body)
	}

	c := &panelChanges{}
	useList("profiles:\n  example-profile: [claude-haiku-c]\n")
	if _, err := c.resolveStudioWorkRouteFromSource(loadRouteProfileConfig(t, env.entry.ConfigPath), "standard", "claude-sonnet-a", env.repo); err == nil {
		t.Fatal("a reviewed route that left the profile must not start")
	}
}
