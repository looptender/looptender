//go:build !darwin && !linux

package main

import (
	"errors"
	"os"
)

func openUsageEvidence(path string) (*os.File, error) {
	return nil, errors.New("usage evidence reader unsupported on this platform")
}
