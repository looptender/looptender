package control

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const MemoryDirFileName = "memory-dir.json"

const memoryDirFileLimit = 8 << 10

type MemoryDirStamp struct {
	ModTime time.Time `json:"modTime"`
}

type MemoryDir struct {
	Version  int            `json:"version"`
	Path     string         `json:"path"`
	By       string         `json:"by"`
	NamedAt  time.Time      `json:"namedAt"`
	Baseline MemoryDirStamp `json:"baseline"`
}

var ErrMemoryDirUnreadable = errors.New("memory-dir.json could not be read")

func LoadMemoryDir(stateDir string) (*MemoryDir, error) {
	reader, err := snapshot.OpenRecord(filepath.Join(stateDir, MemoryDirFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrMemoryDirUnreadable
	}
	defer reader.Close()
	b, err := io.ReadAll(io.LimitReader(reader, memoryDirFileLimit+1))
	var m MemoryDir
	if err != nil || len(b) > memoryDirFileLimit || json.Unmarshal(b, &m) != nil || m.Version != 1 || !validDecisionsRecordPath(m.Path) || m.By == "" || m.NamedAt.IsZero() || m.Baseline.ModTime.IsZero() {
		return nil, ErrMemoryDirUnreadable
	}
	return &m, nil
}

func SaveMemoryDir(stateDir string, m MemoryDir) error {
	if !validDecisionsRecordPath(m.Path) || m.By == "" || m.NamedAt.IsZero() || m.Baseline.ModTime.IsZero() {
		return errors.New("invalid memory directory reference")
	}
	m.Version = 1
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(stateDir, MemoryDirFileName), append(b, '\n'), 0o600)
}

