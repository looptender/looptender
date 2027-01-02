//go:build unix

package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"syscall"

	"github.com/looptender/looptender/internal/goalfiles"
)

const goalFilesOnThisSystem = true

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

func listGoalFolder(folder string) ([]goalFileSeen, []string, error) {
	entries, err := os.ReadDir(folder)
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
		if goalfiles.RichText(name) && len(rich) < goalFilesRichShown {
			rich = append(rich, name)
		}
		if !goalfiles.Counts(name) || !entry.Type().IsRegular() {
			continue
		}
		info, err := os.Lstat(filepath.Join(folder, name))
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
	return out, rich, nil
}

func openGoalFile(folder, name string, flag int) (*os.File, goalFileSeen, string) {
	f, err := os.OpenFile(filepath.Join(folder, name), flag|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, goalFileSeen{}, goalFileGone
	case errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.EMLINK):
		return nil, goalFileSeen{}, goalFileLink
	case err != nil:
		return nil, goalFileSeen{}, goalFileUnread
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, goalFileSeen{}, goalFileUnread
	}
	seen, problem := goalFileSeenOf(name, info)
	if problem == "" && seen.Size > goalfiles.MaxFileBytes {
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

func readGoalFile(folder, name string) ([]byte, goalFileSeen, string) {
	f, seen, problem := openGoalFile(folder, name, os.O_RDONLY)
	if problem != "" {
		return nil, goalFileSeen{}, problem
	}
	defer f.Close()
	content, problem := readGoalFileFrom(f)
	return content, seen, problem
}

func appendGoalFile(folder, name string, device, inode uint64, decide func(content []byte) ([]byte, string)) (goalFileSeen, bool, string) {
	if !folderIsItself(folder) {
		return goalFileSeen{}, false, goalFileLink
	}
	f, seen, problem := openGoalFile(folder, name, os.O_RDWR|os.O_APPEND)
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

func createGoalFolderMarker(folder string, data []byte) error {
	f, err := os.OpenFile(filepath.Join(folder, goalFolderMarker), os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if closed := f.Close(); err == nil {
		err = closed
	}
	return err
}

func readGoalFolderMarker(folder string) ([]byte, error) {
	f, err := os.OpenFile(filepath.Join(folder, goalFolderMarker), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > goalFolderMarkerMax {
		return nil, errGoalFolderMarker
	}
	return io.ReadAll(io.LimitReader(f, goalFolderMarkerMax))
}
