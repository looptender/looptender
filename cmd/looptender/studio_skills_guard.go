package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const studioSkillGuardHops = 16

type studioSkillGuard struct {
	accounts string
	lstat    func(string) (os.FileInfo, error)
	readlink func(string) (string, error)
	known    map[string]studioSkillGuardResult
}

type studioSkillGuardResult struct {
	canonical string
	ok        bool
}

func newStudioSkillGuard(accountsDir string) *studioSkillGuard {
	g := &studioSkillGuard{lstat: os.Lstat, readlink: os.Readlink, known: map[string]studioSkillGuardResult{}}
	if accountsDir == "" || !filepath.IsAbs(accountsDir) {
		return g
	}
	g.accounts = studioSkillCanonicalDir(filepath.Clean(accountsDir))
	return g
}

func studioSkillCanonicalDir(dir string) string {
	rest := []string{}
	for p := dir; ; p = filepath.Dir(p) {
		canonical, err := filepath.EvalSymlinks(p)
		if err == nil && filepath.IsAbs(canonical) {
			return filepath.Join(append([]string{canonical}, rest...)...)
		}
		if !errors.Is(err, fs.ErrNotExist) || p == filepath.Dir(p) {
			return ""
		}
		rest = append([]string{filepath.Base(p)}, rest...)
	}
}

func (g *studioSkillGuard) inside(p string) bool {
	a, b := strings.ToLower(g.accounts), strings.ToLower(p)
	rel, err := filepath.Rel(a, b)
	return err != nil || rel == "." || !(rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func (g *studioSkillGuard) outside(p string) bool {
	if g == nil || g.accounts == "" || p == "" || !filepath.IsAbs(p) {
		return false
	}
	p = filepath.Clean(p)
	r, seen := g.known[p]
	if !seen {
		canonical, ok := g.resolve(p)
		r = studioSkillGuardResult{canonical, ok}
		g.known[p] = r
	}
	return r.ok && !g.inside(r.canonical)
}

func (g *studioSkillGuard) resolve(p string) (string, bool) {
	parts := studioSkillGuardParts(p)
	cur := string(filepath.Separator)
	hops := 0
	for i := 0; i < len(parts); i++ {
		if g.inside(cur) {
			return "", false
		}
		next := filepath.Join(cur, parts[i])
		info, err := g.lstat(next)
		if errors.Is(err, fs.ErrNotExist) {
			return filepath.Join(append([]string{cur}, parts[i:]...)...), true
		}
		if err != nil {
			return "", false
		}
		if info.Mode()&os.ModeSymlink == 0 {
			cur = next
			continue
		}
		if hops++; hops > studioSkillGuardHops {
			return "", false
		}
		target, err := g.readlink(next)
		if err != nil {
			return "", false
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(cur, target)
		}
		parts = append(studioSkillGuardParts(filepath.Clean(target)), parts[i+1:]...)
		cur = string(filepath.Separator)
		i = -1
	}
	return cur, !g.inside(cur)
}

func studioSkillGuardParts(p string) []string {
	out := []string{}
	for _, part := range strings.Split(filepath.Clean(p), string(filepath.Separator)) {
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func (g *studioSkillGuard) linkOutside(rootPath, path, target string) bool {
	if target == "" {
		return true
	}
	if filepath.IsAbs(target) {
		return g.outside(target)
	}
	stop := filepath.Dir(filepath.Clean(rootPath))
	for dir := filepath.Dir(filepath.Clean(path)); ; dir = filepath.Dir(dir) {
		if !g.outside(dir) {
			return false
		}
		base := g.known[dir].canonical
		if !g.outside(filepath.Join(base, target)) {
			return false
		}
		if dir == stop || dir == filepath.Dir(dir) {
			return true
		}
	}
}
