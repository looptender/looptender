//go:build darwin || linux

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

const (
	accountClaudeImageUnused   = 24 * time.Hour
	accountClaudeImageStaging  = ".staging-"
	accountClaudeImageStagedAt = time.Hour
	accountClaudeImageMaxBytes = 512 << 20
)

type accountClaudeFileID struct {
	dev, ino, nlink uint64
	size            int64
	mtime, ctime    int64
	mode, uid       uint32
}

func accountClaudeFileIDOf(st *unix.Stat_t) accountClaudeFileID {
	return accountClaudeFileID{
		dev: uint64(st.Dev), ino: uint64(st.Ino), nlink: uint64(st.Nlink), size: st.Size,
		mtime: st.Mtim.Nano(), ctime: st.Ctim.Nano(), mode: uint32(st.Mode), uid: st.Uid,
	}
}

type accountClaudeSource struct {
	id     accountClaudeFileID
	digest string
}

type accountClaudeImageCache struct {
	mu      sync.Mutex
	sources map[string]accountClaudeSource
	images  map[string]accountClaudeFileID
	bundles map[string]claudeBundleID
}

var accountClaudeImages = &accountClaudeImageCache{}

func (c *accountClaudeImageCache) verified(ctx context.Context, path string) (string, func() error, func(), error) {
	image, err := c.admitted(ctx, path)
	if err != nil {
		return "", nil, nil, err
	}
	dir := filepath.Dir(image)
	c.mu.Lock()
	want := c.images[image]
	bundle, bundled := c.bundles[image]
	if bundled {
		dir, _ = claudeBundleParent(image)
	}
	c.mu.Unlock()
	unchanged := func() error {
		if bundled {
			if current, err := claudeBundleSnapshot(dir, true); err != nil || current != bundle {
				return errClaudeImage
			}
			return nil
		}
		var st unix.Stat_t
		if accountClaudePrivateDir(dir) != nil || unix.Lstat(image, &st) != nil || accountClaudeFileIDOf(&st) != want {
			c.mu.Lock()
			delete(c.images, image)
			c.mu.Unlock()
			return errors.New("unverified_cli")
		}
		return nil
	}
	used := func() {
		now := time.Now()
		_ = os.Chtimes(dir, now, now)
	}
	return image, unchanged, used, nil
}

func (c *accountClaudeImageCache) admitted(ctx context.Context, path string) (string, error) {
	unverified := errors.New("unverified_cli")
	if err := ctx.Err(); err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sources == nil {
		c.sources, c.images = map[string]accountClaudeSource{}, map[string]accountClaudeFileID{}
	}
	root := accountClaudeImageRoot()
	if err := accountClaudePrivateRoot(root); err != nil {
		return "", unverified
	}
	if parent, ok := claudeBundleParent(path); ok {
		return c.admitBundle(ctx, root, parent)
	}
	f, err := accountClaudeQuotaOpen(path)
	if err != nil {
		return "", unverified
	}
	defer f.Close()
	st, err := accountClaudeFstat(f)
	if err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Size > accountClaudeImageMaxBytes {
		return "", unverified
	}
	source := accountClaudeFileIDOf(&st)
	known, ok := c.sources[path]
	if !ok || known.id != source {
		digest, err := accountClaudeDigest(ctx, f)
		if err != nil {
			return "", err
		}
		known = accountClaudeSource{id: source, digest: digest}
		c.sources[path] = known
	}
	dir := filepath.Join(root, known.digest)
	image := filepath.Join(dir, "claude")
	if c.current(dir, image) {
		return image, nil
	}
	delete(c.images, image)
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return "", unverified
		}
		staged, _, cleanup, err := accountClaudeQuotaCopy(ctx, f, root, accountClaudeImageStaging, func(got string) bool { return got == known.digest })
		if err != nil {
			if cleanup != nil {
				cleanup()
			}
			delete(c.sources, path)
			return "", err
		}
		if err := os.Rename(filepath.Dir(staged), dir); err != nil {
			cleanup()
			if !errors.Is(err, os.ErrExist) && !errors.Is(err, unix.ENOTEMPTY) {
				return "", unverified
			}
		}
	}
	if err := c.admit(ctx, dir, image, known.digest); err != nil {
		if ctx.Err() == nil {
			_ = os.RemoveAll(dir)
		}
		return "", err
	}
	c.prune(root, known.digest)
	return image, nil
}

