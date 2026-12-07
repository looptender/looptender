//go:build !unix

package session

import "os"

func alive(int) bool               { return true }
func ownedByMe(os.FileInfo) bool   { return true }
func heldByOther(path string) bool { _, err := os.Stat(path); return err == nil }
