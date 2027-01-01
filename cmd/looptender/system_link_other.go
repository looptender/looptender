//go:build !unix

package main

func onlySystemWrites(string) bool { return false }
