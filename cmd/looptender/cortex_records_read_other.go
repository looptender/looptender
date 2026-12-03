//go:build !darwin && !linux

package main

import "errors"

func readCortexRecordFile(string, int64) ([]byte, error) {
	return nil, errors.New("file_read_refused")
}
