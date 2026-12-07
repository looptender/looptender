package lock

import "os"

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
