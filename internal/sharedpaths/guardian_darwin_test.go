package sharedpaths

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func init() {
	if len(os.Args) == 2 && os.Args[1] == "__shared-paths-guardian" {
		os.Exit(RunGuardian())
	}
	if len(os.Args) == 3 && os.Args[1] == "--guardian-test" {
		mode := os.Args[2]
		factory := func(d guardianDescriptor) (*exec.Cmd, error) {
			if e := os.WriteFile(filepath.Join(d.Scratch, "worker-started"), nil, 0600); e != nil {
				return nil, e
			}
			if mode == "start-failure" {
				return exec.Command(filepath.Join(d.Scratch, "missing-worker")), nil
			}
			self, e := os.Executable()
			if e != nil {
				return nil, e
			}
			var a, b unix.Stat_t
			_ = unix.Fstat(3, &a)
			_ = unix.Fstat(4, &b)
			c := exec.Command(self, "--guardian-worker", mode, fmt.Sprint(a.Dev), fmt.Sprint(a.Ino), fmt.Sprint(b.Dev), fmt.Sprint(b.Ino))
			c.Env = []string{"GORACE=atexit_sleep_ms=0"}
			return c, nil
		}
		os.Exit(runGuardian(factory))
	}
	if len(os.Args) == 7 && os.Args[1] == "--guardian-worker" {
		mode := os.Args[2]
		if mode == "signal" {
			_ = unix.Kill(os.Getpid(), unix.SIGTERM)
			select {}
		}
		if mode == "hang" {
			time.Sleep(10 * time.Second)
			os.Exit(99)
		}
		if mode == "nonzero" {
			os.Exit(23)
		}
		if mode == "fds" {
			for fd := 3; fd <= 4; fd++ {
				var st unix.Stat_t
				if unix.Fstat(fd, &st) == nil {
					for i := 3; i < 7; i += 2 {
						dev, _ := strconv.ParseUint(os.Args[i], 10, 64)
						ino, _ := strconv.ParseUint(os.Args[i+1], 10, 64)
						if uint64(st.Dev) == dev && st.Ino == ino {
							os.Exit(88)
						}
					}
				}
			}
		}
		_, _ = os.Stdout.WriteString("fictional worker\n")
		os.Exit(0)
	}
}

type guardianFixtureProcess struct {
	scratch         string
	cmd             *exec.Cmd
	control, status *os.File
	binding         guardianBinding
	done            chan struct{}
	stdout, stderr  bytes.Buffer
}

func launchGuardianFixture(t *testing.T, mode string, budget uint64) *guardianFixtureProcess {
	return launchGuardianRaw(t, mode, budget, nil)
}
func launchGuardianRaw(t *testing.T, mode string, budget uint64, mutate func([]byte) []byte) *guardianFixtureProcess {
	t.Helper()
	self, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	cr, cw, e := os.Pipe()
	if e != nil {
		t.Fatal(e)
	}
	sr, sw, e := os.Pipe()
	if e != nil {
		t.Fatal(e)
	}
	args := []string{"--guardian-test", mode}
	if mode == "production" {
		args = []string{"__shared-paths-guardian"}
	}
	p := &guardianFixtureProcess{cmd: exec.Command(self, args...), control: cw, status: sr}
	p.cmd.Env = []string{"GORACE=atexit_sleep_ms=0"}
	p.cmd.ExtraFiles = []*os.File{cr, sw}
	p.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	p.cmd.Stdout = &p.stdout
	p.cmd.Stderr = &p.stderr
	if e = p.cmd.Start(); e != nil {
		t.Fatal(e)
	}
	_ = cr.Close()
	_ = sw.Close()
	t.Cleanup(func() {
		if p.done == nil {
			if err := p.killGroup(); err != nil && err != unix.ESRCH {
				t.Error("guardian cleanup", err)
			}
		}
		_ = cw.Close()
		_ = sr.Close()
		<-p.wait()
	})
	d := guardianFixture()
	d.Scratch = t.TempDir()
	p.scratch = d.Scratch
	d.BudgetMS = budget
	raw, e := marshalGuardianDescriptor(d)
	if e != nil {
		t.Fatal(e)
	}
	p.binding, e = guardianDescriptorBinding(raw)
	if e != nil {
		t.Fatal(e)
	}
	if mutate != nil {
		raw = mutate(raw)
	}
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(raw)))
	packet := append(header[:], raw...)
	if len(raw) > guardianDescriptorLimit {
		packet = header[:]
	}
	if _, e = cw.Write(packet); e != nil {
		t.Fatal(e)
	}
	return p
}
func (p *guardianFixtureProcess) record(t *testing.T) guardianStatus {
	t.Helper()
	_ = p.status.SetReadDeadline(time.Now().Add(3 * time.Second))
	var raw [guardianStatusSize]byte
	if _, e := io.ReadFull(p.status, raw[:]); e != nil {
		t.Fatal("status read", e)
	}
	s, e := decodeGuardianStatus(raw[:], p.binding)
	if e != nil {
		t.Fatal(e)
	}
	return s
}
func (p *guardianFixtureProcess) killGroup() error {
	pid := p.cmd.Process.Pid
	if p.done != nil || pid <= 1 {
		return unix.EINVAL
	}
	group, err := unix.Getpgid(pid)
	if err != nil {
		return err
	}
	if group != pid {
		return unix.EINVAL
	}
	return unix.Kill(-pid, unix.SIGKILL)
}

