//go:build darwin || linux

package main

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/looptender/looptender/internal/cortexskills"
	"golang.org/x/sys/unix"
)

const studioSkillGuardHops = 16

var errStudioSkillGuardRefused = errors.New("refused")

type studioSkillIdentity struct {
	present  bool
	dev, ino uint64
}

type studioSkillGuard struct {
	sys         skillSys
	ok          bool
	accountsDir string
	folders     []string
	ids         []studioSkillIdentity
	text        string
	home        string
	known       map[string]string
	past        studioSkillPast
}

type studioSkillPast map[studioSkillIdentity]bool

func (p studioSkillPast) remember(accountsDir string, folders []string) {
	g := &studioSkillGuard{sys: nativeSkillSys}
	for _, dir := range append([]string{accountsDir}, folders...) {
		ids, _, _ := g.identities(dir, nil)
		for _, id := range ids {
			if id.present {
				p[id] = true
			}
		}
	}
}

func newStudioSkillGuard(accountsDir, home string, folders []string, past studioSkillPast) *studioSkillGuard {
	return newStudioSkillGuardWith(accountsDir, home, folders, past, nativeSkillSys)
}

func newStudioSkillGuardWith(accountsDir, home string, folders []string, past studioSkillPast, sys skillSys) *studioSkillGuard {
	g := &studioSkillGuard{sys: sys, known: map[string]string{}, past: past}
	if !filepath.IsAbs(accountsDir) {
		return g
	}
	ids, text, ok := g.identities(accountsDir, folders)
	if !ok {
		return g
	}
	g.ok, g.accountsDir, g.folders, g.ids, g.text = true, accountsDir, folders, ids, strings.ToLower(text)
	if filepath.IsAbs(home) {
		g.home, _ = g.resolve(home)
	}
	return g
}

func (g *studioSkillGuard) identities(accountsDir string, folders []string) ([]studioSkillIdentity, string, bool) {
	ids := []studioSkillIdentity{}
	text := ""
	for i, p := range append([]string{accountsDir}, folders...) {
		if !filepath.IsAbs(p) {
			return nil, "", false
		}
		canonical, st, err := g.walk(p, false)
		if errors.Is(err, unix.ENOENT) {
			ids = append(ids, studioSkillIdentity{})
			if i == 0 {
				text = filepath.Clean(p)
			}
			continue
		}
		if err != nil || (i == 0 && st.Mode&unix.S_IFMT != unix.S_IFDIR) {
			return nil, "", false
		}
		ids = append(ids, studioSkillIdentity{present: true, dev: uint64(st.Dev), ino: uint64(st.Ino)})
		if i == 0 {
			text = canonical
		}
	}
	return ids, text, true
}

func (g *studioSkillGuard) unchanged() bool {
	if g == nil || !g.ok {
		return false
	}
	ids, _, ok := g.identities(g.accountsDir, g.folders)
	return ok && slices.Equal(ids, g.ids)
}

func (g *studioSkillGuard) accounts(st *unix.Stat_t) bool {
	for _, id := range g.ids {
		if id.present && uint64(st.Dev) == id.dev && uint64(st.Ino) == id.ino {
			return true
		}
	}
	return g.past[studioSkillIdentity{present: true, dev: uint64(st.Dev), ino: uint64(st.Ino)}]
}

func (g *studioSkillGuard) textInside(p string) bool {
	rel, err := filepath.Rel(g.text, strings.ToLower(p))
	return err != nil || rel == "." || !(rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func (g *studioSkillGuard) walk(p string, guarded bool) (string, unix.Stat_t, error) {
	var last unix.Stat_t
	if !filepath.IsAbs(p) {
		return "", last, errStudioSkillGuardRefused
	}
	dirFlags := unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
	fd, err := g.sys.open(unix.AT_FDCWD, "/", dirFlags, 0)
	if err != nil {
		return "", last, err
	}
	defer func() { unix.Close(fd) }()
	if unix.Fstat(fd, &last) != nil {
		return "", last, errStudioSkillGuardRefused
	}
	cur := "/"
	parts := strings.Split(p, "/")
	hops := 0
	isFile := false
	for len(parts) > 0 {
		part := parts[0]
		parts = parts[1:]
		if part == "" || part == "." {
			continue
		}
		if isFile {
			return "", last, errStudioSkillGuardRefused
		}
		if guarded && (g.accounts(&last) || g.textInside(cur)) {
			return "", last, errStudioSkillGuardRefused
		}
		if part == ".." {
			next, err := g.sys.open(fd, "..", dirFlags, 0)
			if err != nil {
				return "", last, err
			}
			unix.Close(fd)
			fd, cur = next, filepath.Dir(cur)
			if unix.Fstat(fd, &last) != nil {
				return "", last, errStudioSkillGuardRefused
			}
			continue
		}
		var st unix.Stat_t
		if err := g.sys.stat(fd, part, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return "", last, err
		}
		if guarded && g.accounts(&st) {
			return "", last, errStudioSkillGuardRefused
		}
		switch st.Mode & unix.S_IFMT {
		case unix.S_IFLNK:
			if hops++; hops > studioSkillGuardHops {
				return "", last, errStudioSkillGuardRefused
			}
			buf := make([]byte, cortexskills.MaxPathBytes+1)
			n, err := g.sys.readlink(fd, part, buf)
			if err != nil || n == 0 || n > cortexskills.MaxPathBytes {
				return "", last, errStudioSkillGuardRefused
			}
			target := string(buf[:n])
			if strings.HasPrefix(target, "/") {
				root, err := g.sys.open(unix.AT_FDCWD, "/", dirFlags, 0)
				if err != nil {
					return "", last, err
				}
				unix.Close(fd)
				fd, cur = root, "/"
				if unix.Fstat(fd, &last) != nil {
					return "", last, errStudioSkillGuardRefused
				}
			}
			parts = append(strings.Split(target, "/"), parts...)
		case unix.S_IFDIR:
			next, err := g.sys.open(fd, part, dirFlags, 0)
			if err != nil {
				return "", last, err
			}
			var opened unix.Stat_t
			if unix.Fstat(next, &opened) != nil || opened.Dev != st.Dev || opened.Ino != st.Ino {
				unix.Close(next)
				return "", last, errStudioSkillGuardRefused
			}
			unix.Close(fd)
			fd, cur, last = next, filepath.Join(cur, part), opened
		case unix.S_IFREG:
			cur, last, isFile = filepath.Join(cur, part), st, true
		default:
			return "", last, errStudioSkillGuardRefused
		}
	}
	if guarded && (g.accounts(&last) || g.textInside(cur)) {
		return "", last, errStudioSkillGuardRefused
	}
	return cur, last, nil
}

func (g *studioSkillGuard) resolve(p string) (string, bool) {
	if g == nil || !g.ok {
		return "", false
	}
	if c, ok := g.known[p]; ok {
		return c, c != ""
	}
	c, _, err := g.walk(p, true)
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
