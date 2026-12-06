//go:build !unix

package lanedisk

import "io/fs"

type usage struct {
	bytes    int64
	links    uint64
	dev, ino uint64
	known    bool
}

// fileUsage is the apparent size where allocation and links are not read.
func fileUsage(info fs.FileInfo) usage {
	return usage{bytes: info.Size(), links: 1}
}
