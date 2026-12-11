//go:build !unix

package control

import "os"

func ownedByUser(os.FileInfo) bool { return true }
