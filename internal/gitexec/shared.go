package gitexec

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const maxPointerBytes = 64 << 10

var ErrNoGitFolder = errors.New("no Git folder was found")

type Refusal struct {
	Reason string
	Fix    string
}

func (r *Refusal) Error() string { return r.Reason + ". " + r.Fix }

type Shared struct {
	Folder string
	Own    string
	Top    string
	Linked bool
}

func SharedFolder(dir string) (Shared, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return Shared{}, err
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return Shared{}, ErrNoGitFolder
	}
	for ; ; dir = filepath.Dir(dir) {
		pointer := filepath.Join(dir, ".git")
		info, err := os.Stat(pointer)
		switch {
		case err == nil && info.IsDir():
			return ownFolder(dir, pointer)
		case err == nil:
			return pointedFolder(dir, pointer)
		case bareFolder(dir):
			return ownFolder("", dir)
		case dir == filepath.Dir(dir):
			return Shared{}, ErrNoGitFolder
		}
	}
}

func bareFolder(dir string) bool {
	for _, name := range []string{"HEAD", "objects", "refs"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			return false
		}
	}
	return true
}

func ownFolder(top, folder string) (Shared, error) {
	folder, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return Shared{}, ErrNoGitFolder
	}
	if _, err := os.Lstat(filepath.Join(folder, "commondir")); !errors.Is(err, os.ErrNotExist) {
		return Shared{}, otherRepository(folder)
	}
	return Shared{Folder: folder, Own: folder, Top: top}, nil
}

func pointedFolder(dir, pointer string) (Shared, error) {
	line, err := readPointer(pointer)
	target, ok := strings.CutPrefix(line, "gitdir: ")
	if err != nil || !ok || target == "" {
		return Shared{}, otherRepository(pointer)
	}
	own := resolveFrom(dir, target)
	if filepath.Base(filepath.Dir(own)) != "worktrees" {
		return ownFolder(dir, own)
	}
	shared, err := filepath.EvalSymlinks(filepath.Dir(filepath.Dir(own)))
	if err != nil {
		return Shared{}, otherRepository(own)
	}
	s := Shared{Folder: shared, Own: filepath.Join(shared, "worktrees", filepath.Base(own)), Top: dir, Linked: true}
	if real, err := filepath.EvalSymlinks(own); err != nil || real != s.Own {
		return Shared{}, otherRepository(own)
	}
	common, err := readPointer(filepath.Join(s.Own, "commondir"))
	if err != nil || common == "" {
		return Shared{}, otherRepository(s.Own)
	}
	if named, err := filepath.EvalSymlinks(resolveFrom(s.Own, common)); err != nil || named != shared {
		return Shared{}, otherRepository(s.Own)
	}
	if _, err := os.Lstat(filepath.Join(shared, "commondir")); !errors.Is(err, os.ErrNotExist) {
		return Shared{}, otherRepository(shared)
	}
	return s, nil
}

func otherRepository(folder string) error {
	return &Refusal{
		Reason: "the Git folder " + quotedPath(folder) + " does not belong to the repository it is in, or names another one as its own",
		Fix:    "Check its commondir and gitdir files, or create the worktree again",
	}
}

func readPointer(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxPointerBytes))
	return strings.TrimRight(string(b), "\r\n"), err
}

func resolveFrom(dir, path string) string {
	path = filepath.FromSlash(path)
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(dir, path)
}

func quotedPath(path string) string { return `"` + path + `"` }

func WithoutRepository(base []string) []string {
	var out []string
	for _, kv := range base {
		name, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(name) {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE", "GIT_PREFIX":
			continue
		}
		out = append(out, kv)
	}
	return out
}
