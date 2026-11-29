//go:build !darwin && !linux

package lock

import "os"

// No tested no-follow/native-local-filesystem identity path is provided here.
// In particular this does not turn Windows LockFileEx into a read-only query.
func openEvidence(string) (*os.File, error)   { return nil, errEvidence }
func nativeIdentity(*os.File) (string, error) { return "", errEvidence }

func privateEvidence(*os.File) bool { return false }
