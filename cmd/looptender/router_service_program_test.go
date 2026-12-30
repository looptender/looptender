//go:build darwin || linux

package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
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
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		r.asked.Add(1)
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
	if !strings.Contains(says, "requests are still open through it (2)") || !strings.Contains(says, "run `looptender router service install --dir ") {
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

func TestAFrontThatNeverAnswersIsReplaced(t *testing.T) {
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
	for _, label := range []string{r.rec.CoreLabel, r.rec.FrontLabel} {
		if !strings.Contains(says, "`systemctl --user restart "+label+"`") {
			t.Errorf("%s is not named: %s", label, says)
		}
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
