package main

import (
	"errors"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
)

// The adoption rule, by case: a daemon bound to an unowned loop follows only
// that loop's first claim, made by enable, and only when it has no thread
// identity or the claimant's. Every other move ends it.
func TestLeaseFollowsOnlyTheFirstEnableClaim(t *testing.T) {
	unbound := ownerLease{}
	first := &control.Ownership{ThreadID: "thr_owner", Generation: 1}
	second := &control.Ownership{ThreadID: "thr_other", Generation: 2, Previous: &control.Handoff{ThreadID: "thr_owner", Status: "handed_off", At: time.Unix(1, 0)}}
	for _, tc := range []struct {
		name     string
		lease    ownerLease
		identity string
		f        control.File
		follows  bool
	}{
		{"no identity, first claim", unbound, "", control.File{Ownership: first}, true},
		{"claimant's identity, first claim", unbound, "thr_owner", control.File{Ownership: first}, true},
		{"another thread's identity, first claim", unbound, "thr_starter", control.File{Ownership: first}, false},
		{"no identity, a later claim (generation 2)", unbound, "", control.File{Ownership: second}, false},
		{"no identity, generation 2 without a previous owner", unbound, "", control.File{Ownership: &control.Ownership{ThreadID: "thr_other", Generation: 2}}, false},
		{"no identity, a transfer of an unowned loop", unbound, "", control.File{Ownership: first, BBTarget: "thr_owner"}, false},
		{"claimant's identity, a transfer of an unowned loop", unbound, "thr_owner", control.File{Ownership: first, BBTarget: "thr_owner"}, false},
		{"bound to an owner, another claim", ownerLease{thread: "thr_owner", generation: 1}, "", control.File{Ownership: second}, false},
		{"bound to an owner, a supervisor-made move", ownerLease{thread: "thr_owner", generation: 1}, "",
			control.File{Ownership: &control.Ownership{ThreadID: "thr_successor", Generation: 2, Followed: &control.Followed{Base: 1, From: []string{"thr_owner"}}}}, true},
		{"unowned still", unbound, "", control.File{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := leaseFollows(tc.lease, tc.identity, tc.f); got != tc.follows {
				t.Fatalf("leaseFollows = %t, want %t", got, tc.follows)
			}
		})
	}
}

// A daemon with no thread identity on an unowned loop survives enable's
// first claim but not a BB transfer's, which writes the same generation-1
// claim (control.BindBBTarget).
func TestIdentityFreeDaemonExitsOnATransferOfAnUnownedLoop(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	for _, tc := range []struct {
		name  string
		claim func(*control.File) error
		want  error
	}{
		{"enable", func(f *control.File) error { return control.ClaimOwner(f, "thr_owner", false) }, nil},
		{"transfer", func(f *control.File) error { return control.BindBBTarget(f, "thr_destination") }, errOwnershipMoved},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := control.Save(dir, control.File{Enabled: true}); err != nil {
				t.Fatal(err)
			}
			f, err := control.Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			lease := leaseOf(f)
			if *lease != (ownerLease{}) {
				t.Fatalf("bound to %+v", *lease)
			}
			if err := tc.claim(&f); err != nil {
				t.Fatal(err)
			}
			if err := control.Save(dir, f); err != nil {
				t.Fatal(err)
			}
			if err := checkOwnership(dir, lease); !errors.Is(err, tc.want) && err != tc.want {
				t.Fatalf("checkOwnership = %v, want %v", err, tc.want)
			}
		})
	}
}
