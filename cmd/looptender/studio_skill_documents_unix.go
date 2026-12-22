//go:build darwin || linux

package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/cortexskills"
	"golang.org/x/sys/unix"
)

const skillDocumentsSupported = true

type skillDocumentTarget struct {
	path  string
	guard *studioSkillGuard
	doc   skillDocument
}

func resolveSkillDocument(q skillDocumentRequest, m skillDocumentMatch) (skillDocumentTarget, bool) {
	var t skillDocumentTarget
	if !validSkillPath(m.home) || m.home == "/" || m.routes.Problem == "catalog_unreadable" || m.routes.Problem == "accounts_directory_unavailable" {
		return t, false
	}
	if m.routes.AccountsDir != "" {
		t.guard = newStudioSkillGuard(m.routes.AccountsDir, m.home, m.routes.AccountFolders, m.past)
		if !t.guard.unchanged() {
			return t, false
		}
	}
	if q.Action == "create" {
		t.path = filepath.Join(m.home, strings.TrimPrefix(q.Folder, "~/"), q.Name, "SKILL.md")
	} else {
		o := m.observation
		if !m.visible || m.count != 1 || m.install.Scope != "user" || m.install.State != "observed" || o.LinkTarget != "" || !utf8.Valid(o.Data) || bytes.IndexByte(o.Data, 0) >= 0 {
			return t, false
		}
		t.path = o.Path
		root := m.roots[o.Root].Path
		if !skillPathWithin(root, t.path) || filepath.Base(t.path) != "SKILL.md" {
			return t, false
		}
		t.doc.Content = string(o.Data)
		t.doc.Editable = personalSkillFolder(m.install.Folder) && filepath.Dir(filepath.Dir(t.path)) == root && o.DirectoryID == q.Name && writableSkillName(q.Name)
		if !t.doc.Editable {
			t.doc.Reason = "Only direct personal skills in the Agents, Codex and Claude Code folders can be edited."
		}
		if q.Action == "edit" && !t.doc.Editable {
			return t, false
		}
	}
	if !validSkillPath(t.path) || !skillPathWithin(m.home, t.path) || (t.guard != nil && t.guard.textInside(t.path)) {
		return t, false
	}
	for _, root := range m.roots {
		if root.Scope == "project" && skillPathWithin(strings.ToLower(root.Path), strings.ToLower(t.path)) {
			return t, false
		}
	}
	dir, revision, ok := t.inspect(q.Action == "create", m.observation.FileKey)
	if !ok {
		return t, false
	}
	dir.Close()
	t.doc.SchemaVersion = 1
	t.doc.Revision = revision
	return t, q.Action != "edit" || q.Revision == revision
}

const skillDirFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC

func (t skillDocumentTarget) inspect(create bool, fileKey string) (*os.File, string, bool) {
	fd, err := unix.Open("/", skillDirFlags, 0)
	if err != nil {
		return nil, "", false
	}
	defer func() {
		if fd >= 0 {
			unix.Close(fd)
		}
	}()
	parts := strings.Split(strings.TrimPrefix(filepath.Dir(t.path), "/"), "/")
	hash := sha256.New()
	fmt.Fprintf(hash, "%s\x00", t.path)
	for i := 0; ; i++ {
		var st unix.Stat_t
		if unix.Fstat(fd, &st) != nil || (t.guard != nil && t.guard.accounts(&st)) {
			return nil, "", false
		}
		fmt.Fprintf(hash, "%d:%d/", st.Dev, st.Ino)
		if i == len(parts) {
			if create || !t.checkFile(fd, fileKey, hash) {
				return nil, "", false
			}
			break
		}
		if create && i == len(parts)-1 {
			var existing unix.Stat_t
			if unix.Fstatat(fd, "SKILL.md", &existing, unix.AT_SYMLINK_NOFOLLOW) != unix.ENOENT {
				return nil, "", false
			}
		}
		next, err := unix.Openat(fd, parts[i], skillDirFlags, 0)
		if create && err == unix.ENOENT && i >= len(parts)-3 {
			if t.guard != nil && !t.guard.unchanged() {
				return nil, "", false
			}
			fmt.Fprintf(hash, "missing:%d", i)
			dir := os.NewFile(uintptr(fd), "/"+strings.Join(parts[:i], "/"))
			fd = -1
			return dir, fmt.Sprintf("sha256:%x", hash.Sum(nil)), true
		}
		if err != nil {
			return nil, "", false
		}
		unix.Close(fd)
		fd = next
	}
	if t.guard != nil && !t.guard.unchanged() {
		return nil, "", false
	}
	dir := os.NewFile(uintptr(fd), filepath.Dir(t.path))
	fd = -1
	return dir, fmt.Sprintf("sha256:%x", hash.Sum(nil)), true
}

