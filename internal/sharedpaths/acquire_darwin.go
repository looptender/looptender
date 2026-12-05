package sharedpaths

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

type fileStamp struct {
	dev       int32
	ino       uint64
	mode      uint16
	size      int64
	sec, nsec int64
}

func stamp(s unix.Stat_t) fileStamp {
	return fileStamp{s.Dev, s.Ino, s.Mode, s.Size, s.Mtim.Sec, s.Mtim.Nsec}
}
func sameIdentity(a, b fileStamp) bool { return a.dev == b.dev && a.ino == b.ino && a.mode == b.mode }

type observation struct {
	meta    fileStamp
	absent  bool
	hash    [32]byte
	content bool
	limit   int
}
type acquisition struct {
	cleanupFailed bool
	closeFileFn   func(*os.File) error
	closeFDFn     func(int) error
	b             budget
	observations  map[string]observation
	parents       map[string]fileStamp
}

func newAcquisition(b budget) *acquisition {
	return &acquisition{b: b, observations: map[string]observation{}, parents: map[string]fileStamp{}}
}

// openDir authenticates every component without following symlinks. Ancestors
// bind identity/mode rather than unrelated directory times. Selected directories
// and entries have separate full observations. No pathname resolution promise
// extends beyond these cooperative closing brackets.
func (a *acquisition) openDir(path string) (f *os.File, err error) {
	if a.b.check() != nil || !filepath.IsAbs(path) || filepath.Clean(path) != path || len(path) > maxPathBytes {
		return nil, errUnavailable
	}
	fd, e := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if e != nil {
		return nil, errUnavailable
	}
	defer func() {
		if fd >= 0 {
			if e := a.closeFD(fd); e != nil {
				err = errCleanupUnknown
			}
			if err != nil && f != nil {
				_ = a.closeFile(f)
				f = nil
			}
		}
	}()
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if path == "/" {
		parts = nil
	}
	if len(parts) > 128 {
		return nil, errUnavailable
	}
	cur := "/"
	for i := 0; i <= len(parts); i++ {
		var st unix.Stat_t
		if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR {
			return nil, errUnavailable
		}
		got := stamp(st)
		if old, ok := a.parents[cur]; ok && !sameIdentity(old, got) {
			return nil, errUnavailable
		}
		a.parents[cur] = got
		if i == len(parts) {
			break
		}
		if a.b.check() != nil {
			return nil, errUnavailable
		}
		next, e := unix.Openat(fd, parts[i], unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
		if e != nil {
			return nil, errUnavailable
		}
		e = a.closeFD(fd)
		fd = next
		if e != nil {
			return nil, errUnavailable
		}
		cur = filepath.Join(cur, parts[i])
	}
	f = os.NewFile(uintptr(fd), path)
	fd = -1
	return f, nil
}
func fdStat(f *os.File) (fileStamp, error) {
	var s unix.Stat_t
	if unix.Fstat(int(f.Fd()), &s) != nil {
		return fileStamp{}, errUnavailable
	}
	return stamp(s), nil
}
func (a *acquisition) observe(path string, limit int, read bool) (data []byte, out observation, err error) {
	if a.b.check() != nil {
		return nil, out, errUnavailable
	}
	parent, e := a.openDir(filepath.Dir(path))
	if e != nil {
		return nil, out, e
	}
	defer func() {
		if a.closeFile(parent) != nil {
			err = errCleanupUnknown
			data = nil
		}
	}()
	name := filepath.Base(path)
	var st unix.Stat_t
	e = unix.Fstatat(int(parent.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(e, unix.ENOENT) {
		out.absent = true
		return nil, out, nil
	}
	if e != nil {
		return nil, out, errUnavailable
	}
	out.meta = stamp(st)
	out.limit = limit
	out.content = read
	if !read {
		return nil, out, nil
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Size < 0 || st.Size > int64(limit) {
		return nil, out, errUnavailable
	}
	fd, e := unix.Openat(int(parent.Fd()), name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if e != nil {
		return nil, out, errUnavailable
	}
	f := os.NewFile(uintptr(fd), path)
	defer func() {
		if a.closeFile(f) != nil {
			err = errCleanupUnknown
			data = nil
		}
	}()
	before, e := fdStat(f)
	if e != nil || before != out.meta {
		return nil, out, errUnavailable
	}
	data, e = io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if e != nil || len(data) > limit || int64(len(data)) != before.size {
		return nil, out, errUnavailable
	}
	after, e := fdStat(f)
	var end unix.Stat_t
	if e != nil || before != after || unix.Fstatat(int(parent.Fd()), name, &end, unix.AT_SYMLINK_NOFOLLOW) != nil || stamp(end) != before || a.b.check() != nil {
		return nil, out, errUnavailable
	}
	out.hash = sha256.Sum256(data)
	return data, out, nil
}
func (a *acquisition) remember(path string, limit int, read bool) ([]byte, observation, error) {
	data, o, e := a.observe(path, limit, read)
	if e != nil {
		return nil, o, e
	}
	if old, ok := a.observations[path]; ok && old != o {
		return nil, o, errUnavailable
	}
	a.observations[path] = o
	return data, o, nil
}
func (a *acquisition) read(path string, limit int) ([]byte, error) {
	b, o, e := a.remember(path, limit, true)
	if e != nil || o.absent {
		return nil, errUnavailable
	}
	return b, nil
}
func (a *acquisition) absent(path string) error {
	_, o, e := a.remember(path, 0, false)
	if e != nil || !o.absent {
		return errUnavailable
	}
	return nil
}
func (a *acquisition) directory(path string) (fileStamp, error) {
	_, o, e := a.remember(path, 0, false)
	if e != nil || o.absent || o.meta.mode&unix.S_IFMT != unix.S_IFDIR {
		return fileStamp{}, errUnavailable
	}
	return o.meta, nil
}
func (a *acquisition) closeBracket() error {
	// Copy the keys: observe re-authenticates parent chains but doesn't add files.
	for p, want := range a.observations {
		_, got, e := a.observe(p, want.limit, want.content)
		if e != nil || got != want {
			return errUnavailable
		}
	}
	for p, want := range a.parents {
		f, e := a.openDir(p)
		if e != nil {
			return e
		}
		got, e := fdStat(f)
		ce := a.closeFile(f)
		if e != nil || ce != nil || !sameIdentity(want, got) {
			return errUnavailable
		}
	}
	return a.b.check()
}
func pointer(raw []byte) (string, error) {
	if len(raw) == 0 || len(raw) > 4096 || bytes.IndexByte(raw, 0) >= 0 {
		return "", errUnavailable
	}
	s := strings.TrimSuffix(string(raw), "\n")
	if strings.ContainsAny(s, "\r\n") || s == "" {
		return "", errUnavailable
	}
	return s, nil
}
func resolvePointer(base, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(base, p)
}

// Per-acquisition close seams retain uncertainty even when an intermediate
// profile/association check returns its existing opaque unavailable error.
func (a *acquisition) closeFile(f *os.File) error {
	var e error
	if a.closeFileFn != nil {
		e = a.closeFileFn(f)
	} else {
		e = f.Close()
	}
	if e != nil {
		a.cleanupFailed = true
	}
	return e
}
func (a *acquisition) closeFD(fd int) error {
	var e error
	if a.closeFDFn != nil {
		e = a.closeFDFn(fd)
	} else {
		e = unix.Close(fd)
	}
	if e != nil {
		a.cleanupFailed = true
	}
	return e
}
