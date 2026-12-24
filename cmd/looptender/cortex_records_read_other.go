//go:build !darwin && !linux

package main

import "errors"

const cortexRecordReads = false

func readCortexRecordFile(string, int64) ([]byte, error) {
	return nil, errors.New("file_read_refused")
}

func replaceCortexRecordFile(string, []byte, []byte) error {
	return errors.New("file_write_refused")
}

func readCortexDeferrals(string) ([]byte, error) {
	return nil, errors.New("deferral_file_unreadable")
}

func appendCortexDeferral(string, func([]byte) ([]byte, error)) error {
	return errors.New("deferral_file_unwritable")
}
