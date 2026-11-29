// Package textfile reads bounded regular files without transforming their bytes.
// Callers own text validation and user-facing policy. A successful read is not an
// immutable snapshot of a file another process may be changing in place.
package textfile

import (
	"errors"
	"io"
	"os"
)

// Errors contain neither the input path nor underlying filesystem error text.
// Callers can distinguish failures with errors.Is, including a close failure
// accompanying another failure.
var (
	ErrInvalidLimit = errors.New("invalid file read limit")
	ErrUnsupported  = errors.New("regular file reader unsupported on this platform")
	ErrOpen         = errors.New("cannot open input file")
	ErrStat         = errors.New("cannot inspect input file")
	ErrNotRegular   = errors.New("input is not a regular file")
	ErrTooLarge     = errors.New("input file exceeds byte limit")
	ErrRead         = errors.New("cannot read input file")
	ErrClose        = errors.New("cannot close input file")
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

func readRegular(path string, maxBytes int64, open func(string) (inputFile, error)) (data []byte, err error) {
	// Leave room for the sentinel byte in both int64 and the allocation's int.
	if maxBytes <= 0 || maxBytes >= int64(^uint(0)>>1) {
		return nil, ErrInvalidLimit
	}
	f, err := open(path)
	if err != nil {
		return nil, err
	}
	defer func() {
		if f.Close() != nil {
			data = nil
			err = errors.Join(err, ErrClose)
		}
	}()
	info, err := f.Stat()
	if err != nil || info == nil || info.Size() < 0 {
		return nil, ErrStat
	}
	if !info.Mode().IsRegular() {
		return nil, ErrNotRegular
	}
	if info.Size() > maxBytes {
		return nil, ErrTooLarge
	}
	data, err = io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, ErrRead
	}
	if int64(len(data)) > maxBytes {
		return nil, ErrTooLarge
	}
	return data, nil
}
