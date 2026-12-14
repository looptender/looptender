//go:build !darwin

package main

import "testing"

func TestRemoteCanPairOffMacOS(t *testing.T) {
	if remoteCanPair() {
		t.Fatal("a build off macOS reported it can pair")
	}
}
