package lock

import "os"

// FileInfo snapshots the identity of the file this Lock actually holds. It does
// not reopen the path or acquire a lock. A nil or released Lock returns
// os.ErrClosed. Callers must retain exclusive ownership of the Lock's lifecycle
// while relying on the result; this snapshot does not prevent a later Release
// or a change to the file's path.
func (l *Lock) FileInfo() (os.FileInfo, error) {
	if l == nil {
		return nil, os.ErrClosed
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil, os.ErrClosed
	}
	return l.f.Stat()
}
