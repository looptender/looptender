//go:build unix

package lanedisk

import (
	"io/fs"
	"syscall"
)

type usage struct {
	bytes    int64
	links    uint64
	dev, ino uint64
	known    bool
}

// fileUsage is a file's allocated bytes (512-byte blocks, so a sparse or
// compressed file counts what it takes), its link count and its identity.
func fileUsage(info fs.FileInfo) usage {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return usage{bytes: info.Size(), links: 1}
	}
	return usage{bytes: int64(st.Blocks) * 512, links: uint64(st.Nlink), dev: uint64(st.Dev), ino: uint64(st.Ino), known: true}
}
