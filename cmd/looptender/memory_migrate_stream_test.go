package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Migrating 48 MiB of fictional notes allocates a small fraction of that:
// files are hashed and copied through one fixed buffer, not held whole. The
// copies match their sources byte for byte.
func TestMemoryMigrateStreamsCopies(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, root)
	src := filepath.Join(root, "legacy-example")
	dest := filepath.Join(root, "project-memory", "example-proj")
	if err := os.MkdirAll(filepath.Join(src, "notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	const files, size = 6, 8 << 20 // each at the default per-file limit
	for i := 0; i < files; i++ {
		p := filepath.Join(src, "notes", "fictional-"+string(rune('a'+i))+".md")
		if err := os.WriteFile(p, []byte("# Fictional note "+string(rune('a'+i))+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(p, size); err != nil {
			t.Fatal(err)
		}
	}
	var out, errBuf bytes.Buffer
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	code := memoryMigrateCommand(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, []string{"--from", src, "--to", dest}, time.Now)
	runtime.ReadMemStats(&after)
	if code != 0 {
		t.Fatalf("migrate: %d %s", code, errBuf.String())
	}
	allocated := after.TotalAlloc - before.TotalAlloc
	t.Logf("allocated %d KiB migrating %d MiB", allocated>>10, files*size>>20)
	if allocated > 8<<20 {
		t.Fatalf("allocated %d MiB migrating %d MiB; copies are not streamed", allocated>>20, files*size>>20)
	}
	for i := 0; i < files; i++ {
		rel := filepath.Join("notes", "fictional-"+string(rune('a'+i))+".md")
		a, _ := os.ReadFile(filepath.Join(src, rel))
		b, err := os.ReadFile(filepath.Join(dest, rel))
		if err != nil || sha256.Sum256(a) != sha256.Sum256(b) {
			t.Fatalf("%s not copied exactly: %v", rel, err)
		}
		if info, _ := os.Stat(filepath.Join(dest, rel)); info.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode %v", rel, info.Mode())
		}
	}
}

// A source that changes between the scan and its copy is refused: nothing
// is put at the destination and no temporary file is left. Same length with
// other bytes, a longer file, and one grown past the per-file limit are each
// caught; an unchanged file next to them copies.
func TestCopyMigratedFileRefusesSourceChangedAfterScan(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no-follow open is Unix-only")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	src, dest := filepath.Join(root, "src"), filepath.Join(root, "dest")
	for _, d := range []string{src, dest} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	original := []byte("# Fictional note, scanned\n")
	bounds := defaultMigrateBounds
	bounds.FileBytes = 64
	for name, changed := range map[string][]byte{
		"same length":       []byte("# Fictional note, CHANGED\n"),
		"longer":            append(append([]byte{}, original...), "more\n"...),
		"past the limit":    bytes.Repeat([]byte("x"), 65),
		"unchanged control": original,
	} {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(src, "note.md")
			if err := os.WriteFile(p, original, 0o600); err != nil {
				t.Fatal(err)
			}
			count, total := 0, int64(0)
			items, err := scanMigrateTree(src, &count, &total, bounds)
			if err != nil || len(items) != 1 {
				t.Fatalf("scan: %v %d", err, len(items))
			}
			if err := os.WriteFile(p, changed, 0o600); err != nil {
				t.Fatal(err)
			}
			dst := filepath.Join(dest, "note.md")
			_ = os.Remove(dst)
			err = copyMigratedFile(items[0], dst, bounds.FileBytes)
			if bytes.Equal(changed, original) {
				if got, _ := os.ReadFile(dst); err != nil || !bytes.Equal(got, original) {
					t.Fatalf("control: %v %q", err, got)
				}
				return
			}
			var be *migrateBoundError
			if err == nil || !(strings.Contains(err.Error(), "changed after it was scanned") || errors.As(err, &be)) {
				t.Fatalf("want a refusal, got %v", err)
			}
			if _, serr := os.Lstat(dst); !errors.Is(serr, os.ErrNotExist) {
				t.Fatalf("destination written: %v", serr)
			}
			entries, _ := os.ReadDir(dest)
			if len(entries) != 0 {
				t.Fatalf("left in destination: %v", entries[0].Name())
			}
		})
	}
}
