//go:build !unix && !windows

package main

func pollerProcessAlive(int) bool { return false }
