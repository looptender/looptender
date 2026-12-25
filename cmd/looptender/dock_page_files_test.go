//go:build !windows

package main

import "os"

func init() {
	dir, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	dockPageUI = os.DirFS(dir)
}
