//go:build !unix

package lanedisk

import "io/fs"

type usage struct {
	bytes    int64
	links    uint64
	dev, ino uint64
	known    bool
}

func fileUsage(info fs.FileInfo) usage {
	return usage{bytes: info.Size(), links: 1}
}
