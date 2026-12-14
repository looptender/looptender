//go:build darwin

package main

import (
	"strings"
	"testing"
)

func TestRemoteCanPairFollowsThePin(t *testing.T) {
	saved := presenceHelperCDHashes
	t.Cleanup(func() { presenceHelperCDHashes = saved })
	for _, c := range []struct {
		pins string
		want bool
	}{
		{"", false},
		{"not-a-hash", false},
		{strings.Repeat("a", 40), true},
		{strings.Repeat("a", 40) + "," + strings.Repeat("b", 40), true},
	} {
		presenceHelperCDHashes = c.pins
		if got := remoteCanPair(); got != c.want {
			t.Fatalf("pins %q: %v", c.pins, got)
		}
	}
}

func TestRemoteCanPairIgnoresTheHelperFile(t *testing.T) {
	saved := presenceHelperCDHashes
	t.Cleanup(func() { presenceHelperCDHashes = saved })
	presenceHelperCDHashes = strings.Repeat("c", 40)
	if !remoteCanPair() {
		t.Fatal("a pinned build reported it cannot pair because the helper is missing at runtime")
	}
}
