package sharedpaths

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// guardianExecutable retains the opening identity until every command finishes.
// It brackets cooperative pathname replacement; it does not attest executing
// bytes against a hostile writer or grant permission to a wire-supplied path.
type guardianExecutable struct {
	path string
	file *os.File
	info os.FileInfo
}

func acquireGuardianExecutable() (*guardianExecutable, error) {
	path, err := os.Executable()
	if err != nil {
		return nil, errUnavailable
	}
	return openGuardianExecutable(path)
}

// Called only with os.Executable in production; the explicit path seam permits
// fictional replacement/error tests without mutating the running executable.
func openGuardianExecutable(path string) (*guardianExecutable, error) {
	return openGuardianExecutableWith(path, guardianProgramAdmission{(*os.File).Stat, (*guardianExecutable).check, (*os.File).Close})
}

// Instance-local admission seam; production fixes all three operations above.
// Tests close actual owned descriptors before injecting a close error.
type guardianProgramAdmission struct {
	stat  func(*os.File) (os.FileInfo, error)
	check func(*guardianExecutable) error
	close func(*os.File) error
}

func openGuardianExecutableWith(path string, admission guardianProgramAdmission) (*guardianExecutable, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || len(path) > maxPathBytes {
		return nil, errUnavailable
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errUnavailable
	}
	f := os.NewFile(uintptr(fd), path)
	info, err := admission.stat(f)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		if admission.close(f) != nil {
			return nil, errCleanupUnknown
		}
		return nil, errUnavailable
	}
	p := &guardianExecutable{path: path, file: f, info: info}
	if admission.check(p) != nil {
		if admission.close(f) != nil {
			return nil, errCleanupUnknown
		}
		return nil, errUnavailable
	}
	return p, nil
}
func (p *guardianExecutable) check() error {
	if p == nil || p.file == nil || p.info == nil {
		return errUnavailable
	}
	held, e1 := p.file.Stat()
	named, e2 := os.Lstat(p.path)
	if e1 != nil || e2 != nil {
		return errUnavailable
	}
	for _, got := range []os.FileInfo{held, named} {
		if !got.Mode().IsRegular() || !os.SameFile(p.info, got) || got.Mode() != p.info.Mode() || got.Size() != p.info.Size() || !got.ModTime().Equal(p.info.ModTime()) {
			return errUnavailable
		}
	}
	return nil
}
func (p *guardianExecutable) close() error {
	if p == nil || p.file == nil {
		return errUnavailable
	}
	if p.file.Close() != nil {
		return errUnavailable
	}
	return nil
}
