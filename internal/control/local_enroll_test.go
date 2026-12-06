package control

import (
	"strings"
	"testing"
	"time"
)

// Invariant from the #784 review: the control-lock owner check compares
// incarnation and generation only, so no enrollment step may rewrite a
// claim's owner fields while keeping both. Reown, the only owner rewrite,
// requires a higher generation.
func TestReownNeverKeepsIncarnationAndGeneration(t *testing.T) {
	owner := LocalOwner{Kind: "local", Principal: "example-coordinator", Incarnation: strings.Repeat("1", 32), Generation: 1, EnrollmentRef: "example:decision",
		Coordinator: LocalCoordinator{SelectedConfig: "/example/loop/coordinator.yaml", CanonicalConfig: "/example/loop/coordinator.yaml", Runtime: "/example/loop/runtime", Target: "primary", Sources: strings.Repeat("a", 64)}}
	raw, err := EnrollLocal([]byte(`{"enabled":false,"paused":true,"stop":false,"awaitingUser":false,"updatedAt":"2026-01-02T03:04:05Z"}`), owner, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	r, err := DecodeLocalControl(raw)
	if err != nil {
		t.Fatal(err)
	}
	rewrites := map[string]func(*LocalOwner){
		"principal":       func(o *LocalOwner) { o.Principal = "example-other" },
		"enrollment ref":  func(o *LocalOwner) { o.EnrollmentRef = "example:forged" },
		"sources digest":  func(o *LocalOwner) { o.Coordinator.Sources = strings.Repeat("b", 64) },
		"selected config": func(o *LocalOwner) { o.Coordinator.SelectedConfig = "/example/other/coordinator.yaml" },
		"canonical":       func(o *LocalOwner) { o.Coordinator.CanonicalConfig = "/example/other/coordinator.yaml" },
		"unchanged":       func(*LocalOwner) {},
	}
	for name, rewrite := range rewrites {
		same := r.Owner
		rewrite(&same)
		if _, err := r.Reown(same, time.Now()); err == nil {
			t.Errorf("%s: owner rewritten at the same incarnation and generation", name)
		}
		lower := same
		lower.Generation = 0
		if _, err := r.Reown(lower, time.Now()); err == nil {
			t.Errorf("%s: owner rewritten at a lower generation", name)
		}
		next := same
		next.Generation++
		out, err := r.Reown(next, time.Now())
		if err != nil {
			t.Errorf("%s: rewrite with the generation raised refused: %v", name, err)
			continue
		}
		got, err := DecodeLocalControl(out)
		if err != nil || got.Owner != next || string(got.fields["paused"]) != "true" {
			t.Errorf("%s: published owner %+v, gates %s", name, got.Owner, got.fields["paused"])
		}
	}
}
