//go:build !unix

package supervise

import "os"

func executableByOwner(os.FileInfo) bool { return true }
