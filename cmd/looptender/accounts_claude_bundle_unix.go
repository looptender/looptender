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

	"github.com/looptender/looptender/internal/accounts"
	"golang.org/x/sys/unix"
)

const claudeBundleProgram = "claude.app/Contents/MacOS/claude"

var claudeBundleFiles = [...]string{
	claudeBundleProgram, "claude.app/Contents/Info.plist",
	"claude.app/Contents/CodeResources", "claude.app/Contents/_CodeSignature/CodeResources",
}
var claudeBundleDirs = [...]string{"claude.app", "claude.app/Contents", "claude.app/Contents/MacOS", "claude.app/Contents/_CodeSignature"}
var errClaudeImage = errors.New("unverified_cli")

type claudeBundleID struct {
	dirs  [len(claudeBundleDirs)]accountClaudeFileID
	files [len(claudeBundleFiles)]accountClaudeFileID
}

func claudeBundleParent(path string) (string, bool) {
	return strings.CutSuffix(path, "/"+claudeBundleProgram)
}

func claudeTrustedParents(dir string) bool {
	if strings.HasPrefix(dir, "/var/") {
		if target, err := os.Readlink("/var"); err == nil && (target == "private/var" || target == "/private/var") {
			dir = "/private" + dir
		}
	}
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return false
	}
	for {
		var st unix.Stat_t
		if unix.Lstat(dir, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || (st.Uid != 0 && st.Uid != uint32(os.Getuid())) || (st.Mode&0022 != 0 && st.Mode&unix.S_ISVTX == 0) {
			return false
		}
		if dir == "/" {
			return true
		}
		dir = filepath.Dir(dir)
	}
}

