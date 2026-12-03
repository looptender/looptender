// Package admission provides a dedicated, nonwaiting Cursor sender reservation
// with nonmutating pending queries. It has no production callers yet.
//
// Participants must cooperate on a stable local namespace: never replace or
// unlink the fixed object. Detected leaf changes are refused; this is not a
// hostile-namespace or remote-filesystem security boundary. Queries are only
// point-in-time facts. A future reader must query again under operation ownership.
package admission

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const Name = "cursor-admission.lock"
const sentinel byte = '1'

var (
	ErrBusy        = errors.New("sender admission is held")
	ErrAbsent      = errors.New("sender admission object is absent")
	ErrUnknown     = errors.New("sender admission is unavailable or unsafe")
	ErrIncomplete  = errors.New("sender admission initialization is incomplete")
	ErrCorrupt     = errors.New("sender admission object is corrupt")
	ErrUnsupported = errors.New("sender admission primitive is unsupported")
	ErrCleanup     = errors.New("sender admission cleanup could not be fully verified")
)

type State uint8

const (
	Unknown State = iota
	Free
	Pending
)

// ReleaseResult distinguishes lost ownership from a failed close. Errors are
// diagnostics, never proof that a provider turn did not start. The result is
// cached: calling Release again never retries an ambiguous handle operation.
type ReleaseResult struct {
	OwnershipReleased, HandleClosed bool
	UnlockFailed, CloseFailed       bool
}

func (r ReleaseResult) Err() error {
	if r.UnlockFailed || r.CloseFailed {
		return ErrCleanup
	}
	return nil
}

type Guard struct {
	mu     sync.Mutex
	file   *os.File
	io     operations
	result ReleaseResult
}

