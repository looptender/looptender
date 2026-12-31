//go:build !windows

package snapshot

import "os"

func Open(path string) (*os.File, error) { return OpenRegular(path) }

func Replace(source, target string) error { return os.Rename(source, target) }

func ReplaceStrict(source, target string) error { return os.Rename(source, target) }

func OpenRecord(path string) (*os.File, error) { return OpenRegular(path) }

func Lstat(path string) (os.FileInfo, error) { return os.Lstat(path) }

func Stat(path string) (os.FileInfo, error) { return os.Stat(path) }

func LstatRecord(path string) (os.FileInfo, error) { return os.Lstat(path) }

func Remove(path string) error { return os.Remove(path) }

func ReplaceAtomic(source, target string) error { return os.Rename(source, target) }
