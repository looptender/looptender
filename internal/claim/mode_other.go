//go:build !unix

package claim

import "os"

func openToOthers(os.FileInfo) bool { return false }
