package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMemoryInventoryUpgradePrivatePath(t *testing.T) {
	for _, kind := range []string{"public-file", "readonly-file", "public-parent", "checkout-file", "checkout-directory", "hardlink", "final-symlink"} {
		t.Run(kind, func(t *testing.T) {
			r, _, _, _ := upgradeFixture(t)
			dir := filepath.Dir(r.Target)
			switch kind {
			case "public-file":
				_ = os.Chmod(r.Target, 0644)
			case "readonly-file":
				_ = os.Chmod(r.Target, 0400)
			case "public-parent":
				_ = os.Chmod(dir, 0755)
			case "checkout-file":
				_ = os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: fictional\n"), 0600)
			case "checkout-directory":
				_ = os.Mkdir(filepath.Join(dir, ".git"), 0700)
			case "hardlink":
				if err := os.Link(r.Target, filepath.Join(dir, "alias.yaml")); err != nil {
					t.Fatal(err)
				}
			case "final-symlink":
				_ = os.Rename(r.Target, r.Target+".original")
				if err := os.Symlink(r.Target+".original", r.Target); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := inspectUpgradePath(r.Target, true); err == nil {
				t.Fatal("path policy admitted", kind)
			}
		})
	}
}
func TestMemoryInventoryUpgradeTransactionFailures(t *testing.T) {
	for _, fault := range []string{"short-write", "write-error", "temp-sync", "temp-close", "revalidation", "rename-before", "rename-after", "directory-sync", "parent-close", "readback", "foreign-temp", "temp-mode", "cleanup", "late-original", "late-source", "parent-replaced"} {
		t.Run(fault, func(t *testing.T) {
			r, _, _, d := upgradeFixture(t)
			p, err := inspectUpgradePath(r.Target, true)
			if err != nil {
				t.Fatal(err)
			}
			proposed := []byte("fictional replacement bytes\n")
			revalidate := func() error { return nil }
			readback := func() error { return nil }
			ops := d.files
			renameCount := 0
			originalClose := ops.close
			originalSync := ops.sync
			hit := false
			originalWrite := ops.write
			ops.write = func(f *os.File, b []byte) (int, error) {
				if fault == "short-write" {
					hit = true
					return 0, nil
				}
				if fault == "write-error" {
					hit = true
					return 0, errors.New("injected")
				}
				return originalWrite(f, b)
			}
			ops.rename = func(a, b string) error {
				renameCount++
				if fault == "rename-before" {
					hit = true
					return errors.New("injected")
				}
				err := os.Rename(a, b)
				if fault == "rename-after" {
					return errors.New("unknown after effect")
				}
				return err
			}
			ops.sync = func(f *os.File) error {
				if (fault == "temp-sync" && strings.Contains(f.Name(), ".memory-upgrade-")) || (fault == "directory-sync" && f.Name() == filepath.Dir(p.Path)) {
					hit = true
					return errors.New("injected")
				}
				return originalSync(f)
			}
			ops.close = func(f *os.File) error {
				err := originalClose(f)
				if (fault == "temp-close" && strings.Contains(f.Name(), ".memory-upgrade-")) || (fault == "parent-close" && f.Name() == filepath.Dir(p.Path)) {
					hit = true
					return errors.New("injected")
				}
				return err
			}
			if fault == "revalidation" || fault == "cleanup" {
				revalidate = func() error { return errors.New("injected") }
			}
			if fault == "cleanup" {
				ops.remove = func(string) error { return errors.New("injected") }
			}
			if fault == "readback" {
				readback = func() error { return errors.New("injected") }
			}
			foreign := ""
			ops.before = func(stage string) {
				if stage == "before_revalidate" && (fault == "foreign-temp" || fault == "temp-mode") {
					names, _ := filepath.Glob(filepath.Join(filepath.Dir(r.Target), ".memory-upgrade-*"))
					if len(names) != 1 {
						t.Fatal(names)
					}
					foreign = names[0]
					if fault == "foreign-temp" {
						_ = os.Rename(foreign, foreign+".owned")
						_ = os.WriteFile(foreign, []byte("foreign"), 0600)
					} else {
						_ = os.Chmod(foreign, 0644)
					}
				}
				if stage == "before_rename" && fault == "late-original" {
					_ = os.WriteFile(r.Target, []byte("changed original\n"), 0600)
				}
				if stage == "before_revalidate" && fault == "parent-replaced" {
					dir := filepath.Dir(r.Target)
					_ = os.Rename(dir, dir+".moved")
					_ = os.Mkdir(dir, 0700)
					_ = os.WriteFile(r.Target, []byte("foreign parent target"), 0600)
					t.Cleanup(func() { _ = os.RemoveAll(dir + ".moved") })
				}
				if stage == "readback" && fault == "late-source" {
					_ = os.WriteFile(r.Target, []byte("foreign post-publication"), 0600)
				}
			}
			out := replaceMemoryUpgrade(p, proposed, revalidate, readback, ops)
			switch fault {
			case "short-write", "write-error", "temp-sync", "temp-close", "directory-sync", "parent-close":
				if !hit {
					t.Fatal("fault hook did not fire")
				}
			}
			if out.Write == "replaced_verified" || renameCount > 1 {
				t.Fatalf("fault became success/retry: %+v count=%d", out, renameCount)
			}
			switch fault {
			case "rename-before", "rename-after", "directory-sync", "parent-close", "readback", "late-source":
				if out.Write != "outcome_unknown" {
					t.Fatal("uncertain publication/durability reported known", out)
				}
			}
			if foreign != "" {
				if _, err := os.Lstat(foreign); err != nil {
					t.Fatal("removed foreign or mode-changed object")
				}
			}
			if fault == "rename-after" || fault == "directory-sync" || fault == "parent-close" || fault == "readback" {
				raw, _ := os.ReadFile(r.Target)
				if string(raw) != string(proposed) {
					t.Fatal("automatic rollback/cleanup of destination")
				}
			}
		})
	}
}
