//go:build darwin || linux

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/router/heldport"
	"github.com/looptender/looptender/internal/router/pointer"
)

type fakeRouterLaunchd struct {
	t      *testing.T
	h      *claudeRouterHarness
	host   routerServiceHost
	core   string
	front  string
	mu     sync.Mutex
	loaded map[string]*runningCommand
	calls  []string
	fail   map[string]int
	silent map[string]bool
	unheld bool
	held   net.Listener
}

func (f *fakeRouterLaunchd) release() {
	if f.held != nil {
		f.held.Close()
		f.held = nil
	}
}

func (f *fakeRouterLaunchd) handOver(port int) (net.Listener, error) {
	if f.held == nil || f.held.Addr().(*net.TCPAddr).Port != port {
		return nil, heldport.ErrNone
	}
	file, err := f.held.(*net.TCPListener).File()
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return net.FileListener(file)
}

const routerTestReservationOffset = 1000

func reserveRouterUser(t *testing.T) int {
	t.Helper()
	listen := func(port int) (net.Listener, error) {
		return net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	}
	for uid := 100; uid < 1000; uid++ {
		port := routerDefaultPort(uid)
		reservation, err := listen(port + routerTestReservationOffset)
		if err != nil {
			continue
		}
		free, err := listen(port)
		if err != nil {
			reservation.Close()
			continue
		}
		free.Close()
		t.Cleanup(func() { reservation.Close() })
		return uid
	}
	t.Skip("no free port in the router's default range")
	return -1
}

func TestRouterTestsNeverShareAPort(t *testing.T) {
	first, second := reserveRouterUser(t), reserveRouterUser(t)
	if routerDefaultPort(first) == routerDefaultPort(second) {
		t.Fatalf("both tests were given port %d", routerDefaultPort(first))
	}
}

func newFakeRouterLaunchd(t *testing.T, h *claudeRouterHarness) *fakeRouterLaunchd {
	t.Helper()
	base := t.TempDir()
	home := filepath.Join(base, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(base, "looptender")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	uid := reserveRouterUser(t)
	dir, err := canonicalFuturePath(h.routerDir)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeRouterLaunchd{t: t, h: h, loaded: map[string]*runningCommand{}, fail: map[string]int{}, silent: map[string]bool{}}
	prevPause := routerBootstrapPause
	routerBootstrapPause = time.Millisecond
	t.Cleanup(func() { routerBootstrapPause = prevPause })
	f.core, f.front = routerServiceIdentities("launchd", dir)
	f.host = routerServiceHost{platform: "darwin", home: home, executable: exe, searchPath: "/usr/bin:/bin", uid: uid, run: f.run, portFree: loopbackPortFree}
	prevHeld := heldPortListener
	heldPortListener = f.handOver
	t.Cleanup(func() {
		heldPortListener = prevHeld
		f.release()
	})
	prev := routerSwitchingHost
	routerSwitchingHost = func() routerServiceHost { return f.host }
	t.Cleanup(func() { routerSwitchingHost = prev })
	return f
}

func (f *fakeRouterLaunchd) run(_ context.Context, args ...string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, strings.Join(args, " "))
	domain := launchdLoginDomain(f.host.uid)
	switch args[0] {
	case "print":
		if args[1] == domain {
			return 0, nil
		}
		if f.loaded[strings.TrimPrefix(args[1], domain+"/")] != nil {
			return 0, nil
		}
		return 113, nil
	case "bootstrap":
		label := strings.TrimSuffix(filepath.Base(args[2]), ".plist")
		if n := f.fail[label]; n != 0 {
			f.fail[label] = n - 1
			return 5, nil
		}
		if f.silent[label] {
			f.loaded[label] = &runningCommand{done: make(chan int, 1), cancel: func() {}}
			f.loaded[label].done <- 0
			if label == f.front && !f.unheld {
				f.held, _ = net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(routerDefaultPort(f.host.uid)))
			}
			return 0, nil
		}
		switch label {
		case f.core:
			f.loaded[label] = f.h.startRouter()
		case f.front:
			extra := []string{}
			if b, _ := os.ReadFile(args[2]); strings.Contains(string(b), "<string>--tls</string>") {
				extra = append(extra, "--tls")
			}
			port := strconv.Itoa(routerDefaultPort(f.host.uid))
			if b, _ := os.ReadFile(args[2]); strings.Contains(string(b), "<key>Sockets</key>") {
				f.held, _ = net.Listen("tcp4", "127.0.0.1:"+port)
				extra = append(extra, "--held-port")
			}
			rc, _ := f.h.startFrontAs(port, extra...)
			f.loaded[label] = rc
		default:
			return 5, nil
		}
		return 0, nil
	case "bootout":
		label := strings.TrimPrefix(args[1], domain+"/")
		if rc := f.loaded[label]; rc != nil {
			rc.stop()
			delete(f.loaded, label)
			if label == f.front {
				f.release()
			}
			return 0, nil
		}
		return 3, nil
	}
	return 1, nil
}

