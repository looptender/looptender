//go:build !unix

package snapshot

import "os"

func openWithoutWaiting(path string) (*os.File, error) { return Open(path) }
