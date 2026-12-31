//go:build !darwin && !linux && !windows

package main

func fileIdentity(string) string { return "" }
