//go:build !unix

package state

import "os"

func ownedByUser(os.FileInfo, bool) bool { return true }
