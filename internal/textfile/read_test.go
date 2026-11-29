package textfile

import (
	"bytes"
	"errors"
	"io"
	"math"
	"os"
	"strings"
	"testing"
	"time"
)

type fileInfo struct {
	size int64
	mode os.FileMode
}

func (f fileInfo) Name() string       { return "fictional" }
func (f fileInfo) Size() int64        { return f.size }
func (f fileInfo) Mode() os.FileMode  { return f.mode }
func (f fileInfo) ModTime() time.Time { return time.Time{} }
func (f fileInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fileInfo) Sys() any           { return nil }

type fakeFile struct {
	data                            *strings.Reader
	info                            os.FileInfo
	statErr, readErr, closeErr      error
	stats, reads, closes, bytesRead int
}

func (f *fakeFile) Stat() (os.FileInfo, error) { f.stats++; return f.info, f.statErr }
func (f *fakeFile) Read(p []byte) (int, error) {
	f.reads++
	if f.stats == 0 {
		panic("read before acquired descriptor validation")
	}
	n, e := f.data.Read(p)
	f.bytesRead += n
	if f.readErr != nil {
		return n, f.readErr
	}
	return n, e
}
func (f *fakeFile) Close() error { f.closes++; return f.closeErr }

func TestReadFailureReturnsNoPrefixAndCloses(t *testing.T) {
	secret := errors.New("fictional private path and contents")
	for _, tc := range []struct {
		name                             string
		size                             int64
		mode                             os.FileMode
		statErr, readErr, closeErr, want error
		noRead                           bool
	}{
		{name: "stat", statErr: secret, want: ErrStat, noRead: true},
		{name: "negative size", size: -1, want: ErrStat, noRead: true},
		{name: "directory", mode: os.ModeDir, want: ErrNotRegular, noRead: true},
		{name: "pipe substitution", mode: os.ModeNamedPipe, want: ErrNotRegular, noRead: true},
		{name: "device substitution", mode: os.ModeDevice, want: ErrNotRegular, noRead: true},
		{name: "unknown type", mode: os.ModeIrregular, want: ErrNotRegular, noRead: true},
		{name: "known overflow", size: 9, want: ErrTooLarge, noRead: true},
		{name: "growth past stat", size: 0, want: ErrTooLarge},
		{name: "read after prefix", readErr: secret, want: ErrRead},
		{name: "close after overflow", closeErr: secret, want: ErrTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeFile{data: strings.NewReader("123456789rest"), info: fileInfo{tc.size, tc.mode}, statErr: tc.statErr, readErr: tc.readErr, closeErr: tc.closeErr}
			opens := 0
			b, e := readRegular("fictional", 8, func(string) (inputFile, error) { opens++; return f, nil })
			if b != nil || !errors.Is(e, tc.want) || strings.Contains(e.Error(), secret.Error()) {
				t.Fatalf("bytes=%v error=%v", b, e)
			}
			if tc.closeErr != nil && !errors.Is(e, ErrClose) {
				t.Fatal("close category lost")
			}
			if opens != 1 || f.closes != 1 || f.bytesRead > 9 {
				t.Fatal("acquisition/close/read bound")
			}
			if tc.noRead && f.reads != 0 {
				t.Fatal("content read before acquired metadata accepted")
			}
		})
	}
}

func TestReadSuccessAndCloseFailure(t *testing.T) {
	for _, tc := range []struct{ name, contents string }{{"empty", ""}, {"whitespace", " \n界\t "}, {"exact", "12345678"}, {"raw non-UTF8", "x\xffy"}} {
		contents := tc.contents
		for _, closeFails := range []bool{false, true} {
			t.Run(tc.name+"/"+map[bool]string{false: "success", true: "close failure"}[closeFails], func(t *testing.T) {
				f := &fakeFile{data: strings.NewReader(contents), info: fileInfo{int64(len(contents)), 0}}
				if closeFails {
					f.closeErr = io.ErrClosedPipe
				}
				b, e := readRegular("fictional", 8, func(string) (inputFile, error) { return f, nil })
				if closeFails {
					if b != nil || !errors.Is(e, ErrClose) {
						t.Fatal("successful bytes escaped close failure")
					}
				} else if e != nil || !bytes.Equal(b, []byte(contents)) {
					t.Fatal("bytes changed")
				}
				if f.closes != 1 {
					t.Fatal("handle not closed exactly once")
				}
			})
		}
	}
}

func TestInvalidLimitNeverOpens(t *testing.T) {
	for _, n := range []int64{-1, 0, math.MaxInt64, int64(^uint(0) >> 1)} {
		b, e := readRegular("fictional", n, func(string) (inputFile, error) { t.Fatal("opened invalid limit"); return nil, nil })
		if b != nil || !errors.Is(e, ErrInvalidLimit) {
			t.Fatal("invalid limit admitted")
		}
	}
	b, e := readRegular("fictional", 8, func(string) (inputFile, error) { return nil, ErrOpen })
	if b != nil || !errors.Is(e, ErrOpen) {
		t.Fatal("open failure")
	}
}

func TestAcquisitionMissingCategory(t *testing.T) {
	for _, e := range []error{os.ErrNotExist, &os.PathError{Op: "open", Path: "private", Err: os.ErrNotExist}} {
		got := acquisitionError(e)
		if !errors.Is(got, ErrOpen) || !errors.Is(got, ErrNotExist) || strings.Contains(got.Error(), "private") {
			t.Fatal(got)
		}
	}
	if errors.Is(acquisitionError(os.ErrPermission), ErrNotExist) {
		t.Fatal("permission is not absence")
	}
}

func TestReadMetadataIsAcquiredAndDiscardedOnFailure(t *testing.T) {
	for _, fail := range []bool{false, true} {
		f := &fakeFile{data: strings.NewReader("data"), info: fileInfo{4, 0600}}
		if fail {
			f.closeErr = io.ErrClosedPipe
		}
		b, info, e := readRegularInfo("fictional", 4, func(string) (inputFile, error) { return f, nil })
		if fail {
			if b != nil || info != nil || !errors.Is(e, ErrClose) {
				t.Fatal("failure escaped")
			}
		} else if e != nil || string(b) != "data" || info != f.info || f.stats != 1 {
			t.Fatal("metadata not from acquired descriptor")
		}
	}
}
