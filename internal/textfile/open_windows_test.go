package textfile

import (
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsNativeAcquisitionContract(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		kind                         uint32
		createErr, typeErr, closeErr error
		want                         error
	}{
		{name: "disk", kind: windows.FILE_TYPE_DISK},
		{name: "pipe", kind: windows.FILE_TYPE_PIPE, want: ErrNotRegular},
		{name: "character", kind: windows.FILE_TYPE_CHAR, want: ErrNotRegular},
		{name: "unknown", kind: windows.FILE_TYPE_UNKNOWN, want: ErrNotRegular},
		{name: "type error", typeErr: windows.ERROR_ACCESS_DENIED, want: ErrStat},
		{name: "busy pipe", createErr: windows.ERROR_PIPE_BUSY, want: ErrOpen},
		{name: "close failure", kind: windows.FILE_TYPE_PIPE, closeErr: windows.ERROR_INVALID_HANDLE, want: ErrNotRegular},
	} {
		t.Run(tc.name, func(t *testing.T) {
			creates, types, closes, wraps := 0, 0, 0, 0
			f := &fakeFile{data: strings.NewReader("fictional"), info: fileInfo{9, 0}}
			calls := windowsCalls{
				create: func(name *uint16, access, share uint32, attrs *windows.SecurityAttributes, disposition, flags uint32, template windows.Handle) (windows.Handle, error) {
					creates++
					if filepath.Base(windows.UTF16PtrToString(name)) != "fictional.md" || access != windows.GENERIC_READ || share != windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE || attrs != nil || disposition != windows.OPEN_EXISTING || flags != windows.FILE_ATTRIBUTE_NORMAL || template != 0 {
						t.Fatal("unsafe acquisition arguments")
					}
					if tc.createErr != nil {
						return windows.InvalidHandle, tc.createErr
					}
					return 123, nil
				},
				fileType: func(h windows.Handle) (uint32, error) {
					types++
					if h != 123 {
						t.Fatal("wrong handle")
					}
					return tc.kind, tc.typeErr
				},
				close: func(h windows.Handle) error {
					closes++
					if h != 123 {
						t.Fatal("wrong close")
					}
					return tc.closeErr
				},
				wrap: func(h windows.Handle, name string) inputFile {
					wraps++
					if h != 123 || name != "fictional.md" {
						t.Fatal("wrong wrapper")
					}
					return f
				},
			}
			b, e := readRegular("fictional.md", 16, func(path string) (inputFile, error) { return openWindows(path, calls) })
			if creates != 1 {
				t.Fatal("retried acquisition")
			}
			if tc.want == nil {
				if e != nil || string(b) != "fictional" || wraps != 1 || f.closes != 1 || closes != 0 {
					t.Fatal("disk contract")
				}
				return
			}
			if b != nil || !errors.Is(e, tc.want) || wraps != 0 || f.reads != 0 {
				t.Fatalf("unsafe refusal: %v", e)
			}
			if tc.createErr != nil {
				if types != 0 || closes != 0 {
					t.Fatal("used invalid handle")
				}
			} else if types != 1 || closes != 1 {
				t.Fatal("handle not inspected/closed once")
			}
			if tc.closeErr != nil && !errors.Is(e, ErrClose) {
				t.Fatal("close error lost")
			}
		})
	}
}

func TestWindowsDiskHandleStillRequiresRegularMetadata(t *testing.T) {
	f := &fakeFile{data: strings.NewReader("must not read"), info: fileInfo{0, os.ModeDir}}
	calls := windowsCalls{
		create: func(*uint16, uint32, uint32, *windows.SecurityAttributes, uint32, uint32, windows.Handle) (windows.Handle, error) {
			return 123, nil
		},
		fileType: func(windows.Handle) (uint32, error) { return windows.FILE_TYPE_DISK, nil },
		close:    func(windows.Handle) error { t.Fatal("ownership already passed to file"); return nil },
		wrap:     func(windows.Handle, string) inputFile { return f },
	}
	b, e := readRegular("fictional.md", 16, func(p string) (inputFile, error) { return openWindows(p, calls) })
	if b != nil || !errors.Is(e, ErrNotRegular) || f.stats != 1 || f.reads != 0 || f.closes != 1 {
		t.Fatal("disk classification bypassed descriptor validation")
	}
}

