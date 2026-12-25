//go:build !windows

package main

import (
	"embed"
	"io/fs"
)

var dockPageUI fs.FS = embed.FS{}
