//go:build darwin

package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

var presenceHelperCDHashes string

const presenceHelperName = "looptender-presence"

func remoteCanPair() bool { return len(parsePresencePins(presenceHelperCDHashes)) > 0 }

func platformPresence() presenceChecker {
	pins := parsePresencePins(presenceHelperCDHashes)
	if len(pins) == 0 {
		return noPresence{why: &presenceUnavailable{"this build does not include the presence helper"}}
	}
	return helperPresence{pins: pins, locate: presenceHelperBeside}
}

func presenceHelperBeside() (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	if self, err = filepath.EvalSymlinks(self); err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(self), presenceHelperName), nil
}

type helperPresence struct {
	pins   []string
	locate func() (string, error)
}

func (h helperPresence) Available() error {
	path, err := h.locate()
	if err != nil {
		return &presenceUnavailable{"the looptender executable could not be located"}
	}
	return checkPresenceHelperFile(path)
}

func (h helperPresence) Ask(ctx context.Context, req presenceRequest) (presenceReply, error) {
	path, err := h.locate()
	if err != nil {
		return presenceReply{}, &presenceUnavailable{"the looptender executable could not be located"}
	}
	if err := checkPresenceHelperFile(path); err != nil {
		return presenceReply{}, err
	}
	return runPresenceHelper(ctx, path, h.pins, req)
}

func checkPresenceHelperFile(path string) error {
	fi, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return &presenceUnavailable{"the presence helper is not installed: " + presenceHelperName + " is missing beside the looptender executable"}
	case err != nil:
		return &presenceUnavailable{"the presence helper could not be read"}
	case !fi.Mode().IsRegular():
		return &presenceUnavailable{"the presence helper is not a regular file (a link is refused)"}
	case fi.Mode().Perm()&0o022 != 0:
		return &presenceUnavailable{"the presence helper is writable by other users"}
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); !ok || (int(st.Uid) != os.Getuid() && st.Uid != 0) {
		return &presenceUnavailable{"the presence helper is owned by another user"}
	}
	return nil
}

var errPresenceHelperUntrusted = errors.New("the presence helper beside looptender is not the one this build pins")

const (
	csopsStatus  = 0
	csopsCDHash  = 5
	csValid      = 0x00000001
	csHard       = 0x00000100
	csKill       = 0x00000200
	csRuntime    = 0x00010000
	cdhashLength = 20

	procInfoCallPIDInfo = 2
	procPIDThreadInfo   = 5
	procPIDListThreads  = 6
	threadStateWaiting  = 3
)

func csops(pid, op int, buf unsafe.Pointer, size uintptr) error {
	if _, _, e := unix.Syscall6(unix.SYS_CSOPS, uintptr(pid), uintptr(op), uintptr(buf), size, 0, 0); e != 0 {
		return e
	}
	return nil
}

func verifyRunningHelper(pid int, pins []string) error {
	var status uint32
	if err := csops(pid, csopsStatus, unsafe.Pointer(&status), unsafe.Sizeof(status)); err != nil {
		return fmt.Errorf("%w (code signature unreadable: %v)", errPresenceHelperUntrusted, err)
	}
	if want := uint32(csValid | csHard | csKill | csRuntime); status&want != want {
		return fmt.Errorf("%w (signature not valid, or without the hardened runtime and kill-on-invalid)", errPresenceHelperUntrusted)
	}
	var cd [cdhashLength]byte
	if err := csops(pid, csopsCDHash, unsafe.Pointer(&cd[0]), uintptr(len(cd))); err != nil {
		return fmt.Errorf("%w (code hash unreadable: %v)", errPresenceHelperUntrusted, err)
	}
	if !presencePinned(hex.EncodeToString(cd[:]), pins) {
		return errPresenceHelperUntrusted
	}
	return nil
}

type procThreadInfo struct {
	UserTime    uint64
	SystemTime  uint64
	CPUUsage    int32
	Policy      int32
	RunState    int32
	Flags       int32
	SleepTime   int32
	CurPri      int32
	Priority    int32
	MaxPriority int32
	Name        [64]byte
}

var procInfo = procPIDInfo

func procPIDInfo(pid, flavor int, arg uint64, buf unsafe.Pointer, size uintptr) (int, error) {
	n, _, e := unix.Syscall6(unix.SYS_PROC_INFO, procInfoCallPIDInfo, uintptr(pid), uintptr(flavor), uintptr(arg), uintptr(buf), size)
	if e != 0 {
		return 0, e
	}
	return int(n), nil
}

func helperParkedAtExec(pid int) (bool, error) {
	var threads [16]byte
	n, err := procInfo(pid, procPIDListThreads, 0, unsafe.Pointer(&threads[0]), unsafe.Sizeof(threads))
	if err != nil || n != 8 {
		return false, err
	}
	var info procThreadInfo
	n, err = procInfo(pid, procPIDThreadInfo, binary.NativeEndian.Uint64(threads[:]), unsafe.Pointer(&info), unsafe.Sizeof(info))
	if errors.Is(err, unix.ESRCH) {
		return false, nil
	}
	if err != nil || n != int(unsafe.Sizeof(info)) {
		return false, err
	}
	return info.RunState == threadStateWaiting, nil
}

