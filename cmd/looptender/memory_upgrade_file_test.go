package main

import (
	"bytes"
	"context"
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
			out := replaceMemoryUpgrade(context.Background(), p, proposed, revalidate, readback, ops)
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

func TestMemoryInventoryUpgradeCancellationAtPublicationBoundary(t *testing.T) {
	for _, stage := range []string{"before_staging", "before_revalidate", "before_rename", "rename_attempt", "readback"} {
		t.Run(stage, func(t *testing.T) {
			r, req, report, d := upgradeFixture(t)
			preview, ok := upgradeRun(t, r, req, report, d, true, memoryMax)
			if !ok {
				t.Fatal(preview.Upgrade)
			}
			r.Apply = true
			r.Expect = preview.Upgrade.Private.Expect
			original, err := os.ReadFile(r.Target)
			if err != nil {
				t.Fatal(err)
			}
			originalPath, err := inspectUpgradePath(r.Target, true)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			hit := false
			created, renames, removals := 0, 0, 0
			var owned upgradeIdentity
			var temp string
			open, rename, remove := d.files.open, d.files.rename, d.files.remove
			d.files.open = func(path string, exclusive bool) (*os.File, error) {
				f, err := open(path, exclusive)
				if exclusive && err == nil {
					created++
					temp = path
					st, e := f.Stat()
					owned, e = upgradeIDIf(st, e)
					if e != nil {
						t.Fatal(e)
					}
				}
				return f, err
			}
			d.files.before = func(at string) {
				if at == stage {
					hit = true
					cancel()
				}
			}
			d.files.rename = func(a, b string) error {
				renames++
				if stage == "rename_attempt" {
					hit = true
					cancel()
				}
				return rename(a, b)
			}
			d.files.remove = func(path string) error {
				removals++
				st, err := os.Lstat(path)
				id, err := upgradeIDIf(st, err)
				if err != nil || path != temp || !upgradeSameObject(owned, id) {
					t.Fatal("cleanup did not target the invocation-owned temp")
				}
				return remove(path)
			}
			out, ok := memoryUpgradeRun(ctx, r, req, report, memorySetupEnvelope(&report, req, true, "unavailable", ""), true, memoryMax, d)
			got, err := os.ReadFile(r.Target)
			if err != nil {
				t.Fatal(err)
			}
			if !hit || ok {
				t.Fatalf("cancellation not exercised/refused: hit=%t ok=%t outcome=%+v", hit, ok, out.Upgrade)
			}
			postAttempt := stage == "rename_attempt" || stage == "readback"
			if postAttempt {
				if renames != 1 || created != 1 || removals != 0 || bytes.Equal(got, original) || out.Upgrade.Write != "outcome_unknown" || out.Upgrade.Reason != "readback_unavailable" {
					t.Fatalf("post-attempt cancellation retried/rolled back/reported known: renames=%d created=%d removals=%d outcome=%+v", renames, created, removals, out.Upgrade)
				}
			} else {
				if renames != 0 || !bytes.Equal(got, original) || !originalPath.current(true) || out.Upgrade.Write != "not_attempted" {
					t.Fatalf("prepublication cancellation changed original: renames=%d outcome=%+v", renames, out.Upgrade)
				}
				if stage == "before_staging" {
					if created != 0 || removals != 0 || out.Upgrade.Cleanup != "none" {
						t.Fatalf("cancelled operation staged: created=%d removals=%d outcome=%+v", created, removals, out.Upgrade)
					}
				} else if created != 1 || removals != 1 || out.Upgrade.Cleanup != "removed" {
					t.Fatalf("owned staging not cleaned: created=%d removals=%d outcome=%+v", created, removals, out.Upgrade)
				}
			}
			temps, err := filepath.Glob(filepath.Join(filepath.Dir(r.Target), ".memory-upgrade-*"))
			if err != nil || len(temps) != 0 {
				t.Fatalf("unexpected staging residue: %v %v", temps, err)
			}
		})
	}
}
