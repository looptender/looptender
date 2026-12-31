//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
)

func TestRouterServiceComesBackAfterARestart(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	prevPause, prevHost := routerBootstrapPause, routerStatusHost
	routerBootstrapPause = time.Millisecond
	t.Cleanup(func() { routerBootstrapPause, routerStatusHost = prevPause, prevHost })

	h, _, _, _, _ := makeFakeRouterServiceHost(t, "darwin")
	l := &standInLaunchd{loaded: map[string]bool{}}
	h.run = func(_ context.Context, args ...string) (int, error) { return l.run(args...), nil }
	routerStatusHost = func() routerServiceHost { return h }
	dir, err := canonicalFuturePath(shortRouterTestDir(t, "rr-"))
	if err != nil {
		t.Fatal(err)
	}
	core, front := routerServiceIdentities("launchd", dir)
	in := func(domain string) map[string]bool {
		return map[string]bool{domain + "/501/" + core: true, domain + "/501/" + front: true}
	}
	both := func(domain string) bool { return l.loaded[domain+"/501/"+core] && l.loaded[domain+"/501/"+front] }
	install := func() (int, string) {
		code, out, errs := runRouterServiceWithHost(h, "install", "--dir", dir, "--port", "43123")
		return code, out + errs
	}
	status := func() string {
		_, out, _ := runRouterServiceWithHost(h, "status", "--dir", dir)
		return out
	}

	if code, out := install(); code != exitOK || !both("gui") {
		t.Fatalf("install: %d %s", code, out)
	}
	l.restart(t, h.definitionDir())
	if !both("gui") || !strings.Contains(status(), "installed and loaded") {
		t.Fatalf("after a restart: %v %s", l.loaded, status())
	}

	settings := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(settings, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	makeFrontCertificate(t, dir)
	if code, _, errs := runRouterCLI(t, "on", "--allow-unstarted", "--dir", dir, "--front-url", "https://127.0.0.1:43123", "--settings", settings); code != exitOK {
		t.Fatalf("on: %d %s", code, errs)
	}
	t.Cleanup(func() { _, _, _ = runRouterCLI(t, "off", "--dir", dir) })

	coreFile, frontFile := filepath.Join(h.definitionDir(), core+".plist"), filepath.Join(h.definitionDir(), front+".plist")
	asEarlierInstall(t, coreFile)
	asEarlierInstall(t, frontFile)
	l.loaded = in("user")
	if out := status(); !strings.Contains(out, "not expected to load again after a restart") || !strings.Contains(out, "looptender router service install --dir "+dir) {
		t.Fatalf("earlier install, loaded: %s", out)
	}

	l.restart(t, h.definitionDir())
	command := "looptender router service install --dir " + dir
	_, routerOut, _ := runRouterCLI(t, "status", "--dir", dir)
	var r doctorReport
	doctorRouter(context.Background(), &r, dir, false)
	if len(r.Checks) != 1 {
		t.Fatalf("doctor: %+v", r.Checks)
	}
	for name, out := range map[string]string{"router service status": status(), "router status": routerOut, "doctor": r.Checks[0].Message + " " + r.Checks[0].Fix} {
		if !strings.Contains(out, "installed but not loaded, for example after a restart") || !strings.Contains(out, command) || !strings.Contains(out, "--port 43123") {
			t.Fatalf("%s after a restart of an earlier install: %s", name, out)
		}
	}

	recorded, _, err := readRouterServiceRecord(dir)
	if err != nil {
		t.Fatal(err)
	}
	printed := strings.Fields(routerServiceInstallCommand(recorded))
	if code, _, errs := runRouterServiceWithHost(h, printed[3:]...); code != exitOK || !both("gui") || l.twoCopies {
		t.Fatalf("the printed command after a restart of an earlier install: %d %s %v", code, errs, l.loaded)
	}
	asEarlierInstall(t, coreFile)
	asEarlierInstall(t, frontFile)

	l.loaded, l.stuck = in("user"), true
	before, _ := os.ReadFile(coreFile)
	n := l.bootstraps
	if code, out := install(); code != exitFailed || l.bootstraps != n || !strings.Contains(out, "must not start beside it") {
		t.Fatalf("install beside a copy that stays loaded: %d %s", code, out)
	}
	if after, _ := os.ReadFile(coreFile); !bytes.Equal(before, after) {
		t.Fatal("a refused install changed the property list")
	}
	l.stuck, l.noLogin = false, true
	if code, out := install(); code != exitFailed || !both("user") || !strings.Contains(out, "not logged in at the Mac's own screen") {
		t.Fatalf("install without a login session: %d %s", code, out)
	}
	l.noLogin = false

	rec, _, err := readRouterServiceRecord(dir)
	if err != nil {
		t.Fatal(err)
	}
	prevWait := routerFixWait
	routerFixWait = time.Millisecond
	msg := routerServiceApplyFix(context.Background(), h, routerServiceFix{need: routerFixRepair, record: rec})
	routerFixWait = prevWait
	if !strings.Contains(msg, "the previous service was registered again") || !both("user") || both("gui") {
		t.Fatalf("a repair that does not answer: %q %v", msg, l.loaded)
	}

	if code, out := install(); code != exitOK || !both("gui") || both("user") || l.twoCopies {
		t.Fatalf("install over an earlier one: %d %s %v two=%v", code, out, l.loaded, l.twoCopies)
	}
	for k := range in("user") {
		l.loaded[k] = true
	}
	if code, out, errs := runRouterServiceWithHost(h, "remove", "--dir", dir); code != exitOK || len(l.loaded) != 0 {
		t.Fatalf("remove: %d %s %s %v", code, out, errs, l.loaded)
	}
}
