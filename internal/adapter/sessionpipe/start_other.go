//go:build !darwin && !linux && !windows

package sessionpipe

func procStart(int) string { return "" }
