//go:build darwin || linux

package main

import "testing"

func TestCoordinatorProfilePersonCheckByPlatform(t *testing.T) {
	for _, c := range []struct {
		name        string
		goos        string
		agentParent bool
		marker      bool
		want        bool
	}{
		{"darwin, a person", "darwin", false, false, true},
		{"linux, a person", "linux", false, false, true},
		{"darwin, an agent parent", "darwin", true, false, false},
		{"linux, an agent parent", "linux", true, false, false},
		{"linux, a marker", "linux", false, true, false},
		{"windows reads only the markers", "windows", true, false, true},
		{"windows, a marker", "windows", false, true, false},
		{"another system, a marker", "freebsd", false, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			asPerson(t)
			withReviewLevelChain(t, c.agentParent)
			if c.marker {
				t.Setenv("LOOPTENDER_SUPERVISED_LOOP", "example-loop")
			}
			if got := coordinatorProfilePersonCheckFor(c.goos); got != c.want {
				t.Fatalf("got %t, want %t", got, c.want)
			}
		})
	}
}
