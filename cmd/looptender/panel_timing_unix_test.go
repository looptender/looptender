//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/allowance"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
)

// timingPost prepares or confirms a timing change as the page does.
func (w panelChangeWorld) timingPost(t *testing.T, key, step, form, body string) (int, panelChangeReply) {
	t.Helper()
	saved := w.form
	w.form = form
	code, raw := w.postRaw(t, panelTimingPrefix+key+"/"+step, body)
	w.form = saved
	var reply panelChangeReply
	if code == http.StatusOK {
		if err := json.Unmarshal([]byte(raw), &reply); err != nil || reply.SchemaVersion != 1 {
			t.Fatalf("reply %q: %v", raw, err)
		}
	}
	return code, reply
}

// timingChange prepares and, when the review is offered, confirms it.
func (w panelChangeWorld) timingChange(t *testing.T, key, body string) (prepared, done panelChangeReply) {
	t.Helper()
	if _, prepared = w.timingPost(t, key, "prepare", w.form, body); prepared.Preview == nil {
		return prepared, panelChangeReply{}
	}
	_, done = w.timingPost(t, key, "confirm", prepared.Preview.Form, `{"action":"`+prepared.Preview.Action+`"}`)
	return prepared, done
}

func servedTiming(t *testing.T, w panelChangeWorld) string {
	t.Helper()
	_, body := dockRequest(t, http.MethodGet, w.page+dockServerPath, withCookie(w.cookie))
	var served dockServed
	if err := json.Unmarshal([]byte(body), &served); err != nil {
		t.Fatal(err)
	}
	return served.Timing
}

