package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

const studioMoveToModelsJSON = `[{"model":"example-codex-model","displayName":"Example Codex","isDefault":true,"supportedReasoningEfforts":[{"reasoningEffort":"low"},{"reasoningEffort":"medium"}]},{"model":"example-codex-small","displayName":"Example Codex Small","supportedReasoningEfforts":[]}]`

type studioMoveToWorld struct {
	w        studioWorld
	key      string
	form     string
	cfgPath  string
	stateDir string
	bbCalls  *[]string
}

func newStudioMoveToWorld(t *testing.T, adapter string, person bool) studioMoveToWorld {
	t.Helper()
	base := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(base); err == nil {
		base = resolved
	}
	bin := filepath.Join(base, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bb", "codex", "claude"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	calls := &[]string{}
	oldLook, oldBB := studioMoveToLookPath, studioMoveToBB
	studioMoveToLookPath = func(name string) (string, error) {
		p := filepath.Join(bin, filepath.Base(name))
		if _, err := os.Stat(p); err != nil {
			return "", errors.New("not found")
		}
		return p, nil
	}
	studioMoveToBB = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		*calls = append(*calls, strings.Join(args, " "))
		if len(args) >= 3 && args[0] == "provider" && args[1] == "models" {
			switch args[2] {
			case "codex":
				return []byte(studioMoveToModelsJSON), nil
			case "claude-code":
				return []byte(`[{"model":"example-claude-model","supportedReasoningEfforts":[{"reasoningEffort":"medium"}]}]`), nil
			}
		}
		return nil, errors.New("unavailable")
	}
	t.Cleanup(func() { studioMoveToLookPath, studioMoveToBB = oldLook, oldBB })

	loopDir := filepath.Join(base, "loop")
	stateDir := filepath.Join(loopDir, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(loopDir, "looptender.yaml")
	var body string
	if adapter == "bb" {
		body = "  provider: claude-code\n  group: example-claude\n  adapter: bb\n  bb:\n    thread: thr_example_coordinator\n    model: example-claude-model\n    reasoning: medium\n    cli: " + filepath.Join(bin, "bb") + "\n"
	} else {
		work := filepath.Join(base, "work")
		os.MkdirAll(work, 0o700)
		body = "  provider: claude-code\n  group: example-claude\n  adapter: claude\n  claude:\n    cli: " + filepath.Join(bin, "claude") + "\n    workdir: " + work + "\n"
	}
	cfg := "version: 1\nloop:\n  name: example-coordinator\n  state_dir: " + stateDir + "\n" + body + "  prompt: \"Continue the fictional task.\"\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(cfgPath); err != nil {
		t.Fatalf("fixture config: %v", err)
	}
	if err := control.Save(stateDir, control.File{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	regDir := filepath.Join(base, "registry")
	if err := os.MkdirAll(regDir, 0o700); err != nil {
		t.Fatal(err)
	}
	entry, err := registry.Add(regDir, "example-coordinator", cfgPath, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	w, _ := newStudioWorld(t, "")
	w.h.studio.reader.directory = regDir
	w.h.changes.registry = regDir
	w.h.changes.controlsOnly = false
	w.h.changes.caller = ""
	w.h.changes.supervised = false
	w.h.changes.personSession = func(string) bool { return person }
	if !person {
		w.h.changes.caller = "thr_example_agent"
	}
	var info studioInfo
	_ = json.Unmarshal(w.request(http.MethodGet, studioAPIPrefix, "", nil).Body.Bytes(), &info)
	return studioMoveToWorld{w: w, key: dockKey(entry.ID), form: info.Form, cfgPath: cfgPath, stateDir: stateDir, bbCalls: calls}
}

func (m studioMoveToWorld) call(t *testing.T, step, body, form string) (int, panelChangeReply) {
	t.Helper()
	rec := m.w.request(http.MethodPost, studioLoopsPrefix+m.key+"/"+step, body, func(r *http.Request) { r.Header.Set(panelFormHeader, form) })
	var reply panelChangeReply
	if rec.Code == 200 {
		if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
			t.Fatalf("%s: %s", step, rec.Body)
		}
	}
	return rec.Code, reply
}

func previewText(p *panelPreview) string {
	if p == nil {
		return ""
	}
	var parts []string
	for _, l := range p.Lines {
		b, _ := json.Marshal(l)
		parts = append(parts, string(b))
	}
	return strings.Join(parts, "\n")
}

const studioMoveToCodex = `{"action":"move_to","provider":"codex","model":"example-codex-model","reasoning":"medium"}`

func TestStudioMoveToListsChoicesSoNothingIsTyped(t *testing.T) {
	m := newStudioMoveToWorld(t, "bb", true)
	code, reply := m.call(t, "prepare", `{"action":"move_to_options"}`, m.form)
	if code != 200 || reply.MoveChoices == nil {
		t.Fatalf("options: %d %+v", code, reply)
	}
	o := reply.MoveChoices
	if o.Current.Provider != "claude-code" || o.Current.Model != "example-claude-model" || o.Current.Reasoning != "medium" || len(o.Providers) != 2 {
		t.Fatalf("options %+v", o)
	}
	var codex *studioMoveToProvider
	for i := range o.Providers {
		if o.Providers[i].ID == "codex" {
			codex = &o.Providers[i]
		}
	}
	if codex == nil || !codex.Available || len(codex.Models) != 2 || codex.Models[0].ID != "example-codex-model" || !codex.Models[0].Default || strings.Join(codex.Models[0].Efforts, ",") != "low,medium" || codex.Models[1].Efforts == nil {
		t.Fatalf("codex choices %+v", codex)
	}
	if _, err := os.Stat(filepath.Join(m.stateDir, control.MoveFileName)); !os.IsNotExist(err) {
		t.Fatal("listing choices wrote a move")
	}
	if code, _ := m.call(t, "confirm", `{"action":"move_to_options"}`, m.form); code != http.StatusBadRequest {
		t.Fatalf("options on confirm: %d", code)
	}
}

func TestStudioMoveToAddsARouteInTheSourceEnvironmentAndAsksOneMove(t *testing.T) {
	m := newStudioMoveToWorld(t, "bb", true)
	before, _ := os.ReadFile(m.cfgPath)
	_, reply := m.call(t, "prepare", studioMoveToCodex, m.form)
	if reply.Preview == nil {
		t.Fatalf("prepare: %+v", reply.Result)
	}
	text := previewText(reply.Preview)
	for _, want := range []string{"Adds the route move-codex-", "new BB thread on codex, model example-codex-model, effort medium, permission mode accept-edits", "same BB project and environment as the thread it continues", "nobody types anything", "does not count toward the 3 threads", "at least an hour", "unknown outcome holds the loop", "Automatic handoff settings are unchanged"} {
		if !strings.Contains(text, want) {
			t.Fatalf("review is missing %q:\n%s", want, text)
		}
	}
	if after, _ := os.ReadFile(m.cfgPath); string(after) != string(before) {
		t.Fatal("the review changed the configuration")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(m.cfgPath), "fallbacks.yaml")); !os.IsNotExist(err) {
		t.Fatal("the review wrote a route")
	}
	_, done := m.call(t, "confirm", studioMoveToCodex, reply.Preview.Form)
	if done.Result == nil || done.Result.Outcome != "done" || !strings.Contains(done.Result.Text, "new BB thread on codex") {
		t.Fatalf("confirm: %+v", done.Result)
	}
	cfg, err := config.Load(m.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	fb, err := config.LoadFallbacks(cfg.Loop.Fallbacks)
	if err != nil || len(fb.Candidates) != 1 {
		t.Fatalf("fallbacks %+v %v", fb, err)
	}
	c := fb.Candidates[0]
	if c.Adapter != "bb" || c.Provider != "codex" || c.BB == nil || !c.BB.NewThread || c.BB.Model != "example-codex-model" || c.BB.Reasoning != "medium" || c.BB.Project != "" || c.BB.Environment != "" || c.Disabled {
		t.Fatalf("candidate %+v bb=%+v", c, c.BB)
	}
	if len(cfg.Loop.Errors.FailoverOn) != 0 {
		t.Fatalf("automatic handoff was turned on: %v", cfg.Loop.Errors.FailoverOn)
	}
	req, err := control.LoadMove(m.stateDir)
	if err != nil || req == nil || req.Route != c.ID || req.From != state.Primary {
		t.Fatalf("move request %+v %v", req, err)
	}
	_, again := m.call(t, "prepare", studioMoveToCodex, m.form)
	if again.Preview == nil || !strings.Contains(previewText(again.Preview), "Uses the route "+c.ID) || !strings.Contains(previewText(again.Preview), "Replaces the move to "+c.ID) {
		t.Fatalf("a second review did not reuse the route: %+v %+v", again.Preview, again.Result)
	}
}

func TestStudioMoveToIsAPersonsAndRefusesWhatItCannotDo(t *testing.T) {
	agent := newStudioMoveToWorld(t, "bb", false)
	for _, body := range []string{`{"action":"move_to_options"}`, studioMoveToCodex} {
		_, reply := agent.call(t, "prepare", body, agent.form)
		if reply.Result == nil || reply.Result.Outcome == "done" || reply.Preview != nil || reply.MoveChoices != nil {
			t.Fatalf("an agent session was not refused for %s: %+v", body, reply)
		}
	}
	if len(*agent.bbCalls) != 0 {
		t.Fatalf("an agent session reached BB: %v", *agent.bbCalls)
	}

	m := newStudioMoveToWorld(t, "bb", true)
	cases := []struct{ body, want string }{
		{`{"action":"move_to","provider":"claude-code","model":"example-claude-model","reasoning":"medium"}`, "already on claude-code"},
		{`{"action":"move_to","provider":"codex","model":"example-unlisted","reasoning":"medium"}`, "does not list example-unlisted"},
		{`{"action":"move_to","provider":"codex","model":"example-codex-model","reasoning":"high"}`, "does not offer effort high"},
		{`{"action":"move_to","provider":"codex","model":"example-codex-model"}`, "Pick an effort"},
	}
	for _, c := range cases {
		_, reply := m.call(t, "prepare", c.body, m.form)
		if reply.Result == nil || !strings.Contains(reply.Result.Text, c.want) || reply.Preview != nil {
			t.Fatalf("%s: %+v", c.body, reply.Result)
		}
	}
	for _, body := range []string{
		`{"action":"move_to","provider":"antigravity","model":"example","reasoning":"medium"}`,
		`{"action":"move_to","provider":"codex","model":"example-codex-model","reasoning":"medium","thread":"thr_example"}`,
		`{"action":"move_to","provider":"codex","model":"-x","reasoning":"medium"}`,
		`{"action":"move_to_options","provider":"codex"}`,
	} {
		if code, _ := m.call(t, "prepare", body, m.form); code != http.StatusBadRequest {
			t.Fatalf("%s: %d", body, code)
		}
	}
	control.Update(m.stateDir, func(f *control.File) { f.Paused = true })
	if _, reply := m.call(t, "prepare", studioMoveToCodex, m.form); reply.Result == nil || !strings.Contains(reply.Result.Text, "paused") {
		t.Fatalf("a paused loop: %+v", reply.Result)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(m.cfgPath), "fallbacks.yaml")); !os.IsNotExist(err) {
		t.Fatal("a refused review wrote a route")
	}

	headless := newStudioMoveToWorld(t, "claude", true)
	if _, reply := headless.call(t, "prepare", studioMoveToCodex, headless.form); reply.Result == nil || !strings.Contains(reply.Result.Text, "first route is a BB thread") {
		t.Fatalf("a headless loop: %+v", reply.Result)
	}
	if remoteActionAllowed(studioMoveToAction) || remoteActionAllowed(studioMoveToOptionsAction) {
		t.Fatal("move_to is allowed from a remote device")
	}
}

func TestStudioMoveToConfirmChecksAgainAndNeverMovesUnreviewed(t *testing.T) {
	m := newStudioMoveToWorld(t, "bb", true)
	_, reply := m.call(t, "prepare", studioMoveToCodex, m.form)
	if reply.Preview == nil {
		t.Fatalf("prepare: %+v", reply.Result)
	}
	other := `{"action":"move_to","provider":"codex","model":"example-codex-model","reasoning":"low"}`
	if _, r := m.call(t, "confirm", other, reply.Preview.Form); r.Result == nil || r.Result.Outcome != "review_again" {
		t.Fatalf("a different choice was confirmed: %+v", r.Result)
	}
	_, reply = m.call(t, "prepare", studioMoveToCodex, m.form)
	control.Update(m.stateDir, func(f *control.File) { f.Stop = true })
	_, r := m.call(t, "confirm", studioMoveToCodex, reply.Preview.Form)
	if r.Result == nil || r.Result.Outcome == "done" {
		t.Fatalf("confirmed after a stop: %+v", r.Result)
	}
	if req, _ := control.LoadMove(m.stateDir); req != nil {
		t.Fatalf("a move was recorded after a stop: %+v", req)
	}
	if !strings.Contains(r.Result.Text, "Stop was requested") || !strings.Contains(r.Result.Text, "Nothing was asked") {
		t.Fatalf("the result does not give the reason: %q", r.Result.Text)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(m.cfgPath), "fallbacks.yaml")); !os.IsNotExist(err) {
		t.Fatal("a move refused at confirm left a route behind")
	}
	if err := control.ClaimMoveGrant(m.stateDir, control.MoveRequest{}, time.Now()); !errors.Is(err, control.ErrMoveNotIssued) {
		t.Fatalf("a refused move left a grant: %v", err)
	}
	if _, r := m.call(t, "confirm", studioMoveToCodex, reply.Preview.Form); r.Result == nil || r.Result.Outcome != "review_again" {
		t.Fatalf("a review was used twice: %+v", r.Result)
	}
}

