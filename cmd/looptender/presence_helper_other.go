//go:build !darwin

package main

// platformPresence: only macOS has a presence helper. Every grant on other
// platforms is refused, at a terminal and in the dock.
func platformPresence() presenceChecker { return noPresence{} }
