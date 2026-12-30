//go:build darwin || linux

package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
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
	if held, says := r.portHeldBy(t); held != "unknown" || !strings.Contains(says, "not answering on port") || !strings.Contains(says, "Whether launchd holds port "+port+" is unknown") {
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
		h.query = func(context.Context, ...string) ([]byte, int, error) { return nil, 1, nil }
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
	if _, err := frontCertificate(dir, time.Now()); err != nil {
		t.Fatal(err)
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

	if err := os.WriteFile(rec.socketDefinition(), unit, 0o600); err != nil {
		t.Fatal(err)
	}
	enabled[socket] = true
	if _, out, _ := runRouterServiceWithHost(h, "status", "--dir", dir); !strings.Contains(out, "not installed. But systemd still has the socket unit "+socket) || !strings.Contains(out, "looptender router service remove --dir ") {
		t.Errorf("status with a socket unit an earlier version left: %s", out)
	}
	h.portFree = func(int) bool { return false }
	if code, _, errs := runRouterServiceWithHost(h, "install", "--dir", dir, "--port", "43123"); code != exitFailed || !strings.Contains(errs, "nothing changed: systemd still has the socket unit") {
		t.Errorf("install over it: %d %s", code, errs)
	}
	h.portFree = nil
	did("remove")
	if _, err := os.Lstat(rec.socketDefinition()); !os.IsNotExist(err) || enabled[socket] {
		t.Errorf("remove without a record left the socket unit: %v", err)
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

func TestStatusSaysWhoHoldsThePortOnlyWhenItCanTell(t *testing.T) {
	stalling, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer stalling.Close()
	taken := stalling.Addr().(*net.TCPAddr).Port
	closed, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	free := closed.Addr().(*net.TCPAddr).Port
	closed.Close()
	for _, c := range []struct {
		name, platform, socket string
		port                   int
		held, own, handedOver  bool
		want                   string
	}{
		{"systemd listens and the front is down", "linux", "active", taken, true, false, false, "service_manager"},
		{"systemd listens and the front answers", "linux", "active", taken, true, true, true, "service_manager"},
		{"another program listens instead of systemd", "linux", "inactive", taken, true, false, false, "other_program"},
		{"another program listens after the socket unit failed", "linux", "failed", taken, true, false, false, "other_program"},
		{"systemd cannot be asked", "linux", "", taken, true, false, false, "unknown"},
		{"systemd does not listen", "linux", "inactive", free, true, false, false, "nobody"},
		{"a program accepts and stalls on a Mac", "darwin", "", taken, true, false, false, "unknown"},
		{"the front got the port from launchd", "darwin", "", taken, true, true, true, "service_manager"},
		{"the front was started by hand and opened the port", "darwin", "", taken, true, true, false, "front"},
		{"nothing listens on a Mac", "darwin", "", free, true, false, false, "nobody"},
		{"a front of an earlier version", "darwin", "", taken, false, true, false, "front"},
		{"an earlier version and no front", "darwin", "", taken, false, false, false, ""},
	} {
		h, dir, _, _, _ := makeFakeRouterServiceHost(t, c.platform)
		rec, err := newRouterServiceRecord(h, dir, "", c.port, "", true)
		if err != nil {
			t.Fatal(err)
		}
		rec.HeldPort = c.held
		h.query = func(_ context.Context, args ...string) ([]byte, int, error) {
			if c.socket == "" {
				return nil, 1, nil
			}
			return []byte("Id=" + args[len(args)-1] + "\nLoadState=loaded\nActiveState=" + c.socket + "\nUnitFileState=enabled\nFragmentPath=" + rec.socketDefinition() + "\nDropInPaths=\n"), 0, nil
		}
		if got := routerPortHolder(t.Context(), h, rec, c.own, c.handedOver); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestInstallEndsByWhoHoldsThePort(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	before := routerPortHeldWait
	routerPortHeldWait = 50 * time.Millisecond
	t.Cleanup(func() { routerPortHeldWait = before })
	for _, c := range []struct {
		name, platform, socket string
		taken                  bool
		code                   int
		says                   string
	}{
		{"nobody on a Mac", "darwin", "", false, exitFailed, "launchd does not hold port %s for the front, which does not open it itself: nobody has it open; both services are stopped"},
		{"nobody on Linux", "linux", "inactive", false, exitFailed, "systemd does not hold port %s for the front, which does not open it itself: nobody has it open; both services are stopped"},
		{"another program on Linux", "linux", "failed", true, exitFailed, "another program has it open; stop that program; both services are stopped"},
		{"systemd cannot be asked", "linux", "", true, exitOK, "Whether systemd holds port %s is unknown; check with"},
		{"systemd listens", "linux", "active", true, exitOK, "Installed and started router core and front services."},
		{"something listens on a Mac", "darwin", "", true, exitOK, "Installed and started router core and front services."},
	} {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
		if !c.taken {
			ln.Close()
		}
		h, dir, _, calls, _ := makeFakeRouterServiceHost(t, c.platform)
		h.portFree = func(int) bool { return true }
		h.query = func(_ context.Context, args ...string) ([]byte, int, error) {
			unit := args[len(args)-1]
			if c.socket == "" {
				return nil, 1, nil
			}
			return []byte("Id=" + unit + "\nLoadState=loaded\nActiveState=" + c.socket + "\nUnitFileState=enabled\nFragmentPath=" + filepath.Join(h.definitionDir(), unit) + "\nDropInPaths=\n"), 0, nil
		}
		code, out, errs := runRouterServiceWithHost(h, "install", "--dir", dir, "--port", port)
		ln.Close()
		if want := strings.ReplaceAll(c.says, "%s", port); code != c.code || !strings.Contains(out+errs, want) {
			t.Errorf("%s: %d %s%s, want %d %s", c.name, code, out, errs, c.code, want)
		}
		_, err = os.Lstat(filepath.Join(dir, routerServiceRecordName))
		if left := err == nil; left != (c.code == exitOK) {
			t.Errorf("%s: a record is left: %v", c.name, left)
		}
		if last := (*calls)[len(*calls)-1]; c.code != exitOK && last[0] != "bootout" && last[0] != "disable" {
			t.Errorf("%s: the services were left loaded: %v", c.name, *calls)
		}
	}
}

func TestAnInstallThatStopsTheServicesSaysSo(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	pause := routerBootstrapPause
	routerBootstrapPause = time.Millisecond
	t.Cleanup(func() { routerBootstrapPause = pause })
	for _, c := range [][3]string{{"darwin", "bootstrap", "router.core."}, {"darwin", "bootstrap", "router.front."}, {"linux", "enable", "router-front-"}} {
		h, dir, _, _, _ := makeFakeRouterServiceHost(t, c[0])
		before := h.run
		h.run = func(ctx context.Context, args ...string) (int, error) {
			if last := args[len(args)-1]; args[0] == c[1] && strings.Contains(last, c[2]) && !strings.HasSuffix(last, ".socket") {
				return 5, nil
			}
			return before(ctx, args...)
		}
		code, _, errs := runRouterServiceWithHost(h, "install", "--dir", dir, "--port", "43123")
		if code != exitFailed || !strings.Contains(errs, "(exit 5, err <nil>); both services are stopped; run the same command again in a minute") {
			t.Errorf("%v: %d %s", c, code, errs)
		}
	}
}

func TestTheReviewNamesWhatIsRegisteredAndWhoHoldsThePort(t *testing.T) {
	for platform, says := range map[string][]string{
		"darwin": {"two launchd jobs. They run /example/looptender", "launchd opens https://127.0.0.1:28501 for the front and holds the port"},
		"linux":  {"two systemd user services, and a systemd socket unit for the port. They run /example/looptender", "systemd opens https://127.0.0.1:28501 for the front and holds the port"},
	} {
		h := routerServiceHost{platform: platform}
		for need, first := range map[string]string{routerFixInstall: "First installs the router service: ", routerFixRepair: "First repairs the router service: "} {
			got := h.reviewWords(need, "/example/looptender", "https://127.0.0.1:28501")
			for _, want := range append([]string{first}, says...) {
				if !strings.Contains(got, want) {
					t.Errorf("%s %s: %q is not in %s", platform, need, want, got)
				}
			}
		}
	}
}

func TestTheFrontRefusesAPortOutOfRange(t *testing.T) {
	for _, args := range [][]string{{"--port", "65537"}, {"--port", "-1"}, {"--held-port"}} {
		code, _, errs := runRouterCLI(t, append([]string{"front", "--dir", t.TempDir()}, args...)...)
		if code != exitUsage || !strings.Contains(errs, "--port must be a port number") {
			t.Errorf("%v: %d %s", args, code, errs)
		}
	}
}

func TestACertificateCopyThatCannotBeComparedIsRefused(t *testing.T) {
	r := newStudioSwitchingRig(t)
	if res := r.turn(t, true); res.Outcome != "done" {
		t.Fatalf("on: %+v", res)
	}
	target := frontTarget{url: "https://127.0.0.1:" + strconv.Itoa(routerDefaultPort(r.fake.host.uid)), trust: filepath.Join(r.h.routerDir, routerFrontCertName)}
	key := filepath.Join(r.h.routerDir, routerFrontKeyName)
	pair, err := os.ReadFile(key)
	if err != nil {
		t.Fatal(err)
	}
	expect := func(what string, want frontVerdict) {
		t.Helper()
		if got := checkFront(t.Context(), r.h.routerDir, target, ownFrontLimit); got != want {
			t.Errorf("%s: %s, want %s", what, frontPortWords[got], frontPortWords[want])
		}
	}
	expect("the same certificate", frontAnswers)
	if err := os.Chmod(key, 0o644); err != nil {
		t.Fatal(err)
	}
	expect("a key file others can read", frontUnproven)
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	expect("no key file", frontUnproven)
	_, says := r.portHeldBy(t)
	if !strings.Contains(says, "is missing, cannot be read, or can be read by others. Install the router service again, in Terminal, which makes the file again: looptender router service install") {
		t.Errorf("status: %s", says)
	}
	if code, _, errs := runRouterCLI(t, "on", "--dir", r.h.routerDir); code != exitFailed {
		t.Errorf("router on: %d %s", code, errs)
	}
	if out := newPointerChecker(false).check(t.Context(), r.h.routerDir); out.Direct != 1 {
		t.Errorf("the pointer check left sessions pointed: %+v", out)
	}
	if err := os.WriteFile(key, pair, 0o600); err != nil {
		t.Fatal(err)
	}
	expect("the key file back", frontAnswers)
}

func TestInstallingAgainMakesAMissingKeyFileAgain(t *testing.T) {
	r := newStudioSwitchingRig(t)
	if res := r.turn(t, true); res.Outcome != "done" {
		t.Fatalf("on: %+v", res)
	}
	if err := os.Remove(filepath.Join(r.h.routerDir, routerFrontKeyName)); err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(routerDefaultPort(r.fake.host.uid))
	if code, _, errs := runRouterServiceWithHost(r.fake.host, "install", "--dir", r.h.routerDir, "--accounts", r.h.accountsDir, "--port", port); code != exitOK {
		t.Fatalf("install: %d %s", code, errs)
	}
	if held, says := r.portHeldBy(t); held != "service_manager" || strings.Contains(says, "But") {
		t.Errorf("status: %q %s", held, says)
	}
}

func TestOnAMacAProgramOnEveryAddressHoldsThePort(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("only macOS lets another program open the port beside it")
	}
	for _, address := range []string{"0.0.0.0:0", "[::]:0"} {
		t.Run(address, func(t *testing.T) {
			ln, err := net.Listen("tcp", address)
			if err != nil {
				t.Skip(err)
			}
			defer ln.Close()
			port := ln.Addr().(*net.TCPAddr).Port
			if !loopbackPortOpens(port) {
				t.Error("the port cannot be opened beside it, so this shows nothing")
			}
			if loopbackPortFree(port) {
				t.Error("the port counts as free")
			}
		})
	}
}

func TestInstallingAgainOnLinuxStartsAFrontWithoutItsKeyFileAgain(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	h, dir, _, calls, _ := makeFakeRouterServiceHost(t, "linux")
	install := func() (restarted bool) {
		t.Helper()
		*calls = nil
		if code, _, errs := runRouterServiceWithHost(h, "install", "--dir", dir, "--port", "43123"); code != exitOK {
			t.Fatalf("install: %d %s", code, errs)
		}
		for _, c := range *calls {
			restarted = restarted || c[0] == "restart" && strings.Contains(c[1], "router-front-")
		}
		if restarted {
			if _, err := frontCertificate(dir, time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		return restarted
	}
	install()
	if _, err := frontCertificate(dir, time.Now()); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(dir, routerFrontKeyName)
	if install() {
		t.Error("a front that has its key file was restarted")
	}
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	if !install() || !frontKeyKept(dir) {
		t.Error("without the key file the front was left running")
	}
	if err := os.Chmod(key, 0o644); err != nil {
		t.Fatal(err)
	}
	if !install() || !frontKeyKept(dir) {
		t.Error("with a key file others can read the front was left running")
	}
	if install() {
		t.Error("the front was restarted once more")
	}
}
