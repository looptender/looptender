package main

// Code staging is command-owned and cooperative, not a sandbox against the
// interpreter, privileged actors or concurrent same-user pathname replacement.
import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"time"

	"github.com/looptender/looptender/internal/memoryresources"
)

const memoryBootstrap = "import sys\nif sys.version_info < (3, 9) or sys.platform not in ('darwin', 'linux'): raise SystemExit(2)\nimport runpy\nentry = sys.argv[1]\nsys.argv = sys.argv[1:]\nrunpy.run_path(entry, run_name='__main__')\n"

// Keep the resource path linked into every release executable, including
// unsupported targets. A compile-time GOOS branch would discard the embedded
// package on Windows. Refusal still occurs before selection, staging or Python.
//
//go:noinline
func memoryPlatformSupported(platform string) bool {
	return platform == "darwin" || platform == "linux"
}

type memorySelection struct {
	entry   string
	pins    map[string][32]byte
	members []memoryresources.Member
}

func selectMemorySource(root string) (memorySelection, error) {
	if root != "" {
		entry, pins, err := memorySource(root)
		return memorySelection{entry: entry, pins: pins}, err
	}
	b, err := memoryresources.Embedded()
	if err != nil {
		return memorySelection{}, errMemory
	}
	return memorySelection{entry: b.Entry, members: b.Members}, nil
}
func memoryPython() (string, error) {
	p, err := exec.LookPath("python3")
	if err != nil || !filepath.IsAbs(p) {
		return "", errMemory
	}
	p, err = filepath.EvalSymlinks(p)
	if err != nil || !filepath.IsAbs(p) {
		return "", errMemory
	}
	return p, nil
}
func memoryAvailability(root string) string {
	if _, err := selectMemorySource(root); err != nil {
		return "unavailable"
	}
	if _, err := memoryPython(); err != nil {
		return "unavailable"
	}
	if root != "" {
		return "source_present_interpreter_unverified"
	}
	return "embedded_resources_verified_interpreter_unverified"
}

// A private current-user parent or a root/current-user sticky shared parent is
// trusted for staging. Ancestors and same-user concurrency are not fenced.
func memoryParentPolicy(mode os.FileMode, owner, current uint32) bool {
	if !mode.IsDir() || mode&os.ModeSymlink != 0 {
		return false
	}
	if owner == current && mode.Perm()&0022 == 0 {
		return true
	}
	return (owner == 0 || owner == current) && mode&os.ModeSticky != 0
}
func memoryTempParent(path string) (string, error) {
	current, ok := memoryCurrentUID()
	if !ok || !filepath.IsAbs(path) {
		return "", errMemory
	}
	p, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", errMemory
	}
	st, err := os.Lstat(p)
	if err != nil {
		return "", errMemory
	}
	uid, ok := memoryUID(st)
	if !ok || !memoryParentPolicy(st.Mode(), uid, current) {
		return "", errMemory
	}
	for dir := p; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); !errors.Is(err, os.ErrNotExist) {
			return "", errMemory
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	return p, nil
}

type memoryStage struct {
	root   string
	dirs   map[string]os.FileInfo
	files  map[string][]byte
	stat   func(string) (os.FileInfo, error)
	remove func(string) error
}

