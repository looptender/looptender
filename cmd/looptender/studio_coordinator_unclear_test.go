package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

func (x *coordinatorLaunchTest) restartPanel(t *testing.T) {
	t.Helper()
	reader := &dockReader{ctx: context.Background(), directory: x.registryDir, accountsDir: x.accountsDir, refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, query: inspectDaemon}
	api, err := newStudioAPI(reader, dockDefaultRefresh, "")
	if err != nil {
		t.Fatal(err)
	}
	api.work = newStudioWorkReader(x.registryDir, func() time.Time { return x.now })
	x.handler.studio = api
	x.handler.changes.reader = reader
}

type coordinatorSeen struct {
	Loop  studioLoop
	Needs []studioNeed
	Group string
	Menu  panelListLoop
}

func (x *coordinatorLaunchTest) seen(t *testing.T, loop string) coordinatorSeen {
	t.Helper()
	x.restartPanel(t)
	r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:47777"+x.handler.state.pagePath()+"api/v2/snapshot", nil)
	r.Host = "127.0.0.1:47777"
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.AddCookie(&http.Cookie{Name: panelCookieName, Value: x.session})
	w := httptest.NewRecorder()
	x.handler.ServeHTTP(w, r)
	var snap studioSnapshot
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &snap) != nil {
		t.Fatalf("snapshot: %d %s", w.Code, w.Body)
	}
	studioValidateServed(t, "snapshot", w.Body.Bytes())
	var out coordinatorSeen
	i := slices.IndexFunc(snap.Loops, func(l studioLoop) bool { return l.InternalName == loop })
	if i < 0 {
		t.Fatalf("%s is not listed: %s", loop, w.Body)
	}
	out.Loop = snap.Loops[i]
	for _, n := range snap.NeedsYou {
		if n.Key == out.Loop.Key {
			out.Needs = append(out.Needs, n)
		}
	}
	for _, it := range snap.Work.Items {
		if it.Loop == out.Loop.Key {
			out.Group = it.Group
		}
	}
	list := buildPanelList(x.handler.changes.reader.read(context.Background(), true))
	j := slices.IndexFunc(list.Loops, func(l panelListLoop) bool { return l.Name == loop })
	if j < 0 {
		t.Fatalf("%s is not in the menu", loop)
	}
	out.Menu = list.Loops[j]
	return out
}

func (x *coordinatorLaunchTest) needsPerson(t *testing.T, loop string) coordinatorSeen {
	t.Helper()
	got := x.seen(t, loop)
	if got.Loop.State != "waiting_for_you" || got.Loop.Phrase != "Start unclear" || !got.Loop.NeedsYou || got.Loop.Inactive || got.Loop.Archived {
		t.Errorf("Studio shows %s, %q, needs you %v, inactive %v", got.Loop.State, got.Loop.Phrase, got.Loop.NeedsYou, got.Loop.Inactive)
	}
	if len(got.Needs) != 1 || !strings.Contains(got.Needs[0].Reason, "start from Studio is unclear") || !strings.Contains(got.Needs[0].Reason, "stop it") {
		t.Errorf("needs %+v", got.Needs)
	}
	if got.Group != studioGroupLive {
		t.Errorf("Work groups it as %q", got.Group)
	}
	if !got.Menu.NeedsYou || got.Menu.State != "waiting_for_you" || got.Menu.Phrase != "Start unclear" {
		t.Errorf("the menu shows %+v", got.Menu)
	}
	return got
}

func (x *coordinatorLaunchTest) status(t *testing.T, cfg *config.Config) string {
	t.Helper()
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"status", "-c", cfg.Path()}, &out, &errOut); code != exitOK {
		t.Fatalf("status: %d %s", code, errOut.String())
	}
	return out.String()
}

func turnedOn(t *testing.T, cfgPath string) {
	t.Helper()
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := control.Update(cfg.Loop.StateDir, func(f *control.File) { f.Enabled = true }); err != nil {
		t.Fatal(err)
	}
}

func (x *coordinatorLaunchTest) launch(t *testing.T, start func(string) (int, string)) (*studioCoordinatorResult, *config.Config) {
	t.Helper()
	fake := studioCoordinatorStart
	studioCoordinatorStart = func(ctx context.Context, cfgPath string) (int, string) {
		fake(ctx, cfgPath)
		return start(cfgPath)
	}
	rep := x.prepare(t, x.request())
	if rep.Preview == nil {
		t.Fatalf("no preview: %+v", rep.Result)
	}
	var res *studioCoordinatorResult
	func() {
		defer func() { _ = recover() }()
		res = x.confirm(t, rep.Preview.Form).Result
	}()
	studioCoordinatorStart = fake
	if len(x.starts) == 0 {
		t.Fatalf("start was not reached: %+v", res)
	}
	cfg, err := config.Load(x.starts[len(x.starts)-1])
	if err != nil {
		t.Fatal(err)
	}
	return res, cfg
}

