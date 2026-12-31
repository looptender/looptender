//go:build !unix && !windows

package lock

import "os"

func moveControlUnlessFile(root *os.Root, from, to string) error { return root.Rename(from, to) }
