package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const studioSkillGuardHops = 16

type studioSkillGuardSys struct {
	lstat    func(string) (os.FileInfo, error)
	readlink func(string) (string, error)
}

var nativeStudioSkillGuardSys = studioSkillGuardSys{lstat: os.Lstat, readlink: os.Readlink}

type studioSkillGuard struct {
	sys      studioSkillGuardSys
	accounts string
	home     string
	known    map[string]string
}

func newStudioSkillGuard(accountsDir, home string) *studioSkillGuard {
	return newStudioSkillGuardWith(accountsDir, home, nativeStudioSkillGuardSys)
}

func newStudioSkillGuardWith(accountsDir, home string, sys studioSkillGuardSys) *studioSkillGuard {
	g := &studioSkillGuard{sys: sys, known: map[string]string{}}
	if !filepath.IsAbs(accountsDir) {
		return g
	}
	g.accounts = g.canonicalAccounts(accountsDir)
	if filepath.IsAbs(home) {
		g.home, _ = g.resolve(home)
	}
	return g
}

func (g *studioSkillGuard) canonicalAccounts(dir string) string {
	rest := []string{}
	for p := filepath.Clean(dir); ; p = filepath.Dir(p) {
		canonical, err := g.walk(p, false)
		if err == nil {
			return filepath.Join(append([]string{canonical}, rest...)...)
		}
		if !errors.Is(err, fs.ErrNotExist) || p == filepath.Dir(p) {
			return ""
		}
		rest = append([]string{filepath.Base(p)}, rest...)
	}
}

func (g *studioSkillGuard) inside(p string) bool {
	rel, err := filepath.Rel(strings.ToLower(g.accounts), strings.ToLower(p))
	return err != nil || rel == "." || !(rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

var errStudioSkillGuardRefused = errors.New("refused")

func (g *studioSkillGuard) walk(p string, guarded bool) (string, error) {
	if !filepath.IsAbs(p) {
		return "", errStudioSkillGuardRefused
	}
	parts := strings.Split(p, string(filepath.Separator))
	cur := string(filepath.Separator)
	hops := 0
	for len(parts) > 0 {
		part := parts[0]
		parts = parts[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			cur = filepath.Dir(cur)
			continue
		}
		if guarded && g.inside(cur) {
			return "", errStudioSkillGuardRefused
		}
		next := filepath.Join(cur, part)
		info, err := g.sys.lstat(next)
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink == 0 {
			cur = next
			continue
		}
		if hops++; hops > studioSkillGuardHops {
			return "", errStudioSkillGuardRefused
		}
		target, err := g.sys.readlink(next)
		if err != nil || target == "" {
			return "", errStudioSkillGuardRefused
		}
		if filepath.IsAbs(target) {
			cur = string(filepath.Separator)
		}
		parts = append(strings.Split(target, string(filepath.Separator)), parts...)
	}
	if guarded && g.inside(cur) {
		return "", errStudioSkillGuardRefused
	}
	return cur, nil
}

func (g *studioSkillGuard) resolve(p string) (string, bool) {
	if g == nil || g.accounts == "" {
		return "", false
	}
	if c, ok := g.known[p]; ok {
		return c, c != ""
	}
	c, err := g.walk(p, true)
	if err != nil {
		c = ""
	}
	g.known[p] = c
	return c, c != ""
}

func (g *studioSkillGuard) shown(p string) string {
	c, ok := g.resolve(p)
	if !ok {
		return ""
	}
	if g.home != "" {
		return studioHomePath(c, g.home)
	}
	return c
}
