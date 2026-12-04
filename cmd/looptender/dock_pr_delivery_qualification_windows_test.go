package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Finite measurement only. Enumeration remains the acceptance oracle. Opening,
// retaining and closing these diagnostic handles can affect the observation;
// therefore no-handler and guarded-GET fixtures use the identical schedule.
// Sources: Microsoft CreateFileW (BACKUP_SEMANTICS / OPEN_REPARSE_POINT),
// GetFileInformationByHandle; Go1.26.11 os File.Stat vs DirEntry.Info.
// https://learn.microsoft.com/en-us/windows/win32/api/fileapi/nf-fileapi-createfilew
// https://learn.microsoft.com/en-us/windows/win32/api/fileapi/nf-fileapi-getfileinformationbyhandle
type dockPRWindowsHandle struct {
	file     *os.File
	relative string
}
type dockPRWindowsMetadata struct {
	Path                                    string
	At                                      string
	Type, Mode                              uint32
	Size, Mtime                             int64
	Attributes, Volume, IndexHigh, IndexLow uint32
}
type dockPRWindowsPhase struct {
	Name, Started, Finished, Digest string
	Inventory                       []treeDigestRecord
	RegistryDigest                  string
	RegistryInventory               []treeDigestRecord
	Handles                         []dockPRWindowsMetadata
	Lstat                           []treeDigestRecord
}

