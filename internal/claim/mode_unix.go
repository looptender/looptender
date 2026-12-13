//go:build unix

package claim

import "os"

func openToOthers(info os.FileInfo) bool { return info.Mode().Perm()&0o077 != 0 }