func claudeBundleSnapshot(parent string, private bool) (claudeBundleID, error) {
	var id claudeBundleID
	if !claudeTrustedParents(parent) || private && accountClaudePrivateDir(parent) != nil {
		return id, errClaudeImage
	}
	for i, name := range claudeBundleDirs {
		path := filepath.Join(parent, name)
		var st unix.Stat_t
		if unix.Lstat(path, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Mode&0022 != 0 || st.Uid != uint32(os.Getuid()) && st.Uid != 0 || private && accountClaudePrivateDir(path) != nil {
			return id, errClaudeImage
		}
		id.dirs[i] = accountClaudeFileIDOf(&st)
		d, err := os.Open(path)
		if err != nil {
			return id, errClaudeImage
		}
		count := [...]int{1, 4, 1, 1}[i]
		entries, err := d.Readdirnames(count + 1)
		d.Close()
		if err != nil || len(entries) != count {
			return id, errClaudeImage
		}
	}
	var total int64
	for i, name := range claudeBundleFiles {
		var st unix.Stat_t
		if unix.Lstat(filepath.Join(parent, name), &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&0022 != 0 || st.Nlink != 1 || st.Uid != uint32(os.Getuid()) && st.Uid != 0 || st.Size <= 0 || st.Size > accountClaudeImageMaxBytes-total {
			return id, errClaudeImage
		}
		mode := uint32(0400)
		if i == 0 {
			mode = 0500
		}
		if private && (st.Uid != uint32(os.Getuid()) || uint32(st.Mode)&07777 != mode) {
			return id, errClaudeImage
		}
		total += st.Size
		id.files[i] = accountClaudeFileIDOf(&st)
	}
	return id, nil
}

func (c *accountClaudeImageCache) bundleDigest(ctx context.Context, parent string, id claudeBundleID, source bool) (string, error) {
	h := sha256.New()
	for i, name := range claudeBundleFiles {
		path := filepath.Join(parent, name)
		if known, ok := c.sources[path]; source && ok && known.id == id.files[i] {
			io.WriteString(h, known.digest)
			continue
		}
		f, err := accountClaudeQuotaOpen(path)
		if err != nil {
			return "", errClaudeImage
		}
		st, err := accountClaudeFstat(f)
		if err != nil || accountClaudeFileIDOf(&st) != id.files[i] {
			f.Close()
			return "", errClaudeImage
		}
		digest, err := accountClaudeDigest(ctx, f)
		f.Close()
		if err != nil {
			return "", err
		}
		if source {
			c.sources[path] = accountClaudeSource{id: id.files[i], digest: digest}
		}
		io.WriteString(h, digest)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyClaudeBundleFile(ctx context.Context, src, dst string, want accountClaudeFileID, mode os.FileMode) error {
	f, err := accountClaudeQuotaOpen(src)
	if err != nil {
		return errClaudeImage
	}
	defer f.Close()
	st, err := accountClaudeFstat(f)
	if err != nil || accountClaudeFileIDOf(&st) != want {
		return errClaudeImage
	}
	if !cloneClaudeFile(f, dst) {
		out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return errClaudeImage
		}
		defer out.Close()
		for left := want.size; left > 0; {
			if err := ctx.Err(); err != nil {
				return err
			}
			n, err := io.CopyN(out, f, min(left, 1<<20))
			if err != nil {
				return errClaudeImage
			}
			left -= n
		}
		if out.Close() != nil {
			return errClaudeImage
		}
	}
	if os.Chmod(dst, mode) != nil {
		return errClaudeImage
	}
	return nil
}

func stageClaudeBundle(ctx context.Context, src, dst string, id claudeBundleID) error {
	stage, err := os.MkdirTemp(filepath.Dir(dst), accountClaudeImageStaging)
	if err != nil {
		return errClaudeImage
	}
	defer os.RemoveAll(stage)
	for _, name := range claudeBundleDirs {
		if os.Mkdir(filepath.Join(stage, name), 0700) != nil {
			return errClaudeImage
		}
	}
	for i, name := range claudeBundleFiles {
		mode := os.FileMode(0400)
		if i == 0 {
			mode = 0500
		}
		if err := copyClaudeBundleFile(ctx, filepath.Join(src, name), filepath.Join(stage, name), id.files[i], mode); err != nil {
			return err
		}
	}
	if err := os.Rename(stage, dst); err != nil && !errors.Is(err, os.ErrExist) && !errors.Is(err, unix.ENOTEMPTY) {
		return errClaudeImage
	}
	return nil
}

func (c *accountClaudeImageCache) admitBundle(ctx context.Context, root, src string) (string, error) {
	if !claudeTrustedParents(root) {
		return "", errClaudeImage
	}
	source, err := claudeBundleSnapshot(src, false)
	if err != nil {
		return "", err
	}
	digest, err := c.bundleDigest(ctx, src, source, true)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, digest)
	image := filepath.Join(dir, claudeBundleProgram)
	if known, ok := c.bundles[image]; ok {
		if current, err := claudeBundleSnapshot(dir, true); err == nil && current == known {
			return image, nil
		}
		delete(c.bundles, image)
		_ = os.RemoveAll(dir)
		return "", errClaudeImage
	}
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		if err := stageClaudeBundle(ctx, src, dir, source); err != nil {
			return "", err
		}
	}
	before, err := claudeBundleSnapshot(dir, true)
	if err == nil {
		var got string
		got, err = c.bundleDigest(ctx, dir, before, false)
		if err == nil && got != digest {
			err = errClaudeImage
		}
	}
	if err == nil {
		err = accountClaudeSignature(ctx, filepath.Join(dir, "claude.app"))
	}
	if err == nil {
		err = accountClaudeSignature(ctx, image)
	}
	if after, e := claudeBundleSnapshot(dir, true); err != nil || e != nil || before != after {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		_ = os.RemoveAll(dir)
		return "", errClaudeImage
	}
	if c.bundles == nil {
		c.bundles = map[string]claudeBundleID{}
	}
	c.bundles[image] = before
	c.prune(root, digest)
	return image, nil
}

func accountClaudeLauncherSafe(cli, program string) bool {
	if _, ok := claudeBundleParent(program); !ok || cli == program {
		return true
	}
	if _, err := os.Lstat(cli); errors.Is(err, os.ErrNotExist) {
		cli = accounts.ClaudeInstallLauncher(cli)
	}
	for i := 0; i < 16; i++ {
		if !claudeTrustedParents(filepath.Dir(cli)) {
			return false
		}
		if cli == program {
			return true
		}
		target, err := os.Readlink(cli)
		if err != nil {
			return false
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(cli), target)
		}
		cli = filepath.Clean(target)
	}
	return false
}