func dockPRWindowsNow() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func dockPRWindowsOpen(t *testing.T, root, relative string) dockPRWindowsHandle {
	t.Helper()
	// Owned, freshly constructed fixture only: reject reparse points at every
	// component below root. No hostile namespace/atomic no-follow claim.
	parts := strings.Split(filepath.FromSlash(relative), string(filepath.Separator))
	path := root
	for _, part := range append([]string{""}, parts...) {
		path = filepath.Join(path, part)
		ptr, err := windows.UTF16PtrFromString(path)
		if err != nil {
			t.Fatal("directory name unavailable")
		}
		attrs, err := windows.GetFileAttributes(ptr)
		if err != nil || attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || attrs&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
			t.Fatalf("%q directory/reparse qualification failed", relative)
		}
	}
	ptr, err := windows.UTF16PtrFromString(filepath.Join(root, filepath.FromSlash(relative)))
	if err != nil {
		t.Fatal("directory name unavailable")
	}
	h, err := windows.CreateFile(ptr, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		t.Fatalf("%q read-only directory open failed: %v", relative, err)
	}
	f := os.NewFile(uintptr(h), relative)
	if f == nil {
		windows.CloseHandle(h)
		t.Fatalf("%q directory handle unavailable", relative)
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		f.Close()
		t.Fatalf("%q opened directory qualification failed", relative)
	}
	return dockPRWindowsHandle{f, relative}
}
func dockPRWindowsHandleInfo(t *testing.T, h dockPRWindowsHandle) dockPRWindowsMetadata {
	t.Helper()
	var native windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(h.file.Fd()), &native); err != nil {
		t.Fatalf("%q identity unavailable", h.relative)
	}
	if native.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || native.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		t.Fatalf("%q no longer qualified directory", h.relative)
	}
	if native.FileIndexHigh == 0 && native.FileIndexLow == 0 {
		t.Fatalf("%q identity unsupported/unqualified", h.relative)
	}
	i, err := h.file.Stat()
	if err != nil {
		t.Fatalf("%q handle metadata unavailable", h.relative)
	}
	// Native identity and File.Stat are separately queried on the same held
	// object, not an atomic metadata snapshot. Refuse inconsistent mtimes.
	if i.ModTime().UnixNano() != native.LastWriteTime.Nanoseconds() {
		t.Fatalf("%q handle metadata reads disagree", h.relative)
	}
	return dockPRWindowsMetadata{h.relative, dockPRWindowsNow(), uint32(i.Mode().Type()), uint32(i.Mode()), i.Size(), i.ModTime().UnixNano(), native.FileAttributes, native.VolumeSerialNumber, native.FileIndexHigh, native.FileIndexLow}
}
func dockPRWindowsEnum(t *testing.T, root, name string) dockPRWindowsPhase {
	t.Helper()
	p := dockPRWindowsPhase{Name: name, Started: dockPRWindowsNow()}
	p.Digest, p.Inventory = treeDigestWithRecords(t, root)
	if len(p.Inventory) > 128 {
		t.Fatal("fixture inventory exceeded finite bound")
	}
	for n := range p.Inventory {
		rel, err := filepath.Rel(root, p.Inventory[n].Path)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			t.Fatal("fixture path escaped")
		}
		p.Inventory[n].Path = filepath.ToSlash(rel)
	}
	p.Finished = dockPRWindowsNow()
	return p
}
func dockPRWindowsInventories(t *testing.T, root, registry, name string) dockPRWindowsPhase {
	t.Helper()
	p := dockPRWindowsEnum(t, root, name)
	r := dockPRWindowsEnum(t, registry, name+"-registry")
	p.RegistryDigest = r.Digest
	p.RegistryInventory = r.Inventory
	p.Finished = r.Finished
	return p
}
func dockPRWindowsLstat(t *testing.T, root string, handles []dockPRWindowsHandle) []treeDigestRecord {
	t.Helper()
	var out []treeDigestRecord
	for n, h := range handles {
		i, err := os.Lstat(filepath.Join(root, filepath.FromSlash(h.relative)))
		if err != nil {
			t.Fatalf("%q Lstat unavailable", h.relative)
		}
		out = append(out, treeDigestRecord{Path: h.relative, Ordinal: n, Type: i.Mode().Type(), Mode: i.Mode(), Size: i.Size(), Mtime: i.ModTime().UnixNano()})
	}
	return out
}
func TestDockPRDeliveryWindowsMetadataQualification(t *testing.T) {
	for _, operation := range []string{"no-handler", "guarded-GET", "directory-mtime-mutation"} {
		t.Run(operation, func(t *testing.T) {
			started := dockPRWindowsNow()
			s, cfg, e := dockPRFixture(t)
			deliveryTrack(t, cfg)
			calls := 0
			if _, err := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, deliveryQuery(t, &calls), deliveryNow, realDeliveryOps()); err != nil {
				t.Fatal("fictional capture setup failed")
			}
			root := filepath.Dir(cfg.Path())
			setupFinished := dockPRWindowsNow()
			var phases []dockPRWindowsPhase
			var handles []dockPRWindowsHandle
			filesystem := "unqualified"
			// Always emit completed phases, including on errors or failed acceptance.
			defer func() {
				for _, h := range handles {
					if err := h.file.Close(); err != nil {
						t.Errorf("%q deferred close failed", h.relative)
					}
				}
				b, err := json.Marshal(struct {
					Operation, OS, Go, Filesystem, Started, SetupFinished string
					Phases                                                []dockPRWindowsPhase
				}{operation, runtime.GOOS, runtime.Version(), filesystem, started, setupFinished, phases})
				if err != nil {
					t.Error("qualification receipt encoding failed")
					return
				}
				t.Logf("WINDOWS_METADATA_QUALIFICATION %s", b)
			}()
			phases = append(phases, dockPRWindowsInventories(t, root, s.reader.directory, "E0"))
			for _, rel := range []string{"state/targets", "state/targets/primary"} {
				handles = append(handles, dockPRWindowsOpen(t, root, rel))
			}
			var fsName [256]uint16
			if err := windows.GetVolumeInformationByHandle(windows.Handle(handles[0].file.Fd()), nil, 0, nil, nil, nil, &fsName[0], uint32(len(fsName))); err != nil {
				t.Fatal("filesystem query unsupported/unqualified")
			}
			filesystem = windows.UTF16ToString(fsName[:])
			if filesystem == "" {
				t.Fatal("filesystem unavailable")
			}
			h0 := dockPRWindowsPhase{Name: "H0", Started: dockPRWindowsNow()}
			for _, h := range handles {
				h0.Handles = append(h0.Handles, dockPRWindowsHandleInfo(t, h))
			}
			h0.Finished = dockPRWindowsNow()
			phases = append(phases, h0)
			l0 := dockPRWindowsPhase{Name: "Lstat0", Started: dockPRWindowsNow(), Lstat: dockPRWindowsLstat(t, root, handles), Finished: dockPRWindowsNow()}
			phases = append(phases, l0)
			op := dockPRWindowsPhase{Name: operation, Started: dockPRWindowsNow()}
			target := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
			switch operation {
			case "guarded-GET":
				w := dockPRRequest(s, "GET", dockKey(e.ID), "&identifiers=1")
				got := dockPRResponse(t, w)
				if got.View.State != "cached" {
					t.Errorf("guarded GET state=%s want=cached", got.View.State)
				}
			case "directory-mtime-mutation":
				// This separate positive control deliberately writes one owned directory
				// timestamp. os.Chtimes closes its writer before returning; no sleeps.
				if h0.Handles[1].Mtime == target.UnixNano() {
					t.Fatal("mutation precondition failed")
				}
				if err := os.Chtimes(filepath.Join(cfg.Loop.StateDir, "targets", "primary"), target, target); err != nil {
					t.Fatal("directory timestamp mutation unsupported/unqualified")
				}
			}
			op.Finished = dockPRWindowsNow()
			phases = append(phases, op)
			h1 := dockPRWindowsPhase{Name: "H1", Started: dockPRWindowsNow()}
			for _, h := range handles {
				h1.Handles = append(h1.Handles, dockPRWindowsHandleInfo(t, h))
			}
			h1.Finished = dockPRWindowsNow()
			phases = append(phases, h1)
			phases = append(phases, dockPRWindowsInventories(t, root, s.reader.directory, "E1"))
			e1 := phases[len(phases)-1]
			closePhase := dockPRWindowsPhase{Name: "close", Started: dockPRWindowsNow()}
			for _, h := range handles {
				if err := h.file.Close(); err != nil {
					t.Errorf("%q close failed", h.relative)
				}
			}
			handles = nil
			closePhase.Finished = dockPRWindowsNow()
			phases = append(phases, closePhase)
			phases = append(phases, dockPRWindowsInventories(t, root, s.reader.directory, "E-after-close"))
			e2 := phases[len(phases)-1]
			// Report all phases before deciding acceptance; do not upgrade a stable
			// handle result into success when the original enumeration digest differs.
			for n, a := range h0.Handles {
				b := h1.Handles[n]
				a.At = ""
				b.At = ""
				if operation == "directory-mtime-mutation" && n == 1 {
					if b.Mtime != target.UnixNano() {
						t.Error("handle missed exact directory-mtime mutation")
					}
					a.Mtime = b.Mtime
				}
				if !reflect.DeepEqual(a, b) {
					t.Errorf("%q held-object metadata/identity changed", a.Path)
				}
			}
			if operation == "directory-mtime-mutation" {
				if phases[0].Digest == e1.Digest {
					t.Error("original digest missed deliberate directory mutation")
				}
				for _, phase := range []dockPRWindowsPhase{e1, e2} {
					found := false
					for _, r := range phase.Inventory {
						if r.Path == "state/targets/primary" {
							found = true
							if r.Mtime != target.UnixNano() {
								t.Errorf("%s missed exact directory-mtime mutation", phase.Name)
							}
						}
					}
					if !found {
						t.Error("mutated directory missing")
					}
				}
			} else if phases[0].Digest != e1.Digest {
				t.Error("original E0/E1 digest equality failed; qualification remains unresolved")
			}
			if e1.Digest != e2.Digest {
				t.Error("original digest changed after diagnostic close")
			}
			if phases[0].RegistryDigest != e1.RegistryDigest || e1.RegistryDigest != e2.RegistryDigest {
				t.Error("original registry digest equality failed")
			}
			if calls != 6 {
				t.Errorf("query count=%d want=6", calls)
			}
		})
	}
}
