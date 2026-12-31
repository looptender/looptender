//go:build !unix

package lock

import "os"

const controlOpenFlags = 0

func oneControlMover(*os.Root) (func(), error) { return func() {}, nil }
