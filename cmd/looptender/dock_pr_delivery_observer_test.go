package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"testing"
)

// Endpoint fixtures opt in explicitly. All legacy treeDigest callers continue
// to use DirEntry.Info; traversal, hash schema and record capture stay shared.
func dockPRObservedTree(t *testing.T, root string) (string, []treeDigestRecord) {
	t.Helper()
	h := sha256.New()
	var records []treeDigestRecord
	treeDigestWriteWithInfo(t, root, h, func(r treeDigestRecord) { records = append(records, r) }, dockPRObservedInfo)
	return fmt.Sprintf("%x", h.Sum(nil)), records
}

type dockPRDirectoryFile interface {
	Stat() (os.FileInfo, error)
	Close() error
}

// The opener must open a directory without following a reparse point. Every
// acquired handle is closed, including stat/type failures. Never fall back.
func dockPRDirectoryMetadata(path string, open func(string) (dockPRDirectoryFile, error)) (os.FileInfo, error) {
	f, err := open(path)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return nil, errors.Join(err, closeErr)
	}
	if info == nil || !info.IsDir() || info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return nil, errors.New("directory metadata type unavailable")
	}
	return info, nil
}

// Keep the strategy signature explicit for source review and parity tests.
var _ func(string, fs.DirEntry) (os.FileInfo, error) = dockPRObservedInfo
