package lanedisk

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
)

var CacheNames = []string{"gocache", "npm-cache", "pip-cache"}

const MaxEntries = 2_000_000

var threadID = regexp.MustCompile(`^thr_[A-Za-z0-9_-]{1,128}$`)

type Usage struct {
	Bytes    int64
	Freeable int64
	Complete bool
}

type Measurer struct {
	seen map[fileID]bool
}

type fileID struct{ dev, ino uint64 }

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

func Size(ctx context.Context, dir string) (bytes int64, complete bool) {
	var m Measurer
	u := m.Measure(ctx, dir)
	return u.Bytes, u.Complete
}

type Cache struct {
	Name string
	Path string
}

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
