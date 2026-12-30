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
	return l.pidOf(rep.Front.Label)
}

func (l liveRouter) pidOf(label string) int {
	l.t.Helper()
	command, pattern := []string{"launchctl", "print", "gui/" + strconv.Itoa(os.Getuid()) + "/" + label}, `(?m)^\s*pid = (\d+)$`
	if runtime.GOOS == "linux" {
		command, pattern = []string{"systemctl", "--user", "show", "--property=MainPID", label}, `(?m)^MainPID=([1-9]\d*)$`
	}
	for range 400 {
		out, _ := exec.Command(command[0], command[1:]...).Output()
		if m := regexp.MustCompile(pattern).FindSubmatch(out); m != nil {
			n, _ := strconv.Atoi(string(m[1]))
			return n
		}
		time.Sleep(100 * time.Millisecond)
	}
	l.t.Fatalf("%s has no process", label)
	return 0
}

func (l liveRouter) runs(binary, what string, rep routerServiceReport) string {
	l.t.Helper()
	want, state := serviceBinaryDigest(l.t.Context(), binary)
	if state != "available" {
		l.t.Fatalf("%s: %s", binary, state)
	}
	var pids []string
	for _, label := range []string{rep.Core.Label, rep.Front.Label} {
		pid := l.pidOf(label)
		image := linuxProcessProgram(pid)
		path, _ := os.Readlink(image)
		got, state := serviceBinaryDigest(l.t.Context(), image)
		if state != "available" || got != want {
			l.t.Errorf("%s: %s, process %d, runs %s (%s), which is not the program of %s", what, label, pid, path, state, binary)
		}
		pids = append(pids, strconv.Itoa(pid))
	}
	l.t.Logf("%s: router and front are processes %s", what, strings.Join(pids, " and "))
	return strings.Join(pids, " ")
}

func (l liveRouter) replacedAtTheSamePath(binary, base string, rep routerServiceReport) {
	l.t.Helper()
	program := filepath.Join(base, "bin", "looptender")
	if err := os.Mkdir(filepath.Dir(program), 0o700); err != nil {
		l.t.Fatal(err)
	}
	content, err := os.ReadFile(binary)
	if err != nil {
		l.t.Fatal(err)
	}
	before := ""
	for _, version := range []string{"one", "two"} {
		if err := os.WriteFile(program+".new", append(content, version...), 0o700); err != nil {
			l.t.Fatal(err)
		}
		if err := os.Rename(program+".new", program); err != nil {
			l.t.Fatal(err)
		}
		l.must(program, "install")
		l.comesUp("version " + version + " at one path")
		now := l.runs(program, "version "+version+" at one path", rep)
		if now == before {
			l.t.Errorf("version %s: the same processes run", version)
		}
		before = now
	}
	l.must(program, "install")
	if now := l.runs(program, "the same version at one path", rep); now != before {
		l.t.Errorf("an install that changes nothing started them again: %s, then %s", before, now)
	}
}

func (l liveRouter) freeWithin(d time.Duration, free func(int) bool) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if free(liveRouterPort) {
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
	rep, _, _ := l.service(os.Getenv("LIVE_ROUTER_BINARY"), "status")
	l.t.Fatalf("%s: the front does not answer: %v\n      %s\n      %s", what, err, rep.Message, l.holders(rep))
}

func (l liveRouter) output(command ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, command[0], command[1:]...).CombinedOutput()
	if err != nil {
		return strings.TrimSpace(string(out)) + " (" + err.Error() + ")"
	}
	return strings.TrimSpace(string(out))
}

func (l liveRouter) holders(rep routerServiceReport) string {
	keep := func(out, pattern string) string {
		var lines []string
		for _, line := range strings.Split(out, "\n") {
			if regexp.MustCompile(pattern).MatchString(line) {
				lines = append(lines, strings.Join(strings.Fields(line), " "))
			}
		}
		return strings.Join(lines, "; ")
	}
	parts := []string{"port can be opened: " + strconv.FormatBool(loopbackPortOpens(liveRouterPort))}
	for _, label := range []string{rep.Front.Label, rep.Core.Label} {
		if runtime.GOOS == "linux" {
			parts = append(parts, label+": "+keep(l.output("systemctl", "--user", "show", "--property=ActiveState,SubState,MainPID", label), "="))
			continue
		}
		parts = append(parts, label+": "+keep(l.output("launchctl", "print", "gui/"+strconv.Itoa(os.Getuid())+"/"+label), `^\t(state|pid|active count|last exit code|exit timeout) = |Could not find|exit status`))
	}
	if runtime.GOOS == "linux" {
		parts = append(parts, "listening: "+keep(l.output("ss", "-Hltnp"), ":"+strconv.Itoa(liveRouterPort)))
	} else {
		parts = append(parts, "open: "+keep(l.output("lsof", "-nP", "-iTCP:"+strconv.Itoa(liveRouterPort)), "TCP"))
	}
	parts = append(parts, "processes: "+keep(l.output("ps", "-axww", "-o", "pid,ppid,stat,command"), "looptender router (run|front) "))
	return strings.Join(parts, "\n      ")
}

