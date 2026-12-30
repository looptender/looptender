//go:build darwin || linux

package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
)

func (r *studioSwitchingRig) portHeldBy(t *testing.T) (string, string) {
	t.Helper()
	_, out, _ := runRouterServiceWithHost(r.fake.host, "status", "--json", "--dir", r.h.routerDir)
	var rep routerServiceReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	return rep.PortHeld, rep.Message
}

func TestThePortStaysHeldWhileTheFrontIsDown(t *testing.T) {
	r := newStudioSwitchingRig(t)
	if res := r.turn(t, true); res.Outcome != "done" {
		t.Fatalf("on: %+v", res)
	}
	port := strconv.Itoa(routerDefaultPort(r.fake.host.uid))
	address := "127.0.0.1:" + port
	if held, _ := r.portHeldBy(t); held != "service_manager" {
		t.Errorf("with the front running: %q", held)
	}
	r.fake.mu.Lock()
	r.fake.loaded[r.fake.front].stop()
	r.fake.mu.Unlock()
	if ln, err := net.Listen("tcp4", address); err == nil {
		ln.Close()
		t.Fatal("another program could open the port while the front was down")
	}
	if held, says := r.portHeldBy(t); held != "service_manager" || !strings.Contains(says, "not answering on port") {
		t.Errorf("with the front down: %q %s", held, says)
	}
	if out := newPointerChecker(true).check(t.Context(), r.h.routerDir); len(out.Silent) != 1 {
		t.Errorf("the pointer check with the front down: %+v", out)
	}
	session := trustingClient(t, filepath.Join(r.h.routerDir, routerFrontCertName))
	answered := make(chan error, 1)
	go func() {
		resp, err := session.Get("https://" + address + "/looptender/front")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				err = os.ErrInvalid
			}
		}
		answered <- err
	}()
	time.Sleep(50 * time.Millisecond)
	r.h.startFrontAs(port, "--tls", "--held-port")
	if err := <-answered; err != nil {
		t.Errorf("a connection made while the front was down: %v", err)
	}
	r.fake.crash(r.fake.front)
}

func TestAFrontWithoutItsHeldSocketNeverOpensThePort(t *testing.T) {
	r := newStudioSwitchingRig(t)
	port := strconv.Itoa(routerDefaultPort(r.fake.host.uid))
	for name, held := range map[string]string{"no socket": "", "a socket on another port": "127.0.0.1:0"} {
		if held != "" {
			ln, err := net.Listen("tcp4", held)
			if err != nil {
				t.Fatal(err)
			}
			r.fake.held = ln
		}
		code, _, errs := runRouterCLI(t, "front", "--dir", r.h.routerDir, "--port", port, "--tls", "--held-port")
		if code != exitFailed || !strings.Contains(errs, "port "+port+" was not handed over") {
			t.Errorf("%s: %d %s", name, code, errs)
		}
		if portTaken(t.Context(), routerDefaultPort(r.fake.host.uid)) {
			t.Errorf("%s: the port is open", name)
		}
	}
}

func TestAPortAnotherProgramHoldsIsNamedBeforeAnythingChanges(t *testing.T) {
	for _, platform := range []string{"darwin", "linux"} {
		h, dir, _, calls, _ := makeFakeRouterServiceHost(t, platform)
		h.portFree = loopbackPortFree
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
		t.Setenv("BB_THREAD_ID", "")
		t.Setenv(control.SupervisedLoopVar, "")
		code, _, errs := runRouterServiceWithHost(h, "install", "--dir", dir, "--port", port)
		if code != exitFailed || !strings.Contains(errs, "nothing changed: port "+port+" is already in use") {
			t.Errorf("%s: %d %s", platform, code, errs)
		}
		for _, c := range *calls {
			if c[0] != "print" {
				t.Errorf("%s: asked the service manager to %v", platform, c)
			}
		}
		if _, err := os.Lstat(filepath.Join(dir, routerServiceRecordName)); !os.IsNotExist(err) {
			t.Errorf("%s: a record was written: %v", platform, err)
		}
	}
}

func TestAHalfClosedConnectionIsNotAListenerOnThePort(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	session, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	front, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	if loopbackPortRefuses(port) || loopbackPortFree(port) {
		t.Error("a port with a listener counts as free")
	}
	front.Close()
	ln.Close()
	if !loopbackPortRefuses(port) || !loopbackPortFree(port) {
		t.Error("a port with only a half-closed connection does not count as free")
	}
}

func TestAPortAProgramKeepsWithoutListeningIsNotFree(t *testing.T) {
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(fd)
	if err := syscall.Bind(fd, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatal(err)
	}
	name, err := syscall.Getsockname(fd)
	if err != nil {
		t.Fatal(err)
	}
	if loopbackPortFree(name.(*syscall.SockaddrInet4).Port) {
		t.Error("the port counts as free")
	}
}