func (f *fakeRouterLaunchd) crash(label string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if rc := f.loaded[label]; rc != nil {
		rc.stop()
		delete(f.loaded, label)
		if label == f.front {
			f.release()
		}
	}
}

func (f *fakeRouterLaunchd) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func TestStudioSubscriptionSwitching(t *testing.T) {
	main := claudeSub{id: "0123456789abcdef0123456789abcdef", label: "main", account: "11111111-2222-4333-8444-555555555555", token: "sk-ant-oat01-fictional-main"}
	spare := claudeSub{id: "fedcba9876543210fedcba9876543210", label: "spare", account: "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", token: "sk-ant-oat01-fictional-spare"}
	h := newClaudeRouterHarness(t, main, spare)
	main, spare = h.subs[0], h.subs[1]
	userHome := t.TempDir()
	if err := os.Symlink(main.dir, filepath.Join(userHome, ".claude")); err != nil {
		t.Fatal(err)
	}
	fake := newFakeRouterLaunchd(t, h)

	w, _ := newStudioWorld(t, "")
	w.h.changes.controlsOnly = false
	w.h.changes.caller = ""
	w.h.changes.supervised = false
	w.h.changes.personSession = func(string) bool { return true }
	w.h.changes.reader.routerDir = h.routerDir
	w.h.changes.reader.accountsDir = h.accountsDir
	t.Setenv("HOME", userHome)

	infoRec := w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	if infoRec.Code != 200 || json.Unmarshal(infoRec.Body.Bytes(), &info) != nil || !info.Person {
		t.Fatalf("info: %d %s", infoRec.Code, infoRec.Body)
	}
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}
	prepare := func(enabled bool) panelChangeReply {
		t.Helper()
		rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", `{"action":"set_subscription_switching","enabled":`+strconv.FormatBool(enabled)+`}`, withForm(info.Form))
		var reply panelChangeReply
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &reply) != nil {
			t.Fatalf("prepare: %d %s", rec.Code, rec.Body)
		}
		return reply
	}
	confirm := func(form string) panelChangeReply {
		t.Helper()
		rec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"set_subscription_switching"}`, withForm(form))
		var reply panelChangeReply
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Result == nil {
			t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
		}
		return reply
	}
	preview := func(r panelChangeReply) string {
		t.Helper()
		if r.Preview == nil {
			t.Fatalf("no preview: %+v", r.Result)
		}
		return strings.Join(dockLineTexts(r.Preview.Lines), " ")
	}
	nothingChanged := func(what string) {
		t.Helper()
		if _, err := os.Stat(filepath.Join(main.dir, "settings.json")); !os.IsNotExist(err) {
			t.Fatalf("%s changed a settings file", what)
		}
		if n := fake.count("bootstrap"); n != 0 {
			t.Fatalf("%s registered a service: %v", what, fake.calls)
		}
		if _, err := os.Stat(filepath.Join(h.routerDir, routerServiceRecordName)); !os.IsNotExist(err) {
			t.Fatalf("%s wrote a service record", what)
		}
	}

	sw := routerSwitchingSummary(t.Context(), h.routerDir, h.accountsDir)
	if sw == nil || sw.On || !strings.Contains(sw.Text, "Ready to turn on") || !strings.Contains(sw.Text, "also installs the router service") || strings.Contains(sw.Text, "`") {
		t.Fatalf("summary without a service: %+v", sw)
	}

	w.h.changes.personSession = func(string) bool { return false }
	w.h.changes.caller = "thr_example_agent"
	if r := prepare(true); r.Result == nil || r.Result.Outcome != "refused" {
		t.Fatalf("a non-person session was not refused: %+v", r)
	}
	w.h.changes.caller = ""
	w.h.changes.personSession = func(string) bool { return true }
	nothingChanged("a non-person prepare")

	t.Setenv("BB_THREAD_ID", "thr_example_agent")
	if r := prepare(true); r.Result == nil || r.Result.Outcome != "refused" {
		t.Fatalf("a panel inside a BB thread was not refused: %+v", r)
	}
	if text, outcome := routerSwitchingApply(t.Context(), h.routerDir, h.accountsDir, true, ""); outcome != "refused" {
		t.Fatalf("apply inside a BB thread: %s %s", outcome, text)
	}
	t.Setenv("BB_THREAD_ID", "")
	nothingChanged("a BB thread")

	stale := prepare(true)
	if text := preview(stale); !strings.Contains(text, "First installs the router service") || !strings.Contains(text, "keep running when BB or Studio quits") {
		t.Fatalf("prepare on without a service: %s", text)
	}
	nothingChanged("prepare")
	if err := writePrivateJSON(filepath.Join(h.routerDir, routerStateFileName), routerStateFile{Accounts: []string{main.id}}); err != nil {
		t.Fatal(err)
	}
	if c := confirm(stale.Preview.Form); c.Result.Outcome != "review_again" {
		t.Fatalf("confirm after the order changed: %+v", c.Result)
	}
	nothingChanged("a stale review")
	if err := writePrivateJSON(filepath.Join(h.routerDir, routerStateFileName), routerStateFile{}); err != nil {
		t.Fatal(err)
	}

	r := prepare(true)
	if text := preview(r); !strings.Contains(text, routerPlanTermsLine) || !strings.Contains(text, routerSpreadLine) || !strings.Contains(text, "First installs the router service") {
		t.Fatalf("prepare on: %s", text)
	}
	wantCaveats(t, r.Preview, routerPlanTermsLine)
	if c := confirm(r.Preview.Form); c.Result.Outcome != "done" || !strings.Contains(c.Result.Text, "router service is set up") {
		t.Fatalf("confirm on: %+v", c.Result)
	}
	if fake.count("bootstrap") != 2 {
		t.Fatalf("service registrations: %v", fake.calls)
	}
	rec, recorded, err := readRouterServiceRecord(h.routerDir)
	if err != nil || !recorded || rec.Executable != fake.host.executable || rec.Port != routerDefaultPort(fake.host.uid) {
		t.Fatalf("service record: %+v %v %v", rec, recorded, err)
	}
	for _, def := range []string{rec.CoreDefinition, rec.FrontDefinition} {
		if !strings.HasPrefix(def, filepath.Join(fake.host.home, "Library", "LaunchAgents")) {
			t.Fatalf("definition outside LaunchAgents: %s", def)
		}
		b, err := os.ReadFile(def)
		if err != nil || !strings.Contains(string(b), "<key>KeepAlive</key><true/>") || !strings.Contains(string(b), "<key>BB_THREAD_ID</key><string></string><key>LOOPTENDER_SUPERVISED_LOOP</key><string></string>") {
			t.Fatalf("definition %s: %v %s", def, err, b)
		}
	}
	env := readPointedSettingsEnv(t, filepath.Join(main.dir, "settings.json"))
	secret := extractClientSecret(t, env[pointer.KeyHeaders])
	h.up.Script(main.token, limitStep(time.Now().Add(time.Hour)))
	if code, _ := sendTurn(t, env[pointer.KeyBaseURL], secret, main.token, main.account, "13131313-2222-4333-8444-555555555555"); code != http.StatusOK || h.up.Served(spare.token) != 1 {
		t.Fatalf("turn after Studio on: %d spare=%d", code, h.up.Served(spare.token))
	}
	sw = routerSwitchingSummary(t.Context(), h.routerDir, h.accountsDir)
	if sw == nil || !sw.On || !sw.Available || !strings.Contains(sw.Text, "Order: main, spare.") || len(sw.Problems) != 0 {
		t.Fatalf("summary on: %+v", sw)
	}
	if sw.Provider != "claude-code" || sw.ProviderName != "Claude Code" || sw.Accounts == nil || *sw.Accounts != 2 || len(sw.pointed) != 1 || sw.pointed[0] != canonicalDir(main.dir) {
		t.Fatalf("summary scope: provider %q %q accounts %v pointed %v", sw.Provider, sw.ProviderName, sw.Accounts, sw.pointed)
	}
	snap := buildStudioSnapshot(dockReport{routerSwitching: sw}, "test")
	raw, _ := json.Marshal(snap.Accounts)
	if !strings.Contains(string(raw), `"switching":{"on":true,"available":true`) {
		t.Fatalf("snapshot accounts: %s", raw)
	}

	if r := prepare(true); r.Result == nil || r.Result.Outcome != "unchanged" {
		t.Fatalf("prepare on while on: %+v", r.Result)
	}
	bootouts := fake.count("bootout")
	r = prepare(false)
	if text := preview(r); !strings.Contains(text, "stays installed") {
		t.Fatalf("prepare off: %s", text)
	}
	if c := confirm(r.Preview.Form); c.Result.Outcome != "done" || !strings.Contains(c.Result.Text, "off") {
		t.Fatalf("confirm off: %+v", c.Result)
	}
	if _, err := os.Stat(filepath.Join(main.dir, "settings.json")); !os.IsNotExist(err) {
		t.Fatal("off left the pointer")
	}
	if fake.count("bootout") != bootouts {
		t.Fatalf("off removed the service: %v", fake.calls)
	}
	if sw = routerSwitchingSummary(t.Context(), h.routerDir, h.accountsDir); sw == nil || sw.On || !strings.Contains(sw.Text, "Ready to turn on") || strings.Contains(sw.Text, "router service") {
		t.Fatalf("summary off: %+v", sw)
	}

	r = prepare(true)
	if text := preview(r); strings.Contains(text, "router service:") {
		t.Fatalf("prepare on with a healthy service: %s", text)
	}
	fake.crash(fake.front)
	if c := confirm(r.Preview.Form); c.Result.Outcome != "review_again" {
		t.Fatalf("confirm after the front stopped, reviewed without a repair: %+v", c.Result)
	}
	r = prepare(true)
	if text := preview(r); !strings.Contains(text, "First repairs the router service") {
		t.Fatalf("prepare on with the front down: %s", text)
	}
	if c := confirm(r.Preview.Form); c.Result.Outcome != "done" {
		t.Fatalf("confirm repair: %+v", c.Result)
	}
	if fake.count("bootstrap") != 4 {
		t.Fatalf("repair registrations: %v", fake.calls)
	}

	other := filepath.Join(filepath.Dir(fake.host.executable), "looptender-next")
	if err := os.WriteFile(other, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	r = prepare(false)
	if c := confirm(r.Preview.Form); c.Result.Outcome != "done" {
		t.Fatalf("confirm off again: %+v", c.Result)
	}
	installed := fake.host.executable
	fake.host.executable = other
	if sw = routerSwitchingSummary(t.Context(), h.routerDir, h.accountsDir); sw == nil || !strings.Contains(sw.Text, "also repairs the router service") {
		t.Fatalf("summary with another executable: %+v", sw)
	}
	fake.host.executable = installed

	recordPath := filepath.Join(h.routerDir, routerServiceRecordName)
	good, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatal(err)
	}
	rec, _, _ = readRouterServiceRecord(h.routerDir)
	bootstraps := fake.count("bootstrap")
	unchanged := func(what string) {
		t.Helper()
		if _, err := os.Stat(filepath.Join(main.dir, "settings.json")); !os.IsNotExist(err) {
			t.Fatalf("%s changed a settings file", what)
		}
		if n := fake.count("bootstrap"); n != bootstraps {
			t.Fatalf("%s registered a service: %v", what, fake.calls)
		}
	}
	planted := rec
	planted.Executable, planted.Upstream = other, "https://upstream.example.com"
	if err := writePrivateJSON(recordPath, planted); err != nil {
		t.Fatal(err)
	}
	if r := prepare(true); r.Result == nil || r.Result.Outcome != "refused" || !strings.Contains(r.Result.Text, "own upstream") {
		t.Fatalf("prepare with a planted upstream: %+v %+v", r.Result, r.Preview)
	}
	if sw = routerSwitchingSummary(t.Context(), h.routerDir, h.accountsDir); sw == nil || !strings.Contains(sw.Text, "own upstream") {
		t.Fatalf("summary with a planted upstream: %+v", sw)
	}
	unchanged("a planted upstream")

	for _, change := range []func(*routerServiceRecord){
		func(r *routerServiceRecord) { r.Upstream = "https://upstream.example.com" },
		func(r *routerServiceRecord) { r.TLS = false },
		func(r *routerServiceRecord) { r.AccountsDir = filepath.Dir(h.accountsDir) },
	} {
		if err := os.WriteFile(recordPath, good, 0o600); err != nil {
			t.Fatal(err)
		}
		r = prepare(true)
		if text := preview(r); !strings.Contains(text, "Subscriptions come from the accounts catalog in") {
			t.Fatalf("prepare on with a healthy service: %s", text)
		}
		changed := rec
		change(&changed)
		if err := writePrivateJSON(recordPath, changed); err != nil {
			t.Fatal(err)
		}
		if c := confirm(r.Preview.Form); c.Result.Outcome != "review_again" {
			t.Fatalf("confirm after the record changed to %+v: %+v", changed, c.Result)
		}
		unchanged("a record changed after the review")
	}
}

