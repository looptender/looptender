//go:build unix

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/router/loopcert"
	"github.com/looptender/looptender/internal/router/pointer"
)

const personSettings = "{\n  \"model\": \"example\",\n  \"env\": {\n    \"EDITOR\": \"vi\",\n    \"ANTHROPIC_CUSTOM_HEADERS\": \"X-Example: one\"\n  }\n}\n"

type pointerRig struct {
	t        *testing.T
	dir      string
	settings string
	port     int
	now      time.Time
}

func newPointerRig(t *testing.T) *pointerRig {
	t.Helper()
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	t.Setenv("HOME", t.TempDir())
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	r := &pointerRig{t: t, dir: shortRouterTestDir(t, "pc-"), settings: filepath.Join(t.TempDir(), "settings.json"), port: port, now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	if err := os.WriteFile(r.settings, []byte(personSettings), 0o600); err != nil {
		t.Fatal(err)
	}
	makeFrontCertificate(t, r.dir)
	if code, _, stderr := runRouterCLI(t, r.on()...); code != exitOK {
		t.Fatalf("router on: %d %s", code, stderr)
	}
	return r
}

func makeFrontCertificate(t *testing.T, dir string) tls.Certificate {
	t.Helper()
	cert, err := frontCertificate(dir, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func (r *pointerRig) on() []string {
	return []string{"on", "--allow-unstarted", "--dir", r.dir, "--front-url", fmt.Sprintf("https://127.0.0.1:%d", r.port), "--settings", r.settings}
}

func (r *pointerRig) checker() pointerChecker {
	c := newPointerChecker(false)
	c.now = func() time.Time { return r.now }
	return c
}

func (r *pointerRig) after(d time.Duration) pointerCheckResult {
	r.now = r.now.Add(d)
	return r.checker().check(context.Background(), r.dir)
}

func (r *pointerRig) text() string {
	r.t.Helper()
	b, err := os.ReadFile(r.settings)
	if err != nil {
		r.t.Fatal(err)
	}
	return string(b)
}

func (r *pointerRig) entry() pointerEntry {
	r.t.Helper()
	ps, err := readPointerState(r.dir)
	if err != nil || len(ps.Entries) != 1 {
		r.t.Fatalf("pointer state: %v %+v", err, ps)
	}
	for _, e := range ps.Entries {
		return e
	}
	return pointerEntry{}
}

func (r *pointerRig) serve(h http.HandlerFunc) func() {
	r.t.Helper()
	ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", r.port))
	if err != nil {
		r.t.Fatal(err)
	}
	srv := &http.Server{Handler: h, TLSConfig: &tls.Config{Certificates: []tls.Certificate{makeFrontCertificate(r.t, r.dir)}, MinVersion: tls.VersionTLS12}, ErrorLog: log.New(io.Discard, "", 0)}
	go srv.ServeTLS(ln, "", "")
	stop := func() { srv.Close() }
	r.t.Cleanup(stop)
	return stop
}

func healthyFront(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, `{"front":1,"open":0}`) }

func (r *pointerRig) wantUntouched(before string) {
	r.t.Helper()
	if got := r.text(); got != before {
		r.t.Fatalf("the settings changed:\n%s\nwant\n%s", got, before)
	}
}

func (r *pointerRig) wantDirect(before string) {
	r.t.Helper()
	secret := extractClientSecret(r.t, settingsEnv(r.t, before)[pointer.KeyHeaders])
	want := strings.Replace(before, fmt.Sprintf("https://127.0.0.1:%d", r.port), pointer.ProviderURL, 1)
	want = strings.Replace(want, secret, pointer.Unpointed, 1)
	if got := r.text(); got != want {
		r.t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	ps, err := readPointerState(r.dir)
	if err != nil {
		r.t.Fatal(err)
	}
	if _, ok := ps.Clients.Lookup(secret); ok {
		r.t.Fatal("the client secret was not rotated")
	}
	if e := r.entry(); !e.Record.Unpointed || e.DirectAt == nil {
		r.t.Fatalf("not recorded: %+v", e)
	}
}

func settingsEnv(t *testing.T, text string) map[string]string {
	t.Helper()
	var f struct {
		Env map[string]string `json:"env"`
	}
	if err := json.Unmarshal([]byte(text), &f); err != nil {
		t.Fatal(err)
	}
	return f.Env
}

func TestPointerCheckSendsSessionsDirectAfterThirtySeconds(t *testing.T) {
	r := newPointerRig(t)
	before := r.text()
	for _, d := range []time.Duration{0, 15 * time.Second, 14 * time.Second} {
		if out := r.after(d); !out.Waiting || out.Direct != 0 {
			t.Fatalf("before thirty seconds: %+v", out)
		}
		r.wantUntouched(before)
	}
	if out := r.after(time.Second); out.Direct != 1 || out.Waiting {
		t.Fatalf("after thirty seconds: %+v", out)
	}
	r.wantDirect(before)
	direct := r.text()
	if out := r.after(time.Minute); out.Direct != 0 || out.Waiting || len(out.Problems) != 0 {
		t.Fatalf("a later check: %+v", out)
	}
	r.wantUntouched(direct)

	code, stdout, _ := runRouterCLI(t, "status", "--dir", r.dir)
	if code != exitOK || !strings.Contains(stdout, "pointed 0") || !strings.Contains(stdout, "goes to the provider") || !strings.Contains(stdout, "looptender router on") {
		t.Fatalf("status: %d %s", code, stdout)
	}
	rep := doctorReport{Checks: []doctorCheck{}}
	doctorRouter(context.Background(), &rep, r.dir, false)
	if len(rep.Checks) != 1 || rep.Checks[0].ID != "router.pointer" || strings.Contains(rep.Checks[0].Message, r.settings) {
		t.Fatalf("doctor: %+v", rep.Checks)
	}
	if n := routerNotices(rep.Router); len(n) != 1 || !strings.Contains(n[0].ID, "router_front_gone") || n[0].Since.IsZero() {
		t.Fatalf("notice: %+v", n)
	}

	if code, _, stderr := runRouterCLI(t, r.on()...); code != exitOK {
		t.Fatalf("router on again: %d %s", code, stderr)
	}
	if e := r.entry(); e.Record.Unpointed || e.DirectAt != nil || !strings.Contains(r.text(), fmt.Sprintf("127.0.0.1:%d", r.port)) {
		t.Fatalf("not pointed again: %+v\n%s", e, r.text())
	}
	if code, _, stderr := runRouterCLI(t, "off", "--dir", r.dir); code != exitOK {
		t.Fatalf("router off: %d %s", code, stderr)
	}
	r.wantUntouched(personSettings)
}

func TestPointerCheckStartsAgainWhenTheFrontComesBack(t *testing.T) {
	r := newPointerRig(t)
	before := r.text()
	r.after(0)
	r.after(20 * time.Second)
	stop := r.serve(healthyFront)
	if out := r.after(20 * time.Second); out.Waiting || out.Direct != 0 || len(out.Problems) != 0 {
		t.Fatalf("answering again: %+v", out)
	}
	if _, err := os.Lstat(filepath.Join(r.dir, pointerCheckFileName)); !os.IsNotExist(err) {
		t.Fatalf("the record of the silence stayed: %v", err)
	}
	stop()
	if out := r.after(20 * time.Second); !out.Waiting || out.Direct != 0 {
		t.Fatalf("a new silence: %+v", out)
	}
	r.wantUntouched(before)
}

func TestPointerCheckDoesNotJoinTwoDistantSilences(t *testing.T) {
	r := newPointerRig(t)
	before := r.text()
	r.after(0)
	if out := r.after(time.Hour); !out.Waiting || out.Direct != 0 {
		t.Fatalf("%+v", out)
	}
	if out := r.after(-2 * time.Hour); !out.Waiting || out.Direct != 0 {
		t.Fatalf("a clock set back: %+v", out)
	}
	r.wantUntouched(before)
}

func TestPointerCheckConfirmsBeforeItWrites(t *testing.T) {
	r := newPointerRig(t)
	before := r.text()
	r.after(0)
	r.now = r.now.Add(40 * time.Second)
	c, calls := r.checker(), 0
	c.probe = func(context.Context, frontTarget) frontVerdict {
		calls++
		if calls == 1 {
			return frontNotAnswering
		}
		return frontAnswers
	}
	if out := c.check(context.Background(), r.dir); out.Direct != 0 || calls != 2 {
		t.Fatalf("%+v after %d probes", out, calls)
	}
	r.wantUntouched(before)
}

func TestPointerCheckAndASlowFront(t *testing.T) {
	r := newPointerRig(t)
	before := r.text()
	var slow atomic.Bool
	slow.Store(true)
	r.serve(func(w http.ResponseWriter, q *http.Request) {
		if slow.Load() {
			select {
			case <-q.Context().Done():
			case <-time.After(5 * time.Second):
			}
		}
		healthyFront(w, q)
	})
	if out := r.after(0); !out.Waiting || out.Direct != 0 {
		t.Fatalf("one slow answer: %+v", out)
	}
	slow.Store(false)
	if out := r.after(40 * time.Second); out.Direct != 0 || out.Waiting {
		t.Fatalf("answering in time: %+v", out)
	}
	r.wantUntouched(before)
	slow.Store(true)
	r.after(time.Second)
	if out := r.after(30 * time.Second); out.Direct != 1 {
		t.Fatalf("slow for thirty seconds: %+v", out)
	}
	r.wantDirect(before)
}

func TestPointerCheckWhenAnotherProgramHoldsThePort(t *testing.T) {
	r := newPointerRig(t)
	before := r.text()
	r.serve(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, "hello") })
	if out := r.after(0); out.Direct != 1 {
		t.Fatalf("%+v", out)
	}
	r.wantDirect(before)
	if e := r.entry(); e.DirectReason != frontOther {
		t.Fatalf("reason %q", e.DirectReason)
	}
}

func TestProbeFrontOverTLS(t *testing.T) {
	dir := t.TempDir()
	write := func(name string) (string, func(net.Listener, http.Handler)) {
		cert, pem, err := loopcert.New(time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name, routerFrontCertName)
		for _, file := range []string{path, filepath.Join(dir, name, routerFrontKeyName)} {
			if err := os.WriteFile(file, pem, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return path, func(ln net.Listener, h http.Handler) {
			srv := &http.Server{Handler: h, TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}, ErrorLog: log.New(io.Discard, "", 0)}
			go srv.ServeTLS(ln, "", "")
			t.Cleanup(func() { srv.Close() })
		}
	}
	own, serve := write("own")
	other, _ := write("other")
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serve(ln, http.HandlerFunc(healthyFront))
	at := "https://" + ln.Addr().String()
	for _, c := range []struct {
		name   string
		target frontTarget
		want   frontVerdict
	}{
		{"its own certificate", frontTarget{at, own}, frontAnswers},
		{"a certificate sessions do not trust", frontTarget{at, other}, frontHeldByOther},
		{"no certificate to compare", frontTarget{at, filepath.Join(dir, "missing.pem")}, frontUnknown},
		{"not a loopback address", frontTarget{"https://example.com", own}, frontUnknown},
	} {
		if got := probeFront(context.Background(), c.target); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	if got := probeFront(gone, frontTarget{at, own}); got != frontUnknown {
		t.Errorf("a cancelled check: %v", got)
	}
}

func TestPointerCheckLeavesWhatItIsNotSureOf(t *testing.T) {
	silent := func(context.Context, frontTarget) frontVerdict { return frontNotAnswering }
	for _, c := range []struct {
		name  string
		probe func(context.Context, frontTarget) frontVerdict
		spoil func(*pointerRig)
	}{
		{"an uncertain probe", func(context.Context, frontTarget) frontVerdict { return frontUnknown }, func(*pointerRig) {}},
		{"another tool's address", silent, func(r *pointerRig) {
			r.put(strings.Replace(r.text(), fmt.Sprintf("127.0.0.1:%d", r.port), "127.0.0.1:9", 1))
		}},
		{"a client secret that is not ours", silent, func(r *pointerRig) {
			r.put(strings.Replace(r.text(), pointer.SecretHeader+": ", pointer.SecretHeader+": x", 1))
		}},
		{"settings that are not JSON", silent, func(r *pointerRig) { r.put("{\"env\":") }},
		{"a link", silent, func(r *pointerRig) {
			real := r.settings + ".real"
			if err := os.Rename(r.settings, real); err != nil {
				r.t.Fatal(err)
			}
			if err := os.Symlink(real, r.settings); err != nil {
				r.t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newPointerRig(t)
			c.spoil(r)
			before := r.text()
			state, _ := os.ReadFile(filepath.Join(r.dir, pointerStateFileName))
			ch := r.checker()
			ch.probe = c.probe
			ch.check(context.Background(), r.dir)
			r.now = r.now.Add(40 * time.Second)
			ch = r.checker()
			ch.probe = c.probe
			out := ch.check(context.Background(), r.dir)
			if out.Direct != 0 || len(out.Problems) == 0 {
				t.Fatalf("%+v", out)
			}
			r.wantUntouched(before)
			if now, _ := os.ReadFile(filepath.Join(r.dir, pointerStateFileName)); !bytes.Equal(state, now) {
				t.Fatal("the pointer state changed")
			}
		})
	}
}

func (r *pointerRig) put(text string) {
	r.t.Helper()
	if err := os.WriteFile(r.settings, []byte(text), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func TestPointerCheckKeepsAPersonsOtherEdits(t *testing.T) {
	r := newPointerRig(t)
	r.put(strings.Replace(r.text(), `"example"`, `"another"`, 1))
	before := r.text()
	r.after(0)
	if out := r.after(30 * time.Second); out.Direct != 1 {
		t.Fatalf("%+v", out)
	}
	r.wantDirect(before)
	if code, _, stderr := runRouterCLI(t, "off", "--dir", r.dir); code != exitOK {
		t.Fatalf("router off: %d %s", code, stderr)
	}
	r.wantUntouched(strings.Replace(personSettings, `"example"`, `"another"`, 1))
}

func TestPointerCheckAndFilesItCannotUse(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("file modes do not stop root")
	}
	t.Run("settings that cannot be read", func(t *testing.T) {
		r := newPointerRig(t)
		before := r.text()
		os.Chmod(r.settings, 0)
		r.after(0)
		out := r.after(30 * time.Second)
		os.Chmod(r.settings, 0o600)
		if out.Direct != 0 || len(out.Problems) != 1 {
			t.Fatalf("%+v", out)
		}
		r.wantUntouched(before)
	})
	t.Run("a folder that cannot be written", func(t *testing.T) {
		r := newPointerRig(t)
		before := r.text()
		os.Chmod(filepath.Dir(r.settings), 0o500)
		r.after(0)
		out := r.after(30 * time.Second)
		os.Chmod(filepath.Dir(r.settings), 0o700)
		if out.Direct != 0 || len(out.Problems) != 1 || r.entry().Record.Unpointed {
			t.Fatalf("%+v", out)
		}
		r.wantUntouched(before)
	})
	t.Run("pointer state that cannot be saved", func(t *testing.T) {
		r := newPointerRig(t)
		before := r.text()
		ps, err := readPointerState(r.dir)
		if err != nil {
			t.Fatal(err)
		}
		os.Chmod(r.dir, 0o500)
		n, problems := directEntries(r.dir, ps, entryTarget(r.entry()), frontSilent, r.now)
		os.Chmod(r.dir, 0o700)
		if n != 0 || len(problems) != 1 || r.entry().Record.Unpointed {
			t.Fatalf("%d %v", n, problems)
		}
		r.wantUntouched(before)
	})
}

func TestTwoPointerChecksAtOnce(t *testing.T) {
	r := newPointerRig(t)
	before := r.text()
	r.after(0)
	r.now = r.now.Add(30 * time.Second)
	var direct atomic.Int64
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			direct.Add(int64(r.checker().check(context.Background(), r.dir).Direct))
		}()
	}
	wg.Wait()
	if direct.Load() != 1 {
		t.Fatalf("%d checks rewrote the pointer", direct.Load())
	}
	r.wantDirect(before)
}

func TestPointerCheckWaitsForTheLock(t *testing.T) {
	r := newPointerRig(t)
	before := r.text()
	r.after(0)
	l, err := lock.AcquireNamed(r.dir, pointerLockName)
	if err != nil {
		t.Fatal(err)
	}
	if out := r.after(30 * time.Second); !out.Waiting || out.Direct != 0 {
		t.Fatalf("%+v", out)
	}
	r.wantUntouched(before)
	l.Release()
	if out := r.after(time.Second); out.Direct != 1 {
		t.Fatalf("%+v", out)
	}
}

func TestPointerCheckInAnAgentsSessionOnlyReports(t *testing.T) {
	r := newPointerRig(t)
	before := r.text()
	r.serve(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, "hello") })
	t.Setenv("BB_THREAD_ID", "thr_example")
	if out := checkRouterPointers(context.Background(), r.dir); out.Direct != 0 || len(out.Problems) != 1 {
		t.Fatalf("%+v", out)
	}
	r.wantUntouched(before)
}

func folderBytes(t *testing.T, dirs ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			content := ""
			if info.Mode().IsRegular() {
				b, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				content = string(b)
			}
			out[path] = info.Mode().String() + "\n" + content
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func TestDoctorAndRouterStatusOnlyReport(t *testing.T) {
	for _, c := range []struct {
		name, says string
		held       bool
		silentFor  time.Duration
	}{
		{name: "a silent front", says: "not answering on port"},
		{name: "a front silent for thirty seconds", says: "not answering on port", silentFor: 40 * time.Second},
		{name: "a port held by another program", says: "held by another program", held: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newPointerRig(t)
			if c.held {
				r.serve(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, "hello") })
			}
			if c.silentFor > 0 {
				now := time.Now().UTC()
				key := entryTarget(r.entry()).key()
				if err := writePointerCheck(r.dir, pointerCheckFile{Silent: map[string]frontSilence{key: {Since: now.Add(-c.silentFor), Last: now}}}); err != nil {
					t.Fatal(err)
				}
			}
			before := folderBytes(t, r.dir, filepath.Dir(r.settings))
			look := func() {
				t.Helper()
				code, stdout, stderr := runRouterCLI(t, "status", "--dir", r.dir)
				if code != exitOK || !strings.Contains(stdout, c.says) || !strings.Contains(stdout, "looptender router off") {
					t.Fatalf("status: %d %s %s", code, stdout, stderr)
				}
				if code, stdout, stderr = runRouterCLI(t, "status", "--json", "--dir", r.dir); code != exitOK || !strings.Contains(stdout, c.says) {
					t.Fatalf("status --json: %d %s %s", code, stdout, stderr)
				}
				rep := doctorReport{Checks: []doctorCheck{}}
				doctorRouter(context.Background(), &rep, r.dir, false)
				said := fmt.Sprintf("%+v", rep.Checks)
				if !strings.Contains(said, c.says) || !strings.Contains(said, "looptender router off") {
					t.Fatalf("doctor: %s", said)
				}
				if after := folderBytes(t, r.dir, filepath.Dir(r.settings)); !maps.Equal(before, after) {
					t.Fatalf("a file changed or was added:\n%v\nwant\n%v", after, before)
				}
			}
			look()
			pointerClock = func() time.Time { return time.Now().Add(pointerSilentFor + 10*time.Second) }
			defer func() { pointerClock = time.Now }()
			look()
		})
	}
}

