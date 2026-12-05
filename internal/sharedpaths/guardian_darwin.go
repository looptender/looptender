package sharedpaths

import (
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// guardianCommand has no executable/argv/environment input. It reconstructs
// only the fixed admitted operation using the collector's shared profile.
func guardianCommand(d guardianDescriptor) (*exec.Cmd, error) {
	if _, e := marshalGuardianDescriptor(d); e != nil {
		return nil, e
	}
	s := &scratch{path: d.Scratch}
	var r *repository
	if d.Repository != nil {
		r = &repository{admin: d.Repository.Admin, work: d.Repository.Work}
	}
	var args []string
	switch d.Operation {
	case "version":
		args = []string{"--version"}
	case "config":
		args = []string{"config", "--file", d.Config, "--no-includes", "--null", "--list"}
	case "cat-file":
		args = []string{"cat-file", "-t", d.Base}
	case "ancestor":
		args = []string{"merge-base", "--is-ancestor", d.Base, d.Head}
	case "tree":
		args = []string{"ls-tree", "-r", "-z", "--full-tree", d.Base}
	case "diff":
		args = []string{"diff", "--raw", "-z", "--no-abbrev", "--no-ext-diff", "--no-textconv", "--no-renames", "--ignore-submodules=all", d.Base, "--"}
	default:
		return nil, errWireValue
	}
	c := exec.Command("/usr/bin/git", gitArgs(s, r, args...)...)
	c.Dir = d.Scratch
	c.Env = protectedEnv(s, d.Index)
	// nil stdin means an explicitly opened null device in os/exec. No ExtraFiles
	// or SysProcAttr: the worker inherits this guardian's group, not its IPC.
	return c, nil
}

// RunGuardian is only the narrowly hidden command entry. No package init runs it.
func RunGuardian() int {
	if len(os.Args) != 2 || os.Args[1] != "__shared-paths-guardian" {
		return 2
	}
	return runGuardian(guardianCommand)
}

func guardianPrivatePipes() error {
	if os.Getpid() != unix.Getpgrp() {
		return errWireValue
	}
	var a, b unix.Stat_t
	if unix.Fstat(3, &a) != nil || unix.Fstat(4, &b) != nil || a.Mode&unix.S_IFMT != unix.S_IFIFO || b.Mode&unix.S_IFMT != unix.S_IFIFO {
		return errWireValue
	}
	for fd, mode := range map[int]int{3: unix.O_RDONLY, 4: unix.O_WRONLY} {
		flags, e := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
		if e != nil || flags&unix.O_ACCMODE != mode {
			return errWireValue
		}
		if _, e = unix.FcntlInt(uintptr(fd), unix.F_SETFD, unix.FD_CLOEXEC); e != nil {
			return errWireValue
		}
		if unix.SetNonblock(fd, true) != nil {
			return errWireValue
		}
	}
	return nil
}
func guardianWaitFD(fd int, events int16, end time.Time) error {
	for time.Now().Before(end) {
		ms := time.Until(end).Milliseconds()
		if ms > 10 {
			ms = 10
		}
		if ms < 1 {
			ms = 1
		}
		f := []unix.PollFd{{Fd: int32(fd), Events: events}}
		n, e := unix.Poll(f, int(ms))
		if e == unix.EINTR {
			continue
		}
		if e != nil {
			return e
		}
		if n > 0 {
			if !time.Now().Before(end) {
				return errWireValue
			}
			return nil
		}
	}
	return errWireValue
}
func guardianRead(fd int, b []byte, end time.Time) error {
	for len(b) > 0 {
		if !time.Now().Before(end) {
			return errWireValue
		}
		n, e := unix.Read(fd, b)
		if n > 0 {
			b = b[n:]
			continue
		}
		if e == unix.EINTR {
			continue
		}
		if e == unix.EAGAIN {
			if guardianWaitFD(fd, unix.POLLIN, end) != nil {
				return errWireValue
			}
			continue
		}
		return errWireValue
	}
	if !time.Now().Before(end) {
		return errWireValue
	}
	return nil
}
func guardianWrite(fd int, b []byte, end time.Time) error {
	for len(b) > 0 {
		if !time.Now().Before(end) {
			return errWireValue
		}
		n, e := unix.Write(fd, b)
		if n > 0 {
			b = b[n:]
			continue
		}
		if e == unix.EINTR {
			continue
		}
		if e == unix.EAGAIN {
			if guardianWaitFD(fd, unix.POLLOUT, end) != nil {
				return errWireValue
			}
			continue
		}
		return errWireValue
	}
	if !time.Now().Before(end) {
		return errWireValue
	}
	return nil
}

// After GO the only valid control condition is an open, empty pipe.
func guardianControlOpen() bool {
	var b [1]byte
	for {
		n, e := unix.Read(3, b[:])
		if e == unix.EINTR {
			continue
		}
		return n <= 0 && e == unix.EAGAIN
	}
}
func guardianEmergency() {
	// This process itself is the still-live identity, not a stored PID. A failed
	// signal causes early guardian exit/refusal; it is never converted to success.
	if os.Getpid() == unix.Getpgrp() {
		if e := unix.Kill(-os.Getpid(), unix.SIGKILL); e != nil {
			os.Exit(2)
		}
	}
	os.Exit(2)
}

// The command constructor is an internal test seam only; RunGuardian always
// supplies guardianCommand. No environment or protocol field selects it.
func runGuardian(command func(guardianDescriptor) (*exec.Cmd, error)) int {
	started := time.Now()
	end := started.Add(5 * time.Second)
	if guardianPrivatePipes() != nil {
		return 2
	}
	defer unix.Close(3)
	defer unix.Close(4)
	var size [4]byte
	if guardianRead(3, size[:], end) != nil {
		return 2
	}
	n := binary.BigEndian.Uint32(size[:])
	if n == 0 || n > guardianDescriptorLimit {
		return 2
	}
	raw := make([]byte, int(n))
	if guardianRead(3, raw, end) != nil {
		return 2
	}
	d, e := parseGuardianDescriptor(raw)
	if e != nil {
		return 2
	}
	end = started.Add(time.Duration(d.BudgetMS) * time.Millisecond)
	if !time.Now().Before(end) {
		return 2
	}
	b, e := guardianDescriptorBinding(raw)
	if e != nil {
		return 2
	}
	if !guardianControlOpen() {
		return 2
	}
	ready, _ := encodeGuardianStatus(guardianStatus{Type: 1}, b)
	if guardianWrite(4, ready[:], end) != nil {
		return 2
	}
	var goByte [1]byte
	if guardianRead(3, goByte[:], end) != nil || goByte[0] != guardianGo || !guardianControlOpen() {
		return 2
	}
	// From admission through Start, Wait, terminal write and the final hold, a
	// separate watchdog observes both deadline and parent/control loss.
	go func() {
		for {
			if !time.Now().Before(end) || !guardianControlOpen() {
				guardianEmergency()
			}
			if guardianWaitFD(3, unix.POLLIN, end) != nil {
				guardianEmergency()
			}
		}
	}()
	cmd, e := command(d)
	if e != nil {
		guardianEmergency()
	}
	cmd.Stdin = nil
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	startErr := cmd.Start()
	a, c := os.Stdout.Close(), os.Stderr.Close()
	if a != nil || c != nil {
		guardianEmergency()
	}
	terminal := guardianStatus{Type: 2, Kind: 3}
	if startErr == nil {
		e = cmd.Wait()
		terminal = guardianWorkerStatus(cmd.ProcessState, e)
	}
	encoded, e := encodeGuardianStatus(terminal, b)
	if e != nil || guardianWrite(4, encoded[:], end) != nil {
		guardianEmergency()
	}
	// No normal completion exit: keep group ownership alive for the parent's
	// final destructive signal. The watchdog handles abandonment and timeout.
	select {}
}
func guardianWorkerStatus(state *os.ProcessState, err error) guardianStatus {
	s := guardianStatus{Type: 2, Kind: 4}
	if state == nil {
		return s
	}
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return s
		}
	}
	w, ok := state.Sys().(syscall.WaitStatus)
	if !ok {
		return s
	}
	if w.Signaled() {
		n := uint32(w.Signal())
		if n >= 1 && n <= 31 {
			return guardianStatus{Type: 2, Kind: 2, Code: n}
		}
		return s
	}
	if w.Exited() && w.ExitStatus() >= 0 && w.ExitStatus() <= 255 {
		return guardianStatus{Type: 2, Kind: 1, Code: uint32(w.ExitStatus())}
	}
	return s
}
