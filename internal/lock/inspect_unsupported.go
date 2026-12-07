//go:build !darwin && !linux

package lock

import "os"

func inspectFile(*os.File) (string, string) {
	return "unavailable", "read_only_lock_query_unsupported"
}
