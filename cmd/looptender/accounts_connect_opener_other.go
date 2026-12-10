//go:build !darwin && !linux

package main

func accountConnectOpener(env []string, found func(string)) ([]string, func(), bool) {
	return env, func() {}, false
}
