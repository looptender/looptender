//go:build !windows

package runner

func openElsewhere(error) bool { return false }
