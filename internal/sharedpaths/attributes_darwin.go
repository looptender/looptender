package sharedpaths

import (
	"io"
	"path/filepath"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

type scanCounts struct{ entries, names, opens, closes int }

func (a *acquisition) scanAttributes(r repository, roots []string) (counts scanCounts, err error) {
	if len(roots) > 127 {
		return counts, errUnavailable
	}
	excludedRoots := make(map[string]bool, len(roots)+1)
	excludedRoots[".git"] = true
	for _, p := range roots {
		if !validPath(p) || p == ".git" {
			return counts, errUnavailable
		}
		excludedRoots[p] = true
	}
	var visit func(string, string, int) error
	visit = func(path, relative string, depth int) (err error) {
		if depth > maxDepth || a.b.check() != nil {
			return errUnavailable
		}
		f, e := a.openDir(path)
		if e != nil {
			return e
		}
		counts.opens++
		defer func() {
			counts.closes++
			if a.closeFile(f) != nil {
				err = errCleanupUnknown
			}
		}()
		before, e := fdStat(f)
		if e != nil {
			return e
		}
		for {
			if a.b.check() != nil {
				return errUnavailable
			}
			names, e := f.Readdirnames(1)
			if len(names) > 0 {
				name := names[0]
				counts.entries++
				// The overflow name may be returned, but is not statted/opened/retained.
				if counts.entries > maxEntries || len(name) > 255 || counts.names+len(name) > maxNames || !utf8.ValidString(name) {
					return errUnavailable
				}
				counts.names += len(name)
				rel := name
				if relative != "" {
					rel = relative + "/" + name
				}
				if !validPath(rel) {
					return errUnavailable
				}
				if name == ".gitattributes" {
					return errUnavailable
				}
				child := filepath.Join(path, name)
				_, o, se := a.observe(child, 0, false)
				if se != nil || o.absent {
					return errUnavailable
				}
				if old, ok := a.observations[child]; ok {
					if old.absent || old.meta != o.meta {
						return errUnavailable
					}
				} else {
					a.observations[child] = o
				}
				if excludedRoots[rel] {
					continue
				}
				if name == ".git" {
					return errUnavailable
				}
				switch o.meta.mode & unix.S_IFMT {
				case unix.S_IFDIR:
					if e = visit(child, rel, depth+1); e != nil {
						return e
					}
				case unix.S_IFREG, unix.S_IFLNK: // Ordinary symlink leaves are never followed.
				default:
					return errUnavailable
				}
			}
			if e == io.EOF {
				break
			}
			if e != nil {
				return errUnavailable
			}
		}
		after, e := fdStat(f)
		if e != nil || after != before {
			return errUnavailable
		}
		return a.b.check()
	}
	err = visit(r.work, "", 0)
	return counts, err
}

// scanPackNames checks only the bounded admitted objects/pack directory, without
// opening pack contents or following any entry. Git's object reader handles
// qualified pack storage; promisor/alternate layouts remain unavailable.
func (a *acquisition) scanPackNames(common string) (err error) {
	p := filepath.Join(common, "objects", "pack")
	if _, err = a.directory(p); err != nil {
		return err
	}
	f, err := a.openDir(p)
	if err != nil {
		return err
	}
	defer func() {
		if a.closeFile(f) != nil {
			err = errCleanupUnknown
		}
	}()
	count := 0
	for {
		if a.b.check() != nil {
			return errUnavailable
		}
		rows, e := f.Readdirnames(1)
		if len(rows) > 0 {
			count++
			n := rows[0]
			if count > 1024 || len(n) != 50 && len(n) != 49 {
				return errUnavailable
			}
			// Only pack-<40 lowercase hex>.pack or .idx.
			ext := filepath.Ext(n)
			if len(n) < 46 || n[:5] != "pack-" || !oid(n[5:45]) || (ext != ".pack" && ext != ".idx") {
				return errUnavailable
			}
			_, o, se := a.remember(filepath.Join(p, n), 0, false)
			if se != nil || o.absent || o.meta.mode&unix.S_IFMT != unix.S_IFREG {
				return errUnavailable
			}
		}
		if e == io.EOF {
			return nil
		}
		if e != nil {
			return errUnavailable
		}
	}
}
