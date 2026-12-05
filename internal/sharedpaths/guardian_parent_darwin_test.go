package sharedpaths

import (
	"context"
	"encoding/binary"
	"fmt"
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

// A test-only protocol peer; production always invokes the frozen RunGuardian.
func init() {
	if len(os.Args) == 2 && os.Args[1] == "--guardian-residual" {
		_, _ = unix.Write(3, []byte{1})
		_ = unix.Close(3)
		time.Sleep(4 * time.Second)
		os.Exit(0)
	}
	if len(os.Args) != 3 || os.Args[1] != "--guardian-parent-fixture" {
		return
	}
	mode := os.Args[2]
	if guardianPrivatePipes() != nil {
		os.Exit(2)
	}
	end := time.Now().Add(3 * time.Second)
	// Fixture emergency cleanup bounds all children even under omission overlays.
	go func() { time.Sleep(2500 * time.Millisecond); guardianEmergency() }()
	var size [4]byte
	if guardianRead(3, size[:], end) != nil {
		os.Exit(2)
	}
	n := binary.BigEndian.Uint32(size[:])
	if n > guardianDescriptorLimit {
		os.Exit(2)
	}
	raw := make([]byte, n)
	if guardianRead(3, raw, end) != nil {
		os.Exit(2)
	}
	d, e := parseGuardianDescriptor(raw)
	if e != nil {
		os.Exit(2)
	}
	binding, e := guardianDescriptorBinding(raw)
	if e != nil {
		os.Exit(2)
	}
	ready, _ := encodeGuardianStatus(guardianStatus{Type: 1}, binding)
	readyRaw := ready[:]
	if mode == "preterminal" {
		row, _ := encodeGuardianStatus(guardianStatus{Type: 2, Kind: 1}, binding)
		readyRaw = append(append([]byte{}, ready[:]...), row[:]...)
	}
	if guardianWrite(4, readyRaw, end) != nil {
		os.Exit(2)
	}
	var goByte [1]byte
	if guardianRead(3, goByte[:], end) != nil || goByte[0] != guardianGo {
		os.Exit(2)
	}
	switch mode {
	case "early":
		os.Exit(0)
	case "hang":
		select {}
	case "stdout":
		_, _ = os.Stdout.Write([]byte(strings.Repeat("x", maxOutput+1)))
	case "stderr":
		_, _ = os.Stderr.Write([]byte(strings.Repeat("x", maxStderr+1)))
	case "residual":
		r, w, e := os.Pipe()
		if e != nil {
			os.Exit(2)
		}
		self, _ := os.Executable()
		c := exec.Command(self, "--guardian-residual")
		c.Env = []string{"GORACE=atexit_sleep_ms=0"}
		c.ExtraFiles = []*os.File{w}
		c.Stdout = os.Stdout
		c.Stderr = os.Stderr
		if c.Start() != nil {
			os.Exit(2)
		}
		_ = w.Close()
		var b [1]byte
		if _, e = r.Read(b[:]); e != nil {
			os.Exit(2)
		}
		_ = r.Close()
		if os.WriteFile(filepath.Join(d.Scratch, "child-pid"), []byte(strconv.Itoa(c.Process.Pid)), 0600) != nil {
			os.Exit(2)
		}
	}
	terminal := guardianStatus{Type: 2, Kind: 1}
	if mode == "nonzero" {
		terminal.Code = 23
	}
	if mode == "wrong-binding" {
		binding.Nonce[0] ^= 1
	}
	row, _ := encodeGuardianStatus(terminal, binding)
	if mode == "truncated" {
		_ = guardianWrite(4, row[:30], end)
		_ = unix.Close(4)
		select {}
	}
	if mode == "late" {
		time.Sleep(300 * time.Millisecond)
	}
	statusRaw := row[:]
	if mode == "extra" {
		statusRaw = append(append([]byte{}, row[:]...), 1)
	}
	if guardianWrite(4, statusRaw, end) != nil {
		os.Exit(2)
	}

	_ = os.Stdout.Close()
	_ = os.Stderr.Close()
	select {}
}
func parentFixture(t *testing.T, mode string, modify func(*guardianParentOps), ctx context.Context, duration time.Duration) (commandResult, error) {
	t.Helper()
	p, e := acquireGuardianExecutable()
	if e != nil {
		t.Fatal(e)
	}
	defer p.close()
	d := guardianFixture()
	d.Scratch = t.TempDir()
	ops := guardianParentOps{}
	if mode != "production" {
		ops.command = func(path string) *exec.Cmd { return exec.Command(path, "--guardian-parent-fixture", mode) }
	}
	if modify != nil {
		modify(&ops)
	}
	b := budget{end: time.Now().Add(duration), now: time.Now}
	return withCommandBudget(ctx, b, func(local budget) (commandResult, error) { return guardianParent(ctx, local, p, d, ops) })
}
func TestGuardianParentNative(t *testing.T) {
	for _, mode := range []string{"production", "normal", "nonzero", "preterminal", "early", "hang", "stdout", "stderr", "wrong-binding", "truncated", "extra", "late"} {
		t.Run(mode, func(t *testing.T) {
			duration := 2 * time.Second
			if mode == "hang" || mode == "late" {
				duration = 150 * time.Millisecond
			}
			res, e := parentFixture(t, mode, nil, context.Background(), duration)
			positive := mode == "production" || mode == "normal" || mode == "nonzero"
			if positive {
				if e != nil || !res.settled {
					t.Fatal("positive refused", e)
				}
				want := 0
				if mode == "nonzero" {
					want = 23
				}
				if res.code != want {
					t.Fatal("worker exit changed")
				}
			} else if e == nil || len(res.out) != 0 || res.settled {
				t.Fatal("refusal promoted", e, res.code, res.settled)
			}
		})
	}
}
func TestGuardianParentSignalAndCloseRefusal(t *testing.T) {
	for _, kind := range []string{"EPERM", "ESRCH", "close"} {
		t.Run(kind, func(t *testing.T) {
			signals := 0
			res, e := parentFixture(t, "normal", func(o *guardianParentOps) {
				o.signal = func(pid int, s syscall.Signal) error {
					signals++
					actual := unix.Kill(pid, s)
					if actual != nil {
						return actual
					}
					if kind == "EPERM" {
						return unix.EPERM
					}
					if kind == "ESRCH" {
						return unix.ESRCH
					}
					return nil
				}
				if kind == "close" {
					count := 0
					o.closeFile = func(f *os.File) error {
						count++
						e := f.Close()
						if count == 5 {
							return unix.EIO
						}
						return e
					}
				}
			}, context.Background(), 2*time.Second)
			if e == nil || res.settled || len(res.out) != 0 || signals != 1 {
				t.Fatal("error promoted or signal retried", e, res.settled, signals)
			}
		})
	}
}
func TestGuardianParentCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	timer := time.AfterFunc(100*time.Millisecond, cancel)
	defer timer.Stop()
	res, e := parentFixture(t, "hang", nil, ctx, 2*time.Second)
	if e == nil || res.settled || len(res.out) != 0 {
		t.Fatal("cancel promoted")
	}
}
func TestGuardianParentResidualChild(t *testing.T) {
	p, e := acquireGuardianExecutable()
	if e != nil {
		t.Fatal(e)
	}
	defer p.close()
	d := guardianFixture()
	d.Scratch = t.TempDir()
	kq, e := unix.Kqueue()
	if e != nil {
		t.Fatal(e)
	}
	defer unix.Close(kq)
	child := 0
	observed := false
	ops := guardianParentOps{command: func(path string) *exec.Cmd { return exec.Command(path, "--guardian-parent-fixture", "residual") }}
	ops.onTerminal = func(leader int) {
		raw, e := os.ReadFile(filepath.Join(d.Scratch, "child-pid"))
		if e != nil {
			t.Error("child identity", e)
			return
		}
		child, e = strconv.Atoi(string(raw))
		if e != nil || child <= 0 {
			t.Error("child pid")
			return
		}
		pg, e := unix.Getpgid(child)
		if e != nil || pg != leader {
			t.Error("child group")
			return
		}
		changes := []unix.Kevent_t{{Ident: uint64(child), Filter: unix.EVFILT_PROC, Flags: unix.EV_ADD | unix.EV_ONESHOT, Fflags: unix.NOTE_EXIT}}
		if _, e = unix.Kevent(kq, changes, nil, nil); e != nil {
			t.Error(e)
		}
	}
	ops.beforeReap = func(leader int) {
		var events [1]unix.Kevent_t
		timeout := unix.NsecToTimespec(int64(500 * time.Millisecond))
		n, e := unix.Kevent(kq, nil, events[:], &timeout)
		observed = e == nil && n == 1 && events[0].Flags&unix.EV_ERROR == 0 && events[0].Ident == uint64(child) && events[0].Fflags&unix.NOTE_EXIT != 0
		if !observed {
			t.Error("known remaining child not observed exiting before leader reap")
			_ = unix.Kill(-leader, unix.SIGKILL)
		} // explicit test cleanup, leader still unreaped
	}
	b := budget{end: time.Now().Add(2 * time.Second), now: time.Now}
	res, e := withCommandBudget(context.Background(), b, func(local budget) (commandResult, error) {
		return guardianParent(context.Background(), local, p, d, ops)
	})
	if e != nil || !res.settled || !observed {
		t.Fatal("remaining child cleanup unavailable", e)
	}
}
func TestGuardianOperationClosed(t *testing.T) {
	s := &scratch{path: "/fiction/scratch"}
	r := &repository{admin: "/fiction/admin", work: "/fiction/work"}
	base := strings.Repeat("a", 40)
	for _, op := range []string{"version", "config", "cat-file", "ancestor", "tree", "diff"} {
		d := guardianFixture()
		d.Operation = op
		if op == "config" {
			d.Config = d.Scratch + "/config-0"
		} else if op != "version" {
			d.Repository = &guardianRepository{r.admin, r.work}
			d.Index = d.Scratch + "/index-0"
			d.Base = base
			if op == "ancestor" {
				d.Head = base
			}
		}
		c, e := guardianCommand(d)
		if e != nil {
			t.Fatal(e)
		}
		repo := r
		if d.Repository == nil {
			repo = nil
		}
		prefix := len(gitArgs(s, repo))
		args := c.Args[1+prefix:]
		got, e := guardianOperation(s, repo, d.Index, args)
		if e != nil || got.Operation != op {
			t.Fatal("mapping", op, e)
		}
		for _, bad := range [][]string{append(append([]string{}, args...), "--help"), {"status"}, {"diff", "--output=/fiction/target"}} {
			if _, e := guardianOperation(s, repo, d.Index, bad); e == nil {
				t.Fatal("arbitrary operation admitted", fmt.Sprint(bad))
			}
		}
	}
}

func TestGuardianParentClosingIdentity(t *testing.T) {
	p, e := acquireGuardianExecutable()
	if e != nil {
		t.Fatal(e)
	}
	defer p.close()
	d := guardianFixture()
	d.Scratch = t.TempDir()
	ops := guardianParentOps{command: func(path string) *exec.Cmd { return exec.Command(path, "--guardian-parent-fixture", "normal") }, onTerminal: func(int) { p.path = filepath.Join(d.Scratch, "unrecognized-program") }}
	b := budget{end: time.Now().Add(2 * time.Second), now: time.Now}
	res, e := withCommandBudget(context.Background(), b, func(local budget) (commandResult, error) {
		return guardianParent(context.Background(), local, p, d, ops)
	})
	if e == nil || len(res.out) != 0 {
		t.Fatal("closing executable identity ignored")
	}
}