func (g *Guard) Release() ReleaseResult {
	if g == nil {
		return ReleaseResult{OwnershipReleased: true, HandleClosed: true}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.file == nil {
		return g.result
	}
	f := g.file
	g.file = nil
	unlockErr := g.io.unlock(f)
	closeErr := g.io.close(f)
	g.result = ReleaseResult{OwnershipReleased: unlockErr == nil || closeErr == nil, HandleClosed: closeErr == nil, UnlockFailed: unlockErr != nil, CloseFailed: closeErr != nil}
	return g.result
}

// Acquire creates at most one fixed object (0600) and initializes an empty
// sentinel only after winning exclusive ownership. It never waits for a holder.
// Cancellation is checked before IO and after successful/delayed IO. Ordinary
// filesystem calls themselves have no universal elapsed-time bound.
func Acquire(ctx context.Context, dir string) (*Guard, error) {
	return acquire(ctx, dir, true, defaults())
}

// TryHoldExisting is the matching noncreating, noninitializing migration probe.
// Linux callers MUST use this OFD-aware probe rather than generic flock. This
// helper does not wire migration, enumerate roots or widen migration coverage.
func TryHoldExisting(ctx context.Context, dir string) (*Guard, error) {
	return acquire(ctx, dir, false, defaults())
}

// Query never acquires sender exclusion. Missing means Free; incomplete,
// corrupt, substituted and indeterminate objects mean Unknown with an error.
func Query(ctx context.Context, dir string) (State, error) { return query(ctx, dir, defaults()) }

type operations struct {
	open    func(string, bool, bool) (*os.File, error)
	lstat   func(string) (os.FileInfo, error)
	mkdir   func(string, os.FileMode) error
	acquire func(*os.File) error
	pending func(*os.File) (bool, error)
	unlock  func(*os.File) error
	close   func(*os.File) error
	init    func(*os.File) error
	point   func(string)
}

func defaults() operations {
	return operations{open: openFile, lstat: os.Lstat, mkdir: os.MkdirAll, acquire: take, pending: pending, unlock: drop, close: (*os.File).Close, init: func(f *os.File) error {
		n, e := f.WriteAt([]byte{sentinel}, 0)
		if e != nil || n != 1 {
			return ErrUnknown
		}
		return nil
	}}
}
func check(ctx context.Context) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if d, ok := ctx.Deadline(); ok && !time.Now().Before(d) {
		return context.DeadlineExceeded
	}
	return nil
}
func point(ctx context.Context, io operations, p string) error {
	if io.point != nil {
		io.point(p)
	}
	return check(ctx)
}
func bound(io operations, path string, f *os.File) (os.FileInfo, error) {
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || safeLeaf(f) != nil {
		return nil, ErrUnknown
	}
	at, e := io.lstat(path)
	if e != nil || !at.Mode().IsRegular() || !os.SameFile(st, at) {
		return nil, ErrUnknown
	}
	return st, nil
}
func openBound(ctx context.Context, io operations, path string, write, create bool) (*os.File, error) {
	before, e := io.lstat(path)
	if canceled := check(ctx); canceled != nil {
		return nil, canceled
	}
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, ErrUnknown
	}
	exists := e == nil
	if exists && !before.Mode().IsRegular() {
		return nil, ErrUnknown
	}
	if !exists && !create {
		return nil, ErrAbsent
	}
	if e := point(ctx, io, "before-open"); e != nil {
		return nil, e
	}
	f, e := io.open(path, write, !exists)
	if e != nil {
		if canceled := check(ctx); canceled != nil {
			return nil, canceled
		}
		return nil, ErrUnknown
	} // an appeared/replaced object is never adopted
	fail := func(e error) (*os.File, error) {
		if canceled := check(ctx); canceled != nil {
			e = canceled
		}
		if io.close(f) != nil {
			e = errors.Join(e, ErrCleanup)
		}
		return nil, e
	}
	if e := point(ctx, io, "after-open"); e != nil {
		return fail(e)
	}
	opened, e := bound(io, path, f)
	if e != nil {
		return fail(e)
	}
	if exists && !os.SameFile(before, opened) {
		return fail(ErrUnknown)
	}
	if e := check(ctx); e != nil {
		return fail(e)
	}
	return f, nil
}
func validate(st os.FileInfo, f *os.File, allowEmpty bool) error {
	if st.Size() == 0 {
		if allowEmpty {
			return nil
		}
		return ErrIncomplete
	}
	if st.Size() != 1 {
		return ErrCorrupt
	}
	var b [1]byte
	n, e := f.ReadAt(b[:], 0)
	if e != nil || n != 1 {
		return ErrUnknown
	}
	if b[0] != sentinel {
		return ErrCorrupt
	}
	return nil
}
func acquire(ctx context.Context, dir string, create bool, io operations) (*Guard, error) {
	if e := check(ctx); e != nil {
		return nil, e
	}
	if !supported {
		return nil, ErrUnsupported
	}
	if create {
		mkdirErr := io.mkdir(dir, 0700)
		if canceled := check(ctx); canceled != nil {
			return nil, canceled
		}
		if mkdirErr != nil {
			return nil, ErrUnknown
		}
		if e := point(ctx, io, "after-mkdir"); e != nil {
			return nil, e
		}
	}
	path := filepath.Join(dir, Name)
	f, e := openBound(ctx, io, path, true, create)
	if e != nil {
		return nil, e
	}
	if e = io.acquire(f); e != nil {
		if canceled := check(ctx); canceled != nil {
			e = canceled
		}
		if !errors.Is(e, ErrBusy) && !errors.Is(e, ErrUnsupported) && !errors.Is(e, context.Canceled) && !errors.Is(e, context.DeadlineExceeded) {
			e = ErrUnknown
		}
		if io.close(f) != nil {
			e = errors.Join(e, ErrCleanup)
		}
		return nil, e
	}
	g := &Guard{file: f, io: io}
	fail := func(e error) (*Guard, error) {
		if canceled := check(ctx); canceled != nil {
			e = canceled
		}
		return nil, errors.Join(e, g.Release().Err())
	}
	if e := point(ctx, io, "after-acquire"); e != nil {
		return fail(e)
	}
	st, e := bound(io, path, f)
	if e != nil {
		return fail(e)
	}
	if e = validate(st, f, true); e != nil {
		return fail(e)
	}
	if e := check(ctx); e != nil {
		return fail(e)
	}
	if create && st.Size() == 0 {
		if e := io.init(f); e != nil {
			return fail(ErrUnknown)
		}
		if e := point(ctx, io, "after-init"); e != nil {
			return fail(e)
		}
	}
	st, e = bound(io, path, f)
	if e != nil {
		return fail(e)
	}
	if e = validate(st, f, !create); e != nil {
		return fail(e)
	}
	if e := point(ctx, io, "admitted"); e != nil {
		return fail(e)
	}
	return g, nil
}
func query(ctx context.Context, dir string, io operations) (state State, err error) {
	if e := check(ctx); e != nil {
		return Unknown, e
	}
	if !supported {
		return Unknown, ErrUnsupported
	}
	path := filepath.Join(dir, Name)
	f, e := openBound(ctx, io, path, false, false)
	if errors.Is(e, ErrAbsent) {
		if e := check(ctx); e != nil {
			return Unknown, e
		}
		return Free, nil
	}
	if e != nil {
		return Unknown, e
	}
	defer func() {
		closeErr := io.close(f)
		if canceled := check(ctx); canceled != nil {
			state = Unknown
			err = errors.Join(err, canceled)
		}
		if closeErr != nil {
			state = Unknown
			err = errors.Join(err, ErrCleanup)
		}
	}()
	st, e := bound(io, path, f)
	if e != nil {
		return Unknown, e
	}
	if st.Size() == 0 {
		return Unknown, ErrIncomplete
	}
	if st.Size() != 1 {
		return Unknown, ErrCorrupt
	}
	held, e := io.pending(f)
	if canceled := check(ctx); canceled != nil {
		return Unknown, canceled
	}
	if e != nil {
		if errors.Is(e, ErrUnsupported) {
			return Unknown, ErrUnsupported
		}
		if errors.Is(e, ErrCorrupt) {
			return Unknown, ErrCorrupt
		}
		return Unknown, ErrUnknown
	}
	if e := point(ctx, io, "after-query"); e != nil {
		return Unknown, e
	}
	st, e = bound(io, path, f)
	if e != nil {
		return Unknown, e
	}
	if st.Size() == 0 {
		return Unknown, ErrIncomplete
	}
	if st.Size() != 1 {
		return Unknown, ErrCorrupt
	}
	// Windows cannot read a held byte through this query handle. A held result
	// is conservative; bytes are validated once the native query reports free.
	if !held {
		if e := validate(st, f, false); e != nil {
			return Unknown, e
		}
	}
	if e := check(ctx); e != nil {
		return Unknown, e
	}
	if held {
		return Pending, nil
	}
	return Free, nil
}
