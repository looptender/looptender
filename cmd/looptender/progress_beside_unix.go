//go:build unix

package main

import (
	"errors"
	"io"
	"os"
	"syscall"
)

const progressBesideSupported = true

func besideIdentity(info os.FileInfo) (device, inode uint64, links uint64, ok bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, 0, false
	}
	return uint64(st.Dev), uint64(st.Ino), uint64(st.Nlink), true
}

func createProgressBeside(path string, text []byte) (device, inode uint64, made bool, err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return 0, 0, false, err
	}
	info, err := f.Stat()
	if err == nil {
		var ok bool
		if device, inode, _, ok = besideIdentity(info); !ok || inode == 0 {
			err = errors.New("the new file's identity cannot be read")
		}
	}
	if err == nil {
		_, err = progressBesideWrite(f, text)
	}
	if closed := f.Close(); err == nil {
		err = closed
	}
	return device, inode, true, err
}

func progressBesideIsFile(path string, device, inode uint64, owned func([]byte) bool) bool {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > progressBesideMaxBytes {
		return false
	}
	dev, ino, links, ok := besideIdentity(info)
	if !ok || links != 1 || dev != device || ino != inode {
		return false
	}
	old, err := io.ReadAll(io.LimitReader(f, progressBesideMaxBytes))
	return err == nil && owned(old)
}

func rewriteProgressBeside(path string, device, inode uint64, owned func(old []byte) bool, text []byte) string {
	f, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return besideNotFound
	case errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.EMLINK):
		return besideLink
	case err != nil:
		if info, lerr := os.Lstat(path); lerr == nil && !info.Mode().IsRegular() {
			if info.Mode()&os.ModeSymlink != 0 {
				return besideLink
			}
			return besideNotPlain
		}
		return besideNotWritable
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return besideNotWritable
	}
	dev, ino, links, ok := besideIdentity(info)
	switch {
	case !info.Mode().IsRegular() || !ok:
		return besideNotPlain
	case dev != device || ino != inode:
		return besideAnotherFile
	case links != 1 || info.Size() > progressBesideMaxBytes:
		return besideNotPlain
	}
	old, err := io.ReadAll(io.LimitReader(f, progressBesideMaxBytes))
	if err != nil {
		return besideNotWritable
	}
	if !owned(old) {
		return besideLinesChanged
	}
	if string(old) == string(text) {
		return ""
	}
	if _, err := f.WriteAt(text, 0); err != nil {
		return besideNotWritable
	}
	if err := f.Truncate(int64(len(text))); err != nil {
		return besideNotWritable
	}
	return ""
}
