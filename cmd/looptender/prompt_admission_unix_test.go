//go:build unix

package main

import (
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/prompt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPromptAdmissionSymlinkPolicy(t *testing.T) {
	f, path := policyFixture(t)
	target := filepath.Join(f.root, "retained.md")
	if e := os.Rename(path, target); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(target, path); e != nil {
		t.Fatal(e)
	}
	cfg, e := config.Load(f.config)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = prompt.ComposeWake(cfg.Loop); e != nil {
		t.Fatal("read symlink refused", e)
	}
	if _, e = applyPromptPolicy(cfg, f.config, time.Now(), promptApplyOptions{}); e == nil {
		t.Fatal("apply followed symlink")
	}
	if i, e := os.Lstat(path); e != nil || i.Mode()&os.ModeSymlink == 0 {
		t.Fatal("link changed")
	}
}