func (l liveRouter) withPlainArguments(rep routerServiceReport) {
	l.t.Helper()
	for _, unit := range []string{rep.Core.Definition, rep.Front.Definition} {
		b, err := os.ReadFile(unit)
		if err != nil {
			l.t.Fatal(err)
		}
		if err := os.WriteFile(unit, []byte(strings.ReplaceAll(string(b), `" ":`, `" "`)), 0o600); err != nil {
			l.t.Fatal(err)
		}
	}
	l.t.Logf("the earlier version with arguments it knows: %s %s",
		l.output("systemctl", "--user", "daemon-reload"), l.output("systemctl", "--user", "restart", rep.Core.Label, rep.Front.Label))
}

func (l liveRouter) reinstall(binary, what string, rep routerServiceReport) {
	l.t.Helper()
	l.t.Logf("%s, before:\n      %s", what, l.holders(rep))
	type result struct {
		errs string
		err  error
	}
	start, done := time.Now(), make(chan result, 1)
	go func() {
		_, errs, err := l.service(binary, "install")
		done <- result{errs, err}
	}()
	last := ""
	watch := func() {
		if now := l.holders(rep); now != last {
			last = now
			l.t.Logf("%s, after %.1fs:\n      %s", what, time.Since(start).Seconds(), now)
		}
	}
	var got result
	for running := true; running; {
		select {
		case got = <-done:
			running = false
		case <-time.After(500 * time.Millisecond):
			watch()
		}
	}
	l.t.Logf("%s: install ended after %.1fs", what, time.Since(start).Seconds())
	if got.err == nil {
		return
	}
	l.t.Errorf("%s: %v %s", what, got.err, got.errs)
	for range 20 {
		watch()
		time.Sleep(time.Second)
	}
	if runtime.GOOS == "darwin" {
		for _, label := range []string{rep.Front.Label, rep.Core.Label} {
			l.t.Logf("%s, unloading %s: %s", what, label, l.output("launchctl", "bootout", "gui/"+strconv.Itoa(os.Getuid())+"/"+label))
		}
	}
	for range 20 {
		watch()
		time.Sleep(time.Second)
	}
	l.must(binary, "install")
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
	if runtime.GOOS == "linux" {
		l.withPlainArguments(first)
	}
	opened := false
	for range 300 {
		if opened = portTaken(t.Context(), liveRouterPort); opened {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !opened {
		t.Fatalf("control: the earlier version's front never opened the port:\n      %s", l.holders(first))
	}
	if err := syscall.Kill(l.pid(first), syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	if !l.freeWithin(3*time.Second, loopbackPortOpens) {
		t.Error("control: the port of a front that opens it itself was never free after the front was killed")
	}

	l.must(binary, "install")
	l.comesUp("over an earlier version")
	rep := l.must(binary, "status")
	if rep.PortHeld != "service_manager" || rep.FrontPort != "own" {
		t.Errorf("status: %+v", rep)
	}

	running := ""
	if runtime.GOOS == "linux" {
		running = l.runs(binary, "over an earlier version", rep)
	}

	l.reinstall(binary, "the same install at once", rep)
	l.comesUp("after the same install at once")
	if runtime.GOOS == "linux" {
		if now := l.runs(binary, "after the same install at once", rep); now != running {
			t.Errorf("an install that changes nothing started them again: %s, then %s", running, now)
		}
	}

	for round := range 2 {
		if err := syscall.Kill(l.pid(rep), syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
		waited := make(chan error, 1)
		go func() { waited <- l.answers(75 * time.Second) }()
		if l.freeWithin(3*time.Second, loopbackPortOpens) {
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
	if l.freeWithin(65*time.Second, loopbackPortOpens) {
		t.Error("the port was free while the front kept failing")
	}
	if err := os.Chmod(l.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	l.comesUp("after the front kept failing")

	l.reinstall(binary, "the same install again", rep)
	l.comesUp("after the same install again")
	if rep = l.must(binary, "status"); rep.PortHeld != "service_manager" || rep.FrontPort != "own" {
		t.Errorf("status after the same install again: %+v", rep)
	}
	if runtime.GOOS == "linux" {
		l.replacedAtTheSamePath(binary, base, rep)
	}
	l.must(binary, "remove")
	if !l.freeWithin(15*time.Second, loopbackPortFree) {
		t.Error("the port stayed held after the service was removed")
	}
}