func (c *accountClaudeImageCache) current(dir, image string) bool {
	want, ok := c.images[image]
	if !ok || accountClaudePrivateDir(dir) != nil {
		return false
	}
	var st unix.Stat_t
	return unix.Lstat(image, &st) == nil && accountClaudeFileIDOf(&st) == want
}

func (c *accountClaudeImageCache) admit(ctx context.Context, dir, image, digest string) error {
	unverified := errors.New("unverified_cli")
	if err := accountClaudePrivateDir(dir); err != nil {
		return unverified
	}
	f, err := accountClaudeQuotaOpen(image)
	if err != nil {
		return unverified
	}
	defer f.Close()
	st, err := accountClaudeFstat(f)
	if err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&0777 != 0500 || st.Uid != uint32(os.Getuid()) || st.Nlink != 1 || st.Size > accountClaudeImageMaxBytes {
		return unverified
	}
	got, err := accountClaudeDigest(ctx, f)
	if err != nil {
		return err
	}
	if got != digest {
		return unverified
	}
	if err := accountClaudeSignature(ctx, image); err != nil {
		return err
	}
	var after unix.Stat_t
	if unix.Lstat(image, &after) != nil || accountClaudeFileIDOf(&after) != accountClaudeFileIDOf(&st) {
		return unverified
	}
	c.images[image] = accountClaudeFileIDOf(&after)
	return nil
}

func (c *accountClaudeImageCache) prune(root, keep string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	now := time.Now()
	for _, e := range entries {
		name := e.Name()
		if name == keep {
			continue
		}
		path := filepath.Join(root, name)
		if _, inUse := c.bundles[filepath.Join(path, claudeBundleProgram)]; inUse {
			continue
		}
		if _, inUse := c.images[filepath.Join(path, "claude")]; inUse {
			continue
		}
		info, err := os.Lstat(path)
		if err != nil {
			continue
		}
		limit := accountClaudeImageUnused
		if strings.HasPrefix(name, accountClaudeImageStaging) {
			limit = accountClaudeImageStagedAt
		}
		if now.Sub(info.ModTime()) > limit {
			_ = os.RemoveAll(path)
		}
	}
}

func accountClaudeFstat(f *os.File) (unix.Stat_t, error) {
	var st unix.Stat_t
	raw, err := f.SyscallConn()
	if err != nil {
		return st, err
	}
	var statErr error
	if err := raw.Control(func(fd uintptr) { statErr = unix.Fstat(int(fd), &st) }); err != nil {
		return st, err
	}
	return st, statErr
}

func accountClaudeDigest(ctx context.Context, f *os.File) (string, error) {
	unverified := errors.New("unverified_cli")
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", unverified
	}
	h := sha256.New()
	buf := make([]byte, 256<<10)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := f.Read(buf)
		total += int64(n)
		if total > accountClaudeImageMaxBytes {
			return "", unverified
		}
		h.Write(buf[:n])
		if err == io.EOF {
			return hex.EncodeToString(h.Sum(nil)), nil
		}
		if err != nil {
			return "", unverified
		}
	}
}

func accountClaudePrivateRoot(root string) error {
	if err := os.MkdirAll(filepath.Dir(root), 0700); err != nil {
		return err
	}
	if err := os.Mkdir(root, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return accountClaudePrivateDir(root)
}

func accountClaudePrivateDir(path string) error {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Mode&0777 != 0700 || st.Uid != uint32(os.Getuid()) {
		return errors.New("unverified_cli")
	}
	return nil
}
