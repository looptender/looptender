//go:build !darwin

package session

func canonical(path string) string { return path }
