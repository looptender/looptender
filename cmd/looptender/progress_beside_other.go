//go:build !unix

package main

import "errors"

const progressBesideSupported = false

var errProgressBesideUnsupported = errors.New("a progress file beside the goal is not written on this system")

func createProgressBeside(string, []byte) error { return errProgressBesideUnsupported }

func rewriteProgressBeside(string, func([]byte) bool, []byte) error {
	return errProgressBesideUnsupported
}
