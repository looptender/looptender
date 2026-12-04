package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Only endpoint-test directories change acquisition. Enumeration continues to
// determine names/order; regular-file metadata/content retain the legacy path.
func dockPRObservedInfo(path string, d fs.DirEntry) (os.FileInfo, error) {
	return dockPRWindowsInfo(path, d, dockPRFreshDirectoryOpen)
}
func dockPRWindowsInfo(path string, d fs.DirEntry, open func(string) (dockPRDirectoryFile, error)) (os.FileInfo, error) {
	info, err := d.Info()
	if err != nil {
		return nil, err
	}
	if info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return nil, errors.New("reparse/irregular fixture entry refused")
	}
	if !info.IsDir() {
		return info, nil
	}
	return dockPRDirectoryMetadata(path, open)
}
func dockPRFreshDirectoryOpen(path string) (dockPRDirectoryFile, error) {
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(ptr, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	var native windows.ByHandleFileInformation
	err = windows.GetFileInformationByHandle(h, &native)
	if err != nil || native.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || native.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return nil, errors.Join(errors.New("opened fixture directory unavailable/reparse/type mismatch"), err, windows.CloseHandle(h))
	}
	f := os.NewFile(uintptr(h), "fixture-directory")
	if f == nil {
		return nil, errors.Join(errors.New("fixture directory handle unavailable"), windows.CloseHandle(h))
	}
	return f, nil
}

// These fixtures hold no diagnostic directory handle across the operation.
// Each metadata acquisition is a new read-only open, stat and checked close.
func TestDockPRDeliveryWindowsFreshObserver(t *testing.T) {
	for _, operation := range []string{"no-handler", "guarded-GET", "directory-mtime-mutation"} {
		t.Run(operation, func(t *testing.T) {
			s, cfg, e := dockPRFixture(t)
			deliveryTrack(t, cfg)
			calls := 0
			if _, err := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, deliveryQuery(t, &calls), deliveryNow, realDeliveryOps()); err != nil {
				t.Fatal(err)
			}
			root := filepath.Dir(cfg.Path())
			var phases []dockPRWindowsPhase
			var events []string
			defer func() {
				b, err := json.Marshal(struct {
					Operation string
					Phases    []dockPRWindowsPhase
					Events    []string
				}{operation, phases, events})
				if err != nil {
					t.Error(err)
					return
				}
				t.Logf("WINDOWS_FRESH_OBSERVER %s", b)
			}()
			capture := func(name string) dockPRWindowsPhase {
				p := dockPRWindowsPhase{Name: name, Started: dockPRWindowsNow()}
				h := sha256.New()
				treeDigestWriteWithInfo(t, root, h, func(r treeDigestRecord) {
					rel, err := filepath.Rel(root, r.Path)
					if err != nil {
						t.Fatal("relative path unavailable")
					}
					r.Path = filepath.ToSlash(rel)
					p.Inventory = append(p.Inventory, r)
				}, func(path string, d fs.DirEntry) (os.FileInfo, error) {
					return dockPRWindowsInfo(path, d, func(path string) (dockPRDirectoryFile, error) {
						rel, err := filepath.Rel(root, path)
						if err != nil {
							return nil, err
						}
						events = append(events, "open:"+filepath.ToSlash(rel))
						f, err := dockPRFreshDirectoryOpen(path)
						if err != nil {
							return nil, err
						}
						return &dockPRTracedDirectory{f, filepath.ToSlash(rel), &events}, nil
					})
				})
				p.Digest = fmt.Sprintf("%x", h.Sum(nil))
				p.RegistryDigest, p.RegistryInventory = dockPRObservedTree(t, s.reader.directory)
				for n := range p.RegistryInventory {
					rel, err := filepath.Rel(s.reader.directory, p.RegistryInventory[n].Path)
					if err != nil {
						t.Fatal("registry relative path unavailable")
					}
					p.RegistryInventory[n].Path = filepath.ToSlash(rel)
				}
				p.Finished = dockPRWindowsNow()
				phases = append(phases, p)
				return p
			}
			before := capture("fresh-before")
			target := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
			if operation == "guarded-GET" {
				got := dockPRResponse(t, dockPRRequest(s, "GET", dockKey(e.ID), "&identifiers=1"))
				if got.View.State != "cached" {
					t.Error("expected cached")
				}
			}
			if operation == "directory-mtime-mutation" {
				if err := os.Chtimes(filepath.Join(cfg.Loop.StateDir, "targets", "primary"), target, target); err != nil {
					t.Fatal("directory mutation unsupported")
				}
			}
			after := capture("fresh-after")
			if operation == "directory-mtime-mutation" {
				if before.Digest == after.Digest {
					t.Error("fresh observer missed directory mutation")
				}
				if len(before.Inventory) != len(after.Inventory) {
					t.Fatal("mutation changed inventory")
				}
				found := false
				for n, a := range before.Inventory {
					b := after.Inventory[n]
					if a.Path == "state/targets/primary" {
						found = true
						if a.Mtime == target.UnixNano() || b.Mtime != target.UnixNano() {
							t.Error("exact directory mutation not observed")
						}
						a.Mtime = b.Mtime
					}
					if !reflect.DeepEqual(a, b) {
						t.Errorf("unexpected mutation at %q", a.Path)
					}
				}
				if !found {
					t.Error("directory absent")
				}
			} else if before.Digest != after.Digest {
				t.Error("fresh observer strict equality failed")
			}
			if before.RegistryDigest != after.RegistryDigest || calls != 6 {
				t.Error("registry or query changed")
			}
			// Every directory in both traversals must be freshly opened/stat'ed/closed,
			// in that order, before any subsequent directory acquisition.
			var want []string
			for _, phase := range []dockPRWindowsPhase{before, after} {
				for _, r := range phase.Inventory {
					if r.Type == os.ModeDir {
						want = append(want, "open:"+r.Path, "stat:"+r.Path, "close:"+r.Path)
					}
				}
			}
			if !reflect.DeepEqual(events, want) {
				t.Fatal("fresh acquisition/close schedule differs")
			}
		})
	}
}

