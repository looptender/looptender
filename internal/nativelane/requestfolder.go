package nativelane

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/looptender/looptender/internal/snapshot"
)

var (
	ErrFolderRecord   = errors.New("the lanes record could not be read")
	ErrFolderReserved = errors.New("a lane of this loop is named requests or refused")
	ErrFolderNotOwn   = errors.New("it, or the folder that holds it, is a link or not a folder")
	ErrFolderHolds    = errors.New("it holds something other than requests")
	ErrFolderUnread   = errors.New("it could not be read")
)

func CheckRequestFolder(stateDir string) error {
	f, _, err := Load(stateDir)
	switch {
	case err != nil:
		return ErrFolderRecord
	case f.HasReservedLane():
		return ErrFolderReserved
	}
	for _, p := range []string{Dir(stateDir), RequestsDir(stateDir)} {
		fi, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			return ErrNoRequestFolder
		}
		if err != nil {
			return ErrFolderUnread
		}
		if !fi.IsDir() {
			return ErrFolderNotOwn
		}
	}
	if f.Enabled {
		return nil
	}
	return holdsOnlyRequests(stateDir)
}

func PrepareRequestFolder(stateDir string) (string, error) {
	err := CheckRequestFolder(stateDir)
	if errors.Is(err, ErrNoRequestFolder) {
		if err = EnsureRequestsDir(stateDir); err == nil {
			err = CheckRequestFolder(stateDir)
		}
	}
	if err != nil {
		return "", err
	}
	return RequestsDir(stateDir), EnsureRequestsDir(stateDir)
}

func holdsOnlyRequests(stateDir string) error {
	root, err := openRequests(stateDir)
	if err != nil {
		return ErrFolderUnread
	}
	defer root.Close()
	d, err := root.Open(".")
	if err != nil {
		return ErrFolderUnread
	}
	defer d.Close()
	entries, err := d.ReadDir(maxDirEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return ErrFolderUnread
	}
	if len(entries) > maxDirEntries {
		return ErrFolderHolds
	}
	for _, e := range entries {
		n := e.Name()
		if !e.Type().IsRegular() || n != AwaitRequestName && n != CompletionRequestName && !strings.HasPrefix(n, ".tmp-") {
			return ErrFolderHolds
		}
	}
	return nil
}

func requestsDirIsOwn(stateDir string) error {
	fi, err := os.Lstat(RequestsDir(stateDir))
	if errors.Is(err, fs.ErrNotExist) || err == nil && fi.IsDir() {
		return nil
	}
	if err != nil {
		return err
	}
	return errors.New("native lanes: the request folder is a link or not a folder")
}

func openRequests(stateDir string) (*os.Root, error) {
	p := RequestsDir(stateDir)
	seen, err := snapshot.Lstat(p)
	if err != nil {
		return nil, err
	}
	if !seen.IsDir() {
		return nil, errors.New("native lanes: the request folder is a link or not a folder")
	}
	root, err := os.OpenRoot(p)
	if err != nil {
		return nil, err
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(seen, opened) {
		root.Close()
		return nil, errors.New("native lanes: the request folder changed while it was opened")
	}
	return root, nil
}

func removeRequest(stateDir, name string) error {
	root, err := openRequests(stateDir)
	if err != nil {
		return err
	}
	defer root.Close()
	return root.Remove(name)
}

func listRequests(stateDir string) ([]entry, int, error) {
	if err := requestsDirIsOwn(stateDir); err != nil {
		return nil, 0, err
	}
	return listEntries(RequestsDir(stateDir), true)
}