func awaitHelperParked(ctx context.Context, pid int) error {
	for {
		parked, err := helperParkedAtExec(pid)
		if err != nil {
			return fmt.Errorf("%w (its stop at exec could not be read: %v)", errPresenceHelperUntrusted, err)
		}
		if parked {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w (it did not settle at exec)", errPresenceHelperUntrusted)
		case <-time.After(time.Millisecond):
		}
	}
}

func runPresenceHelper(ctx context.Context, path string, pins []string, req presenceRequest) (presenceReply, error) {
	line, err := json.Marshal(req)
	if err != nil {
		return presenceReply{}, err
	}
	line = append(line, '\n')
	cmd := exec.Command(path)
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	cmd.Dir = "/"
	cmd.SysProcAttr = &syscall.SysProcAttr{Ptrace: true}
	cmd.WaitDelay = presenceHelperWaitDelay
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return presenceReply{}, err
	}
	out := &boundedBuffer{max: 4096}
	cmd.Stdout = out
	if err := presenceScreen(ctx, path, pins); err != nil {
		return presenceReply{}, err
	}
	started := make(chan error, 1)
	go func() { started <- cmd.Start() }()
	select {
	case err := <-started:
		if err != nil {
			return presenceReply{}, &presenceUnavailable{"the presence helper could not be started under verification"}
		}
	case <-ctx.Done():
		go func() {
			if <-started == nil {
				stopPresenceHelper(context.Background(), cmd, stdin)
			}
		}()
		return presenceReply{}, fmt.Errorf("%w (it did not start)", errPresenceHelperUntrusted)
	}
	pid := cmd.Process.Pid
	stop := func() { stopPresenceHelper(ctx, cmd, stdin) }
	var ws syscall.WaitStatus
	for {
		_, err = syscall.Wait4(pid, &ws, syscall.WUNTRACED, nil)
		if err != syscall.EINTR {
			break
		}
	}
	if err != nil || !ws.Stopped() {
		stop()
		return presenceReply{}, fmt.Errorf("%w (it did not stop at exec)", errPresenceHelperUntrusted)
	}
	if err := verifyRunningHelper(pid, pins); err != nil {
		stop()
		return presenceReply{}, err
	}
	if err := awaitHelperParked(ctx, pid); err != nil {
		stop()
		return presenceReply{}, err
	}
	if _, _, e := unix.Syscall6(unix.SYS_PTRACE, unix.PT_DETACH, uintptr(pid), 1, 0, 0, 0); e != 0 {
		stop()
		return presenceReply{}, fmt.Errorf("presence helper could not be released: %v", e)
	}
	done := make(chan error, 1)
	go func() {
		_, werr := stdin.Write(line)
		_ = stdin.Close()
		if werr != nil {
			_ = cmd.Process.Kill()
		}
		done <- cmd.Wait()
	}()
	select {
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		return presenceReply{}, ctx.Err()
	case err := <-done:
		if out.over {
			return presenceReply{}, errPresenceMalformed
		}
		exitCode := 0
		if err != nil {
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) {
				return presenceReply{}, errPresenceMalformed
			}
			exitCode = exitErr.ExitCode()
		}
		reply, derr := decodePresenceReply(bytes.TrimSpace(out.Bytes()))
		if derr != nil {
			return presenceReply{}, errPresenceMalformed
		}
		wantCode, ok := presenceExitCodeForOutcome(reply.Outcome)
		if !ok || wantCode != exitCode {
			return presenceReply{}, errPresenceMalformed
		}
		return reply, nil
	}
}

const (
	presenceHelperWaitDelay   = time.Second
	presenceHelperKillRetry   = 100 * time.Millisecond
	presenceHelperKillPatient = time.Minute
)

var killTracedPresenceHelper = func(cmd *exec.Cmd) {
	_, _, _ = unix.Syscall6(unix.SYS_PTRACE, unix.PT_KILL, uintptr(cmd.Process.Pid), 0, 0, 0, 0)
	_ = cmd.Process.Kill()
}

func stopPresenceHelper(ctx context.Context, cmd *exec.Cmd, stdin io.Closer) {
	_ = stdin.Close()
	kill := killTracedPresenceHelper
	reaped := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		reapTracedZombie(cmd.Process.Pid)
		close(reaped)
	}()
	go func() {
		retry := time.Millisecond
		giveUp := time.After(presenceHelperKillPatient)
		for {
			select {
			case <-reaped:
				return
			default:
			}
			kill(cmd)
			select {
			case <-reaped:
				return
			case <-giveUp:
				return
			case <-time.After(retry):
			}
			retry = min(retry*2, presenceHelperKillRetry)
		}
	}()
	select {
	case <-reaped:
	case <-ctx.Done():
	}
}

func reapTracedZombie(pid int) {
	var ws syscall.WaitStatus
	for {
		if _, err := syscall.Wait4(pid, &ws, syscall.WNOHANG, nil); err != syscall.EINTR {
			return
		}
	}
}

var presenceScreen = screenPresenceHelper

func screenPresenceHelper(ctx context.Context, path string, pins []string) error {
	req := "="
	for i, p := range pins {
		if i > 0 {
			req += " or "
		}
		req += `cdhash H"` + p + `"`
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--strict", "-R", req, path)
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w (its signature is not intact or not pinned)", errPresenceHelperUntrusted)
	}
	return nil
}

type boundedBuffer struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > b.max {
		b.over = true
		return 0, io.ErrShortWrite
	}
	return b.buf.Write(p)
}

func (b *boundedBuffer) Bytes() []byte { return b.buf.Bytes() }
