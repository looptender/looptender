//go:build !darwin && !linux

package lock

import "os"

func openEvidence(string) (*os.File, error)   { return nil, errEvidence }
func nativeIdentity(*os.File) (string, error) { return "", errEvidence }

func privateEvidence(*os.File) bool { return false }
