//go:build !darwin && !linux

package main

import "context"

func accountConnectOpener(env []string, found func(string)) ([]string, func(), bool) {
	return env, func() {}, false
}

func accountConnectPortListening(ctx context.Context, pid, port int) bool {
	return false
}
