//go:build darwin || linux

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/testhome"
)

const liveRouterPort = 28987

type liveRouter struct {
	t   *testing.T
	dir string
	acc string
}

func (l liveRouter) service(binary string, args ...string) (routerServiceReport, string, error) {
	l.t.Helper()
	ctx, cancel := context.WithTimeout(l.t.Context(), time.Minute)
	defer cancel()
	args = append([]string{"router", "service", args[0], "--json", "--dir", l.dir}, args[1:]...)
	if args[2] == "install" {
		args = append(args, "--accounts", l.acc, "--port", strconv.Itoa(liveRouterPort))
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	var errs strings.Builder
	cmd.Stderr = &errs
	out, err := cmd.Output()
	var rep routerServiceReport
	if err == nil {
		err = json.Unmarshal(out, &rep)
	}
	return rep, errs.String(), err
}

func (l liveRouter) must(binary string, args ...string) routerServiceReport {
	l.t.Helper()
	rep, errs, err := l.service(binary, args...)
	if err != nil {
		l.t.Fatalf("%v: %v %s", args, err, errs)
	}
	l.t.Logf("%v: %s", args, rep.Message)
	return rep
}

func (l liveRouter) pid(rep routerServiceReport) int {
	l.t.Helper()
	command, pattern := []string{"launchctl", "print", "gui/" + strconv.Itoa(os.Getuid()) + "/" + rep.Front.Label}, `(?m)^\s*pid = (\d+)$`
	if runtime.GOOS == "linux" {
		command, pattern = []string{"systemctl", "--user", "show", "--property=MainPID", rep.Front.Label}, `(?m)^MainPID=([1-9]\d*)$`
	}
	for range 400 {
		out, _ := exec.Command(command[0], command[1:]...).Output()
		if m := regexp.MustCompile(pattern).FindSubmatch(out); m != nil {
			n, _ := strconv.Atoi(string(m[1]))
			return n
		}
		time.Sleep(100 * time.Millisecond)
	}
	l.t.Fatal("the front's service has no process")
	return 0
}

func (l liveRouter) freeWithin(d time.Duration) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if loopbackPortFree(liveRouterPort) {
			return true
		}
	}
	return false
}

func (l liveRouter) answers(d time.Duration) error {
	client := trustingClient(l.t, filepath.Join(l.dir, routerFrontCertName))
	client.Timeout = d
	resp, err := client.Get(fmt.Sprintf("https://127.0.0.1:%d/looptender/front", liveRouterPort))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}

func (l liveRouter) comesUp(what string) {
	l.t.Helper()
	var err error
	for range 90 {
		if _, serr := os.Stat(filepath.Join(l.dir, routerFrontCertName)); serr != nil {
			err = serr
		} else if err = l.answers(5 * time.Second); err == nil {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	l.t.Fatalf("%s: the front does not answer: %v", what, err)
}

func TestLiveServiceManagerHoldsThePort(t *testing.T) {
	binary, earlier := os.Getenv("LIVE_ROUTER_BINARY"), os.Getenv("LIVE_ROUTER_EARLIER_BINARY")
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" || binary == "" || earlier == "" {
		t.Skip("runs only on a hosted runner, with the binaries named")
	}
	testhome.UseDevice(t)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	base, err := os.MkdirTemp(home, "live-router-")
	if err != nil {
		t.Fatal(err)
	}
	l := liveRouter{t: t, dir: filepath.Join(base, "router"), acc: filepath.Join(base, "accounts")}
	for _, d := range []string{l.dir, l.acc} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_ = os.Chmod(l.dir, 0o700)
		_, _, _ = l.service(binary, "remove")
		_ = os.RemoveAll(base)
	})

	other, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", liveRouterPort))
	if err != nil {
		t.Fatal(err)
	}
	if _, errs, err := l.service(binary, "install"); err == nil || !strings.Contains(errs, "is already in use") {
		t.Errorf("install over another program: %v %s", err, errs)
	}
	other.Close()

	l.must(earlier, "install")
	first := l.must(binary, "status")
	for range 100 {
		if portTaken(t.Context(), liveRouterPort) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := syscall.Kill(l.pid(first), syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	if !l.freeWithin(3 * time.Second) {
		t.Error("control: the port of a front that opens it itself was never free after the front was killed")
	}

	l.must(binary, "install")
	l.comesUp("over an earlier version")
	rep := l.must(binary, "status")
	if rep.PortHeld != "service_manager" || rep.FrontPort != "own" {
		t.Errorf("status: %+v", rep)
	}

	for round := range 2 {
		if err := syscall.Kill(l.pid(rep), syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
		waited := make(chan error, 1)
		go func() { waited <- l.answers(75 * time.Second) }()
		if l.freeWithin(3 * time.Second) {
			t.Errorf("round %d: the port was free after the front was killed", round)
		}
		if err := <-waited; err != nil {
			t.Errorf("round %d: a connection made while the front was down: %v", round, err)
		}
	}

	if err := os.Chmod(l.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(l.pid(rep), syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	waiting, err := net.Dial("tcp4", fmt.Sprintf("127.0.0.1:%d", liveRouterPort))
	if err != nil {
		t.Errorf("a connection to a front that fails: %v", err)
	} else {
		defer waiting.Close()
	}
	if l.freeWithin(65 * time.Second) {
		t.Error("the port was free while the front kept failing")
	}
	if err := os.Chmod(l.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	l.comesUp("after the front kept failing")

	l.must(binary, "install")
	l.comesUp("after the same install again")
	l.must(binary, "remove")
	if !l.freeWithin(15 * time.Second) {
		t.Error("the port stayed held after the service was removed")
	}
}
