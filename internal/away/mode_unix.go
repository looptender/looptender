//go:build unix

package away

import "os"

func openToOthers(info os.FileInfo) bool { return info.Mode().Perm()&0o077 != 0 }