func dockLineTexts(lines []dockText) []string {
	out := []string{}
	for _, l := range lines {
		b, _ := json.Marshal(l)
		out = append(out, string(b))
	}
	return out
}

type studioSwitchingRig struct {
	h       *claudeRouterHarness
	fake    *fakeRouterLaunchd
	main    claudeSub
	prepare func(bool) panelChangeReply
	confirm func(string) panelChangeReply
}

func newStudioSwitchingRig(t *testing.T) *studioSwitchingRig {
	t.Helper()
	main := claudeSub{id: "0123456789abcdef0123456789abcdef", label: "main", account: "11111111-2222-4333-8444-555555555555", token: "sk-ant-oat01-fictional-main"}
	spare := claudeSub{id: "fedcba9876543210fedcba9876543210", label: "spare", account: "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", token: "sk-ant-oat01-fictional-spare"}
	h := newClaudeRouterHarness(t, main, spare)
	userHome := t.TempDir()
	if err := os.Symlink(h.subs[0].dir, filepath.Join(userHome, ".claude")); err != nil {
		t.Fatal(err)
	}
	fake := newFakeRouterLaunchd(t, h)
	w, _ := newStudioWorld(t, "")
	w.h.changes.controlsOnly = false
	w.h.changes.caller = ""
	w.h.changes.supervised = false
	w.h.changes.personSession = func(string) bool { return true }
	w.h.changes.reader.routerDir = h.routerDir
	w.h.changes.reader.accountsDir = h.accountsDir
	t.Setenv("HOME", userHome)
	infoRec := w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	if infoRec.Code != 200 || json.Unmarshal(infoRec.Body.Bytes(), &info) != nil {
		t.Fatalf("info: %d %s", infoRec.Code, infoRec.Body)
	}
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}
	rig := &studioSwitchingRig{h: h, fake: fake, main: h.subs[0]}
	rig.prepare = func(enabled bool) panelChangeReply {
		t.Helper()
		rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", `{"action":"set_subscription_switching","enabled":`+strconv.FormatBool(enabled)+`}`, withForm(info.Form))
		var reply panelChangeReply
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &reply) != nil {
			t.Fatalf("prepare: %d %s", rec.Code, rec.Body)
		}
		return reply
	}
	rig.confirm = func(form string) panelChangeReply {
		t.Helper()
		rec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"set_subscription_switching"}`, withForm(form))
		var reply panelChangeReply
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Result == nil {
			t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
		}
		return reply
	}
	return rig
}

func (r *studioSwitchingRig) turn(t *testing.T, on bool) panelResult {
	t.Helper()
	p := r.prepare(on)
	if p.Preview == nil {
		t.Fatalf("no preview: %+v", p.Result)
	}
	return *r.confirm(p.Preview.Form).Result
}

func (r *studioSwitchingRig) nothingLeft(t *testing.T) {
	t.Helper()
	r.fake.mu.Lock()
	loaded := len(r.fake.loaded)
	r.fake.mu.Unlock()
	if loaded != 0 {
		t.Fatalf("jobs left registered: %v", r.fake.calls)
	}
	if _, err := os.Stat(filepath.Join(r.h.routerDir, routerServiceRecordName)); !os.IsNotExist(err) {
		t.Fatal("the service record was left")
	}
	core, front := filepath.Join(r.fake.host.home, "Library", "LaunchAgents", r.fake.core+".plist"), filepath.Join(r.fake.host.home, "Library", "LaunchAgents", r.fake.front+".plist")
	for _, p := range []string{core, front} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s was left", p)
		}
	}
	if _, err := os.Stat(filepath.Join(r.main.dir, "settings.json")); !os.IsNotExist(err) {
		t.Fatal("a settings file was changed")
	}
}

func TestStudioSwitchingExecutable(t *testing.T) {
	t.Run("a build in a checkout or the build cache is refused", func(t *testing.T) {
		r := newStudioSwitchingRig(t)
		for _, dir := range []string{filepath.Join(t.TempDir(), "checkout", "bin"), filepath.Join(t.TempDir(), "go-build1234", "b001", "exe")} {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(dir, "checkout") {
				if err := os.Mkdir(filepath.Join(filepath.Dir(dir), ".git"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			exe := filepath.Join(dir, "looptender")
			if err := os.WriteFile(exe, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			r.fake.host.executable = exe
			if p := r.prepare(true); p.Result == nil || p.Result.Outcome != "refused" || !strings.Contains(p.Result.Text, "not installed") {
				t.Fatalf("%s: %+v", exe, p.Result)
			}
		}
		r.nothingLeft(t)
	})
	t.Run("a binary replaced at the same path is a repair", func(t *testing.T) {
		r := newStudioSwitchingRig(t)
		if res := r.turn(t, true); res.Outcome != "done" {
			t.Fatalf("on: %+v", res)
		}
		if res := r.turn(t, false); res.Outcome != "done" {
			t.Fatalf("off: %+v", res)
		}
		if sw := routerSwitchingSummary(t.Context(), r.h.routerDir, r.h.accountsDir); sw == nil || strings.Contains(sw.Text, "router service") {
			t.Fatalf("summary before the upgrade: %+v", sw)
		}
		if err := os.WriteFile(r.fake.host.executable, []byte("#!/bin/sh\n# a newer fictional build\nexit 0\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		if sw := routerSwitchingSummary(t.Context(), r.h.routerDir, r.h.accountsDir); sw == nil || !strings.Contains(sw.Text, "also repairs the router service") {
			t.Fatalf("summary after the upgrade: %+v", sw)
		}
		p := r.prepare(true)
		if text := strings.Join(dockLineTexts(p.Preview.Lines), " "); !strings.Contains(text, "First repairs the router service") {
			t.Fatalf("%s", text)
		}
		if res := r.confirm(p.Preview.Form).Result; res.Outcome != "done" {
			t.Fatalf("%+v", res)
		}
		if sw := routerSwitchingSummary(t.Context(), r.h.routerDir, r.h.accountsDir); sw == nil || !sw.On {
			t.Fatalf("after the repair: %+v", sw)
		}
	})
}

func TestStudioSwitchingSetupFailures(t *testing.T) {
	t.Run("a load that keeps failing leaves nothing registered", func(t *testing.T) {
		r := newStudioSwitchingRig(t)
		r.fake.fail[r.fake.front] = -1
		res := r.turn(t, true)
		if res.Outcome != "refused" || !strings.Contains(res.Text, "nothing of it was left registered") || !strings.Contains(res.Text, "Switching stays off") {
			t.Fatalf("%+v", res)
		}
		r.nothingLeft(t)
	})
	t.Run("a load refused once right after removal is tried again", func(t *testing.T) {
		r := newStudioSwitchingRig(t)
		r.fake.fail[r.fake.core] = 1
		if res := r.turn(t, true); res.Outcome != "done" {
			t.Fatalf("%+v", res)
		}
	})
	t.Run("a service that does not answer is taken down again", func(t *testing.T) {
		prev := routerFixWait
		routerFixWait = 300 * time.Millisecond
		t.Cleanup(func() { routerFixWait = prev })
		r := newStudioSwitchingRig(t)
		r.fake.silent[r.fake.front] = true
		res := r.turn(t, true)
		if res.Outcome != "refused" || !strings.Contains(res.Text, "did not answer within") || !strings.Contains(res.Text, "nothing of it was left registered") {
			t.Fatalf("%+v", res)
		}
		r.nothingLeft(t)
	})
	t.Run("a service whose port nobody holds is taken down again", func(t *testing.T) {
		prev := routerPortHeldWait
		routerPortHeldWait = 100 * time.Millisecond
		t.Cleanup(func() { routerPortHeldWait = prev })
		r := newStudioSwitchingRig(t)
		r.fake.silent[r.fake.front], r.fake.unheld = true, true
		res := r.turn(t, true)
		if res.Outcome != "refused" || !strings.Contains(res.Text, "nobody has it open; nothing of it was left registered") {
			t.Fatalf("%+v", res)
		}
		r.nothingLeft(t)
	})
	t.Run("the whole confirm stays inside the panel's write timeout", func(t *testing.T) {
		prevWait, prevBudget, prevRollback := routerFixWait, routerApplyBudget, routerFixRollback
		routerFixWait, routerApplyBudget, routerFixRollback = time.Minute, 2*time.Second, time.Second
		t.Cleanup(func() { routerFixWait, routerApplyBudget, routerFixRollback = prevWait, prevBudget, prevRollback })
		r := newStudioSwitchingRig(t)
		r.fake.silent[r.fake.front] = true
		p := r.prepare(true)
		start := time.Now()
		res := r.confirm(p.Preview.Form).Result
		if took := time.Since(start); took > 4*time.Second {
			t.Fatalf("confirm took %s", took)
		}
		if res.Outcome != "refused" || !strings.Contains(res.Text, "did not answer within") {
			t.Fatalf("%+v", res)
		}
		r.nothingLeft(t)
	})
	t.Run("a failed repair registers the previous service again", func(t *testing.T) {
		r := newStudioSwitchingRig(t)
		if res := r.turn(t, true); res.Outcome != "done" {
			t.Fatalf("on: %+v", res)
		}
		if res := r.turn(t, false); res.Outcome != "done" {
			t.Fatalf("off: %+v", res)
		}
		before, err := os.ReadFile(filepath.Join(r.h.routerDir, routerServiceRecordName))
		if err != nil {
			t.Fatal(err)
		}
		next := filepath.Join(filepath.Dir(r.fake.host.executable), "looptender-next")
		if err := os.WriteFile(next, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		r.fake.host.executable = next
		r.fake.fail[r.fake.front] = routerBootstrapTries
		res := r.turn(t, true)
		if res.Outcome != "refused" || !strings.Contains(res.Text, "the previous service was registered again") {
			t.Fatalf("%+v", res)
		}
		after, err := os.ReadFile(filepath.Join(r.h.routerDir, routerServiceRecordName))
		if err != nil || string(after) != string(before) {
			t.Fatalf("the record was not put back: %v", err)
		}
		r.fake.mu.Lock()
		loaded := r.fake.loaded[r.fake.core] != nil && r.fake.loaded[r.fake.front] != nil
		r.fake.mu.Unlock()
		if !loaded {
			t.Fatalf("the previous jobs are not registered: %v", r.fake.calls)
		}
		if _, err := os.Stat(filepath.Join(r.main.dir, "settings.json")); !os.IsNotExist(err) {
			t.Fatal("a settings file was changed")
		}
	})
	t.Run("router on failing after the install says the service stays and switching is off", func(t *testing.T) {
		r := newStudioSwitchingRig(t)
		if err := os.Chmod(r.main.dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(r.main.dir, 0o700) })
		res := r.turn(t, true)
		if res.Outcome != "refused" || !strings.Contains(res.Text, "The router service is set up, but switching was not turned on") {
			t.Fatalf("%+v", res)
		}
		if _, err := os.Stat(filepath.Join(r.main.dir, "settings.json")); !os.IsNotExist(err) {
			t.Fatal("a settings file was changed")
		}
		if st, _ := readRouterState(r.h.routerDir); st.Enabled {
			t.Fatal("switching was recorded as on")
		}
	})
}
