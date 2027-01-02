package textfile

import (
	"errors"
	"io"
	"os"
	"runtime"
)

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

func ReadRegular(path string, maxBytes int64) ([]byte, error) {
	return readRegular(path, maxBytes, openRegular)
}

func ReadRegularNoFollow(path string, maxBytes int64) ([]byte, os.FileInfo, error) {
	return readRegularInfo(path, maxBytes, openRegularNoFollow)
}

func ReadPrivateRegularNoFollow(path string, maxBytes int64) ([]byte, os.FileInfo, error) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return nil, nil, ErrUnsupported
	}
	return readRegularInfoChecked(path, maxBytes, openRegularNoFollow, &privateReadChecks{os.Lstat, os.SameFile})
}

func CopyRegularNoFollow(to io.Writer, path string, maxBytes int64) (info os.FileInfo, err error) {
	if maxBytes <= 0 {
		return nil, ErrInvalidLimit
	}
	f, err := openRegularNoFollow(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err = f.Stat()
	switch {
	case err != nil || info == nil:
		return nil, ErrStat
	case !info.Mode().IsRegular():
		return nil, ErrNotRegular
	case info.Size() > maxBytes:
		return nil, ErrTooLarge
	}
	n, err := io.Copy(to, io.LimitReader(f, info.Size()+1))
	if err != nil {
		return nil, ErrRead
	}
	if n != info.Size() {
		return nil, ErrChanged
	}
	return info, nil
}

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
