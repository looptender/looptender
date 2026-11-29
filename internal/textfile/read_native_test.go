//go:build unix || windows

package textfile

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestRegularFilesAndSymlinks(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "task.md")
	want := []byte(" \nFictional 界🙂\r\n\t ")
	if e := os.WriteFile(p, want, 0600); e != nil {
		t.Fatal(e)
	}
	b, e := ReadRegular(p, int64(len(want)))
	if e != nil || !bytes.Equal(b, want) {
		t.Fatalf("regular: %v", e)
	}
	b, e = ReadRegular(p, int64(len(want)-1))
	if b != nil || !errors.Is(e, ErrTooLarge) {
		t.Fatal("overflow not refused")
	}
	b, e = ReadRegular(d, 64)
	if b != nil || e == nil {
		t.Fatal("directory read")
	}
	for _, target := range []string{p, d} {
		link := filepath.Join(d, "link")
		os.Remove(link)
		if e := os.Symlink(target, link); e != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("symlink fixture unavailable: %v", e)
			}
			t.Fatal(e)
		}
		b, e = ReadRegular(link, 64)
		if target == p {
			if e != nil || !bytes.Equal(b, want) {
				t.Fatal("regular symlink rejected or changed")
			}
		} else if e == nil || b != nil {
			t.Fatal("directory symlink accepted")
		}
	}
}

func TestAcquiredRegularFileSurvivesPathReplacement(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "task.md")
	if e := os.WriteFile(p, []byte("old whole content"), 0600); e != nil {
		t.Fatal(e)
	}
	b, e := readRegular(p, 64, func(path string) (inputFile, error) {
		f, e := openRegular(path)
		if e != nil {
			return nil, e
		}
		if e = os.Rename(path, path+".old"); e != nil {
			f.Close()
			t.Fatal(e)
		}
		if e = os.WriteFile(path, []byte("new whole content"), 0600); e != nil {
			f.Close()
			t.Fatal(e)
		}
		return f, nil
	})
	if e != nil || string(b) != "old whole content" {
		t.Fatalf("reopened pathname: %q %v", b, e)
	}
}
