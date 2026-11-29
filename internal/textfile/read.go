// Package textfile reads bounded regular files without transforming their bytes.
// Callers own text validation and user-facing policy. A successful read is not an
// immutable snapshot of a file another process may be changing in place.
package textfile

import (
	"errors"
	"io"
	"os"
	"runtime"
)

// Errors contain neither the input path nor underlying filesystem error text.
// Callers can distinguish failures with errors.Is, including a close failure
// accompanying another failure.
var (
	ErrInvalidLimit = errors.New("invalid file read limit")
	ErrUnsupported  = errors.New("regular file reader unsupported on this platform")
	ErrNotExist     = errors.New("input file not found")
	ErrOpen         = errors.New("cannot open input file")
	ErrStat         = errors.New("cannot inspect input file")
	ErrNotRegular   = errors.New("input is not a regular file")
	ErrTooLarge     = errors.New("input file exceeds byte limit")
	ErrRead         = errors.New("cannot read input file")
	ErrClose        = errors.New("cannot close input file")
	ErrNotPrivate   = errors.New("input file is not private")
	ErrChanged      = errors.New("input file changed during read")
)

type inputFile interface {
	io.Reader
	Stat() (os.FileInfo, error)
	Close() error
}

// ReadRegular follows symlinks to regular files and reads at most maxBytes+1
// bytes. Every failure returns nil bytes, never a usable prefix. Unix opens are
// nonblocking so a FIFO substitution cannot wait for a writer at open. This is
// not a deadline for device, filesystem, metadata or regular-file I/O.
func ReadRegular(path string, maxBytes int64) ([]byte, error) {
	return readRegular(path, maxBytes, openRegular)
}

// ReadRegularNoFollow refuses a final-component symlink and returns metadata
// from the same acquired descriptor. It does not authenticate parent directories
// or prevent another writer from changing/replacing the file after this read.
func ReadRegularNoFollow(path string, maxBytes int64) ([]byte, os.FileInfo, error) {
	return readRegularInfo(path, maxBytes, openRegularNoFollow)
}

// ReadPrivateRegularNoFollow additionally checks descriptor permissions before
// reading and refuses observed descriptor/path drift afterward. It is supported
// on macOS/Linux only; POSIX mode bits do not establish Windows ACL privacy.
// This is cooperative observation, not parent fencing or an atomic snapshot.
func ReadPrivateRegularNoFollow(path string, maxBytes int64) ([]byte, os.FileInfo, error) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return nil, nil, ErrUnsupported
	}
	return readRegularInfoChecked(path, maxBytes, openRegularNoFollow, &privateReadChecks{os.Lstat, os.SameFile})
}

// Per-call seams permit injected descriptor failures without opening devices.
type privateReadChecks struct {
	lstat    func(string) (os.FileInfo, error)
	sameFile func(os.FileInfo, os.FileInfo) bool
}

func acquisitionError(err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return errors.Join(ErrOpen, ErrNotExist)
	}
	return ErrOpen
}

func readRegular(path string, maxBytes int64, open func(string) (inputFile, error)) ([]byte, error) {
	b, _, err := readRegularInfo(path, maxBytes, open)
	return b, err
}

func readRegularInfo(path string, maxBytes int64, open func(string) (inputFile, error)) (data []byte, info os.FileInfo, err error) {
	return readRegularInfoChecked(path, maxBytes, open, nil)
}

func readRegularInfoChecked(path string, maxBytes int64, open func(string) (inputFile, error), private *privateReadChecks) (data []byte, info os.FileInfo, err error) {
	// Leave room for the sentinel byte in both int64 and the allocation's int.
	if maxBytes <= 0 || maxBytes >= int64(^uint(0)>>1) {
		return nil, nil, ErrInvalidLimit
	}
	f, err := open(path)
	if err != nil {
		return nil, nil, err
	}
	defer func() {
		if f.Close() != nil {
			data, info = nil, nil
			err = errors.Join(err, ErrClose)
		}
	}()
	info, err = f.Stat()
	if err != nil || info == nil || info.Size() < 0 {
		return nil, nil, ErrStat
	}
	if !info.Mode().IsRegular() {
		return nil, nil, ErrNotRegular
	}
	if info.Size() > maxBytes {
		return nil, nil, ErrTooLarge
	}
	if private != nil && info.Mode().Perm()&0077 != 0 {
		return nil, nil, ErrNotPrivate
	}
	data, err = io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, nil, ErrRead
	}
	if int64(len(data)) > maxBytes {
		return nil, nil, ErrTooLarge
	}
	if private != nil {
		after, e := f.Stat()
		if e != nil || after == nil {
			return nil, nil, ErrStat
		}
		current, e := private.lstat(path)
		if e != nil || current == nil {
			return nil, nil, ErrStat
		}
		unchanged := func(other os.FileInfo) bool {
			return other.Mode().IsRegular() && other.Mode().Perm()&0077 == 0 &&
				info.Size() == other.Size() && info.ModTime().Equal(other.ModTime()) && private.sameFile(info, other)
		}
		if !unchanged(after) || !unchanged(current) {
			return nil, nil, ErrChanged
		}
	}
	return data, info, nil
}
