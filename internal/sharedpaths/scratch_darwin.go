package sharedpaths

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

type scratch struct {
	path        string
	dir, parent *os.File
	id          fileStamp
	name        string
	files       map[string]fileStamp
	dirs        map[string]fileStamp
	mutable     map[string]bool
}

func newScratch(a *acquisition, roots []string) (s *scratch, err error) {
	const parentPath = "/private/tmp"
	for _, r := range roots {
		if below(parentPath, r) || below(r, parentPath+"/fc3-") {
			return nil, errUnavailable
		}
	}
	p, e := a.openDir(parentPath)
	if e != nil {
		return nil, e
	}
	var nonce [16]byte
	if _, e = rand.Read(nonce[:]); e != nil {
		_ = p.Close()
		return nil, errUnavailable
	}
	name := "fc3-" + hex.EncodeToString(nonce[:])
	if unix.Mkdirat(int(p.Fd()), name, 0700) != nil {
		_ = p.Close()
		return nil, errUnavailable
	}
	s = &scratch{path: filepath.Join(parentPath, name), parent: p, name: name, files: map[string]fileStamp{}, dirs: map[string]fileStamp{}, mutable: map[string]bool{}}
	fd, e := unix.Openat(int(p.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if e != nil { // No acquired identity: retain the directory, never delete by name.
		_ = p.Close()
		return nil, errUnavailable
	}
	s.dir = os.NewFile(uintptr(fd), s.path)
	s.id, e = fdStat(s.dir)
	if e != nil || s.id.mode&0777 != 0700 {
		_ = s.dir.Close()
		_ = p.Close()
		return nil, errUnavailable
	}
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Uid != uint32(os.Getuid()) {
		_ = s.dir.Close()
		_ = p.Close()
		return nil, errUnavailable
	}
	return s, nil
}
func writeComplete(w io.Writer, raw []byte) error {
	for len(raw) > 0 {
		n, e := w.Write(raw)
		if e != nil || n <= 0 || n > len(raw) {
			return errUnavailable
		}
		raw = raw[n:]
	}
	return nil
}
func (s *scratch) check() error {
	got, e := fdStat(s.dir)
	var st unix.Stat_t
	if e != nil || !sameIdentity(s.id, got) || unix.Fstatat(int(s.parent.Fd()), s.name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || !sameIdentity(s.id, stamp(st)) {
		return errUnavailable
	}
	return nil
}
func (s *scratch) create(name string, raw []byte, mtime *fileStamp) (err error) {
	if s.check() != nil || !validPath(name) || filepath.Base(name) != name {
		return errUnavailable
	}
	fd, e := unix.Openat(int(s.dir.Fd()), name, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if e != nil {
		return errUnavailable
	}
	f := os.NewFile(uintptr(fd), name)
	defer func() {
		if f.Close() != nil {
			err = errUnavailable
		}
	}()
	id, e := fdStat(f)
	if e != nil {
		return errUnavailable
	}
	s.files[name] = id
	if writeComplete(f, raw) != nil {
		return errUnavailable
	}
	if mtime != nil {
		// Nanosecond descriptor-relative utimensat on the exclusive owned entry;
		// verify both the still-open file and its parent/name before any Git access.
		ts := []unix.Timespec{{Sec: mtime.sec, Nsec: mtime.nsec}, {Sec: mtime.sec, Nsec: mtime.nsec}}
		if unix.UtimesNanoAt(int(s.dir.Fd()), name, ts, unix.AT_SYMLINK_NOFOLLOW) != nil {
			return errUnavailable
		}
	}
	after, e := fdStat(f)
	if e != nil || !sameIdentity(id, after) || after.size != int64(len(raw)) {
		return errUnavailable
	}
	if mtime != nil && (after.sec != mtime.sec || after.nsec != mtime.nsec) {
		return errUnavailable
	}
	s.files[name] = after
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		return errUnavailable
	}
	check, e := io.ReadAll(io.LimitReader(f, int64(len(raw))+1))
	if e != nil || !bytes.Equal(raw, check) {
		return errUnavailable
	}
	return s.verify(name, raw)
}
func (s *scratch) verify(name string, raw []byte) (err error) {
	if s.check() != nil {
		return errUnavailable
	}
	fd, e := unix.Openat(int(s.dir.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if e != nil {
		return errUnavailable
	}
	f := os.NewFile(uintptr(fd), name)
	defer func() {
		if f.Close() != nil {
			err = errUnavailable
		}
	}()
	before, e := fdStat(f)
	if e != nil || before != s.files[name] || before.mode&unix.S_IFMT != unix.S_IFREG {
		return errUnavailable
	}
	b, e := io.ReadAll(io.LimitReader(f, int64(len(raw))+1))
	after, ae := fdStat(f)
	if e != nil || ae != nil || before != after || !bytes.Equal(b, raw) {
		return errUnavailable
	}
	var st unix.Stat_t
	if unix.Fstatat(int(s.dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || stamp(st) != before {
		return errUnavailable
	}
	return nil
}
func (s *scratch) mkdir(name string) error {
	if s.check() != nil || unix.Mkdirat(int(s.dir.Fd()), name, 0700) != nil {
		return errUnavailable
	}
	var st unix.Stat_t
	if unix.Fstatat(int(s.dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != uint32(os.Getuid()) {
		return errUnavailable
	}
	s.dirs[name] = stamp(st)
	return nil
}
func (s *scratch) empty(name string) (err error) {
	if s.check() != nil {
		return errUnavailable
	}
	fd, e := unix.Openat(int(s.dir.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if e != nil {
		return errUnavailable
	}
	f := os.NewFile(uintptr(fd), name)
	defer func() {
		if f.Close() != nil {
			err = errUnavailable
		}
	}()
	got, e := fdStat(f)
	if e != nil || got != s.dirs[name] {
		return errUnavailable
	}
	rows, e := f.Readdirnames(1)
	if e != io.EOF || len(rows) != 0 {
		return errUnavailable
	}
	return nil
}

// cleanup only removes the bounded known inventory after directory ownership
// and every entry's type/identity are verified. Unexpected entries (including a
// leaked Git index lock), substitution or inspection errors retain scratch.
func (s *scratch) cleanup() (err error) {
	defer func() {
		if s.dir.Close() != nil {
			err = errUnavailable
		}
		if s.parent.Close() != nil {
			err = errUnavailable
		}
	}()
	if s.check() != nil {
		return errUnavailable
	}
	if _, e := s.dir.Seek(0, io.SeekStart); e != nil {
		return errUnavailable
	}
	count := 0
	for {
		names, e := s.dir.Readdirnames(1)
		if len(names) > 0 {
			count++
			n := names[0]
			if count > len(s.files)+len(s.dirs) {
				return errUnavailable
			}
			var st unix.Stat_t
			if unix.Fstatat(int(s.dir.Fd()), n, &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
				return errUnavailable
			}
			if want, ok := s.files[n]; ok {
				if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Uid != uint32(os.Getuid()) || (!s.mutable[n] && !sameIdentity(want, stamp(st))) {
					return errUnavailable
				}
			} else if want, ok := s.dirs[n]; ok {
				if stamp(st) != want || s.empty(n) != nil {
					return errUnavailable
				}
			} else {
				return errUnavailable
			}
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return errUnavailable
		}
	}
	if count != len(s.files)+len(s.dirs) {
		return errUnavailable
	}
	for n := range s.files {
		if unix.Unlinkat(int(s.dir.Fd()), n, 0) != nil {
			return errUnavailable
		}
	}
	for n := range s.dirs {
		if unix.Unlinkat(int(s.dir.Fd()), n, unix.AT_REMOVEDIR) != nil {
			return errUnavailable
		}
	}
	if s.check() != nil || unix.Unlinkat(int(s.parent.Fd()), s.name, unix.AT_REMOVEDIR) != nil {
		return errUnavailable
	}
	return nil
}
