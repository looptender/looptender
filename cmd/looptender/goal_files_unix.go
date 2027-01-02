//go:build unix

package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"sort"
	"syscall"

	"github.com/looptender/looptender/internal/goalfiles"
)

const goalFilesOnThisSystem = true

type goalFolderHandle struct {
	root *os.Root
}

func openGoalFolder(path string) (*goalFolderHandle, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if before.Mode()&os.ModeSymlink != 0 || !before.IsDir() {
		return nil, errGoalFolderMoved
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(before, opened) || !folderIsItself(path) {
		root.Close()
		return nil, errGoalFolderMoved
	}
	return &goalFolderHandle{root: root}, nil
}

func (g *goalFolderHandle) close() {
	g.root.Close()
}

func goalFileSeenOf(name string, info os.FileInfo) (goalFileSeen, string) {
	st, ok := info.Sys().(*syscall.Stat_t)
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		return goalFileSeen{}, goalFileLink
	case !info.Mode().IsRegular() || !ok || st.Ino == 0 || st.Nlink != 1:
		return goalFileSeen{}, goalFileNotPlain
	case int(st.Uid) != os.Getuid():
		return goalFileSeen{}, goalFileOthers
	}
	return goalFileSeen{Name: name, Device: uint64(st.Dev), Inode: uint64(st.Ino), Size: info.Size(), ModTime: info.ModTime().UTC()}, ""
}

func (g *goalFolderHandle) list() ([]goalFileSeen, []string, error) {
	dir, err := g.root.Open(".")
	if err != nil {
		return nil, nil, err
	}
	entries, err := dir.ReadDir(-1)
	dir.Close()
	if err != nil {
		return nil, nil, err
	}
	names := map[string]bool{}
	for _, entry := range entries {
		names[entry.Name()] = true
	}
	var out []goalFileSeen
	var rich []string
	for _, entry := range entries {
		name := entry.Name()
		if goalfiles.RichText(name) {
			rich = append(rich, name)
		}
		if !goalfiles.Counts(name) || !entry.Type().IsRegular() {
			continue
		}
		info, err := g.root.Lstat(name)
		if err != nil {
			continue
		}
		if seen, problem := goalFileSeenOf(name, info); problem == "" {
			seen.Beside = names[goalfiles.ProgressName(name)]
			out = append(out, seen)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	sort.Strings(rich)
	if len(rich) > goalFilesRichShown {
		rich = rich[:goalFilesRichShown]
	}
	return out, rich, nil
}

func (g *goalFolderHandle) stat(name string) (goalFileSeen, string) {
	named, err := g.root.Lstat(name)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return goalFileSeen{}, goalFileGone
	case err != nil:
		return goalFileSeen{}, goalFileUnread
	}
	return goalFileSeenOf(name, named)
}

func (g *goalFolderHandle) open(name string, flag int) (*os.File, goalFileSeen, string) {
	named, err := g.root.Lstat(name)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, goalFileSeen{}, goalFileGone
	case err != nil:
		return nil, goalFileSeen{}, goalFileUnread
	}
	if _, problem := goalFileSeenOf(name, named); problem != "" {
		return nil, goalFileSeen{}, problem
	}
	f, err := g.root.OpenFile(name, flag|syscall.O_NONBLOCK, 0)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, goalFileSeen{}, goalFileGone
	case err != nil:
		return nil, goalFileSeen{}, goalFileUnread
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, goalFileSeen{}, goalFileUnread
	}
	seen, problem := goalFileSeenOf(name, info)
	switch {
	case problem == "" && !os.SameFile(named, info):
		problem = goalFileLink
	case problem == "" && seen.Size > goalfiles.MaxFileBytes:
		problem = goalFileTooLarge
	}
	if problem != "" {
		f.Close()
		return nil, goalFileSeen{}, problem
	}
	return f, seen, ""
}

func readGoalFileFrom(f *os.File) ([]byte, string) {
	content, err := io.ReadAll(io.LimitReader(f, goalfiles.MaxFileBytes+1))
	switch {
	case err != nil:
		return nil, goalFileUnread
	case len(content) > goalfiles.MaxFileBytes:
		return nil, goalFileTooLarge
	}
	return content, ""
}

func (g *goalFolderHandle) read(name string) ([]byte, goalFileSeen, string) {
	f, seen, problem := g.open(name, os.O_RDONLY)
	if problem != "" {
		return nil, goalFileSeen{}, problem
	}
	defer f.Close()
	content, problem := readGoalFileFrom(f)
	return content, seen, problem
}

func (g *goalFolderHandle) append(name string, device, inode uint64, decide func(content []byte) ([]byte, string)) (goalFileSeen, bool, string) {
	f, seen, problem := g.open(name, os.O_RDWR|os.O_APPEND)
	if problem != "" {
		return goalFileSeen{}, false, problem
	}
	defer f.Close()
	if seen.Device != device || seen.Inode != inode {
		return goalFileSeen{}, false, goalFileAnother
	}
	content, problem := readGoalFileFrom(f)
	if problem != "" {
		return goalFileSeen{}, false, problem
	}
	add, problem := decide(content)
	if problem != "" || len(add) == 0 {
		return seen, false, problem
	}
	if len(content)+len(add) > goalfiles.MaxFileBytes {
		return seen, false, goalFileTooLarge
	}
	if _, err := goalFileWrite(f, add); err != nil {
		return seen, false, goalFileNotWritten
	}
	info, err := f.Stat()
	if err != nil {
		return seen, true, goalFileChangedInWrite
	}
	after, problem := goalFileSeenOf(name, info)
	if problem != "" {
		return seen, true, goalFileChangedInWrite
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return after, true, goalFileChangedInWrite
	}
	now, problem := readGoalFileFrom(f)
	if problem != "" || !bytes.Equal(now, append(append([]byte(nil), content...), add...)) {
		return after, true, goalFileChangedInWrite
	}
	return after, true, ""
}

func (g *goalFolderHandle) createMarker(data []byte) error {
	f, err := g.root.OpenFile(goalFolderMarker, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if closed := f.Close(); err == nil {
		err = closed
	}
	return err
}

func (g *goalFolderHandle) readMarker() ([]byte, error) {
	named, err := g.root.Lstat(goalFolderMarker)
	if err != nil {
		return nil, err
	}
	if !named.Mode().IsRegular() || named.Size() > goalFolderMarkerMax {
		return nil, errGoalFolderMarker
	}
	f, err := g.root.OpenFile(goalFolderMarker, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || !os.SameFile(named, info) || info.Size() > goalFolderMarkerMax {
		return nil, errGoalFolderMarker
	}
	return io.ReadAll(io.LimitReader(f, goalFolderMarkerMax))
}
