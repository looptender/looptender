//go:build !unix

package main

import "errors"

const progressBesideSupported = false

var errProgressBesideUnsupported = errors.New("a progress file beside the goal is not written on this system")

func createProgressBeside(string, []byte) (uint64, uint64, bool, error) {
	return 0, 0, false, errProgressBesideUnsupported
}

func progressBesideIsFile(string, uint64, uint64, func([]byte) bool) bool { return false }

func rewriteProgressBeside(string, uint64, uint64, func([]byte) bool, []byte) string {
	return besideNotWritable
}