func (p *guardianFixtureProcess) wait() <-chan struct{} {
	if p.done == nil {
		p.done = make(chan struct{})
		go func() {
			_ = p.cmd.Wait()
			close(p.done)
		}()
	}
	return p.done
}

func (p *guardianFixtureProcess) reap(t *testing.T, signal bool) {
	t.Helper()
	if signal {
		if e := p.killGroup(); e != nil {
			t.Fatal("owned live group kill", e)
		}
	}
	if !p.settle(time.After(3 * time.Second)) {
		t.Fatal("fixture did not settle")
	}
}

func (p *guardianFixtureProcess) settle(timeout <-chan time.Time) bool {
	select {
	case <-p.wait():
		return true
	case <-timeout:
		return false
	}
}

func TestGuardianFixtureTimeoutCleanup(t *testing.T) {
	var p *guardianFixtureProcess
	if !t.Run("before-go", func(t *testing.T) {
		p = launchGuardianFixture(t, "normal", 4000)
		if p.record(t).Type != 1 {
			t.Fatal("ready")
		}
		expired := make(chan time.Time)
		close(expired)
		if p.settle(expired) {
			t.Fatal("timeout reported as settled")
		}
	}) {
		return
	}
	select {
	case <-p.done:
	default:
		t.Fatal("cleanup returned before Wait")
	}
	if p.killGroup() != unix.EINVAL {
		t.Fatal("group signal allowed after wait")
	}
	if p.cmd.ProcessState == nil || p.cmd.ProcessState.ExitCode() != 2 {
		t.Fatal("cleanup did not join guardian refusing closed control", p.cmd.ProcessState)
	}
}

