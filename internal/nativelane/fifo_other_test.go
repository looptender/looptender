//go:build !unix

package nativelane

import "errors"

func syscallMkfifo(string) error { return errors.New("no FIFOs here") }
