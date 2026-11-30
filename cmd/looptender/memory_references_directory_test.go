package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

type referenceEntry struct {
	name string
	info os.FileInfo
}

func (e referenceEntry) Name() string               { return e.name }
func (e referenceEntry) IsDir() bool                { return true }
func (e referenceEntry) Type() os.FileMode          { return os.ModeDir }
func (e referenceEntry) Info() (os.FileInfo, error) { return e.info, nil }

type referenceDir struct {
	info              os.FileInfo
	entries           []string
	readErr, closeErr error
	calls, closes     int
	hook              func()
}

func (d *referenceDir) Stat() (os.FileInfo, error) { return d.info, nil }
func (d *referenceDir) ReadDir(n int) ([]os.DirEntry, error) {
	d.calls++
	if n != 1 {
		panic("unbounded directory read")
	}
	if d.hook != nil {
		d.hook()
	}
	if len(d.entries) == 0 {
		if d.readErr != nil {
			return nil, d.readErr
		}
		return nil, io.EOF
	}
	s := d.entries[0]
	d.entries = d.entries[1:]
	return []os.DirEntry{referenceEntry{s, d.info}}, d.readErr
}
func (d *referenceDir) Close() error { d.closes++; return d.closeErr }
func referenceDirectoryFixture(t *testing.T, names []string) (memoryReferenceRequest, memoryReferenceIO, *referenceDir) {
	t.Helper()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("native descriptor identity fixtures; unsupported-platform no-IO tested separately")
	}
	req := referenceTestRequest(t)
	req.Inventory.Explicit = nil
	infoPath := t.TempDir()
	if e := os.Chmod(infoPath, 0700); e != nil {
		t.Fatal(e)
	}
	info, e := os.Stat(infoPath)
	if e != nil {
		t.Fatal(e)
	}
	uid, _ := memoryCurrentUID()
	root := filepath.Join(req.ConfigHome, "looptender", "loops")
	legacy := filepath.Join(req.ConfigHome, "keepgoing", "loops")
	dir := &referenceDir{info: info, entries: append([]string(nil), names...)}
	access := memoryReferenceAccess()
	access.uid = func() (uint32, bool) { return uid, true }
	access.openDirectory = func(path string) (memoryReferenceDirectory, error) {
		if path == root {
			return dir, nil
		}
		return &referenceDir{info: info}, nil
	}
	access.lstat = func(path string) (os.FileInfo, error) {
		if path == legacy || strings.HasSuffix(path, "keepgoing.yaml") {
			return nil, os.ErrNotExist
		}
		return info, nil
	}
	calls := new(int)
	access.inventory = referenceTestCapture(t, calls)
	return req, access, dir
}
func TestMemoryInventoryReferencesRawNames(t *testing.T) {
	names := []string{string([]byte{255}), string([]byte{254}), "bad\nname", "bad\rname", "good"}
	req, access, _ := referenceDirectoryFixture(t, names)
	r, e := captureMemoryReferenceInventory(context.Background(), req, access)
	if e != nil || len(r.Producer.References) != 1 {
		t.Fatalf("invalid poisoned good path: %+v %v", r.Producer, e)
	}
	refs := map[string]bool{}
	raws := map[string]bool{}
	for _, o := range r.Producer.Observations {
		if o.Kind == "setup_entry" {
			if refs[o.Ref] {
				t.Fatal("raw-name identity collision")
			}
			refs[o.Ref] = true
			raws[o.RawNameBase64] = true
		}
	}
	for _, name := range names {
		if !raws[base64.StdEncoding.EncodeToString([]byte(name))] {
			t.Fatal("lossless private name missing")
		}
	}
	if len(refs) != 5 || r.ConfigCoverageComplete {
		t.Fatal("invalid observations lost")
	}
	if !strings.Contains(r.Producer.References[0].ConfigPath, "good") {
		t.Fatal("sanitized invalid path forwarded")
	}
}
func TestMemoryInventoryReferencesDirectoryBoundaries(t *testing.T) {
	for _, tc := range []string{"read-error-with-entry", "close-error", "cancel-after-entry", "empty", "absent", "required-absent", "budget", "long-name", "overlong-path"} {
		t.Run(tc, func(t *testing.T) {
			req, access, dir := referenceDirectoryFixture(t, []string{"good"})
			switch tc {
			case "read-error-with-entry":
				dir.readErr = errors.New("fictional read failure")
			case "close-error":
				dir.closeErr = errors.New("fictional close failure")
			case "cancel-after-entry":
			case "empty":
				dir.entries = nil
			case "absent", "required-absent":
				old := access.lstat
				root := filepath.Join(req.ConfigHome, "looptender", "loops")
				access.lstat = func(p string) (os.FileInfo, error) {
					if p == root {
						return nil, os.ErrNotExist
					}
					return old(p)
				}
				if tc == "required-absent" {
					req.Roots = []memoryReferenceRoot{{"selected", root, true}}
				}
			case "budget":
				req.Inventory.MaxAcquireBytes = 4096 + 8192
			case "long-name":
				dir.entries = []string{strings.Repeat("a", 4097)}
			case "overlong-path":
				dir.entries = []string{strings.Repeat("a", 4000)}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc == "cancel-after-entry" {
				dir.hook = cancel
			}
			r, e := captureMemoryReferences(ctx, req, access)
			if tc == "long-name" {
				if e == nil {
					t.Fatal("name bound missing")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			if tc == "empty" || tc == "absent" {
				if !r.EnumerationComplete {
					t.Fatal("known empty became unknown", r)
				}
				return
			}
			if r.EnumerationComplete || !r.UnresolvedSelection {
				t.Fatal("unknown became complete", r)
			}
			if tc == "read-error-with-entry" || tc == "close-error" || tc == "cancel-after-entry" || tc == "budget" {
				n := 0
				for _, o := range r.Observations {
					if o.Kind == "setup_entry" {
						n++
					}
				}
				if n != 1 {
					t.Fatal("known entry dropped")
				}
				if dir.closes != 1 {
					t.Fatal("descriptor not closed")
				}
			}
			if tc == "budget" && r.ReservedBytes != 12288 {
				t.Fatal("failed EOF reservation overspent")
			}
		})
	}
}
func TestMemoryInventoryReferencesCapacityAndRoots(t *testing.T) {
	names := []string{}
	for n := 0; n < 300; n++ {
		names = append(names, fmt.Sprintf("work%03d", n))
	}
	req, access, dir := referenceDirectoryFixture(t, names)
	req.Roots = []memoryReferenceRoot{{"same-location", filepath.Join(req.ConfigHome, "looptender", "loops"), true}}
	// Each selected root gets its own observation, not a deduplicated alias.
	root := filepath.Join(req.ConfigHome, "looptender", "loops")
	original := access.openDirectory
	opens := 0
	access.openDirectory = func(p string) (memoryReferenceDirectory, error) {
		if p == root {
			opens++
			if opens > 1 {
				return &referenceDir{info: dir.info, entries: []string{"work299"}}, nil
			}
		}
		return original(p)
	}
	r, e := captureMemoryReferences(context.Background(), req, access)
	if e != nil || len(r.References) != 301 {
		t.Fatalf("capacity/duplicate occurrence lost: %d %v", len(r.References), e)
	}
	seen := map[string]bool{}
	late := 0
	for _, x := range r.References {
		if seen[x.OccurrenceID] {
			t.Fatal("same-path occurrence collapsed")
		}
		seen[x.OccurrenceID] = true
		if strings.Contains(x.ConfigPath, "work299") {
			late++
		}
	}
	if late != 2 || r.ReservedBytes > inventoryAcquireMax {
		t.Fatal("late reference lost or overspend")
	}
}
func TestMemoryInventoryReferencesDescriptorAndSelectionDrift(t *testing.T) {
	for _, tc := range []string{"ancestor-link", "root-replaced", "child-unavailable", "one-config-unknown"} {
		t.Run(tc, func(t *testing.T) {
			req, access, dir := referenceDirectoryFixture(t, []string{"good"})
			old := access.lstat
			root := filepath.Join(req.ConfigHome, "looptender", "loops")
			child := filepath.Join(root, "good")
			different, e := os.Stat(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			access.lstat = func(p string) (os.FileInfo, error) {
				if tc == "ancestor-link" && p == req.ConfigHome {
					return referenceMode{dir.info, os.ModeDir | os.ModeSymlink | 0700}, nil
				}
				if tc == "root-replaced" && p == root && dir.calls > 0 {
					return different, nil
				}
				if tc == "child-unavailable" && p == child {
					return nil, os.ErrPermission
				}
				if tc == "one-config-unknown" && p == filepath.Join(child, "keepgoing.yaml") {
					return nil, os.ErrPermission
				}
				return old(p)
			}
			r, e := captureMemoryReferences(context.Background(), req, access)
			if e != nil || r.EnumerationComplete || !r.UnresolvedSelection {
				t.Fatal("drift/unknown certified", e)
			}
			if tc == "one-config-unknown" && len(r.References) != 1 {
				t.Fatal("known sibling config reference dropped")
			}
		})
	}
}

// A fixed injected spelling keeps metadata exhaustion independent of temporary
// directory lengths; native temporary files supply identity metadata only.
func TestMemoryInventoryReferencesMetadataAdmission(t *testing.T) {
	for _, tc := range []struct {
		name     string
		entries  int
		closeErr error
	}{
		{"exhaustion", 1400, nil},
		{"exhaustion-close-error", 1400, errors.New("fictional close failure")},
		{"small-success", 2, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			names := make([]string, tc.entries)
			for i := range names {
				names[i] = fmt.Sprintf("%04d", i) + strings.Repeat("a", 196)
			}
			req, access, dir := referenceDirectoryFixture(t, names)
			originalHome := req.ConfigHome
			req.ConfigHome = "/fictional/" + strings.Repeat("p", 117)
			open, stat := access.openDirectory, access.lstat
			access.openDirectory = func(path string) (memoryReferenceDirectory, error) {
				return open(strings.Replace(path, req.ConfigHome, originalHome, 1))
			}
			access.lstat = func(path string) (os.FileInfo, error) {
				return stat(strings.Replace(path, req.ConfigHome, originalHome, 1))
			}
			dir.closeErr = tc.closeErr
			captures := 0
			access.inventory = referenceTestCapture(t, &captures)
			defer func() {
				if p := recover(); p != nil {
					t.Errorf("metadata admission panicked: %v", p)
				}
				if dir.closes != 1 {
					t.Errorf("directory close count = %d, want 1", dir.closes)
				}
			}()
			r, err := captureMemoryReferenceInventory(context.Background(), req, access)
			if tc.entries == 1400 {
				if !errors.Is(err, errMemoryReferences) || !reflect.DeepEqual(r, memoryReferenceInventoryResult{}) {
					t.Fatalf("metadata exhaustion must refuse the whole composite: error=%v", err)
				}
				if captures != 0 || dir.calls >= tc.entries || dir.calls == 0 {
					t.Fatalf("admission did not stop before collector/remaining entries: captures=%d reads=%d", captures, dir.calls)
				}
				return
			}
			if err != nil || !r.EnumerationComplete || !r.ConfigCoverageComplete || captures != tc.entries || len(r.Producer.References) != tc.entries || len(r.Collector.Occurrences) != tc.entries || dir.calls != tc.entries+1 {
				t.Fatalf("small admitted inventory changed: error=%v captures=%d reads=%d", err, captures, dir.calls)
			}
			for i, ref := range r.Producer.References {
				want := filepath.Join(req.ConfigHome, "looptender", "loops", names[i], "looptender.yaml")
				if ref.ConfigPath != want {
					t.Fatalf("reference %d changed: %q", i, ref.ConfigPath)
				}
			}
		})
	}
}
