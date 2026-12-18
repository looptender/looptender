package sharedpaths

import (
	"context"
	"os"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"
)

func TestGuardianParentRefusalOrder(t *testing.T) {
	for _, tc := range []struct {
		name, mode, order string
	}{
		{"cancel", "hang", "GO close observe signal reap"},
		{"close-error", "hang", "GO close signal reap"},
		{"queue-error", "hang", "GO close signal reap"},
		{"invalid-event", "hang", "GO close signal reap"},
		{"exit-seen", "hang", "GO close signal reap"},
		{"wait-error", "hang", "GO close observe signal reap"},
		{"pre-go", "preterminal", "signal reap"},
		{"signal-error", "normal", "GO signal reap"},
		{"success", "normal", "GO signal reap"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			order := ""
			sent, signalled := false, false
			res, err := parentFixture(t, tc.mode, func(o *guardianParentOps) {
				o.onGo = func() {
					sent = true
					order += "GO "
					switch tc.name {
					case "cancel", "close-error", "wait-error":
						cancel()
					}
				}
				o.closeFile = func(f *os.File) error {
					if sent && !signalled {
						flags, err := unix.FcntlInt(f.Fd(), unix.F_GETFL, 0)
						if err != nil || flags&unix.O_ACCMODE != unix.O_WRONLY {
							t.Error("expected control writer", err)
						}
						order += "close "
						if tc.name == "close-error" {
							_ = f.Close()
							return unix.EIO
						}
					}
					return f.Close()
				}
				var leader uint64
				o.kevent = func(kq int, changes, events []unix.Kevent_t, timeout *unix.Timespec) (int, error) {
					if len(changes) > 0 {
						leader = changes[0].Ident
					} else if timeout.Nano() > 0 {
						order += "observe "
						if tc.name == "wait-error" {
							return -1, unix.EBADF
						}
						return 0, nil
					} else if sent && !signalled {
						switch tc.name {
						case "queue-error":
							return -1, unix.EBADF
						case "invalid-event":
							return 1, nil
						case "exit-seen":
							events[0] = unix.Kevent_t{Ident: leader, Filter: unix.EVFILT_PROC, Fflags: unix.NOTE_EXIT}
							return 1, nil
						}
					}
					return unix.Kevent(kq, changes, events, timeout)
				}
				o.signal = func(pid int, sig syscall.Signal) error {
					order += "signal "
					if signalled || leader <= 1 || pid != -int(leader) || sig != unix.SIGKILL {
						t.Error("unexpected group signal")
						return unix.EINVAL
					}
					signalled = true
					err := unix.Kill(pid, sig)
					if tc.name == "signal-error" {
						return unix.EPERM
					}
					return err
				}
				o.beforeReap = func(int) { order += "reap" }
			}, ctx, 2*time.Second)
			if order != tc.order {
				t.Errorf("cleanup order %q, want %q", order, tc.order)
			}
			if tc.name == "success" {
				if err != nil || !res.settled || res.code != 0 {
					t.Fatal("success refused", err)
				}
			} else if err == nil || res.settled || len(res.out) != 0 {
				t.Fatal("refusal promoted")
			}
		})
	}
}

func TestGuardianExitWaitCutoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		calls := 0
		interrupted := func(_ int, _, _ []unix.Kevent_t, timeout *unix.Timespec) (int, error) {
			calls++
			if calls > 3 || time.Duration(timeout.Nano()) != time.Until(start.Add(100*time.Millisecond)) {
				t.Fatal("exit observation restarted its allowance")
			}
			time.Sleep(min(40*time.Millisecond, time.Duration(timeout.Nano())))
			return -1, unix.EINTR
		}
		waitForGuardianExit(-1, interrupted, start.Add(100*time.Millisecond))
		if calls != 3 || time.Since(start) != 100*time.Millisecond {
			t.Fatal("interrupted exit observation", calls, time.Since(start))
		}
	})
}
