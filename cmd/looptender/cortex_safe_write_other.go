//go:build !darwin && !linux

package main

import "errors"

var errCortexSafeUnsupported = errors.New("safe_write_unsupported")

func cortexSafeSupported() bool { return false }

func cortexLockedWrite(string, []*cortexWriteOp) error {
	return errCortexSafeUnsupported
}

func readCortexJournalFile(string) ([]byte, error) {
	return nil, errCortexSafeUnsupported
}