func (t skillDocumentTarget) checkFile(fd int, key string, hash io.Writer) bool {
	scanner := skillScanner{sys: nativeSkillSys}
	f, _, code := scanner.acquire(fd, "SKILL.md")
	if code != "observed" {
		return false
	}
	defer f.Close()
	var st unix.Stat_t
	if unix.Fstat(int(f.Fd()), &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Size != int64(len(t.doc.Content)) {
		return false
	}
	actual := fmt.Sprintf("%d:%d", st.Dev, st.Ino)
	if key != "" && actual != key {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(f, cortexskills.MaxFileBytes+1))
	if err != nil || string(data) != t.doc.Content {
		return false
	}
	var current unix.Stat_t
	if unix.Fstatat(fd, "SKILL.md", &current, unix.AT_SYMLINK_NOFOLLOW) != nil || current.Dev != st.Dev || current.Ino != st.Ino || current.Nlink != 1 || current.Size != st.Size || current.Mtim != st.Mtim || current.Ctim != st.Ctim {
		return false
	}
	fmt.Fprintf(hash, "%s:%d:%d:%d:%d:%d:", actual, st.Mode, st.Mtim.Sec, st.Mtim.Nsec, st.Ctim.Sec, st.Ctim.Nsec)
	hash.Write(data)
	return true
}

func (t skillDocumentTarget) save(q skillDocumentRequest) bool {
	create := q.Action == "create"
	dir, rev, ok := t.inspect(create, "")
	if !ok {
		return false
	}
	defer func() { dir.Close() }()
	if rev != t.doc.Revision {
		return false
	}
	if create {
		rel, err := filepath.Rel(dir.Name(), filepath.Dir(t.path))
		if err != nil || !filepath.IsLocal(rel) {
			return false
		}
		for _, part := range strings.Split(rel, "/") {
			fd := int(dir.Fd())
			if unix.Mkdirat(fd, part, 0700) != nil {
				return false
			}
			next, err := unix.Openat(fd, part, skillDirFlags, 0)
			if err != nil {
				return false
			}
			dir.Close()
			dir = os.NewFile(uintptr(next), filepath.Join(dir.Name(), part))
		}
	}
	suffix, err := panelRandom(16)
	if err != nil {
		return false
	}
	tmp := ".skill-" + suffix
	fd := int(dir.Fd())
	out, err := unix.Openat(fd, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return false
	}
	defer unix.Unlinkat(fd, tmp, 0)
	f := os.NewFile(uintptr(out), tmp)
	_, err = f.WriteString(q.Content)
	synced := err == nil && f.Sync() == nil
	var staged unix.Stat_t
	ready := synced && unix.Fstat(out, &staged) == nil
	if f.Close() != nil || !ready {
		return false
	}
	var cur unix.Stat_t
	if unix.Fstatat(fd, tmp, &cur, unix.AT_SYMLINK_NOFOLLOW) != nil || cur.Ino != staged.Ino || cur.Dev != staged.Dev || cur.Nlink != 1 || cur.Size != int64(len(q.Content)) || cur.Ctim != staged.Ctim {
		return false
	}
	if create {
		scanner := skillScanner{sys: nativeSkillSys}
		parent, _, code := scanner.openParent(t.path)
		if code != "" {
			return false
		}
		defer unix.Close(parent)
		if !sameSkillDir(fd, parent) || (t.guard != nil && !t.guard.unchanged()) {
			return false
		}
		return unix.Linkat(fd, tmp, fd, "SKILL.md", 0) == nil
	}
	current, revision, ok := t.inspect(false, "")
	if !ok {
		return false
	}
	defer current.Close()
	return revision == t.doc.Revision && sameSkillDir(fd, int(current.Fd())) && unix.Renameat(fd, tmp, fd, "SKILL.md") == nil
}

func sameSkillDir(a, b int) bool {
	var x, y unix.Stat_t
	return unix.Fstat(a, &x) == nil && unix.Fstat(b, &y) == nil && x.Dev == y.Dev && x.Ino == y.Ino
}
