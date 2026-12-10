//go:build !unix

package lock

import "errors"

var errInheritUnsupported = errors.New("handing a lock across exec is not supported on this platform")

func (l *Lock) KeepAcrossExec() (uintptr, func(), error) {
	l.RevokeDiagnostic()
	return 0, nil, errInheritUnsupported
}

func Inherit(uintptr, string) (*Lock, error) { return nil, errInheritUnsupported }
