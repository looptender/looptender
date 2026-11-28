package lock

import (
	"errors"
	"os"
)

var errEvidence = errors.New("diagnostic file identity unavailable")

// Evidence retains an existing native identity. It creates nothing, takes no
// locks and never follows a final symlink. Content reads may update OS atime.
// Supported local filesystems are deliberately restricted by platform.
type Evidence struct {
	f              *os.File
	path, identity string
	directory      bool
}

func OpenEvidence(path string, directory bool) (*Evidence, error) {
	return openEvidenceWith(path, directory, openEvidence)
}
func openEvidenceWith(path string, directory bool, open func(string) (*os.File, error)) (*Evidence, error) {
	before, err := os.Lstat(path)
	if err != nil || (directory && !before.IsDir()) || (!directory && !before.Mode().IsRegular()) {
		return nil, errEvidence
	}
	f, err := open(path)
	if err != nil {
		return nil, errEvidence
	}
	info, err := f.Stat()
	if err != nil || !os.SameFile(before, info) || (directory && !info.IsDir()) || (!directory && !info.Mode().IsRegular()) {
		f.Close()
		return nil, errEvidence
	}
	id, err := nativeIdentity(f)
	if err != nil {
		f.Close()
		return nil, errEvidence
	}
	after, err := os.Lstat(path)
	if err != nil || !os.SameFile(info, after) {
		f.Close()
		return nil, errEvidence
	}
	return &Evidence{f: f, path: path, identity: id, directory: directory}, nil
}
func (e *Evidence) Identity() string { return e.identity }
func (e *Evidence) File() *os.File   { return e.f }
func (e *Evidence) Close() error     { return e.f.Close() }
func (e *Evidence) Unchanged() bool {
	current, err := OpenEvidence(e.path, e.directory)
	if err != nil {
		return false
	}
	defer current.Close()
	return current.identity == e.identity
}

// PrivateRegular checks the endpoint secret's local-user file boundary.
func (e *Evidence) PrivateRegular() bool { return privateEvidence(e.f) }
