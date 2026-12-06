package control

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// LoadLocalOwner returns the owner of a tagged local claim. A missing or
// ordinary (BB or ownerless) control record returns nil without error; a
// tagged record that does not decode is an error, never an ownerless loop.
func LoadLocalOwner(dir string) (*LocalOwner, error) {
	f, err := OpenSnapshot(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrLocalControl
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, LocalControlLimit+1))
	if err != nil {
		return nil, ErrLocalControl
	}
	if t := bytes.TrimLeft(raw, " \t\r\n"); len(t) == 0 || t[0] != '[' {
		return nil, nil
	}
	r, err := DecodeLocalControl(raw)
	if err != nil {
		return nil, err
	}
	o := r.Owner
	return &o, nil
}

// LocalAssignmentBindingFor binds assignment evidence to a tagged local
// claim's owner and generation. The claim must name this runtime and the
// canonical configuration; the caller separately checks the configuration
// sources and the presented incarnation.
func LocalAssignmentBindingFor(dir, path, loop string, o LocalOwner) (AssignmentBinding, error) {
	b := AssignmentBinding{Loop: loop, LocalPrincipal: o.Principal, LocalIncarnation: o.Incarnation, Generation: o.Generation}
	if !o.valid() {
		return b, ErrAssignment
	}
	var err error
	if b.Config, err = canonicalPath(path); err != nil || b.Config != o.Coordinator.CanonicalConfig {
		return b, ErrAssignment
	}
	if b.Runtime, err = canonicalPath(dir); err != nil || b.Runtime != o.Coordinator.Runtime {
		return b, ErrAssignment
	}
	g, err := LoadGoal(dir)
	if err != nil || g == nil || g.OwningLoop != loop {
		return b, ErrAssignment
	}
	b.Goal, b.GoalRevision = g.ID, g.Summary().Revision
	if !validAssignmentBinding(b) {
		return b, ErrAssignment
	}
	return b, nil
}

// CheckLocalOwner compares a local binding with the claim on disk. Callers
// hold the control lock, so a replaced claim, a new incarnation or a later
// generation refuses the write.
func CheckLocalOwner(dir string, b AssignmentBinding) error {
	o, err := LoadLocalOwner(dir)
	if err != nil || o == nil || !b.Local() {
		return ErrAssignment
	}
	if o.Principal != b.LocalPrincipal || o.Incarnation != b.LocalIncarnation || o.Generation != b.Generation || o.Coordinator.Runtime != b.Runtime || o.Coordinator.CanonicalConfig != b.Config {
		return ErrAssignment
	}
	return nil
}

func canonicalPath(p string) (string, error) {
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	return filepath.Abs(r)
}
