// Package lanedisk measures the disk a loop's lanes use: their worktrees and
// the build caches in their thread storage. It reads and never writes; the
// cleanup that frees what it lists lives with the person-only panel action.
package lanedisk

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
)

// CacheNames are the only directories in a lane's thread storage that are
// counted as caches: the fallback names docs/coordinating-lanes.md gives a
// lane whose sandbox refuses the shared cache. Anything else in thread
// storage (notes, history, memory) is never counted and never removed.
var CacheNames = []string{"gocache", "npm-cache", "pip-cache"}

// MaxEntries bounds one measurement. A larger tree is reported as a lower
// bound, never silently as its full size.
const MaxEntries = 2_000_000

var threadID = regexp.MustCompile(`^thr_[A-Za-z0-9_-]{1,128}$`)

// Usage is what a tree takes on disk. Bytes is allocated space, each file
// counted once however many links it has; Freeable leaves out files with
// another link, which removing this tree would not free, so it is a lower
// bound of what removal frees. Complete is false when the walk stopped early
// or could not read part of the tree.
type Usage struct {
	Bytes    int64
	Freeable int64
	Complete bool
}

// Measurer measures trees, counting each file (device and inode) once
// across every tree it measures. It is not safe for concurrent use.
type Measurer struct {
	seen map[fileID]bool
}

type fileID struct{ dev, ino uint64 }

// Measure walks dir without following symbolic links and stops at
// MaxEntries or when ctx ends.
func (m *Measurer) Measure(ctx context.Context, dir string) Usage {
	if m.seen == nil {
		m.seen = map[fileID]bool{}
	}
	u := Usage{Complete: true}
	entries := 0
	stop := errors.New("stop")
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			u.Complete = false
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		entries++
		if entries > MaxEntries || ctx.Err() != nil {
			u.Complete = false
			return stop
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			u.Complete = false
			return nil
		}
		f := fileUsage(info)
		if f.known {
			id := fileID{f.dev, f.ino}
			if m.seen[id] {
				return nil
			}
			m.seen[id] = true
		}
		u.Bytes += f.bytes
		if f.links <= 1 {
			u.Freeable += f.bytes
		}
		return nil
	})
	if err != nil && !errors.Is(err, stop) {
		u.Complete = false
	}
	return u
}

// Size is Measure with a measurer of its own: the allocated bytes of dir.
func Size(ctx context.Context, dir string) (bytes int64, complete bool) {
	var m Measurer
	u := m.Measure(ctx, dir)
	return u.Bytes, u.Complete
}

// Cache is one cache directory found in a lane's thread storage.
type Cache struct {
	Name string
	Path string
}

// Caches lists the cache directories present in the thread storage of
// thread below root. Only real directories named in CacheNames, directly in
// root/thread, are listed; a symbolic link is not. An invalid thread ID, or a
// thread storage that is missing or itself a link, lists nothing.
func Caches(root, thread string) []Cache {
	if !threadID.MatchString(thread) || !filepath.IsAbs(root) {
		return nil
	}
	dir := filepath.Join(root, thread)
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return nil
	}
	var out []Cache
	for _, name := range CacheNames {
		p := filepath.Join(dir, name)
		if fi, err := os.Lstat(p); err == nil && fi.IsDir() {
			out = append(out, Cache{Name: name, Path: p})
		}
	}
	return out
}

// IsCachePath reports whether path is exactly a cache directory Caches
// would list for some thread below root. Cleanup checks every path with it
// again before removing anything.
func IsCachePath(root, path string) bool {
	if !filepath.IsAbs(root) || !filepath.IsAbs(path) {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	if err != nil {
		return false
	}
	thread, name := filepath.Split(rel)
	thread = filepath.Clean(thread)
	if !threadID.MatchString(thread) {
		return false
	}
	for _, n := range CacheNames {
		if name == n {
			return true
		}
	}
	return false
}
