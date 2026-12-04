package sharedpaths

import (
	"golang.org/x/sys/unix"
	"path/filepath"
	"strings"
)

type repository struct {
	work, admin, common, head string
	commonID                  fileStamp
}

func (a *acquisition) associate(work string) (repository, error) {
	r := repository{work: work}
	if _, e := a.directory(work); e != nil {
		return r, e
	}
	git := filepath.Join(work, ".git")
	_, o, e := a.remember(git, 0, false)
	if e != nil || o.absent {
		return r, errUnavailable
	}
	switch o.meta.mode & unix.S_IFMT {
	case unix.S_IFDIR:
		r.admin = git
		r.common = git
	case unix.S_IFREG:
		// Upgrade the metadata-only observation to a byte-bound pointer.
		old := a.observations[git]
		b, readObservation, e := a.observe(git, 4096, true)
		if e != nil || readObservation.absent || readObservation.meta != old.meta || (old.content && readObservation != old) {
			return r, errUnavailable
		}
		a.observations[git] = readObservation
		if e != nil {
			return r, e
		}
		s, e := pointer(b)
		if e != nil || !strings.HasPrefix(s, "gitdir: ") {
			return r, errUnavailable
		}
		r.admin = resolvePointer(work, strings.TrimPrefix(s, "gitdir: "))
		if _, e = a.directory(r.admin); e != nil {
			return r, e
		}
		b, e = a.read(filepath.Join(r.admin, "commondir"), 4096)
		if e != nil {
			return r, e
		}
		s, e = pointer(b)
		if e != nil {
			return r, e
		}
		r.common = resolvePointer(r.admin, s)
		rel, e := filepath.Rel(filepath.Join(r.common, "worktrees"), r.admin)
		if e != nil || !validPath(rel) || strings.Contains(rel, "/") {
			return r, errUnavailable
		}
		b, e = a.read(filepath.Join(r.admin, "gitdir"), 4096)
		if e != nil {
			return r, e
		}
		s, e = pointer(b)
		if e != nil || resolvePointer(r.admin, s) != git {
			return r, errUnavailable
		}
	default:
		return r, errUnavailable
	}
	r.commonID, e = a.directory(r.common)
	if e != nil {
		return r, e
	}
	for _, p := range []string{"shallow", "config.worktree", "info/attributes", "info/sparse-checkout", "objects/info/alternates", "objects/info/http-alternates", "refs/replace"} {
		// Parent absence is handled separately: optional standard info directories
		// are normally present; a missing parent is conservative unavailable.
		if e = a.optionalAbsent(filepath.Join(r.common, p)); e != nil {
			return r, e
		}
	}
	if r.admin != r.common {
		if e = a.absent(filepath.Join(r.admin, "config.worktree")); e != nil {
			return r, e
		}
	}
	if e = a.absent(filepath.Join(r.admin, "index.lock")); e != nil {
		return r, e
	}
	raw, e := a.read(filepath.Join(r.admin, "HEAD"), 4096)
	if e != nil {
		return r, e
	}
	s, e := pointer(raw)
	if e != nil || !strings.HasPrefix(s, "ref: refs/heads/") {
		return r, errUnavailable
	}
	ref := strings.TrimPrefix(s, "ref: ")
	if !validPath(ref) || strings.ContainsAny(ref, " ~^:?*[\\") || strings.Contains(ref, "..") || strings.HasSuffix(ref, ".lock") {
		return r, errUnavailable
	}
	raw, e = a.read(filepath.Join(r.common, ref), 4096)
	if e != nil {
		return r, e
	}
	r.head, e = pointer(raw)
	if e != nil || !oid(r.head) {
		return r, errUnavailable
	}
	return r, nil
}
func (a *acquisition) optionalAbsent(path string) error {
	// Inspect explicit ancestors only; no admin-directory enumeration.
	parent := filepath.Dir(path)
	_, o, e := a.remember(parent, 0, false)
	if e != nil {
		return e
	}
	if o.absent {
		return nil
	}
	if o.meta.mode&unix.S_IFMT != unix.S_IFDIR {
		return errUnavailable
	}
	return a.absent(path)
}
