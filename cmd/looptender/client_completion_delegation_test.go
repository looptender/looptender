package main

import (
	"context"
	"testing"
	"time"
)

func TestClientCompletionDelegationUnsupportedPlatform(t *testing.T) {
	if freezeSupported() {
		t.Skip("unsupported-platform refusal fixture")
	}
	r, code := completionDelegation(context.Background(), "", "", "review-completion-delegation", "", "", "", "", "", time.Time{}, time.Now, completionDelegationFaults{})
	if code == 0 || len(r.Issues) != 1 || r.Issues[0] != "unsupported_platform" {
		t.Fatal(code, r)
	}
	v, code := completionRenewalV2(context.Background(), "", "", "prepare-completion-renewal", "", "", "", "", false, time.Now, completionDelegationFaults{})
	if code == 0 || len(v.Issues) != 1 || v.Issues[0] != "unsupported_platform" {
		t.Fatal(code, v)
	}
}
