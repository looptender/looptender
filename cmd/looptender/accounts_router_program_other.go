//go:build !(darwin || linux)

package main

var routerServiceProgram = func() string { return "" }
