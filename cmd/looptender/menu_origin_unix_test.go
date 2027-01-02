//go:build unix

package main

import "testing"

func TestMenuOriginMarkerCountsForTheRouterCommands(t *testing.T) {
	for _, value := range []string{menuOriginAgent, ""} {
		menuOriginOnly(t, value)
		if !supervisedCaller() {
			t.Fatalf("supervisedCaller does not treat %s=%q as an agent's", menuOriginVar, value)
		}
	}
}