type dockPRTracedDirectory struct {
	dockPRDirectoryFile
	relative string
	events   *[]string
}

func (f *dockPRTracedDirectory) Stat() (os.FileInfo, error) {
	*f.events = append(*f.events, "stat:"+f.relative)
	return f.dockPRDirectoryFile.Stat()
}
func (f *dockPRTracedDirectory) Close() error {
	*f.events = append(*f.events, "close:"+f.relative)
	return f.dockPRDirectoryFile.Close()
}

func TestDockPRDeliveryWindowsFreshByteParity(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "fictional"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "fictional", "bytes"), []byte("λ\n\x00\xff"), 0600); err != nil {
		t.Fatal(err)
	}
	// Independent static-tree oracle: assemble original byte schema directly,
	// using a fresh child handle for directory info, without the common walker.
	var expected, actual bytes.Buffer
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		i, err := d.Info()
		if err != nil {
			return err
		}
		if i.IsDir() {
			f, err := dockPRFreshDirectoryOpen(path)
			if err != nil {
				return err
			}
			i, err = f.Stat()
			ce := f.Close()
			if err != nil || ce != nil {
				return errors.Join(err, ce)
			}
		}
		fmt.Fprintf(&expected, "%s %v %d %d\n", path, i.Mode(), i.Size(), i.ModTime().UnixNano())
		if i.Mode().IsRegular() {
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			expected.Write(b)
		}
		return nil
	})
	if err != nil {
		t.Fatal("fresh static oracle acquisition failed")
	}
	treeDigestWriteWithInfo(t, root, &actual, nil, dockPRObservedInfo)
	if !bytes.Equal(expected.Bytes(), actual.Bytes()) {
		t.Fatal("fresh observer full input bytes/order mismatch")
	}
	digest, _ := dockPRObservedTree(t, root)
	if digest != fmt.Sprintf("%x", sha256.Sum256(expected.Bytes())) {
		t.Fatal("fresh observer digest mismatch")
	}
}
