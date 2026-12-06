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

// Size is the apparent size, in bytes, of the regular files below dir. It
// never follows a symbolic link, so a link out of the tree is not counted,
// and it stops at MaxEntries or when ctx ends. Complete is false when it
// stopped early or could not read part of the tree.
func Size(ctx context.Context, dir string) (bytes int64, complete bool) {
	complete = true
	entries := 0
	stop := errors.New("stop")
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			complete = false
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		entries++
		if entries > MaxEntries || ctx.Err() != nil {
			complete = false
			return stop
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			complete = false
			return nil
		}
		bytes += info.Size()
		return nil
	})
	if err != nil && !errors.Is(err, stop) {
		complete = false
	}
	return bytes, complete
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
