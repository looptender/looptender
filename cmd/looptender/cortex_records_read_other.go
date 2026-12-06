//go:build !darwin && !linux

package main

import "errors"

func readCortexRecordFile(string, int64) ([]byte, error) {
	return nil, errors.New("file_read_refused")
}

func replaceCortexRecordFile(string, []byte, []byte) error {
	return errors.New("file_write_refused")
}