func memoryPrivateDirectory(st os.FileInfo) bool {
	uid, known := memoryUID(st)
	current, supported := memoryCurrentUID()
	return known && supported && uid == current && st.IsDir() && st.Mode()&os.ModeSymlink == 0 && st.Mode().Perm() == 0700
}
func newMemoryStage(parent string, members []memoryresources.Member) (*memoryStage, error) {
	p, err := memoryTempParent(parent)
	if err != nil {
		return nil, errMemory
	}
	root, err := os.MkdirTemp(p, "looptender-memory-")
	if err != nil {
		return nil, errMemory
	}
	s := &memoryStage{root: root, dirs: map[string]os.FileInfo{}, files: map[string][]byte{}, stat: os.Lstat, remove: os.Remove}
	st, err := os.Lstat(root)
	// If initial identity is unavailable, leave the unknown pathname untouched.
	if err != nil || !memoryPrivateDirectory(st) {
		return nil, errMemory
	}
	s.dirs[""] = st
	fail := func() (*memoryStage, error) { _ = s.cleanup(); return nil, errMemory }
	for _, m := range members {
		for _, dir := range []string{"continuity", "continuity/core"} {
			if _, ok := s.dirs[dir]; ok {
				continue
			}
			if s.identities() != nil {
				return fail()
			}
			path := filepath.Join(root, dir)
			if os.Mkdir(path, 0700) != nil {
				return fail()
			}
			st, err := os.Lstat(path)
			if err != nil || !memoryPrivateDirectory(st) {
				return fail()
			}
			s.dirs[dir] = st
		}
		if s.identities() != nil {
			return fail()
		}
		path := filepath.Join(root, filepath.FromSlash(m.Path))
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return fail()
		}
		n, werr := f.Write(m.Bytes)
		cerr := f.Close()
		if werr != nil || cerr != nil || n != len(m.Bytes) {
			return fail()
		}
		s.files[m.Path] = m.Bytes
	}
	if s.validate() != nil {
		return fail()
	}
	return s, nil
}
func (s *memoryStage) identities() error {
	for path, want := range s.dirs {
		got, err := s.stat(filepath.Join(s.root, filepath.FromSlash(path)))
		if err != nil || !memoryPrivateDirectory(got) || !os.SameFile(want, got) {
			return errMemory
		}
	}
	return nil
}
func (s *memoryStage) validate() error {
	if s.identities() != nil {
		return errMemory
	}
	for dir, want := range s.dirs {
		allowed := map[string]bool{}
		for name := range s.files {
			if filepath.ToSlash(filepath.Dir(name)) == dir {
				allowed[filepath.Base(name)] = true
			}
		}
		for name := range s.dirs {
			if name != "" && (filepath.ToSlash(filepath.Dir(name)) == dir || (dir == "" && filepath.Dir(name) == ".")) {
				allowed[filepath.Base(name)] = true
			}
		}
		f, err := openUsageEvidence(filepath.Join(s.root, filepath.FromSlash(dir)))
		if err != nil {
			return errMemory
		}
		info, serr := f.Stat()
		entries, rerr := f.ReadDir(len(allowed) + 1)
		cerr := f.Close()
		if serr != nil || !memoryPrivateDirectory(info) || !os.SameFile(want, info) || (rerr != nil && !errors.Is(rerr, io.EOF)) || cerr != nil || len(entries) != len(allowed) {
			return errMemory
		}
		for _, entry := range entries {
			if !allowed[entry.Name()] || entry.Type()&os.ModeSymlink != 0 {
				return errMemory
			}
		}
	}
	current, ok := memoryCurrentUID()
	if !ok {
		return errMemory
	}
	for name, want := range s.files {
		path := filepath.Join(s.root, filepath.FromSlash(name))
		st, err := s.stat(path)
		if err != nil {
			return errMemory
		}
		uid, ok := memoryUID(st)
		if !ok || uid != current || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 {
			return errMemory
		}
		raw, err := memoryReadLimited(path, true, len(want))
		if err != nil || !bytes.Equal(raw, want) {
			return errMemory
		}
	}
	return s.identities()
}

// Never RemoveAll: unexpected members, replaced/unknown directories and failed
// cleanup withhold success. Only the exact validated tree is eligible to remove.
func (s *memoryStage) cleanup() error {
	if s.validate() != nil {
		return errMemory
	}
	for name := range s.files {
		if s.identities() != nil {
			return errMemory
		}
		if s.remove(filepath.Join(s.root, filepath.FromSlash(name))) != nil {
			return errMemory
		}
	}
	dirs := make([]string, 0, len(s.dirs))
	for name := range s.dirs {
		dirs = append(dirs, name)
	}
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
	for _, name := range dirs {
		if s.identities() != nil {
			return errMemory
		}
		if s.remove(filepath.Join(s.root, filepath.FromSlash(name))) != nil {
			return errMemory
		}
		delete(s.dirs, name)
	}
	return nil
}
func memoryBridge(parent context.Context, root, op string, argv []string, budget int, timeout time.Duration) (content []byte, resultErr error) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	selection, err := selectMemorySource(root)
	if err != nil {
		return nil, errMemory
	}
	python, err := memoryPython()
	if err != nil {
		return nil, errMemory
	}
	if ctx.Err() != nil {
		return nil, errMemory
	}
	stage, err := newMemoryStage(os.TempDir(), selection.members)
	if err != nil {
		return nil, errMemory
	}
	return memoryRunStaged(ctx, stage, selection, python, root == "", op, argv, budget)
}

// Retain output until validation and owned cleanup have both completed.
func memoryRunStaged(ctx context.Context, stage *memoryStage, selection memorySelection, python string, embedded bool, op string, argv []string, budget int) (content []byte, resultErr error) {
	defer func() {
		if stage.cleanup() != nil {
			content = nil
			resultErr = errMemory
		}
	}()
	entry := selection.entry
	if embedded {
		entry = filepath.Join(stage.root, filepath.FromSlash(entry))
	}
	if ctx.Err() != nil || stage.validate() != nil {
		return nil, errMemory
	}
	cmd := exec.CommandContext(ctx, python, append([]string{"-I", "-S", "-B", "-c", memoryBootstrap, entry}, argv...)...)
	cmd.Dir = stage.root
	cmd.WaitDelay = time.Second
	out := &doctorBuffer{remaining: 8 * memoryMax}
	stderr := &doctorBuffer{remaining: 8192}
	cmd.Stdout = out
	cmd.Stderr = stderr
	if cmd.Run() != nil || ctx.Err() != nil || out.exceeded || stderr.exceeded {
		return nil, errMemory
	}
	for path, pin := range selection.pins {
		raw, err := memoryRead(path, false)
		if err != nil || sha256.Sum256(raw) != pin {
			return nil, errMemory
		}
	}
	if stage.validate() != nil {
		return nil, errMemory
	}
	return memoryContent(out.Bytes(), op, budget)
}