func TestGuardianNativeWorkerStatus(t *testing.T) {
	for _, tc := range []struct {
		mode string
		kind byte
		code uint32
	}{{"production", 1, 0}, {"normal", 1, 0}, {"nonzero", 1, 23}, {"signal", 2, 15}, {"fds", 1, 0}, {"start-failure", 3, 0}} {
		t.Run(tc.mode, func(t *testing.T) {
			p := launchGuardianFixture(t, tc.mode, 4000)
			if s := p.record(t); s != (guardianStatus{Type: 1}) {
				t.Fatal("ready", s)
			}
			if _, e := p.control.Write([]byte{guardianGo}); e != nil {
				t.Fatal(e)
			}
			if s := p.record(t); s != (guardianStatus{2, tc.kind, tc.code}) {
				t.Fatal("terminal", s)
			}
			p.reap(t, true)
			w := p.cmd.ProcessState.Sys().(syscall.WaitStatus)
			if !w.Signaled() || w.Signal() != syscall.SIGKILL {
				t.Fatal("guardian did not hold")
			}
			if tc.mode == "production" && !strings.HasPrefix(p.stdout.String(), "git version ") {
				t.Fatal("fixed worker output")
			}
			if tc.mode == "fds" && p.stdout.String() != "fictional worker\n" {
				t.Fatal("private FD leakage")
			}
		})
	}
}
func TestGuardianNativeRefusals(t *testing.T) {
	for _, mode := range []string{"no-go", "bad-go", "extra-go", "parent-loss", "watchdog", "status-closed"} {
		t.Run(mode, func(t *testing.T) {
			worker := "hang"
			if mode == "status-closed" {
				worker = "normal"
			}
			p := launchGuardianFixture(t, worker, 300)
			if p.record(t).Type != 1 {
				t.Fatal("ready")
			}
			switch mode {
			case "bad-go":
				_, _ = p.control.Write([]byte{0})
			case "extra-go":
				_, _ = p.control.Write([]byte{guardianGo, guardianGo})
			case "parent-loss":
				_, _ = p.control.Write([]byte{guardianGo})
				_ = p.control.Close()
			case "watchdog":
				_, _ = p.control.Write([]byte{guardianGo})
			case "status-closed":
				_ = p.status.Close()
				_, _ = p.control.Write([]byte{guardianGo})
			}
			p.reap(t, false)
			if p.cmd.ProcessState.Success() {
				t.Fatal("refusal promoted")
			}
			if mode != "status-closed" && p.stdout.Len() != 0 {
				t.Fatal("unexpected task output")
			}
			if mode == "no-go" || mode == "bad-go" || mode == "extra-go" {
				if _, e := os.Stat(filepath.Join(p.scratch, "worker-started")); !os.IsNotExist(e) {
					t.Fatal("worker started without sole GO")
				}
			}
			if mode != "status-closed" {
				var b [guardianStatusSize]byte
				n, _ := p.status.Read(b[:])
				if n != 0 {
					t.Fatal("refusal emitted terminal")
				}
			}
		})
	}
}
func TestGuardianFixedCommand(t *testing.T) {
	d := guardianFixture()
	d.Operation = "diff"
	d.Repository = &guardianRepository{"/fiction/admin", "/fiction/work"}
	d.Index = d.Scratch + "/index-2"
	d.Base = strings.Repeat("b", 40)
	c, e := guardianCommand(d)
	if e != nil {
		t.Fatal(e)
	}
	if c.Path != "/usr/bin/git" || c.Dir != d.Scratch || c.Stdin != nil || c.SysProcAttr != nil || len(c.ExtraFiles) != 0 {
		t.Fatal("worker boundary")
	}
	want := gitArgs(&scratch{path: d.Scratch}, &repository{admin: d.Repository.Admin, work: d.Repository.Work}, "diff", "--raw", "-z", "--no-abbrev", "--no-ext-diff", "--no-textconv", "--no-renames", "--ignore-submodules=all", d.Base, "--")
	if strings.Join(c.Args[1:], "\x00") != strings.Join(want, "\x00") || strings.Join(c.Env, "\x00") != strings.Join(protectedEnv(&scratch{path: d.Scratch}, d.Index), "\x00") {
		t.Fatal("shared profile")
	}
	if guardianWorkerStatus(nil, nil) != (guardianStatus{Type: 2, Kind: 4}) {
		t.Fatal("missing wait promoted")
	}
}

func TestGuardianNativeMalformedAdmission(t *testing.T) {
	for name, mutate := range map[string]func([]byte) []byte{
		"unknown": func(b []byte) []byte {
			return bytes.Replace(b, []byte(`"version":1`), []byte(`"version":1,"executable":"/fiction/other"`), 1)
		},
		"duplicate": func(b []byte) []byte {
			return bytes.Replace(b, []byte(`"version":1`), []byte(`"version":1,"version":1`), 1)
		},
		"overlength": func(b []byte) []byte { return bytes.Repeat([]byte(" "), guardianDescriptorLimit+1) },
		"empty":      func(b []byte) []byte { return nil },
	} {
		t.Run(name, func(t *testing.T) {
			p := launchGuardianRaw(t, "normal", 2000, mutate)
			p.reap(t, false)
			if p.cmd.ProcessState.Success() {
				t.Fatal("admitted")
			}
			if _, e := os.Stat(filepath.Join(p.scratch, "worker-started")); !os.IsNotExist(e) {
				t.Fatal("worker started")
			}
			var b [1]byte
			if n, _ := p.status.Read(b[:]); n != 0 {
				t.Fatal("ready for malformed input")
			}
		})
	}
}

func TestGuardianNativeEntryRefusal(t *testing.T) {
	self, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	c := exec.Command(self, "__shared-paths-guardian")
	c.Env = []string{"GORACE=atexit_sleep_ms=0"}
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if e = c.Run(); e == nil || c.ProcessState.ExitCode() != 2 {
		t.Fatal("missing private pipes admitted", e)
	}
}