func unclearStarts() map[string]func(*testing.T) func(string) (int, string) {
	return map[string]func(*testing.T) func(string) (int, string){
		"never turned on": func(*testing.T) func(string) (int, string) {
			return func(string) (int, string) { return exitFailed, "start: the daemon did not acknowledge startup" }
		},
		"turned on and not acknowledged": func(t *testing.T) func(string) (int, string) {
			return func(p string) (int, string) {
				turnedOn(t, p)
				return exitFailed, "start: the daemon did not acknowledge startup"
			}
		},
		"panel stopped before supervision was on": func(*testing.T) func(string) (int, string) {
			return func(string) (int, string) { panic("fictional panel stop") }
		},
		"panel stopped after supervision was on": func(t *testing.T) func(string) (int, string) {
			return func(p string) (int, string) { turnedOn(t, p); panic("fictional panel stop") }
		},
	}
}

func TestStudioCoordinatorUnclearStartStaysUnderNeedsYou(t *testing.T) {
	for name, start := range unclearStarts() {
		t.Run(name, func(t *testing.T) {
			x := newCoordinatorLaunchTest(t)
			_, cfg := x.launch(t, start(t))
			x.needsPerson(t, cfg.Loop.Name)
			if out := x.status(t, cfg); !strings.Contains(out, "start from Studio is unclear") {
				t.Errorf("status does not say so:\n%s", out)
			}
			ctl, err := control.Load(cfg.Loop.StateDir)
			if err != nil || !ctl.AwaitingUser {
				t.Errorf("not held: %+v %v", ctl, err)
			}
			if len(x.starts) != 1 {
				t.Errorf("started %d times", len(x.starts))
			}
			if got := x.handler.changes.studioCoordinatorOptions(); got.Launches.Today != 1 || got.Hold != "" {
				t.Errorf("launches %+v, hold %q", got.Launches, got.Hold)
			}
		})
	}
}

func TestStudioCoordinatorStoppedBeforeItsHoldIsStillUnclear(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	_, cfg := x.launch(t, unclearStarts()["panel stopped before supervision was on"](t))
	if err := control.Save(cfg.Loop.StateDir, control.File{}); err != nil {
		t.Fatal(err)
	}
	x.needsPerson(t, cfg.Loop.Name)
}

func TestStudioCoordinatorUnclearStartOutlivesItsLaunchRecord(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	_, cfg := x.launch(t, unclearStarts()["never turned on"](t))
	dir, err := coordinatorLaunchesDir()
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{`{"version":1,"entries":[]}`, `{"version":9}`} {
		if err := os.WriteFile(filepath.Join(dir, coordinatorLaunchesFile), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		x.needsPerson(t, cfg.Loop.Name)
	}
}

func TestStudioCoordinatorUnclearStartEndsWhenAPersonSettlesIt(t *testing.T) {
	cmd := func(t *testing.T, cfg *config.Config, args ...string) {
		t.Helper()
		var out, errOut bytes.Buffer
		if code := run(context.Background(), append(args, "-c", cfg.Path()), &out, &errOut); code != exitOK {
			t.Fatalf("%v: %d %s", args, code, errOut.String())
		}
	}
	for _, tc := range []struct {
		name, start   string
		commands      [][]string
		state, phrase string
	}{
		{"stopped before it was on", "never turned on", [][]string{{"stop"}}, "off", "Off"},
		{"stopped", "turned on and not acknowledged", [][]string{{"stop"}}, "stopped", "Stopped"},
		{"finished", "turned on and not acknowledged", [][]string{{"complete"}}, "finished", "Finished"},
		{"turned off", "never turned on", [][]string{{"disable"}}, "off", "Off"},
		{"turned off later", "never turned on", [][]string{{"enable"}, {"resume"}, {"disable"}}, "off", "Off"},
		{"archived", "never turned on", [][]string{{"archive"}}, "archived", "Archived"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newCoordinatorLaunchTest(t)
			_, cfg := x.launch(t, unclearStarts()[tc.start](t))
			for _, c := range tc.commands {
				cmd(t, cfg, c...)
			}
			if got := x.seen(t, cfg.Loop.Name); got.Loop.State != tc.state || got.Loop.Phrase != tc.phrase || got.Loop.NeedsYou || len(got.Needs) != 0 {
				t.Errorf("got %s %q, needs %+v", got.Loop.State, got.Loop.Phrase, got.Needs)
			}
			if out := x.status(t, cfg); strings.Contains(out, "is unclear") {
				t.Errorf("status still says so:\n%s", out)
			}
		})
	}
	t.Run("a resume alone does not turn it on", func(t *testing.T) {
		x := newCoordinatorLaunchTest(t)
		_, cfg := x.launch(t, unclearStarts()["never turned on"](t))
		cmd(t, cfg, "resume")
		x.needsPerson(t, cfg.Loop.Name)
	})
	t.Run("turned on, then resumed", func(t *testing.T) {
		x := newCoordinatorLaunchTest(t)
		_, cfg := x.launch(t, unclearStarts()["never turned on"](t))
		cmd(t, cfg, "enable")
		x.needsPerson(t, cfg.Loop.Name)
		cmd(t, cfg, "resume")
		if got := x.seen(t, cfg.Loop.Name); got.Loop.Phrase == "Start unclear" {
			t.Errorf("still unclear: %+v", got.Needs)
		}
	})
	t.Run("a later hold is its own", func(t *testing.T) {
		x := newCoordinatorLaunchTest(t)
		_, cfg := x.launch(t, unclearStarts()["turned on and not acknowledged"](t))
		cmd(t, cfg, "resume")
		cmd(t, cfg, "await-user", "--note", "Choose a fictional colour.")
		if got := x.seen(t, cfg.Loop.Name); got.Loop.Phrase != "Waiting for you" || len(got.Needs) != 1 || strings.Contains(got.Needs[0].Reason, "unclear") {
			t.Errorf("got %q %+v", got.Loop.Phrase, got.Needs)
		}
	})
}

