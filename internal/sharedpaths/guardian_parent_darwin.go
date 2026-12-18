package sharedpaths

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func guardianOperation(s *scratch, r *repository, index string, args []string) (guardianDescriptor, error) {
	d := guardianDescriptor{Version: 1, BudgetMS: 1, Scratch: s.path, Index: index}
	d.Nonce = "0000000000000000000000000000000000000000000000000000000000000000"
	if r != nil {
		d.Repository = &guardianRepository{Admin: r.admin, Work: r.work}
	}
	switch {
	case len(args) == 1 && args[0] == "--version":
		d.Operation = "version"
	case len(args) == 6 && args[0] == "config":
		d.Operation = "config"
		d.Config = args[2]
	case len(args) == 3 && args[0] == "cat-file":
		d.Operation = "cat-file"
		d.Base = args[2]
	case len(args) == 4 && args[0] == "merge-base":
		d.Operation = "ancestor"
		d.Base = args[2]
		d.Head = args[3]
	case len(args) == 5 && args[0] == "ls-tree":
		d.Operation = "tree"
		d.Base = args[4]
	case len(args) == 10 && args[0] == "diff":
		d.Operation = "diff"
		d.Base = args[8]
	default:
		return guardianDescriptor{}, errUnavailable
	}
	cmd, e := guardianCommand(d)
	if e != nil || !reflect.DeepEqual(cmd.Args[1:], gitArgs(s, r, args...)) {
		return guardianDescriptor{}, errUnavailable
	}
	return d, nil
}
func runGuardianOwned(ctx context.Context, b budget, p *guardianExecutable, d guardianDescriptor) (commandResult, error) {
	return withCommandBudget(ctx, b, func(local budget) (commandResult, error) {
		return guardianParent(ctx, local, p, d, guardianParentOps{})
	})
}

type guardianKevent func(int, []unix.Kevent_t, []unix.Kevent_t, *unix.Timespec) (int, error)

type guardianParentOps struct {
	onGo       func()
	kevent     guardianKevent
	command    func(string) *exec.Cmd
	signal     func(int, syscall.Signal) error
	closeFile  func(*os.File) error
	beforeReap func(int)
	onTerminal func(int)
}

func waitForGuardianExit(kq int, kevent guardianKevent, end time.Time) {
	var events [1]unix.Kevent_t
	for {
		left := time.Until(end)
		if left <= 0 {
			return
		}
		timeout := unix.NsecToTimespec(int64(left))
		if _, err := kevent(kq, nil, events[:], &timeout); err != unix.EINTR {
			return
		}
	}
}

