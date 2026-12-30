//go:build darwin || linux

package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/router/front"
)

type linuxRouterRig struct {
	t       *testing.T
	h       routerServiceHost
	dir     string
	rec     routerServiceRecord
	calls   *[][]string
	pids    map[string]int
	images  string
	failing string
	silent  string
	mainPID func(string) string
	answer  atomic.Pointer[http.HandlerFunc]
	open    atomic.Int64
	asked   atomic.Int64
	port    string
}

func newLinuxRouterRig(t *testing.T) *linuxRouterRig {
	t.Helper()
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	h, dir, _, calls, _ := makeFakeRouterServiceHost(t, "linux")
	r := &linuxRouterRig{t: t, dir: dir, calls: calls, pids: map[string]int{}, images: t.TempDir()}
	next := 100
	start := func(unit string) {
		if strings.HasSuffix(unit, ".socket") {
			return
		}
		next++
		b, err := os.ReadFile(h.executable)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(r.image(next), b, 0o700); err != nil {
			t.Fatal(err)
		}
		r.pids[unit] = next
	}
	note := h.run
	h.run = func(ctx context.Context, args ...string) (int, error) {
		_, _ = note(ctx, args...)
		if r.failing != "" && strings.HasPrefix(strings.Join(args, " "), r.failing) {
			return 1, nil
		}
		if r.silent != "" && strings.HasPrefix(strings.Join(args, " "), r.silent) {
			return -1, errors.New("systemctl timed out or cancelled")
		}
		switch args[0] {
		case "enable":
			if r.pids[args[2]] == 0 {
				start(args[2])
			}
		case "restart":
			start(args[1])
		case "stop", "disable":
			for _, unit := range args[1:] {
				delete(r.pids, unit)
			}
		}
		return 0, nil
	}
	h.query = func(_ context.Context, args ...string) ([]byte, int, error) {
		if args[1] == "--property=MainPID" {
			if r.mainPID != nil {
				return []byte(r.mainPID(args[2])), 0, nil
			}
			return []byte("MainPID=" + strconv.Itoa(r.pids[args[2]]) + "\n"), 0, nil
		}
		return nil, 1, nil
	}
	h.program = r.image
	r.h = h

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r.port = strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	if code, _ := r.install(); code != exitOK {
		t.Fatal("first install failed")
	}
	if r.rec, _, err = readRouterServiceRecord(dir); err != nil {
		t.Fatal(err)
	}
	cert, err := frontCertificate(dir, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.asked.Add(1)
		if answer := r.answer.Load(); answer != nil {
			(*answer)(w, req)
			return
		}
		_ = json.NewEncoder(w).Encode(front.Health{Front: front.Protocol, Open: r.open.Load()})
	}))
	s.Listener.Close()
	s.Listener = ln
	s.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	s.StartTLS()
	t.Cleanup(s.Close)

	wait, pause := routerFrontIdleWait, routerFrontIdlePause
	routerFrontIdleWait, routerFrontIdlePause = 200*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { routerFrontIdleWait, routerFrontIdlePause = wait, pause })
	return r
}

func (r *linuxRouterRig) image(pid int) string {
	return filepath.Join(r.images, strconv.Itoa(pid))
}

func (r *linuxRouterRig) install(more ...string) (int, string) {
	*r.calls = nil
	code, out, errs := runRouterServiceWithHost(r.h, append([]string{"install", "--dir", r.dir, "--port", r.port}, more...)...)
	return code, out + errs
}

func (r *linuxRouterRig) newVersion() {
	r.t.Helper()
	if err := os.WriteFile(r.h.executable, []byte("#!/bin/sh\nexit 0\n# "+strconv.Itoa(len(r.pids))+" next version\n"), 0o700); err != nil {
		r.t.Fatal(err)
	}
}

func (r *linuxRouterRig) restarted() string {
	var units []string
	for _, c := range *r.calls {
		if c[0] == "restart" {
			units = append(units, map[string]string{r.rec.CoreLabel: "router", r.rec.FrontLabel: "front"}[c[1]])
		}
	}
	return strings.Join(units, " ")
}

