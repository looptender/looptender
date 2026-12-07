//go:build unix

package testexec

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const probeSource = `package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func main() {
	if f, err := os.OpenFile(os.Getenv("PROBE_LOG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		f.WriteString(filepath.Base(os.Args[0]) + " " + strings.Join(os.Args[1:], ",") + "\n")
		f.Close()
	}
	if kills := os.Getenv("PROBE_KILLS"); kills != "" {
		b, _ := os.ReadFile(kills)
		left := strings.TrimSpace(string(b))
		if n, _ := strconv.Atoi(left); n > 0 || left == "always" {
			if left != "always" {
				os.WriteFile(kills, []byte(strconv.Itoa(n-1)), 0o600)
			}
			if err := syscall.Kill(os.Getpid(), syscall.SIGKILL); err != nil {
				panic(err)
			}
			// Delivery may follow the syscall return. Never race it with exit(3).
			for {
				time.Sleep(time.Hour)
			}
		}
	}
	os.Exit(3)
}
`

type probe struct {
	dir        *Dir
	log, kills string
	env        []string
}

func newProbe(t *testing.T) *probe {
	t.Helper()
	root := t.TempDir()
	src := filepath.Join(root, "probe.go")
	if err := os.WriteFile(src, []byte(probeSource), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := NewDir(filepath.Join(root, "bin"))
	if err != nil {
		t.Fatal(err)
	}
	p := &probe{dir: d, log: filepath.Join(root, "log"), kills: filepath.Join(root, "kills")}
	p.env = []string{"PROBE_LOG=" + p.log, "PROBE_KILLS=" + p.kills}
	if _, err := d.Build("probe", src, p.env, "built"); err != nil {
		t.Fatal(err)
	}
	return p
}

func (p *probe) runs(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(p.log)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func TestDirRunsEachExecutableOnceAsItIsAdded(t *testing.T) {
	p := newProbe(t)
	alias, err := p.dir.Alias("probe", "other-name", p.env, "aliased")
	if err != nil {
		t.Fatal(err)
	}
	if alias != filepath.Join(p.dir.Path, "other-name") {
		t.Fatalf("alias path %s", alias)
	}
	if got := strings.Join(p.runs(t), "; "); got != "probe built; other-name aliased" {
		t.Fatalf("first runs: %s", got)
	}
	if err := p.dir.Host("sh"); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(filepath.Join(p.dir.Path, "sh")); err != nil || !filepath.IsAbs(target) {
		t.Fatalf("host link: %q %v", target, err)
	}
	if err := p.dir.Host("no-such-command-for-testexec"); err == nil {
		t.Fatal("a missing host command was linked")
	}
}

func TestRunOnceRetriesALaunchEndedByASignal(t *testing.T) {
	p := newProbe(t)
	if err := os.WriteFile(p.kills, []byte("3"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RunOnce(p.dir.File("probe"), p.env, "retried"); err != nil {
		t.Fatalf("three refused launches then one that ran: %v", err)
	}
	if got := len(p.runs(t)); got != 5 {
		t.Fatalf("%d launches, want 5: %v", got, p.runs(t))
	}
}

func killedError(t *testing.T) error {
	t.Helper()
	err := exec.Command("/bin/sh", "-c", "kill -KILL $$").Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.Exited() {
		t.Fatalf("a shell that killed itself: %v", err)
	}
	return err
}

func fakeLaunches(t *testing.T, errs ...error) *int {
	t.Helper()
	n := 0
	old := launch
	launch = func(string, []string, []string) error {
		n++
		if n <= len(errs) {
			return errs[n-1]
		}
		return errs[len(errs)-1]
	}
	t.Cleanup(func() { launch = old })
	return &n
}

func TestRunOnceReportsARefusalAsAnEnvironmentFailure(t *testing.T) {
	launches := fakeLaunches(t, killedError(t))
	path := filepath.Join(t.TempDir(), "probe")
	err := RunOnce(path, nil)
	var refused *RefusedError
	if !errors.As(err, &refused) || refused.Path != path || refused.Launches != maxLaunches {
		t.Fatalf("%T %v", err, err)
	}
	if !strings.HasPrefix(err.Error(), EnvironmentFailure+": the host ended "+path+" by a signal on each of 20 launches") {
		t.Fatalf("message: %s", err)
	}
	if *launches != maxLaunches {
		t.Fatalf("%d launches, want %d", *launches, maxLaunches)
	}
	d, err := NewDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d.File("probe"), nil, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Alias("probe", "refused", nil); !errors.As(err, &refused) || refused.Path != d.File("refused") {
		t.Fatalf("alias of a refused program: %v", err)
	}
}

func TestRunOnceRetryRule(t *testing.T) {
	killed := killedError(t)
	exited := exec.Command("/bin/sh", "-c", "exit 3").Run()
	if exited == nil {
		t.Fatal("a shell that exits 3 succeeded")
	}
	notStarted := errors.New("fictional: no such file")
	for name, c := range map[string]struct {
		errs     []error
		launches int
		ok       bool
	}{
		"killed three times, then ran": {[]error{killed, killed, killed, nil}, 4, true},
		"killed, then exited 3":        {[]error{killed, exited}, 2, true},
		"could not be started":         {[]error{notStarted}, 1, false},
		"killed, then could not start": {[]error{killed, notStarted}, 2, false},
	} {
		launches := fakeLaunches(t, c.errs...)
		err := RunOnce("example", nil)
		var refused *RefusedError
		if (err == nil) != c.ok || *launches != c.launches || errors.As(err, &refused) {
			t.Errorf("%s: %v after %d launches", name, err, *launches)
		}
	}
}

func TestRunOnceWaitsOutATextFileBusy(t *testing.T) {
	busy := &os.PathError{Op: "fork/exec", Path: "example", Err: syscall.ETXTBSY}
	launches := fakeLaunches(t, busy, busy, busy, nil)
	if err := RunOnce("example", nil); err != nil || *launches != 4 {
		t.Fatalf("%v after %d launches", err, *launches)
	}
	killed := killedError(t)
	errs := []error{}
	for range maxLaunches {
		errs = append(errs, busy)
	}
	for range maxLaunches - 1 {
		errs = append(errs, killed)
	}
	launches = fakeLaunches(t, append(errs, nil)...)
	if err := RunOnce("example", nil); err != nil || *launches != 2*maxLaunches {
		t.Fatalf("busy then killed: %v after %d launches", err, *launches)
	}
	old := busyFor
	busyFor = 50 * time.Millisecond
	t.Cleanup(func() { busyFor = old })
	fakeLaunches(t, busy)
	err := RunOnce("example", nil)
	var refused *RefusedError
	if !errors.Is(err, syscall.ETXTBSY) || errors.As(err, &refused) || !strings.Contains(err.Error(), "could not be started") {
		t.Fatalf("busy past the bound: %v", err)
	}
}

func TestRunOnceStartsAProgramOnceItsWriterCloses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "probe")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o700)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("#!/bin/sh\nexit 0\n"); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command(path).Run(); !errors.Is(err, syscall.ETXTBSY) {
		f.Close()
		t.Skipf("this host starts a program open for writing (%v)", err)
	}
	time.AfterFunc(100*time.Millisecond, func() { f.Close() })
	if err := RunOnce(path, nil); err != nil {
		t.Fatal(err)
	}
}

func TestRunOnceDoesNotCallAMissingProgramARefusal(t *testing.T) {
	err := RunOnce(filepath.Join(t.TempDir(), "absent"), nil)
	var refused *RefusedError
	if err == nil || errors.As(err, &refused) || strings.Contains(err.Error(), EnvironmentFailure) {
		t.Fatalf("%v", err)
	}
}

func TestBuildHasATimeLimit(t *testing.T) {
	old := buildTimeout
	buildTimeout = time.Nanosecond
	defer func() { buildTimeout = old }()
	d, err := NewDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Build("example", "../../cmd/looptender", nil); err == nil || !strings.Contains(err.Error(), "no result after 1ns") {
		t.Fatalf("%v", err)
	}
}
