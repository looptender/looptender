package textfile

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type privateInfo struct {
	fileInfo
	stamp    time.Time
	identity int
}

func (f privateInfo) ModTime() time.Time { return f.stamp }

type privateFile struct {
	fakeFile
	after    os.FileInfo
	afterErr error
}

func (f *privateFile) Stat() (os.FileInfo, error) {
	f.stats++
	if f.stats > 1 {
		return f.after, f.afterErr
	}
	return f.info, f.statErr
}

func TestPrivateReadDescriptorAdmission(t *testing.T) {
	base := privateInfo{fileInfo{4, 0600}, time.Unix(1, 0), 1}
	for _, name := range []string{"private", "public", "path private descriptor public", "type", "size", "stat", "read", "close", "read and close", "after stat", "nil after", "path stat", "nil path", "size drift", "mtime drift", "descriptor identity", "path identity", "path size", "path mtime", "path symlink", "mode drift", "growth overflow"} {
		t.Run(name, func(t *testing.T) {
			before, after, pathInfo := base, base, base
			f := &privateFile{fakeFile: fakeFile{data: strings.NewReader("data")}}
			var want error
			noRead := false
			pathErr := error(nil)
			nilPath := false
			switch name {
			case "public", "path private descriptor public":
				before.mode = 0644
				want = ErrNotPrivate
				noRead = true
			case "type":
				before.mode = os.ModeDir | 0700
				want = ErrNotRegular
				noRead = true
			case "size":
				before.size = 9
				want = ErrTooLarge
				noRead = true
			case "stat":
				f.statErr = io.ErrUnexpectedEOF
				want = ErrStat
				noRead = true
			case "read":
				f.readErr = io.ErrUnexpectedEOF
				want = ErrRead
			case "close":
				f.closeErr = io.ErrClosedPipe
				want = ErrClose
			case "read and close":
				f.readErr = io.ErrUnexpectedEOF
				f.closeErr = io.ErrClosedPipe
				want = ErrRead
			case "after stat":
				f.afterErr = io.ErrUnexpectedEOF
				want = ErrStat
			case "nil after":
				want = ErrStat
			case "path stat":
				pathErr = io.ErrUnexpectedEOF
				want = ErrStat
			case "nil path":
				nilPath = true
				want = ErrStat
			case "size drift":
				after.size++
				want = ErrChanged
			case "mtime drift":
				after.stamp = after.stamp.Add(time.Second)
				want = ErrChanged
			case "descriptor identity":
				after.identity++
				want = ErrChanged
			case "path identity":
				pathInfo.identity++
				want = ErrChanged
			case "path size":
				pathInfo.size++
				want = ErrChanged
			case "path mtime":
				pathInfo.stamp = pathInfo.stamp.Add(time.Second)
				want = ErrChanged
			case "path symlink":
				pathInfo.mode = os.ModeSymlink | 0600
				want = ErrChanged
			case "mode drift":
				after.mode = 0644
				want = ErrChanged
			case "growth overflow":
				f.data = strings.NewReader("123456789")
				want = ErrTooLarge
			}
			f.info = before
			f.after = after
			if name == "nil after" {
				f.after = nil
			}
			opens, paths := 0, 0
			checks := &privateReadChecks{
				lstat: func(string) (os.FileInfo, error) {
					paths++
					if nilPath {
						return nil, nil
					}
					return pathInfo, pathErr
				},
				sameFile: func(a, b os.FileInfo) bool { return a.(privateInfo).identity == b.(privateInfo).identity },
			}
			raw, info, err := readRegularInfoChecked("fictional", 8, func(string) (inputFile, error) { opens++; return f, nil }, checks)
			if noRead && (f.reads != 0 || paths != 0) {
				t.Fatal("public/unusable acquired descriptor read before refusal")
			}
			if want == nil {
				if err != nil || string(raw) != "data" || info != before || paths != 1 || f.stats != 2 {
					t.Fatalf("private control: %q %v", raw, err)
				}
			} else if !errors.Is(err, want) || raw != nil || info != nil {
				t.Fatalf("failure escaped: %q %v", raw, err)
			}
			if f.closeErr != nil && !errors.Is(err, ErrClose) {
				t.Fatal("close failure lost")
			}
			if opens != 1 || f.closes != 1 || f.bytesRead > 9 {
				t.Fatal("acquisition/read/close bound")
			}
		})
	}
}

func TestPrivateReadOrdinaryFilesAndDefaults(t *testing.T) {
	p := filepath.Join(t.TempDir(), "fictional.txt")
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		b, info, e := ReadPrivateRegularNoFollow(p, 8)
		if b != nil || info != nil || !errors.Is(e, ErrUnsupported) {
			t.Fatal("unsupported privacy must refuse before opening")
		}
		return
	}
	if e := os.WriteFile(p, []byte("data"), 0600); e != nil {
		t.Fatal(e)
	}
	b, info, e := ReadPrivateRegularNoFollow(p, 8)
	if e != nil || string(b) != "data" || info == nil {
		t.Fatalf("private file: %v", e)
	}
	link := p + "-link"
	if e = os.Symlink(p, link); e != nil {
		t.Fatal(e)
	}
	if b, _, e = ReadPrivateRegularNoFollow(link, 8); e == nil || b != nil {
		t.Fatal("strict link admitted")
	}
	if e = os.Chmod(p, 0644); e != nil {
		t.Fatal(e)
	}
	if b, _, e = ReadPrivateRegularNoFollow(p, 8); !errors.Is(e, ErrNotPrivate) || b != nil {
		t.Fatal("public file admitted")
	}
	if b, e = ReadRegular(link, 8); e != nil || string(b) != "data" {
		t.Fatal("ordinary public/symlink behavior changed")
	}
	if b, _, e = ReadRegularNoFollow(p, 8); e != nil || string(b) != "data" {
		t.Fatal("ordinary nofollow mode behavior changed")
	}
}

func TestPrivateReadInvalidLimitAndOpen(t *testing.T) {
	for _, limit := range []int64{0, -1, int64(^uint(0) >> 1)} {
		b, info, e := readRegularInfoChecked("fictional", limit, func(string) (inputFile, error) { t.Fatal("opened invalid limit"); return nil, nil }, &privateReadChecks{})
		if b != nil || info != nil || !errors.Is(e, ErrInvalidLimit) {
			t.Fatal("invalid limit")
		}
	}
	b, info, e := readRegularInfoChecked("fictional", 8, func(string) (inputFile, error) { return nil, ErrOpen }, &privateReadChecks{})
	if b != nil || info != nil || !errors.Is(e, ErrOpen) {
		t.Fatal("open refusal")
	}
}