func linesText(p *panelPreview) string {
	var b strings.Builder
	for _, l := range p.Lines {
		for _, part := range l {
			b.WriteString(part.T)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// U13 and U10 from the panel: any session turns timing off, as it may
// pause; only a person's session turns it on or lowers a reserve; any
// session that may change the loop raises it. Each change goes through the
// command's review and apply steps and is recorded with the kind of caller,
// "panel", from and to.
func TestPanelTimingSwitchAndReserve(t *testing.T) {
	path := ownTimingSwitch(t)
	person := newPanelChangeWorld(t, true)
	e := person.entry(t, "docs-site-refresh")
	key := dockKey(e.ID)
	raw, _ := os.ReadFile(e.ConfigPath)
	if err := os.WriteFile(e.ConfigPath, append(raw, timingYAML...), 0o600); err != nil {
		t.Fatal(err)
	}
	agent := forgedSession(t, person)
	if got := servedTiming(t, person); got != "person" {
		t.Fatalf("person session offers timing %q", got)
	}
	if got := servedTiming(t, agent); got != "raise" {
		t.Fatalf("agent session offers timing %q", got)
	}

	// An agent's session turns timing off; the review says from what.
	p, done := agent.timingChange(t, key, `{"action":"timing_off"}`)
	if p.Preview == nil || !strings.Contains(linesText(p.Preview), "Timing: on → off, for every loop on this device.") || done.Result == nil || done.Result.Outcome != "done" {
		t.Fatalf("off: %+v %+v", p, done)
	}
	s, err := config.LoadTimingSwitch(path)
	if err != nil || !s.Off || len(s.History) != 1 || s.History[0].From != "on" || s.History[0].Caller != "unverified_session" || s.History[0].Via != "panel" {
		t.Fatalf("off record: %+v %v", s, err)
	}
	if p, _ = person.timingChange(t, key, `{"action":"timing_off"}`); p.Result == nil || p.Result.Outcome != "unchanged" {
		t.Fatalf("off again: %+v", p)
	}
	// It may not turn timing back on.
	if p, _ = agent.timingChange(t, key, `{"action":"timing_on"}`); p.Result == nil || p.Result.Outcome != "refused" || !strings.Contains(p.Result.Text, "Only a person can turn timing back on") {
		t.Fatalf("agent on: %+v", p)
	}
	if s, _ := config.LoadTimingSwitch(path); !s.Off || len(s.History) != 1 {
		t.Fatalf("a refused on changed the switch: %+v", s)
	}

	// The person raises the reserve; the agent may raise it further but not
	// lower it.
	if _, done = person.timingChange(t, key, `{"action":"set_timing_reserve","reserve":20}`); done.Result == nil || done.Result.Outcome != "done" || !strings.Contains(done.Result.Text, "0% → 20%") {
		t.Fatalf("raise: %+v", done)
	}
	if p, _ = agent.timingChange(t, key, `{"action":"set_timing_reserve","reserve":10}`); p.Result == nil || p.Result.Outcome != "refused" || !strings.Contains(p.Result.Text, "Only a person can lower a reserve") {
		t.Fatalf("agent lower: %+v", p)
	}
	if _, done = agent.timingChange(t, key, `{"action":"set_timing_reserve","reserve":30}`); done.Result == nil || done.Result.Outcome != "done" {
		t.Fatalf("agent raise: %+v", done)
	}
	if got := loadFixture(t, e.ConfigPath).Loop.Timing.Reserve; got != 0.3 {
		t.Fatalf("reserve %v", got)
	}
	r, err := config.LoadTimingReserveChanges(e.StateDir)
	if err != nil || len(r.Changes) != 2 || r.Changes[0].From != 0 || r.Changes[0].To != 0.2 || r.Changes[0].Caller != "person" || r.Changes[0].Via != "panel" ||
		r.Changes[1].From != 0.2 || r.Changes[1].To != 0.3 || r.Changes[1].Caller != "unverified_session" {
		t.Fatalf("reserve record: %+v %v", r, err)
	}

	// A review is used once, and a configuration changed since the review
	// is not overwritten.
	_, p = person.timingPost(t, key, "prepare", person.form, `{"action":"set_timing_reserve","reserve":40}`)
	if p.Preview == nil || !strings.Contains(linesText(p.Preview), "Reserve: 30% → 40% of each named window.") || !strings.Contains(linesText(p.Preview), "Recorded as made by you, from the panel") {
		t.Fatalf("review: %+v", p)
	}
	edited, _ := os.ReadFile(e.ConfigPath)
	if err := os.WriteFile(e.ConfigPath, append(edited, "# fictional: edited elsewhere\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, done = person.timingPost(t, key, "confirm", p.Preview.Form, `{"action":"set_timing_reserve"}`); done.Result == nil || done.Result.Outcome != "review_again" {
		t.Fatalf("stale review: %+v", done)
	}
	if _, done = person.timingPost(t, key, "confirm", p.Preview.Form, `{"action":"set_timing_reserve"}`); done.Result == nil || done.Result.Outcome != "review_again" {
		t.Fatalf("replay: %+v", done)
	}
	if got := loadFixture(t, e.ConfigPath).Loop.Timing.Reserve; got != 0.3 {
		t.Fatalf("a refused review changed the reserve: %v", got)
	}

	// The person turns timing back on; the record says from off.
	if _, done = person.timingChange(t, key, `{"action":"timing_on"}`); done.Result == nil || done.Result.Outcome != "done" {
		t.Fatalf("person on: %+v", done)
	}
	if s, _ := config.LoadTimingSwitch(path); s.Off || len(s.History) != 2 || s.History[1].From != "off" || s.History[1].Caller != "person" {
		t.Fatalf("on record: %+v", s)
	}

	// Malformed bodies are refused before anything is read.
	for _, body := range []string{`{"action":"timing_off","reserve":5}`, `{"action":"set_timing_reserve"}`, `{"action":"set_timing_reserve","reserve":100}`, `{"action":"set_timing_reserve","reserve":-1}`, `{"action":"sideways"}`, `{}`} {
		if code, _ := person.timingPost(t, key, "prepare", person.form, body); code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, code)
		}
	}
	// A prepare without the session's form value is refused.
	if code, _ := person.timingPost(t, key, "prepare", "forged", `{"action":"timing_off"}`); code != http.StatusForbidden {
		t.Errorf("forged form: %d", code)
	}
}

// A panel started with controls only turns timing off and nothing else.
func TestPanelTimingControlsOnly(t *testing.T) {
	path := ownTimingSwitch(t)
	dir, rec, root := panelServeInProcessMode(t, time.Hour, false, true)
	page, cookie := panelSession(t, dir, rec)
	w := panelChangeWorld{dir: dir, root: root, page: page, rec: rec, cookie: cookie, origin: "http://127.0.0.1:" + strconv.Itoa(rec.Port)}
	_, body := dockRequest(t, http.MethodGet, page+dockServerPath, withCookie(cookie))
	var served dockServed
	if err := json.Unmarshal([]byte(body), &served); err != nil || served.Form == "" {
		t.Fatalf("served: %s %v", body, err)
	}
	w.form = served.Form
	e := w.entry(t, "docs-site-refresh")
	key := dockKey(e.ID)
	if got := servedTiming(t, w); got != "off" {
		t.Fatalf("controls-only panel offers timing %q", got)
	}
	for _, body := range []string{`{"action":"timing_on"}`, `{"action":"set_timing_reserve","reserve":20}`} {
		if code, _ := w.timingPost(t, key, "prepare", w.form, body); code != http.StatusForbidden {
			t.Errorf("%s: %d", body, code)
		}
	}
	if _, done := w.timingChange(t, key, `{"action":"timing_off"}`); done.Result == nil || done.Result.Outcome != "done" {
		t.Fatalf("off: %+v", done)
	}
	if s, _ := config.LoadTimingSwitch(path); !s.Off {
		t.Fatal("not off")
	}
}

// The loop's page: switch, own setting, reserve, the preview as counts with
// caveats that name no route, and the recent changes by kind of caller.
func TestDockTimingView(t *testing.T) {
	f := newFixture(t)
	original, _ := os.ReadFile(f.cfg)
	write(t, f.cfg, string(original)+"  timing:\n    enabled: false\n    windows: [seven_day]\n    steps: [primary, example-large]\n    reserve: 0.1\n", 0o600)
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	v := dockTimingOf(cfg, &health.Registry{}, config.TimingSwitch{Version: 1}, nil, now)
	if v == nil || v.Switch != "on" || v.Own != "off" || v.Active || v.Reserve != "10%" || v.ReservePercent != 10 || v.Preview == nil || v.Preview.CantTell != "no_reading" || len(v.Changes) != 0 {
		t.Fatalf("no readings: %+v %+v", v, v.Preview)
	}
	resets := now.Add(2 * time.Hour)
	id := probe.UsageIdentity(cfg.Loop.PrimaryCandidate())
	reading := func(ago time.Duration, used float64) *probe.Usage {
		return &probe.Usage{At: now.Add(-ago), Source: probe.UsageSourceClaude, Identity: id,
			Windows: []probe.UsageWindow{{Key: "seven_day", Used: used, ResetsAt: &resets}}}
	}
	hist := allowance.Add(allowance.Add(nil, reading(30*time.Hour, 0.30)), reading(30*time.Minute, 0.60))
	reg := &health.Registry{Candidates: map[string]*health.Entry{"primary": {Usage: reading(30*time.Minute, 0.60), UsageHistory: hist}}}
	at := now.Add(-time.Hour)
	sw := config.TimingSwitch{Version: 1, Off: true, History: []config.TimingSwitchChange{{Off: true, From: "on", By: "thread thr_example", Caller: "bb_thread", Via: "panel", At: at}}}
	if err := config.RecordTimingReserveChange(cfg.Loop.StateDir, 0, 0.1, config.TimingChanger{By: "person", Caller: "person", Via: "command"}, at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	v = dockTimingOf(cfg, reg, sw, nil, now)
	p := v.Preview
	if v.Switch != "off" || p == nil || p.CantTell != "" || p.Up != 1 || p.Down != 0 || p.Hours != 30 || p.Now == "" || len(p.Caveats) < 3 {
		t.Fatalf("preview: %+v", p)
	}
	for _, c := range p.Caveats {
		if strings.Contains(c, "example-large") {
			t.Fatalf("a caveat names a route: %q", c)
		}
	}
	if len(v.Changes) != 2 || v.Changes[0].Setting != "reserve" || v.Changes[0].To != "10%" || v.Changes[1].Setting != "switch" || v.Changes[1].Caller != "bb_thread" {
		t.Fatalf("changes: %+v", v.Changes)
	}
	b, _ := json.Marshal(v)
	if strings.Contains(string(b), "thr_example") {
		t.Fatalf("the view names a thread: %s", b)
	}
	// An unreadable switch reads as such; without a timing section, no view.
	if v = dockTimingOf(cfg, nil, config.TimingSwitch{}, config.ErrTimingSwitchUnreadable, now); v.Switch != "unreadable" || v.Preview != nil {
		t.Fatalf("unreadable: %+v", v)
	}
	cfg.Loop.Timing = nil
	if dockTimingOf(cfg, reg, sw, nil, now) != nil {
		t.Fatal("a view without a timing section")
	}
}

// The page's timing client: prepare sends the reserve, confirm sends only
// the action to the timing endpoint, a confirmation whose reply is lost or
// unreadable is "uncertain" and is never sent again, and a review for
// another loop or action is refused.
func TestPanelTimingClientUnknownOutcome(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node unavailable: actual client runtime not executed")
	}
	b, err := dockUI.ReadFile("dockui/dock.js")
	if err != nil {
		t.Fatal(err)
	}
	js := strings.ReplaceAll(string(b), "\r\n", "\n")
	source := "const assert=require('node:assert/strict');\nconst TIMING_ACTIONS={timing_off:true,timing_on:true,set_timing_reserve:true};\n"
	for _, head := range []string{"function timingReply(d, key, action, step) {", "function timingPost(key, action, step, form, percent) {", "function changePost(key, action, step, form, body, amount) {", "function confirmChange(option) {"} {
		source += jsFunction(t, js, head) + "\n}\n"
	}
	source += `
let raw,posts,focus,loads,sent;
const key='l0123456789ab',p={action:'set_timing_reserve',key,title:'Reserve?',confirm:'Save reserve',form:'a'.repeat(64),expiresAt:'2030-01-01T00:00:00Z',lines:[[{t:'Reserve: 10% → 20% of each named window.'}]],lost:'Outcome unknown; read first.',refused:'Nothing changed.'};
const state={};function render(){}function focusOn(x){focus=x;}function announce(){}function load(){loads++;}
function allowancePost(){throw new Error('allowance endpoint used');}function post(){throw new Error('loop endpoint used');}
global.fetch=async(url,options)=>{posts++;sent={url,body:JSON.parse(options.body)};assert.ok(options.signal instanceof AbortSignal);return {ok:true,json:async()=>raw};};
(async()=>{
 raw={schemaVersion:1,preview:p};
 await timingPost(key,'set_timing_reserve','prepare','f'.repeat(64),20);
 assert.deepEqual(sent,{url:'api/v1/timing/'+key+'/prepare',body:{action:'set_timing_reserve',reserve:20}});
 for(const bad of [{schemaVersion:1},{schemaVersion:1,result:{outcome:'future',text:'Unknown'}},{schemaVersion:1,preview:p},{schemaVersion:1,result:{outcome:'done'}}]){
  raw=bad;posts=0;loads=0;focus='';state.change={key,action:p.action,preview:p};confirmChange(null);
  for(let n=0;n<10;n++)await new Promise(resolve=>setImmediate(resolve));
  assert.equal(posts,1);assert.equal(loads,1);assert.deepEqual(sent,{url:'api/v1/timing/'+key+'/confirm',body:{action:'set_timing_reserve'}});
  assert.equal(focus,'change-result');assert.equal(state.change.result.outcome,'uncertain');assert.equal(state.change.result.text,p.lost);
 }
 for(const change of [{key:'other'},{action:'timing_on'},{lines:[]},{form:'bad'},{lost:''}])assert.throws(()=>timingReply({schemaVersion:1,preview:{...p,...change}},key,'set_timing_reserve','prepare'));
 assert.throws(()=>timingReply({schemaVersion:1,result:{outcome:'done',text:'Saved'}},key,'timing_off','prepare'));
 assert.equal(timingReply({schemaVersion:1,result:{outcome:'unchanged',text:'Already off.'}},key,'timing_off','prepare').result.outcome,'unchanged');
 console.log('timing client checks passed');
})().catch(e=>{console.error(e);process.exitCode=1;});
`
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "--input-type=commonjs", "-")
	cmd.Stdin = bytes.NewBufferString(source)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("client: %v\n%s", err, out)
	}
}
