package main

import (
	"embed"
	"io/fs"
)

//go:embed dockui/index.html dockui/dock.js dockui/routes-help.html
var dockPageFiles embed.FS

var dockPageUI fs.FS = dockPageFiles