func TestStudioCoordinatorIsHeldOnlyWhileItsStartIsUnknown(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	var during coordinatorSeen
	res, cfg := x.launch(t, func(p string) (int, string) {
		turnedOn(t, p)
		cfg, err := config.Load(p)
		if err != nil {
			t.Fatal(err)
		}
		if ctl, err := control.Load(cfg.Loop.StateDir); err != nil || !ctl.AwaitingUser {
			t.Errorf("not held while starting: %+v %v", ctl, err)
		}
		during = x.seen(t, cfg.Loop.Name)
		return exitOK, ""
	})
	if res == nil || res.Outcome != "done" {
		t.Fatalf("got %+v", res)
	}
	if during.Loop.Phrase != "Starting" || during.Loop.NeedsYou || len(during.Needs) != 0 {
		t.Errorf("while starting: %q %+v", during.Loop.Phrase, during.Needs)
	}
	if ctl, err := control.Load(cfg.Loop.StateDir); err != nil || ctl.AwaitingUser || ctl.Note != "" || !ctl.Enabled {
		t.Errorf("after a confirmed start: %+v %v", ctl, err)
	}
	if got := x.seen(t, cfg.Loop.Name); got.Loop.Phrase == "Start unclear" || got.Loop.State == "off" {
		t.Errorf("a confirmed start shows %s %q", got.Loop.State, got.Loop.Phrase)
	}
}

func blockControl(t *testing.T, stateDir string) {
	t.Helper()
	path := filepath.Join(stateDir, control.FileName)
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestStudioCoordinatorStartsNothingItCannotHold(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	setup := studioCoordinatorInit
	studioCoordinatorInit = func(ctx context.Context, args []string) (initReport, error) {
		rep, err := setup(ctx, args)
		if err == nil {
			blockControl(t, filepath.Join(filepath.Dir(rep.ConfigPath), "state"))
		}
		return rep, err
	}
	rep := x.prepare(t, x.request())
	res := x.confirm(t, rep.Preview.Form).Result
	if res == nil || res.Outcome != "failed" || !strings.Contains(res.Text, "Nothing was started") || len(x.starts) != 0 {
		t.Fatalf("got %+v after %d starts", res, len(x.starts))
	}
	if rec := x.launches(t); len(rec.Entries) != 1 || rec.Entries[0].Outcome != coordinatorLaunchFailed {
		t.Fatalf("record %+v", rec)
	}
}

func TestStudioCoordinatorHoldThatCannotBeLiftedIsUnclear(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	res, _ := x.launch(t, func(p string) (int, string) {
		blockControl(t, filepath.Join(filepath.Dir(p), "state"))
		return exitOK, ""
	})
	if res == nil || res.Outcome != "uncertain" || !strings.Contains(res.Text, "could not be lifted") || len(x.starts) != 1 {
		t.Fatalf("got %+v", res)
	}
}

func TestStudioCoordinatorUnclearStartNeverGoesInactive(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	_, cfg := x.launch(t, unclearStarts()["turned on and not acknowledged"](t))
	old := time.Now().Add(-10 * dockInactiveAfter)
	if err := state.Save(cfg.Loop.StateDir, state.File{CheckedAt: old, LastCheck: &state.Check{At: old, Outcome: "succeeded"}}); err != nil {
		t.Fatal(err)
	}
	x.needsPerson(t, cfg.Loop.Name)
}

func TestTelegramStatusSaysAStartIsUnclear(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	_, cfg := x.launch(t, unclearStarts()["never turned on"](t))
	entries, ok := studioRegistryEntries(x.registryDir)
	if !ok {
		t.Fatal("no registry")
	}
	for _, e := range entries {
		item := readTelegramStatusItem(context.Background(), telegramPollConfig{RegistryDir: x.registryDir, DaemonQuery: inspectDaemon}, e, time.Now())
		if got := item.ControlState == "start unclear"; got != (e.Loop == cfg.Loop.Name) {
			t.Errorf("%s is %q", e.Loop, item.ControlState)
		}
	}
}
