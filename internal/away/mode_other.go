//go:build !unix

package away

import "os"

func openToOthers(os.FileInfo) bool { return false }