func TestWindowsPathConversion(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{`C:\fictional\界.md`, `C:\fictional\界.md`},
		{`C:\fictional\` + strings.Repeat("x", 250) + `.md`, `\\?\C:\fictional\` + strings.Repeat("x", 250) + `.md`},
		{`\\example\share\` + strings.Repeat("x", 250) + `.md`, `\\?\UNC\example\share\` + strings.Repeat("x", 250) + `.md`},
	} {
		// Conversion only: no network or device path is opened.
		p, e := windowsPath(tc.input)
		if e != nil || windows.UTF16PtrToString(p) != tc.want {
			t.Fatal("path conversion changed")
		}
	}
	creates := 0
	_, e := openWindows("fictional\x00.md", windowsCalls{create: func(*uint16, uint32, uint32, *windows.SecurityAttributes, uint32, uint32, windows.Handle) (windows.Handle, error) {
		creates++
		return 0, nil
	}})
	if !errors.Is(e, ErrOpen) || creates != 0 {
		t.Fatal("invalid path reached acquisition")
	}
}

func TestWindowsNoFollowAndMissing(t *testing.T) {
	for _, tc := range []struct {
		name             string
		attrs            uint32
		attrErr, openErr error
		want             error
	}{
		{name: "regular"}, {name: "reparse", attrs: windows.FILE_ATTRIBUTE_REPARSE_POINT, want: ErrNotRegular},
		{name: "metadata", attrErr: windows.ERROR_ACCESS_DENIED, want: ErrStat},
		{name: "missing file", openErr: windows.ERROR_FILE_NOT_FOUND, want: ErrNotExist},
		{name: "missing path", openErr: windows.ERROR_PATH_NOT_FOUND, want: ErrNotExist},
		{name: "denied", openErr: windows.ERROR_ACCESS_DENIED, want: ErrOpen},
	} {
		t.Run(tc.name, func(t *testing.T) {
			closed, wrapped, attrs := 0, 0, 0
			calls := windowsCalls{
				create: func(_ *uint16, _ uint32, _ uint32, _ *windows.SecurityAttributes, _ uint32, flags uint32, _ windows.Handle) (windows.Handle, error) {
					if flags != windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT {
						t.Fatal("followed reparse")
					}
					return 123, tc.openErr
				},
				fileType: func(windows.Handle) (uint32, error) { return windows.FILE_TYPE_DISK, nil },
				attributes: func(h windows.Handle) (uint32, error) {
					if h != 123 {
						t.Fatal("wrong handle")
					}
					attrs++
					return tc.attrs, tc.attrErr
				},
				close: func(windows.Handle) error { closed++; return nil },
				wrap: func(windows.Handle, string) inputFile {
					wrapped++
					return &fakeFile{data: strings.NewReader("x"), info: fileInfo{1, 0}}
				},
			}
			b, info, e := readRegularInfo("fictional", 4, func(p string) (inputFile, error) { return openWindowsMode(p, calls, true) })
			if tc.want == nil {
				if e != nil || string(b) != "x" || info == nil || wrapped != 1 || attrs != 1 {
					t.Fatal("regular", e)
				}
				return
			}
			if b != nil || info != nil || !errors.Is(e, tc.want) || wrapped != 0 {
				t.Fatal("refusal", e)
			}
			if tc.openErr != nil {
				if closed != 0 || attrs != 0 {
					t.Fatal("invalid handle used")
				}
			} else if closed != 1 || attrs != 1 {
				t.Fatal("handle leaked")
			}
			if tc.name == "denied" && errors.Is(e, ErrNotExist) {
				t.Fatal("denied treated absent")
			}
		})
	}
}