func ClearMemoryDir(stateDir string) error {
	err := snapshot.Remove(filepath.Join(stateDir, MemoryDirFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

const (
	MemoryDirPresent     = "present"
	MemoryDirMissing     = "missing"
	MemoryDirUnsupported = "unsupported"
	MemoryDirUnavailable = "unavailable"
)

type MemoryDirObservation struct {
	State  string
	Stamp  MemoryDirStamp
	Reason string
}

var (
	memoryDirLstat   = os.Lstat
	memoryDirResolve = filepath.EvalSymlinks
)

func ObserveMemoryDir(path string) MemoryDirObservation {
	if !validDecisionsRecordPath(path) {
		return MemoryDirObservation{State: MemoryDirUnsupported, Reason: "the reference is not an absolute, clean path of graphic characters"}
	}
	parent := filepath.Dir(path)
	if o, ok := resolvedMemoryParent(parent); !ok {
		return o
	}
	info, err := memoryDirLstat(path)
	if o, ok := resolvedMemoryParent(parent); !ok {
		return o
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return MemoryDirObservation{State: MemoryDirMissing}
	case err != nil:
		return MemoryDirObservation{State: MemoryDirUnavailable, Reason: "the directory could not be examined"}
	case info.Mode()&fs.ModeSymlink != 0:
		return MemoryDirObservation{State: MemoryDirUnsupported, Reason: "it is a symbolic link"}
	case !info.IsDir():
		return MemoryDirObservation{State: MemoryDirUnsupported, Reason: "it is not a directory"}
	}
	resolved, rerr := memoryDirResolve(path)
	if rerr != nil {
		return MemoryDirObservation{State: MemoryDirUnavailable, Reason: "the directory could not be examined"}
	}
	if resolved != path {
		return MemoryDirObservation{State: MemoryDirUnsupported, Reason: "a folder on its path is a symbolic link; name the resolved path"}
	}
	if reason := forbiddenMemoryFolder(path); reason != "" {
		return MemoryDirObservation{State: MemoryDirUnsupported, Reason: reason}
	}
	return MemoryDirObservation{State: MemoryDirPresent, Stamp: MemoryDirStamp{ModTime: info.ModTime().UTC()}}
}

func resolvedMemoryParent(dir string) (MemoryDirObservation, bool) {
	resolved, err := memoryDirResolve(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return MemoryDirObservation{State: MemoryDirMissing}, false
	case err != nil:
		return MemoryDirObservation{State: MemoryDirUnavailable, Reason: "its parent folder could not be examined"}, false
	case resolved != dir:
		return MemoryDirObservation{State: MemoryDirUnsupported, Reason: "a folder on its path is a symbolic link; name the resolved path"}, false
	}
	return MemoryDirObservation{}, true
}

func forbiddenMemoryFolder(dir string) string {
	for i := 0; i < 256; i++ {
		if _, err := memoryDirLstat(filepath.Join(dir, ".git")); err == nil {
			return "it is inside a Git worktree, which could publish it"
		}
		for _, name := range []string{FileName, "state.json"} {
			if _, err := memoryDirLstat(filepath.Join(dir, name)); err == nil {
				return "it is inside a loop's state directory"
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
	return "its path is too deep"
}

func MemoryDirPathText(p string) string {
	return DecisionsRecordPathText(p)
}

func MemoryDirUnder(path string, roots []string) bool {
	return DecisionsRecordUnder(path, roots)
}

func MemoryDirStrictUnder(path, root string) bool {
	if path == "" || root == "" {
		return false
	}
	cleanRoot := filepath.Clean(root)
	resolvedRoot, ok := resolveStrictRoot(cleanRoot)
	if !ok {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(resolvedRoot), filepath.Clean(path))
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func ValidCortexSlug(s string) bool {
	if len(s) == 0 || len(s) > 48 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isAlnum := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if i == 0 && !isAlnum {
			return false
		}
		if !isAlnum && c != '-' {
			return false
		}
	}
	return true
}

func MemoryDirUnderCortexMemory(path, projectsBase string) bool {
	if path == "" || projectsBase == "" {
		return false
	}
	resolvedBase, ok := resolveStrictRoot(filepath.Clean(projectsBase))
	if !ok {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(resolvedBase), filepath.Clean(path))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	sep := string(filepath.Separator)
	i := -1
	for idx := 0; idx < len(rel); idx++ {
		if rel[idx] == sep[0] {
			i = idx
			break
		}
	}
	if i <= 0 {
		return false
	}
	slug := rel[:i]
	if !ValidCortexSlug(slug) {
		return false
	}
	rest := rel[i+1:]
	if rest != "memory" && !strings.HasPrefix(rest, "memory"+string(filepath.Separator)) {
		return false
	}
	slugDir := filepath.Join(resolvedBase, slug)
	if info, lerr := memoryDirLstat(slugDir); lerr == nil {
		if info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
			return false
		}
	} else if !errors.Is(lerr, fs.ErrNotExist) {
		return false
	}
	memDir := filepath.Join(slugDir, "memory")
	if info, lerr := memoryDirLstat(memDir); lerr == nil {
		if info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
			return false
		}
	} else if !errors.Is(lerr, fs.ErrNotExist) {
		return false
	}
	return true
}

func resolveStrictRoot(root string) (string, bool) {
	if info, err := memoryDirLstat(root); err == nil {
		if info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
			return "", false
		}
		resolved, rerr := memoryDirResolve(root)
		if rerr != nil {
			return "", false
		}
		return resolved, true
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", false
	}
	var suffix []string
	cur := root
	for i := 0; i < 64; i++ {
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", false
		}
		suffix = append(suffix, filepath.Base(cur))
		cur = parent
		info, err := memoryDirLstat(cur)
		if err == nil {
			if info.Mode()&fs.ModeSymlink != 0 {
				resolved, rerr := memoryDirResolve(cur)
				if rerr != nil {
					return "", false
				}
				cur = resolved
			} else if !info.IsDir() {
				return "", false
			} else {
				resolved, rerr := memoryDirResolve(cur)
				if rerr != nil {
					return "", false
				}
				cur = resolved
			}
			for j := len(suffix) - 1; j >= 0; j-- {
				cur = filepath.Join(cur, suffix[j])
			}
			return cur, true
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", false
		}
	}
	return "", false
}