func TestInstallingANewProgramAtTheSamePathReplacesBothServices(t *testing.T) {
	r := newLinuxRouterRig(t)
	if code, says := r.install(); code != exitOK || r.restarted() != "" {
		t.Errorf("an install that changes nothing: %d restarted %q %s", code, r.restarted(), says)
	}
	if r.asked.Load() != 0 {
		t.Error("an install that changes nothing asked the front whether it is idle")
	}
	r.newVersion()
	if code, says := r.install(); code != exitOK || r.restarted() != "router front" || strings.Contains(says, "still runs") {
		t.Errorf("a new program: %d restarted %q %s", code, r.restarted(), says)
	}
	if code, _ := r.install(); code != exitOK || r.restarted() != "" {
		t.Errorf("the same program again: %d restarted %q", code, r.restarted())
	}
}

func TestInstallingRestartsARouterWhoseUnitChanged(t *testing.T) {
	r := newLinuxRouterRig(t)
	if err := os.WriteFile(r.rec.CoreDefinition, []byte("[Service]\nExecStart=/opt/example/earlier\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, says := r.install(); code != exitOK || r.restarted() != "router" {
		t.Errorf("%d restarted %q %s", code, r.restarted(), says)
	}
	delete(r.pids, r.rec.CoreLabel)
	if err := os.WriteFile(r.rec.CoreDefinition, []byte("[Service]\nExecStart=/opt/example/earlier\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, says := r.install(); code != exitOK || r.restarted() != "" || r.pids[r.rec.CoreLabel] == 0 {
		t.Errorf("a router that was not running: %d restarted %q %s", code, r.restarted(), says)
	}
}

func TestAFrontWithOpenRequestsIsReplacedOnlyOnceItIsIdle(t *testing.T) {
	r := newLinuxRouterRig(t)
	r.open.Store(2)
	r.newVersion()
	code, says := r.install()
	if code != exitOK || r.restarted() != "router" {
		t.Errorf("busy: %d restarted %q", code, r.restarted())
	}
	if strings.Count(says, "waiting up to ") != 1 {
		t.Errorf("the wait is not named once: %s", says)
	}
	if !strings.Contains(says, "`systemctl --user restart "+r.rec.FrontLabel+"`, which cuts requests open through the front") {
		t.Errorf("no way to restart it anyway: %s", says)
	}
	if !strings.Contains(says, "requests are still open through it (2 when it last answered)") || !strings.Contains(says, "run `looptender router service install --dir ") {
		t.Errorf("busy: %s", says)
	}
	routerFrontIdleWait = 20 * time.Second
	asked := r.asked.Load()
	go func() {
		for r.asked.Load() < asked+3 {
			time.Sleep(time.Millisecond)
		}
		r.open.Store(0)
	}()
	if code, says := r.install(); code != exitOK || r.restarted() != "front" || strings.Contains(says, "still runs") {
		t.Errorf("idle later: %d restarted %q %s", code, r.restarted(), says)
	}
}

func TestAFrontThatCannotBeAskedIsLeftRunning(t *testing.T) {
	r := newLinuxRouterRig(t)
	r.newVersion()
	if err := os.WriteFile(filepath.Join(r.dir, routerFrontCertName), []byte("not a certificate\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, says := r.install(); code != exitOK || r.restarted() != "router" || !strings.Contains(says, "did not say whether requests are open") {
		t.Errorf("%d restarted %q %s", code, r.restarted(), says)
	}
}

func TestAFrontThatIsNotThereIsReplaced(t *testing.T) {
	r := newLinuxRouterRig(t)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	silent := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	ln.Close()
	r.port = silent
	if code, says := r.install(); code != exitOK {
		t.Fatalf("%d %s", code, says)
	}
	r.newVersion()
	if code, says := r.install(); code != exitOK || r.restarted() != "router front" {
		t.Errorf("%d restarted %q %s", code, r.restarted(), says)
	}
}

func TestARunningProgramThatCannotBeReadIsLeftAndNamed(t *testing.T) {
	r := newLinuxRouterRig(t)
	r.newVersion()
	for _, pid := range r.pids {
		if err := os.Remove(r.image(pid)); err != nil {
			t.Fatal(err)
		}
	}
	code, says := r.install()
	if code != exitOK || r.restarted() != "" {
		t.Errorf("%d restarted %q", code, r.restarted())
	}
	if !strings.Contains(says, "`systemctl --user restart "+r.rec.CoreLabel+"`.") || !strings.Contains(says, "`systemctl --user restart "+r.rec.FrontLabel+"`, which cuts requests open through the front") {
		t.Errorf("the commands are not named: %s", says)
	}
}

func TestARouterThatDoesNotRestartFailsTheInstall(t *testing.T) {
	r := newLinuxRouterRig(t)
	before, err := os.ReadFile(r.rec.CoreDefinition)
	if err != nil {
		t.Fatal(err)
	}
	r.newVersion()
	r.failing = "restart " + r.rec.CoreLabel
	code, says := r.install("--upstream", "https://example.com")
	if code != exitFailed || !strings.Contains(says, "systemctl restart core failed") || !strings.Contains(says, "both services are stopped") {
		t.Errorf("%d %s", code, says)
	}
	if len(r.pids) != 0 {
		t.Errorf("left running: %v", r.pids)
	}
	if after, err := os.ReadFile(r.rec.CoreDefinition); err != nil || string(after) != string(before) {
		t.Errorf("the earlier unit was not put back: %v", err)
	}
}

func (r *linuxRouterRig) answers(h http.HandlerFunc) {
	r.answer.Store(&h)
}

func TestAFrontThatIsSlowToAnswerIsLeftRunning(t *testing.T) {
	r := newLinuxRouterRig(t)
	r.answers(func(_ http.ResponseWriter, req *http.Request) { <-req.Context().Done() })
	r.newVersion()
	if code, says := r.install(); code != exitOK || r.restarted() != "router" || !strings.Contains(says, "did not say whether requests are open") {
		t.Errorf("slow on every ask: %d restarted %q %s", code, r.restarted(), says)
	}
	asked := r.asked.Load()
	r.answers(func(w http.ResponseWriter, req *http.Request) {
		if r.asked.Load() > asked+1 {
			<-req.Context().Done()
			return
		}
		_ = json.NewEncoder(w).Encode(front.Health{Front: front.Protocol, Open: 3})
	})
	if code, says := r.install(); code != exitOK || r.restarted() != "" || !strings.Contains(says, "(3 when it last answered)") {
		t.Errorf("slow after one answer: %d restarted %q %s", code, r.restarted(), says)
	}
}

func TestAFrontThatResetsEveryConnectionIsReplaced(t *testing.T) {
	r := newLinuxRouterRig(t)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = c.Read(make([]byte, 1))
			_ = c.(*net.TCPConn).SetLinger(0)
			_ = c.Close()
		}
	}()
	r.port = strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	if code, says := r.install(); code != exitOK {
		t.Fatalf("%d %s", code, says)
	}
	r.newVersion()
	if code, says := r.install(); code != exitOK || r.restarted() != "router front" {
		t.Errorf("%d restarted %q %s", code, r.restarted(), says)
	}
}

func TestTheRunningProgramIsReadFromOneProcess(t *testing.T) {
	r := newLinuxRouterRig(t)
	label := r.rec.CoreLabel
	old := r.pids[label]
	r.newVersion()
	next := old + 1000
	b, err := os.ReadFile(r.h.executable)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.image(next), b, 0o700); err != nil {
		t.Fatal(err)
	}
	reads := 0
	for _, c := range []struct {
		name, want string
		pid        func(string) string
	}{
		{"the same process", programDifferent, func(string) string { return "MainPID=" + strconv.Itoa(old) }},
		{"replaced while it is read", programInstalled, func(string) string {
			if reads++; reads == 1 {
				return "MainPID=" + strconv.Itoa(old)
			}
			return "MainPID=" + strconv.Itoa(next)
		}},
		{"replaced every time", programUnknown, func(string) string {
			reads++
			return "MainPID=" + strconv.Itoa(old+1000*(reads%2))
		}},
		{"no process", programNotRunning, func(string) string { return "MainPID=0\n" }},
		{"no number", programUnknown, func(string) string { return "MainPID=\n" }},
		{"another property", programUnknown, func(string) string { return "ExecMainPID=" + strconv.Itoa(old) }},
		{"nothing", programUnknown, func(string) string { return "" }},
		{"below zero", programUnknown, func(string) string { return "MainPID=-1" }},
	} {
		reads, r.mainPID = 0, c.pid
		if got := routerRunningProgram(t.Context(), r.h, r.rec, label); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	for name, query := range map[string]func(context.Context, ...string) ([]byte, int, error){
		"an error":  func(context.Context, ...string) ([]byte, int, error) { return nil, -1, errors.New("timed out") },
		"exit code": func(context.Context, ...string) ([]byte, int, error) { return []byte("MainPID=0"), 1, nil },
	} {
		h := r.h
		h.query = query
		if got := routerRunningProgram(t.Context(), h, r.rec, label); got != programUnknown {
			t.Errorf("%s: %s", name, got)
		}
	}
}

func TestARestartSystemdDoesNotConfirmLeavesThePortHeld(t *testing.T) {
	r := newLinuxRouterRig(t)
	r.newVersion()
	r.silent = "restart " + r.rec.CoreLabel
	code, says := r.install()
	if code != exitFailed || !strings.Contains(says, "did not confirm the restart of "+r.rec.CoreLabel+" within 30s") || !strings.Contains(says, "run `systemctl --user restart "+r.rec.CoreLabel+"`") {
		t.Errorf("router: %d %s", code, says)
	}
	if strings.Contains(says, r.rec.FrontLabel) || r.restarted() != "router" {
		t.Errorf("router: restarted %q %s", r.restarted(), says)
	}
	kept := func(what string) {
		t.Helper()
		for _, c := range *r.calls {
			if c[0] == "disable" || c[0] == "stop" {
				t.Errorf("%s: %v", what, c)
			}
		}
		for _, path := range []string{r.rec.CoreDefinition, r.rec.FrontDefinition, r.rec.socketDefinition(), filepath.Join(r.dir, routerServiceRecordName)} {
			if _, err := os.Lstat(path); err != nil {
				t.Errorf("%s: %v", what, err)
			}
		}
		if r.pids[r.rec.FrontLabel] == 0 {
			t.Errorf("%s: no front", what)
		}
	}
	kept("router")
	r.silent = "restart " + r.rec.FrontLabel
	code, says = r.install("--upstream", "https://example.com")
	if code != exitFailed || !strings.Contains(says, "did not confirm the restart of "+r.rec.FrontLabel) || !strings.Contains(says, "which cuts requests open through the front") || r.restarted() != "front router" {
		t.Errorf("front: %d restarted %q %s", code, r.restarted(), says)
	}
	kept("front")
}

func TestARestartMayTakeLongerThanTheServicesTakeToStop(t *testing.T) {
	r := newLinuxRouterRig(t)
	for _, path := range []string{r.rec.CoreDefinition, r.rec.FrontDefinition} {
		unit, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		_, rest, _ := strings.Cut(string(unit), "\nTimeoutStopSec=")
		line, _, _ := strings.Cut(rest, "\n")
		stop, err := time.ParseDuration(line)
		if err != nil || stop <= 0 {
			t.Fatalf("%s: %q %v", path, line, err)
		}
		if limit := routerSystemctlLimit([]string{"restart", "example.service"}); limit < 2*stop+5*time.Second {
			t.Errorf("%s stops within %s, and its restart is given %s", path, stop, limit)
		}
	}
}

func TestStudioStopsAPartlyLoadedServiceBeforeItInstalls(t *testing.T) {
	r := newLinuxRouterRig(t)
	r.newVersion()
	prev := routerFixWait
	routerFixWait = time.Millisecond
	t.Cleanup(func() { routerFixWait = prev })
	*r.calls = nil
	says := routerServiceApplyFix(t.Context(), r.h, routerServiceFix{need: routerFixRepair, record: r.rec})
	if r.restarted() != "" || len(r.pids) != 0 || !strings.Contains(says, "nothing of it was left registered") {
		t.Errorf("restarted %q, running %v: %s", r.restarted(), r.pids, says)
	}
}
