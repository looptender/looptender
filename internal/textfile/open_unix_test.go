//go:build unix

package textfile

import (
	"errors"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"testing"
)

func TestUnixAcquisitionFlagsAndReplacement(t *testing.T) {
	for _, directory := range []bool{false, true} {
		d := t.TempDir()
		p := filepath.Join(d, "task")
		if e := os.WriteFile(p, []byte("old"), 0600); e != nil {
			t.Fatal(e)
		}
		calls := 0
		b, e := readRegular(p, 16, func(path string) (inputFile, error) {
			return openUnix(path, func(name string, flags int, mode uint32) (int, error) {
				calls++
				if name != p || flags != unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC || mode != 0 {
					t.Fatal("unsafe acquisition flags")
				}
				// Replace the path at acquisition, never open a special file. The fake
				// descriptor cases separately model a pipe/device substitution.
				if e := os.Remove(name); e != nil {
					t.Fatal(e)
				}
				if directory {
					if e := os.Mkdir(name, 0700); e != nil {
						t.Fatal(e)
					}
				} else {
					if e := os.WriteFile(name, []byte("new"), 0600); e != nil {
						t.Fatal(e)
					}
				}
				fd, e := unix.Open(name, flags, mode)
				if e == nil {
					status, e := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
					if e != nil || status&unix.O_NONBLOCK == 0 {
						unix.Close(fd)
						t.Fatal("nonblock not retained")
					}
					descriptor, e := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
					if e != nil || descriptor&unix.FD_CLOEXEC == 0 {
						unix.Close(fd)
						t.Fatal("descriptor inheritable")
					}
				}
				return fd, e
			})
		})
		if directory {
			if b != nil || !errors.Is(e, ErrNotRegular) {
				t.Fatal("substituted directory read")
			}
		} else if e != nil || string(b) != "new" {
			t.Fatal("new acquired regular file not read")
		}
		if calls != 1 {
			t.Fatal("multiple path opens")
		}
	}
}

func TestUnixOpenErrorIsPrivate(t *testing.T) {
	f, e := openUnix("fictional", func(string, int, uint32) (int, error) { return -1, errors.New("private filesystem error") })
	if f != nil || !errors.Is(e, ErrOpen) || e.Error() != "cannot open input file" {
		t.Fatal("raw acquisition error exposed")
	}
}
