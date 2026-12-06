//go:build darwin

package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// presenceHelperCDHashes pins the helper this build trusts: comma-separated
// code directory hashes (CDHash, 40 lowercase hex), one per architecture
// slice, set at build time with
//
//	-ldflags "-X main.presenceHelperCDHashes=<hash>[,<hash>]"
//
// Empty, which is every build that does not ship the helper, means no
// presence check and every grant refused. It is not read from the
// environment, a flag or configuration.
var presenceHelperCDHashes string

// presenceHelperName is the helper's file name, beside the looptender
// executable (after resolving symlinks to that executable).
const presenceHelperName = "looptender-presence"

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

// helperPresence runs the signed helper and verifies the running code
// before it is told anything.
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

// checkPresenceHelperFile is a quick screen with a clear message. It is not
// the trust decision: a same-user process can replace the file after this
// check, which is why runPresenceHelper verifies the code that actually runs.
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

// errPresenceHelperUntrusted: the code that started is not the pinned helper.
var errPresenceHelperUntrusted = errors.New("the presence helper beside looptender is not the one this build pins")

// Code-signing operations (sys/codesign.h). csops on a pid reports the
// kernel's view of the code that process runs.
const (
	csopsStatus  = 0
	csopsCDHash  = 5
	csValid      = 0x00000001
	csHard       = 0x00000100 // invalid pages are not loaded
	csKill       = 0x00000200 // the process is killed if it becomes invalid
	csRuntime    = 0x00010000
	cdhashLength = 20
)

func csops(pid, op int, buf unsafe.Pointer, size uintptr) error {
	if _, _, e := unix.Syscall6(unix.SYS_CSOPS, uintptr(pid), uintptr(op), uintptr(buf), size, 0, 0); e != 0 {
		return e
	}
	return nil
}

// verifyRunningHelper checks the stopped process: a valid signature with
// the hardened runtime, hard and kill flags (a page that fails validation
// after this check kills the helper rather than running unsigned code), and
// a CDHash this build pins.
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

// runPresenceHelper starts the helper traced, so the kernel stops it at its
// first instruction after exec, before any of its code runs. While it is
// stopped, the code it will run is checked against the pins; only then is
// it released and sent the request with the one-time key. A process that
// is not the pinned helper is killed without having run, so it cannot fork
// a copy that keeps the pipes, and never sees the key.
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
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return presenceReply{}, err
	}
	out := &boundedBuffer{max: 4096}
	cmd.Stdout = out
	if err := presenceScreen(ctx, path, pins); err != nil {
		return presenceReply{}, err
	}
	// Start waits for exec to finish. A traced child whose image the kernel
	// refuses during exec can leave it waiting; bound that by the request's
	// deadline. Such a start can only fail: it never yields a reply.
	started := make(chan error, 1)
	go func() { started <- cmd.Start() }()
	select {
	case err := <-started:
		if err != nil {
			// A sandbox that refuses process tracing lands here: no check
			// without verification.
			return presenceReply{}, &presenceUnavailable{"the presence helper could not be started under verification"}
		}
	case <-ctx.Done():
		return presenceReply{}, fmt.Errorf("%w (it did not start)", errPresenceHelperUntrusted)
	}
	pid := cmd.Process.Pid
	// stop ends a helper still stopped under trace. A traced, stopped
	// process does not act on SIGKILL until resumed, and resuming would let
	// unverified code run, so it is killed through the trace (PT_KILL).
	stop := func() {
		_ = stdin.Close()
		_, _, _ = unix.Syscall6(unix.SYS_PTRACE, unix.PT_KILL, uintptr(pid), 0, 0, 0, 0)
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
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
	// PT_DETACH with address 1 resumes where it stopped, with no signal.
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
		<-done
		return presenceReply{}, ctx.Err()
	case err := <-done:
		if err != nil || out.over {
			return presenceReply{}, errPresenceMalformed
		}
	}
	return decodePresenceReply(bytes.TrimSpace(out.Bytes()))
}

// presenceScreen is replaced only by a test that models a file swapped
// after the screen.
var presenceScreen = screenPresenceHelper

// screenPresenceHelper asks the system's codesign (SIP-protected, at a
// fixed path) whether the file's signature is intact and its CDHash pinned.
// It gives a clear refusal for a replaced or edited helper before anything
// runs. It is a screen, not the trust decision: the file can change after
// it, so the running process is checked again while stopped at exec.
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

// boundedBuffer keeps at most max bytes and notes an overflow.
type boundedBuffer struct {
	bytes.Buffer
	max  int
	over bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.max {
		b.over = true
		return 0, io.ErrShortWrite
	}
	return b.Buffer.Write(p)
}
