//go:build darwin || linux

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/looptender/looptender/internal/cortexskills"
	"golang.org/x/sys/unix"
)

// Paths are never authorized by lexical containment alone. Every acquisition
// opens all ancestors with O_NOFOLLOW, then opens relative to acquired parents.
// No filesystem snapshot or wall-clock I/O deadline is promised.
type skillScanner struct {
	roots                 []cortexskills.Root
	obs                   []cortexskills.Observation
	entries, files, bytes int
	statEntry             func(int, string, *unix.Stat_t, int) error
}

func skillReadCode(err error) string {
	switch {
	case errors.Is(err, unix.ENOENT):
		return "missing"
	case errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM):
		return "unreadable"
	case errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR):
		return "unsafe_path"
	default:
		return "read_unknown"
	}
}
func skillOpenParent(path string) (int, string, string) {
	if !validSkillPath(path) || path == "/" {
		return -1, "", "unsafe_path"
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, "", skillReadCode(err)
	}
	for _, p := range parts[:len(parts)-1] {
		next, err := unix.Openat(fd, p, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		unix.Close(fd)
		if err != nil {
			return -1, "", skillReadCode(err)
		}
		fd = next
	}
	return fd, parts[len(parts)-1], ""
}
func skillAcquire(parent int, name string) (*os.File, string, string) {
	var before unix.Stat_t
	if err := unix.Fstatat(parent, name, &before, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return nil, "", skillReadCode(err)
	}
	mode := before.Mode & unix.S_IFMT
	if mode == unix.S_IFLNK {
		buf := make([]byte, cortexskills.MaxPathBytes+1)
		n, err := unix.Readlinkat(parent, name, buf)
		if err != nil {
			return nil, "", skillReadCode(err)
		}
		if n > cortexskills.MaxPathBytes {
			return nil, "", "path_limit"
		}
		var after unix.Stat_t
		if unix.Fstatat(parent, name, &after, unix.AT_SYMLINK_NOFOLLOW) != nil || before.Dev != after.Dev || before.Ino != after.Ino || before.Mode != after.Mode || before.Size != after.Size {
			return nil, "", "changed_during_scan"
		}
		return nil, string(buf[:n]), "link"
	}
	if mode != unix.S_IFREG && mode != unix.S_IFDIR {
		return nil, "", "unsafe_type"
	}
	flags := unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
	if mode == unix.S_IFDIR {
		flags |= unix.O_DIRECTORY
	}
	fd, err := unix.Openat(parent, name, flags, 0)
	if err != nil {
		return nil, "", skillReadCode(err)
	}
	var after unix.Stat_t
	if unix.Fstat(fd, &after) != nil || before.Dev != after.Dev || before.Ino != after.Ino || before.Mode != after.Mode {
		unix.Close(fd)
		return nil, "", "changed_during_scan"
	}
	return os.NewFile(uintptr(fd), "cortex-skill-input"), "", "observed"
}
func skillAcquirePath(path string) (*os.File, string, string) {
	fd, name, code := skillOpenParent(path)
	if code != "" {
		return nil, "", code
	}
	defer unix.Close(fd)
	return skillAcquire(fd, name)
}
func (s *skillScanner) selected(path string) bool {
	for _, r := range s.roots {
		if path == r.Path || strings.HasPrefix(path, r.Path+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
func (s *skillScanner) resolve(f *os.File, target, code, path string, hops int) (*os.File, string, string, int) {
	if code != "link" {
		return f, path, code, hops
	}
	if hops != 0 {
		return nil, path, "link_chain_unknown", hops
	}
	// Cleaning an interior parent step could erase a symlink component and
	// invent a different target. Permit only leading relative parent steps;
	// every remaining component is then acquired with no-follow protection.
	normal := false
	for _, part := range strings.Split(target, string(filepath.Separator)) {
		if part == ".." && (normal || filepath.IsAbs(target)) {
			return nil, path, "unsafe_path", 1
		}
		if part != "" && part != "." && part != ".." {
			normal = true
		}
	}
	resolved := target
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(filepath.Dir(path), target)
	} else {
		resolved = filepath.Clean(resolved)
	}
	if !validSkillPath(resolved) {
		return nil, path, "unsafe_path", 1
	}
	if !s.selected(resolved) {
		return nil, path, "external_link_unknown", 1
	}
	f, _, code = skillAcquirePath(resolved)
	if code == "missing" {
		code = "broken_link"
	}
	if code == "link" {
		code = "link_chain_unknown"
	}
	return f, resolved, code, 1
}

// Missing describes only initial selected-root acquisition. Once a directory
// has been enumerated, a vanished entry is a detected change, not an absent root.
func skillScanFailure(code string) string {
	if code == "missing" {
		return "changed_during_scan"
	}
	return code
}

// Retain the first root-level failure; later traversal cannot erase a limit or
// turn a known incomplete scan into a successful missing-root observation.
func (s *skillScanner) incomplete(root int, code string) {
	if s.roots[root].Code == "observed" {
		s.roots[root].Code = skillScanFailure(code)
	}
}

func (s *skillScanner) add(root int, path, target, code string, data []byte, key string) {
	code = skillScanFailure(code)
	s.obs = append(s.obs, cortexskills.Observation{Root: root, Path: path, DirectoryID: filepath.Base(filepath.Dir(path)), LinkTarget: target, Code: code, Data: data, FileKey: key})
}
func (s *skillScanner) read(root int, f *os.File, display, target string) {
	defer f.Close()
	if s.files >= cortexskills.MaxFiles {
		s.add(root, display, target, "file_count_limit", nil, "")
		return
	}
	s.files++
	before, err := f.Stat()
	if err != nil || !before.Mode().IsRegular() {
		s.add(root, display, target, "unsafe_type", nil, "")
		return
	}
	if before.Size() < 0 || before.Size() > cortexskills.MaxFileBytes {
		s.add(root, display, target, "file_limit", nil, "")
		return
	}
	if s.bytes+int(before.Size()) > cortexskills.MaxTotalBytes {
		s.add(root, display, target, "total_bytes_limit", nil, "")
		return
	}
	readLimit := min(cortexskills.MaxFileBytes, cortexskills.MaxTotalBytes-s.bytes)
	data, err := io.ReadAll(io.LimitReader(f, int64(readLimit)+1))
	s.bytes += len(data)
	if err != nil {
		s.add(root, display, target, "read_unknown", nil, "")
		return
	}
	if len(data) > cortexskills.MaxFileBytes || s.bytes > cortexskills.MaxTotalBytes {
		s.add(root, display, target, "bytes_limit", nil, "")
		return
	}
	after, err := f.Stat()
	if err != nil || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) || int64(len(data)) != after.Size() {
		s.add(root, display, target, "changed_during_scan", nil, "")
		return
	}
	var native unix.Stat_t
	if unix.Fstat(int(f.Fd()), &native) != nil {
		s.add(root, display, target, "read_unknown", nil, "")
		return
	}
	s.add(root, display, target, "observed", data, fmt.Sprintf("%d:%d", native.Dev, native.Ino))
}
func (s *skillScanner) walk(root int, dir *os.File, physical, display, link string, hops, depth int, ancestors map[string]bool) {
	defer dir.Close()
	var st unix.Stat_t
	if unix.Fstat(int(dir.Fd()), &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR {
		s.incomplete(root, "unsafe_type")
		return
	}
	key := fmt.Sprintf("%d:%d", st.Dev, st.Ino)
	if ancestors[key] {
		s.incomplete(root, "cycle_unknown")
		return
	}
	ancestors[key] = true
	defer delete(ancestors, key)
	remaining := cortexskills.MaxEntries - s.entries
	entries, err := dir.ReadDir(remaining + 1)
	if err != nil && err != io.EOF {
		s.incomplete(root, "read_unknown")
		return
	}
	if len(entries) > remaining {
		s.incomplete(root, "entry_limit")
		s.entries = cortexskills.MaxEntries
		return
	}
	s.entries += len(entries)
	s.roots[root].Entries += len(entries)
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	// A skill directory ends traversal: bundled scripts and resources are not
	// opened, interpreted or compared. Only its SKILL.md is acquired.
	for _, entry := range entries {
		if entry.Name() == "SKILL.md" {
			if !validSkillPath(filepath.Join(physical, "SKILL.md")) || !validSkillPath(filepath.Join(display, "SKILL.md")) {
				s.incomplete(root, "path_limit")
				return
			}
			f, target, code := skillAcquire(int(dir.Fd()), "SKILL.md")
			f, _, code, _ = s.resolve(f, target, code, filepath.Join(physical, "SKILL.md"), hops)
			if target == "" {
				target = link
			}
			p := filepath.Join(display, "SKILL.md")
			if code != "observed" {
				s.add(root, p, target, code, nil, "")
				return
			}
			s.read(root, f, p, target)
			return
		}
	}
	for _, entry := range entries {
		// Inspect without following links, including on filesystems where directory
		// entry type hints are unavailable. Ordinary assets are never opened.
		var entryStat unix.Stat_t
		if err := s.statEntry(int(dir.Fd()), entry.Name(), &entryStat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			s.incomplete(root, skillReadCode(err))
			continue
		}
		if entryStat.Mode&unix.S_IFMT == unix.S_IFREG {
			continue
		}
		p := filepath.Join(physical, entry.Name())
		d := filepath.Join(display, entry.Name())
		if depth >= cortexskills.MaxDepth {
			s.incomplete(root, "depth_limit")
			continue
		}
		if !validSkillPath(p) || !validSkillPath(d) {
			s.incomplete(root, "path_limit")
			continue
		}
		f, target, code := skillAcquire(int(dir.Fd()), entry.Name())
		f, p, code, nextHops := s.resolve(f, target, code, p, hops)
		if code != "observed" {
			s.add(root, filepath.Join(d, "SKILL.md"), target, code, nil, "")
			continue
		}
		info, err := f.Stat()
		if err != nil {
			f.Close()
			s.incomplete(root, "read_unknown")
			continue
		}
		if !info.IsDir() {
			f.Close()
			continue
		}
		if target == "" {
			target = link
		}
		s.walk(root, f, p, d, target, nextHops, depth+1, ancestors)
	}
}
func scanCortexSkills(roots []cortexskills.Root) ([]cortexskills.Root, []cortexskills.Observation) {
	return scanCortexSkillsWithStat(roots, unix.Fstatat)
}

// Per-scan dependency permits deterministic filesystem-race fixtures without
// global hooks or changing the native acquisition implementation.
func scanCortexSkillsWithStat(roots []cortexskills.Root, statEntry func(int, string, *unix.Stat_t, int) error) ([]cortexskills.Root, []cortexskills.Observation) {
	s := skillScanner{roots: roots, statEntry: statEntry}
	for i, r := range roots {
		f, target, code := skillAcquirePath(r.Path)
		f, physical, code, hops := s.resolve(f, target, code, r.Path, 0)
		s.roots[i].Code = code
		if code == "observed" {
			s.walk(i, f, physical, r.Path, target, hops, 0, map[string]bool{})
		}
	}
	return s.roots, s.obs
}