func TestStudioSnapshotOffersMoveToProviderOnlyForABBLoopOnItsOwnList(t *testing.T) {
	now := time.Date(2030, 3, 4, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		adapter     string
		identifiers bool
		inactive    bool
		want        bool
	}{
		{"bb", true, false, true},
		{"bb", false, false, false},
		{"bb", true, true, false},
		{"claude", true, false, false},
	} {
		m := newStudioMoveToWorld(t, c.adapter, true)
		cfg, err := config.Load(m.cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		l := studioLoop{Inactive: c.inactive}
		l.setMove(studioLoopMoveOf(cfg, now), c.identifiers)
		if l.MoveToProvider != c.want {
			t.Errorf("%+v: moveToProvider = %v", c, l.MoveToProvider)
		}
	}
}

func TestStudioMoveToIssuesAGrantTheCheckClaimsOnce(t *testing.T) {
	m := newStudioMoveToWorld(t, "bb", true)
	_, reply := m.call(t, "prepare", studioMoveToCodex, m.form)
	if reply.Preview == nil {
		t.Fatalf("prepare: %+v", reply.Result)
	}
	if _, r := m.call(t, "confirm", studioMoveToCodex, reply.Preview.Form); r.Result == nil || r.Result.Outcome != "done" {
		t.Fatalf("confirm: %+v", r.Result)
	}
	req, err := control.LoadMove(m.stateDir)
	if err != nil || req == nil {
		t.Fatalf("request = %+v, %v", req, err)
	}
	if err := control.ClaimMoveGrant(m.stateDir, *req, req.RequestedAt.Add(time.Minute)); err != nil {
		t.Fatalf("the check cannot match the request to what Studio issued: %v", err)
	}
	if err := control.ClaimMoveGrant(m.stateDir, *req, req.RequestedAt.Add(time.Minute)); !errors.Is(err, control.ErrMoveNotIssued) {
		t.Fatalf("a grant was claimed twice: %v", err)
	}
}

func TestStudioMoveToIsRefusedWhileTheLoopIsOnARouteThatIsNotABBThread(t *testing.T) {
	m := newStudioMoveToWorld(t, "bb", true)
	fallbacks := filepath.Join(filepath.Dir(m.cfgPath), "fallbacks.yaml")
	work := filepath.Join(filepath.Dir(m.cfgPath), "work")
	os.MkdirAll(work, 0o700)
	if err := os.WriteFile(fallbacks, []byte("version: 1\ncandidates:\n  - id: example-claude-cli\n    adapter: claude\n    provider: claude-code\n    group: example-claude-cli\n    claude: {cli: "+filepath.Join(filepath.Dir(m.cfgPath), "..", "bin", "claude")+", workdir: "+work+"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(m.cfgPath)
	if err := os.WriteFile(m.cfgPath, []byte(string(raw)+"  fallbacks: fallbacks.yaml\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(m.cfgPath); err != nil {
		t.Fatalf("fixture config: %v", err)
	}
	if err := state.Save(m.stateDir, state.File{ActiveTarget: "example-claude-cli"}); err != nil {
		t.Fatal(err)
	}
	if _, reply := m.call(t, "prepare", `{"action":"move_to_options"}`, m.form); reply.Result == nil || !strings.Contains(reply.Result.Text, "not a BB thread") {
		t.Fatalf("options while on a CLI route: %+v", reply)
	}
	if _, reply := m.call(t, "prepare", studioMoveToCodex, m.form); reply.Result == nil || !strings.Contains(reply.Result.Text, "not a BB thread") {
		t.Fatalf("prepare while on a CLI route: %+v", reply)
	}
	cfg, _ := config.Load(m.cfgPath)
	l := studioLoop{}
	l.setMove(studioLoopMoveOf(cfg, time.Now()), true)
	if l.MoveToProvider {
		t.Fatal("the snapshot offers Move to another provider while the loop is on a route that is not a BB thread")
	}
}

func TestStudioRenewPersonMovesIsAPersonsAndResetsTheCount(t *testing.T) {
	m := newStudioMoveToWorld(t, "bb", true)
	for i := 0; i < 3; i++ {
		control.CountPersonThread(m.stateDir, 1, time.Now())
	}
	cfg, _ := config.Load(m.cfgPath)
	l := studioLoop{}
	l.setMove(studioLoopMoveOf(cfg, time.Now()), true)
	if l.PersonMoves == nil || l.PersonMoves.Used != 3 || l.PersonMoves.Max != 3 {
		t.Fatalf("snapshot person moves = %+v", l.PersonMoves)
	}
	if _, reply := m.call(t, "prepare", studioMoveToCodex, m.form); reply.Result == nil || !strings.Contains(reply.Result.Text, "maximum by a person's move") {
		t.Fatalf("a move past the person cap was reviewed: %+v", reply)
	}
	body := `{"action":"renew_person_moves"}`
	_, reply := m.call(t, "prepare", body, m.form)
	if reply.Preview == nil || !strings.Contains(previewText(reply.Preview), "back to 0 of 3; 3 are used now") {
		t.Fatalf("renew prepare: %+v", reply)
	}
	control.CountPersonThread(m.stateDir, -1, time.Now())
	if _, r := m.call(t, "confirm", body, reply.Preview.Form); r.Result == nil || r.Result.Outcome != "review_again" {
		t.Fatalf("a renewal confirmed after the count changed: %+v", r.Result)
	}
	_, reply = m.call(t, "prepare", body, m.form)
	if _, r := m.call(t, "confirm", body, reply.Preview.Form); r.Result == nil || r.Result.Outcome != "done" {
		t.Fatalf("renew confirm: %+v", r.Result)
	}
	if p, err := control.LoadPersonThreads(m.stateDir); err != nil || p.Created != 0 || p.Renewals != 1 {
		t.Fatalf("after renewal = %+v, %v", p, err)
	}
	if code, _ := m.call(t, "prepare", `{"action":"renew_person_moves","count":9}`, m.form); code != 400 {
		t.Fatalf("an unknown field gave %d", code)
	}
	agent := newStudioMoveToWorld(t, "bb", false)
	if _, r := agent.call(t, "prepare", body, agent.form); r.Result == nil || !strings.Contains(r.Result.Text, "Only a person") {
		t.Fatalf("an agent session renewed: %+v", r)
	}
	if remoteActionAllowed(studioRenewPersonMovesAction) {
		t.Fatal("renewal is allowed from a remote device")
	}
	os.WriteFile(filepath.Join(m.stateDir, control.PersonThreadsFileName), []byte("{broken"), 0o600)
	_, reply = m.call(t, "prepare", body, m.form)
	if reply.Preview == nil || !strings.Contains(previewText(reply.Preview), "cannot be read") {
		t.Fatalf("renew of an unreadable count: %+v", reply)
	}
	if _, r := m.call(t, "confirm", body, reply.Preview.Form); r.Result == nil || r.Result.Outcome != "done" {
		t.Fatalf("renew of an unreadable count: %+v", r.Result)
	}
}
