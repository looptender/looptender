package snapshot

// Opt-in new-setup publication. Existing replacement writers do not use this
// interface. The command owns the finite plan and cooperative identity checks.
import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type CreationStep uint8

const (
	BeforeCreate CreationStep = iota
	BeforeWrite
	BeforePublish
	BeforeValidate
	BeforeFinish
)

type CreationGuard interface {
	Check(CreationStep, ...string) error
	Created(string, os.FileInfo) error
	Written(string, [32]byte, int64) error
	Published(string, string, os.FileInfo) error
	RemoveCreated(string) error
	RetainUnknown(...string)
}

// ErrCreation contains no supplied path or underlying filesystem diagnostic.
var ErrCreation = errors.New("setup outcome is partial or unknown; this invocation did not enable or start supervision")

func creationSupported() bool { return runtime.GOOS == "darwin" || runtime.GOOS == "linux" }

func recordCreated(f *os.File, g CreationGuard) (*os.File, error) {
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() != 0 {
		g.RetainUnknown(f.Name())
		if f.Close() != nil {
			g.RetainUnknown(f.Name())
		}
		return nil, ErrCreation
	}
	if err := g.Created(f.Name(), info); err != nil {
		g.RetainUnknown(f.Name())
		if f.Close() != nil {
			g.RetainUnknown(f.Name())
		}
		return nil, ErrCreation
	}
	return f, nil
}

// CreateFileScoped never adopts an existing leaf or creates a parent.
func CreateFileScoped(path string, flag int, g CreationGuard) (*os.File, error) {
	if g == nil || !creationSupported() || (flag != os.O_WRONLY && flag != os.O_RDWR) {
		return nil, ErrCreation
	}
	if g.Check(BeforeCreate, path) != nil {
		return nil, ErrCreation
	}
	f, err := os.OpenFile(path, flag|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, ErrCreation
	}
	return recordCreated(f, g)
}

func CreateTempScoped(parent, pattern string, g CreationGuard) (*os.File, error) {
	if g == nil || !creationSupported() || (pattern != ".wake-policy-*" && pattern != ".goal.json-*") {
		return nil, ErrCreation
	}
	if g.Check(BeforeCreate, filepath.Join(parent, pattern)) != nil {
		return nil, ErrCreation
	}
	f, err := os.CreateTemp(parent, pattern)
	if err != nil {
		return nil, ErrCreation
	}
	return recordCreated(f, g)
}

// Private per-call seams permit ordinary-file error tests without global hooks.
type creationIO struct {
	write func(*os.File, []byte) error
	close func(*os.File) error
	link  func(string, string) error
}

func normalCreationIO() creationIO { return creationIO{Write, (*os.File).Close, os.Link} }

// WriteFileNewScoped publishes complete bytes at an absent name, with no
// replacement fallback. Link support is filesystem-specific. Path checks are
// cooperative; this is not a hostile-ancestor or power-loss transaction.
func WriteFileNewScoped(path, pattern string, data []byte, perm os.FileMode, flush func(*os.File) error, g CreationGuard) error {
	return writeFileNewScoped(path, pattern, data, perm, flush, g, normalCreationIO())
}
func writeFileNewScoped(path, pattern string, data []byte, perm os.FileMode, flush func(*os.File) error, g CreationGuard, ops creationIO) (err error) {
	if g == nil || !creationSupported() || perm != 0600 || flush == nil || strings.ContainsAny(pattern, "/\\") {
		return ErrCreation
	}
	if g.Check(BeforeCreate, path) != nil {
		return ErrCreation
	}
	f, e := CreateTempScoped(filepath.Dir(path), pattern, g)
	if e != nil {
		return ErrCreation
	}
	name := f.Name()
	closed := false
	defer func() {
		if !closed {
			if ops.close(f) != nil {
				g.RetainUnknown(name)
				err = ErrCreation
			}
		}
		if g.RemoveCreated(name) != nil {
			g.RetainUnknown(name)
			err = ErrCreation
		}
	}()
	if g.Check(BeforeWrite, name) != nil {
		return ErrCreation
	}
	if ops.write(f, data) != nil {
		return ErrCreation
	}
	if f.Chmod(perm) != nil {
		return ErrCreation
	}
	if flush(f) != nil {
		return ErrCreation
	}
	info, e := f.Stat()
	if e != nil {
		g.RetainUnknown(name)
		return ErrCreation
	}
	closed = true
	if ops.close(f) != nil {
		g.RetainUnknown(name)
		return ErrCreation
	}
	if g.Written(name, sha256.Sum256(data), int64(len(data))) != nil {
		return ErrCreation
	}
	if g.Check(BeforePublish, name, path) != nil {
		return ErrCreation
	}
	if ops.link(name, path) != nil {
		// Even an unusual filesystem's uncertain result must not trigger replay.
		g.RetainUnknown(name, path)
		return ErrCreation
	}
	if g.Published(name, path, info) != nil {
		g.RetainUnknown(name, path)
		return ErrCreation
	}
	if g.Check(BeforeValidate, path) != nil {
		return ErrCreation
	}
	return nil
}
