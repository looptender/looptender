package servicebudget

// Linux binding; native qualification remains required for deployment.
import (
	"errors"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"runtime"
	"strings"
)

const scheme = "linux-boottime-bootid-thread-zero-timens-v2"

func boundedProc(path string, limit int) (string, error) {
	f, e := os.Open(path)
	if e != nil {
		return "", unknown
	}
	b, e := io.ReadAll(io.LimitReader(f, int64(limit+1)))
	ce := f.Close()
	if e != nil || ce != nil || len(b) > limit {
		return "", unknown
	}
	return string(b), nil
}
func boot() (string, error) {
	s, e := boundedProc("/proc/sys/kernel/random/boot_id", 37)
	return strings.TrimSuffix(s, "\n"), e
}
func elapsed() (int64, int64, error) {
	var t unix.Timespec
	e := unix.ClockGettime(unix.CLOCK_BOOTTIME, &t)
	return t.Sec, t.Nsec, e
}

func openNamespacePair() (namespacePair, error) {
	current, e := os.Open("/proc/thread-self/ns/time")
	if e != nil {
		return namespacePair{}, unknown
	}
	children, e := os.Open("/proc/thread-self/ns/time_for_children")
	if e != nil {
		_ = current.Close()
		return namespacePair{}, unknown
	}
	closeBoth := func() error { return errors.Join(children.Close(), current.Close()) }
	var a, b unix.Stat_t
	if unix.Fstat(int(current.Fd()), &a) != nil || unix.Fstat(int(children.Fd()), &b) != nil {
		_ = closeBoth()
		return namespacePair{}, unknown
	}
	return namespacePair{namespaceID{uint64(a.Dev), uint64(a.Ino)}, namespaceID{uint64(b.Dev), uint64(b.Ino)}, closeBoth}, nil
}
func platformSample() (Sample, error) {
	return namespaceSample(namespaceOps{
		pin:  func() func() { runtime.LockOSThread(); return runtime.UnlockOSThread },
		pair: openNamespacePair,
		offsets: func() (string, error) {
			link, e := os.Readlink("/proc/thread-self")
			if e != nil {
				return "", unknown
			}
			path, e := offsetsPath(link)
			if e != nil {
				return "", unknown
			}
			return boundedProc(path, 256)
		},
		clock: func() (Sample, error) { return sample(boot, elapsed, scheme) },
	})
}