func guardianParent(ctx context.Context, b budget, p *guardianExecutable, d guardianDescriptor, ops guardianParentOps) (res commandResult, err error) {
	res.code = -1
	if p.check() != nil || b.check() != nil || ctx.Err() != nil {
		return res, errUnavailable
	}
	remaining := b.end.Sub(b.now()).Milliseconds()
	if remaining < 1 {
		return res, errUnavailable
	}
	if remaining > 5000 {
		remaining = 5000
	}
	d.BudgetMS = uint64(remaining)
	var nonce [32]byte
	if _, e := rand.Read(nonce[:]); e != nil {
		return res, errUnavailable
	}
	d.Nonce = hex.EncodeToString(nonce[:])
	raw, e := marshalGuardianDescriptor(d)
	if e != nil {
		return res, errUnavailable
	}
	binding, e := guardianDescriptorBinding(raw)
	if e != nil {
		return res, errUnavailable
	}
	packet := make([]byte, 4+len(raw))
	binary.BigEndian.PutUint32(packet[:4], uint32(len(raw)))
	copy(packet[4:], raw)
	kevent := ops.kevent
	if kevent == nil {
		kevent = unix.Kevent
	}
	signal := ops.signal
	if signal == nil {
		signal = unix.Kill
	}
	closeNative := ops.closeFile
	if closeNative == nil {
		closeNative = func(f *os.File) error { return f.Close() }
	}
	var files []*os.File
	closed := map[*os.File]bool{}
	closeFile := func(f *os.File) error {
		if closed[f] {
			return nil
		}
		closed[f] = true
		return closeNative(f)
	}
	defer func() {
		for _, f := range files {
			if closeFile(f) != nil {
				err = errUnavailable
				res.settled = false
			}
		}
		if p.check() != nil {
			err = errUnavailable
		}
		if err != nil {
			res.out = nil
		}
	}()
	pipe := func() (*os.File, *os.File, error) {
		r, w, e := os.Pipe()
		if e == nil {
			files = append(files, r, w)
		}
		return r, w, e
	}
	outR, outW, e := pipe()
	if e != nil {
		return res, errUnavailable
	}
	errR, errW, e := pipe()
	if e != nil {
		return res, errUnavailable
	}
	controlR, controlW, e := pipe()
	if e != nil {
		return res, errUnavailable
	}
	statusR, statusW, e := pipe()
	if e != nil {
		return res, errUnavailable
	}
	kq, e := unix.Kqueue()
	if e != nil {
		return res, errUnavailable
	}
	defer func() {
		if unix.Close(kq) != nil {
			err = errUnavailable
			res.settled = false
			res.out = nil
		}
	}()
	cmd := exec.Command(p.path, "__shared-paths-guardian")
	if ops.command != nil {
		cmd = ops.command(p.path)
	}
	cmd.Dir = d.Scratch
	cmd.Env = protectedEnv(&scratch{path: d.Scratch}, "")
	cmd.Stdout = outW
	cmd.Stderr = errW
	cmd.ExtraFiles = []*os.File{controlR, statusW}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if cmd.Start() != nil {
		return res, errUnavailable
	}
	pid := cmd.Process.Pid
	goSent, exitPending := false, false
	attempted := false
	signalOK := false
	kill := func() {
		if attempted {
			return
		}
		attempted = true
		signalOK = signal(-pid, unix.SIGKILL) == nil
	}
	defer func() {
		var cleanupEnd time.Time
		if err != nil && goSent && !attempted {
			start := time.Now()
			cleanupEnd = start.Add(time.Second)
			if closeFile(controlW) == nil && exitPending {
				waitForGuardianExit(kq, kevent, start.Add(100*time.Millisecond))
			}
		}
		kill()
		if ops.beforeReap != nil {
			ops.beforeReap(pid)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		reapWait := time.Second
		if !cleanupEnd.IsZero() {
			reapWait = time.Until(cleanupEnd)
		}
		select {
		case waitErr := <-done:
			if cmd.ProcessState == nil {
				err = errUnavailable
				res.settled = false
				break
			}
			if waitErr != nil {
				var exitErr *exec.ExitError
				if !errors.As(waitErr, &exitErr) {
					err = errUnavailable
					res.settled = false
				}
			}
			w, ok := cmd.ProcessState.Sys().(syscall.WaitStatus)
			if !ok || !w.Signaled() || w.Signal() != syscall.SIGKILL || !signalOK {
				err = errUnavailable
				res.settled = false
			}
		case <-time.After(reapWait):
			err = errUnavailable
			res.settled = false
		}
		if err != nil {
			res.out = nil
		}
	}()
	for _, f := range []*os.File{outW, errW, controlR, statusW} {
		if closeFile(f) != nil {
			return res, errUnavailable
		}
	}
	outFD, errFD, statusFD, controlFD := int(outR.Fd()), int(errR.Fd()), int(statusR.Fd()), int(controlW.Fd())
	for _, fd := range []int{outFD, errFD, statusFD, controlFD} {
		if unix.SetNonblock(fd, true) != nil {
			return res, errUnavailable
		}
	}
	change := []unix.Kevent_t{{Ident: uint64(pid), Filter: unix.EVFILT_PROC, Flags: unix.EV_ADD | unix.EV_ONESHOT, Fflags: unix.NOTE_EXIT}}
	if _, e = kevent(kq, change, nil, nil); e != nil {
		return res, errUnavailable
	}
	pg, e := unix.Getpgid(pid)
	if e != nil || pg != pid || p.check() != nil {
		return res, errUnavailable
	}
	var reader guardianStatusReader
	var terminal guardianStatus
	ready, exitSeen := false, false
	exitPending = true
	open := map[int]bool{outFD: true, errFD: true, statusFD: true}
	stderrBytes := 0
	var chunk [8192]byte
	var events [1]unix.Kevent_t
	for {
		if b.check() != nil || ctx.Err() != nil {
			return res, errUnavailable
		}
		zero := unix.Timespec{}
		n, ke := kevent(kq, nil, events[:], &zero)
		if ke != nil && ke != unix.EINTR {
			exitPending = false
			return res, errUnavailable
		}
		if n > 0 {
			exitPending = false
			ev := events[0]
			if ev.Flags&unix.EV_ERROR != 0 || ev.Filter != unix.EVFILT_PROC || ev.Ident != uint64(pid) || ev.Fflags&unix.NOTE_EXIT == 0 {
				return res, errUnavailable
			}
			exitSeen = true
			if !signalOK {
				return res, errUnavailable
			}
		}
		if len(packet) > 0 {
			n, we := unix.Write(controlFD, packet)
			if n > 0 {
				packet = packet[n:]
			}
			if we != nil && we != unix.EAGAIN && we != unix.EINTR {
				return res, errUnavailable
			}
		}
		for fd := range open {
			for {
				n, re := unix.Read(fd, chunk[:])
				if n > 0 {
					switch fd {
					case outFD:
						if n > maxOutput-len(res.out) {
							return res, errUnavailable
						}
						res.out = append(res.out, chunk[:n]...)
					case errFD:
						if n > maxStderr-stderrBytes {
							return res, errUnavailable
						}
						stderrBytes += n
					default:
						rows, se := reader.Feed(chunk[:n], binding)
						if se != nil || (!goSent && reader.n > guardianStatusSize) {
							return res, errUnavailable
						}
						for _, row := range rows {
							if row.Type == 1 {
								if ready || goSent || len(packet) != 0 || exitSeen || p.check() != nil {
									return res, errUnavailable
								}
								ready = true
								pg, ge := unix.Getpgid(pid)
								if ge != nil || pg != pid || b.check() != nil || ctx.Err() != nil {
									return res, errUnavailable
								}
								wn, we := unix.Write(controlFD, []byte{guardianGo})
								if we != nil || wn != 1 {
									return res, errUnavailable
								}
								goSent = true
								if ops.onGo != nil {
									ops.onGo()
								}
							} else {
								if !goSent {
									return res, errUnavailable
								}
								terminal = row
								if ops.onTerminal != nil {
									ops.onTerminal(pid)
								}
								kill()
								if !signalOK {
									return res, errUnavailable
								}
							}
						}
					}
					continue
				}
				if re == unix.EINTR {
					continue
				}
				if re == unix.EAGAIN {
					break
				}
				if re != nil {
					return res, errUnavailable
				}
				delete(open, fd)
				if fd == statusFD && !reader.Complete() {
					return res, errUnavailable
				}
				break
			}
		}
		if exitSeen && len(open) == 0 {
			if !reader.Complete() || !signalOK || terminal.Kind != 1 {
				return res, errUnavailable
			}
			res.code = int(terminal.Code)
			res.settled = true
			return res, nil
		}
		wait := 10 * time.Millisecond
		if left := b.end.Sub(b.now()); left < wait {
			wait = left
		}
		if wait <= 0 {
			return res, errUnavailable
		}
		time.Sleep(wait)
	}
}