func TestSystemdHoldsThePortFromInstallToRemove(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	h, dir, _, calls, _ := makeFakeRouterServiceHost(t, "linux")
	enabled, failing := map[string]bool{}, ""
	note := h.run
	h.run = func(ctx context.Context, args ...string) (int, error) {
		_, _ = note(ctx, args...)
		if failing != "" && strings.Join(args, " ") == failing {
			return 1, nil
		}
		switch args[0] {
		case "enable":
			enabled[args[2]] = true
		case "disable":
			delete(enabled, args[2])
		}
		return 0, nil
	}
	h.query = func(_ context.Context, args ...string) ([]byte, int, error) {
		unit := args[len(args)-1]
		if enabled[unit] {
			return []byte("Id=" + unit + "\nLoadState=loaded\nActiveState=active\nUnitFileState=enabled\nFragmentPath=" + filepath.Join(h.definitionDir(), unit) + "\nDropInPaths=\n"), 0, nil
		}
		return []byte("Id=" + unit + "\nLoadState=not-found\nActiveState=inactive\nUnitFileState=\nFragmentPath=\nDropInPaths=\n"), 0, nil
	}
	did := func(args ...string) string {
		t.Helper()
		*calls = nil
		if code, _, errs := runRouterServiceWithHost(h, append(args, "--dir", dir)...); code != exitOK {
			t.Fatalf("%v: %d %s", args, code, errs)
		}
		var all []string
		for _, c := range *calls {
			all = append(all, strings.Join(c, " "))
		}
		return strings.Join(all, "; ")
	}
	install := []string{"install", "--port", "43123"}
	first := did(install...)
	rec, _, err := readRouterServiceRecord(dir)
	if err != nil || !rec.HeldPort {
		t.Fatalf("%v %+v", err, rec)
	}
	socket, front, core := rec.socketLabel(), rec.FrontLabel, rec.CoreLabel
	fresh := "daemon-reload; enable --now " + core + "; stop " + socket + " " + front + "; enable --now " + socket + "; enable --now " + front
	if first != fresh {
		t.Errorf("install: %s", first)
	}
	unit, _ := os.ReadFile(rec.socketDefinition())
	service, _ := os.ReadFile(rec.FrontDefinition)
	if !strings.Contains(string(unit), "ListenStream=127.0.0.1:43123\n") || !strings.Contains(string(service), "Requires="+socket) || !strings.Contains(string(service), "--held-port") {
		t.Errorf("units:\n%s\n%s", unit, service)
	}
	if again := did(install...); strings.Contains(again, "stop") || strings.Contains(again, "restart") {
		t.Errorf("an unchanged install interrupted the front: %s", again)
	}
	if changed := did(append(install, "--upstream", "https://example.com")...); !strings.HasSuffix(changed, "restart "+front) || strings.Contains(changed, "stop") {
		t.Errorf("a changed front gave up the port: %s", changed)
	}

	earlier := rec
	earlier.HeldPort = false
	_, frontDef, err := routerServiceDefinitions(h, earlier)
	if err != nil || strings.Contains(string(frontDef), "socket") {
		t.Fatalf("%v %s", err, frontDef)
	}
	if err := os.WriteFile(rec.FrontDefinition, frontDef, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(rec.socketDefinition()); err != nil {
		t.Fatal(err)
	}
	delete(enabled, socket)
	if moved := did(install...); moved != fresh {
		t.Errorf("over a front that opened the port itself: %s", moved)
	}

	if removed := did("remove"); !strings.HasPrefix(removed, "disable --now "+socket+"; disable --now "+front+"; disable --now "+core) {
		t.Errorf("remove: %s", removed)
	}
	if _, err := os.Lstat(rec.socketDefinition()); !os.IsNotExist(err) {
		t.Errorf("the socket unit stayed: %v", err)
	}

	failing = "enable --now " + socket
	if code, _, errs := runRouterServiceWithHost(h, "install", "--dir", dir, "--port", "43123"); code != exitFailed || !strings.Contains(errs, "systemd could not open port 43123") {
		t.Errorf("a socket that does not start: %d %s", code, errs)
	}
	for _, path := range []string{rec.socketDefinition(), rec.FrontDefinition, rec.CoreDefinition, filepath.Join(dir, routerServiceRecordName)} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("left after a failed install: %s %v", path, err)
		}
	}
	if len(enabled) != 0 {
		t.Errorf("left enabled: %v", enabled)
	}
}

func TestAPersonMovesAFrontThatOpensThePortItself(t *testing.T) {
	r := newStudioSwitchingRig(t)
	if res := r.turn(t, true); res.Outcome != "done" {
		t.Fatalf("on: %+v", res)
	}
	path := filepath.Join(r.h.routerDir, routerServiceRecordName)
	rec, _, err := readRouterServiceRecord(r.h.routerDir)
	if err != nil {
		t.Fatal(err)
	}
	rec.HeldPort = false
	if err := writePrivateJSON(path, rec); err != nil {
		t.Fatal(err)
	}
	r.replaceFront(t, func(port string) { r.h.startFront(port) })
	if held, says := r.portHeldBy(t); held != "front" || strings.Contains(says, "But") {
		t.Errorf("before: %q %s", held, says)
	}
	calls := r.fake.count("boot")
	_ = r.reports(t)
	if out := newPointerChecker(false).check(t.Context(), r.h.routerDir); out.Direct != 0 || r.fake.count("boot") != calls {
		t.Fatalf("a report or the pointer check changed the service: %+v", out)
	}
}
