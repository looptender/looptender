package config

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	snapfile "github.com/looptender/looptender/internal/snapshot"
)

type sourceSnapshot struct {
	path   string
	size   int64
	sum    [sha256.Size]byte
	absent bool
}

func snapshotFile(path string) sourceSnapshot {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return sourceSnapshot{path: path, absent: true}
	}
	raw, err := snapfile.ReadRegular(path, MaxFileBytes)
	if err != nil {
		return sourceSnapshot{path: path, absent: true}
	}
	return snapshot(path, raw)
}

func snapshot(path string, raw []byte) sourceSnapshot {
	return sourceSnapshot{path: path, size: int64(len(raw)), sum: sha256.Sum256(raw)}
}

func (s sourceSnapshot) matches() bool {
	if s.path == "" {
		return true
	}
	if s.absent {
		return snapshotFile(s.path).absent
	}
	info, err := os.Stat(s.path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != s.size {
		return false
	}
	f, err := snapfile.OpenRegular(s.path)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != s.size {
		return false
	}
	h := sha256.New()
	if n, err := io.Copy(h, io.LimitReader(f, s.size+1)); err != nil || n != s.size {
		return false
	}
	return bytes.Equal(h.Sum(nil), s.sum[:])
}

func (c *Config) CheckSources() error {
	if !c.source.matches() {
		return errors.New("configuration changed or is unreadable")
	}
	if c.FallbackSet != nil && !c.FallbackSet.source.matches() {
		return errors.New("fallback configuration changed or is unreadable")
	}
	if !c.routesSource.matches() {
		return errors.New("standard route list changed")
	}
	return nil
}

func (c *Config) ReadAt() time.Time { return c.readAt }

func (c *Config) SourcesUnavailable() bool {
	unavailable := false
	for _, s := range []sourceSnapshot{c.source, fallbackSource(c), c.routesSource} {
		if s.path == "" {
			continue
		}
		if sourceUnreadable(s.path) {
			unavailable = unavailable || !s.absent
			continue
		}
		if s.absent || !s.matches() {
			return false
		}
	}
	return unavailable
}

func (c *Config) SourceSum(path string) (string, bool) {
	for _, s := range []sourceSnapshot{c.source, fallbackSource(c), c.routesSource} {
		if s.path != "" && s.path == path && !s.absent {
			return fmt.Sprintf("%x", s.sum), true
		}
	}
	return "", false
}

func (c *Config) Path() string { return c.source.path }

func (c *Config) SourcesDigest() string {
	if c.source.path == "" {
		return ""
	}
	h := sha256.New()
	for _, s := range []sourceSnapshot{c.source, fallbackSource(c), c.routesSource} {
		fmt.Fprintf(h, "%q:%d:%x:%t;", s.path, s.size, s.sum, s.absent)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func fallbackSource(c *Config) sourceSnapshot {
	if c.FallbackSet == nil {
		return sourceSnapshot{}
	}
	return c.FallbackSet.source
}

func sourceUnreadable(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return true
	}
	f, err := snapfile.OpenRegular(path)
	if err != nil {
		return true
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return true
	}
	_, err = io.Copy(io.Discard, io.LimitReader(f, (1<<20)+1))
	return err != nil
}

func (c *Config) UnreadableSources() bool {
	for _, s := range []sourceSnapshot{c.source, fallbackSource(c), c.routesSource} {
		if s.path != "" && !s.absent && sourceUnreadable(s.path) {
			return true
		}
	}
	return false
}

func (c *Config) MarkSourcesStale() {
	if c.source.path != "" {
		c.source.absent, c.source.size = false, -1
	}
}

func (c *Config) CheckSourceBytes(configRaw, fallbackRaw []byte) error {
	matches := func(s sourceSnapshot, raw []byte) bool {
		return s.path != "" && !s.absent && raw != nil && int64(len(raw)) == s.size && sha256.Sum256(raw) == s.sum
	}
	if !matches(c.source, configRaw) {
		return errors.New("configuration read does not match loaded source")
	}
	if c.FallbackSet != nil {
		if !matches(c.FallbackSet.source, fallbackRaw) {
			return errors.New("fallback read does not match loaded source")
		}
	} else if fallbackRaw != nil {
		return errors.New("unexpected fallback source read")
	}
	return nil
}

func NotLoaded(path, loop, stateDir string) *Config {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	c := &Config{notLoaded: true, source: sourceSnapshot{path: path, absent: true}}
	c.Loop.Name, c.Loop.StateDir = loop, stateDir
	return c
}

func (c *Config) IsLoaded() bool { return !c.notLoaded }

func MainFile(path string) (loop, stateDir, sum string, err error) {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	raw, err := snapfile.ReadRegular(path, MaxFileBytes)
	if err != nil {
		return "", "", "", err
	}
	cfg, err := parseResolvedConfig(path, raw)
	if err != nil {
		return "", "", "", err
	}
	return cfg.Loop.Name, cfg.Loop.StateDir, cfg.SourceDigest(), nil
}