func TestSupervisorKeepsCheckingUntilTheSilenceIsSettled(t *testing.T) {
	r := newPointerRig(t)
	before := r.text()
	at := r.now
	c := newPointerChecker(false)
	c.now = func() time.Time { at = at.Add(5 * time.Second); return at }
	var errs bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	settleRouterPointers(env{ctx: ctx, stdout: &bytes.Buffer{}, stderr: &errs}, c, r.dir, time.Millisecond)
	r.wantDirect(before)
	if !strings.Contains(errs.String(), "router_front_gone: ") || strings.Contains(errs.String(), pointer.Unpointed) {
		t.Fatalf("said %q", errs.String())
	}
}

func TestStudioSwitchingSaysSessionsGoDirect(t *testing.T) {
	r := newPointerRig(t)
	if got := routerSwitchingRecorded(r.dir, t.TempDir()); got == nil || !got.On || len(got.pointed) != 1 {
		t.Fatalf("while pointed: %+v", got)
	}
	r.after(0)
	r.after(30 * time.Second)
	if got := routerSwitchingRecorded(r.dir, t.TempDir()); got == nil || !got.On || len(got.pointed) != 0 {
		t.Fatalf("a route review still says the router moves these sessions: %+v", got)
	}
	got := routerSwitchingSummary(context.Background(), r.dir, t.TempDir())
	if got == nil || !got.On || len(got.pointed) != 0 || got.Text != "On, but no session is switched now." || !strings.Contains(strings.Join(got.Problems, "\n"), "go direct to the provider") {
		t.Fatalf("%+v", got)
	}
}
