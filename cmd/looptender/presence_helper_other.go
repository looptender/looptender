//go:build !darwin

package main

func platformPresence() presenceChecker { return noPresence{} }

func remoteCanPair() bool { return false }
