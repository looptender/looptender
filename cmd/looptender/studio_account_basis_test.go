package main

import (
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/accountuse"
)

func TestStudioSaysWhyALoopIsOnAnAccount(t *testing.T) {
	now := dockNow
	r := dockReport{ReadAt: now, Complete: true,
		Loops: []dockLoop{
			{Key: "l000000000001", Name: "example-stated", State: "supervising", Provider: "claude-code",
				RouteAccount: &observedAccount{State: observedDirectoryOf, Provider: "claude-code", Label: "claude-b", Configured: "claude-a", Differs: true,
					Text: "running on the directory of claude-b, not claude-a that its route names, so its limits are claude-b's", Seen: "seen 2 h ago, in a BB thread's turn"}},
			{Key: "l000000000002", Name: "example-assumed", State: "supervising", Provider: "codex"},
			{Key: "l000000000003", Name: "example-observed", State: "supervising", Provider: "claude-code"},
		},
		AccountUse: []accountuse.AccountUse{
			{Handle: "h1", Label: "claude-a", Provider: "claude-code", QuotaState: "reported", Freshness: "fresh", ReadAt: &now,
				Loops: []accountuse.LoopUse{{Loop: "example-stated", Basis: "stated"}}},
			{Handle: "h2", Label: "claude-b", Provider: "claude-code", QuotaState: "reported", Freshness: "fresh", ReadAt: &now,
				Loops: []accountuse.LoopUse{{Loop: "example-observed", Basis: "observed"}}},
			{Handle: "h3", Label: "codex-a", Provider: "codex", QuotaState: "reported", Freshness: "fresh", ReadAt: &now},
		},
	}
	s := buildStudioSnapshot(r, "v0.5.0")
	byName := map[string]studioLoop{}
	for _, l := range s.Loops {
		byName[l.Name] = l
	}
	stated := byName["example-stated"]
	if stated.Account != "claude-a" || stated.AccountBasis != "stated" ||
		stated.AccountNote != "Its Claude thread is running on the directory of claude-b, not claude-a that its route names, so its limits are claude-b's (seen 2 h ago, in a BB thread's turn)." {
		t.Errorf("stated: %+v", stated)
	}
	assumed := byName["example-assumed"]
	if assumed.Account != "codex-a" || assumed.AccountBasis != "assumed" || !strings.HasPrefix(assumed.AccountNote, "Assumed:") {
		t.Errorf("assumed: %+v", assumed)
	}
	observed := byName["example-observed"]
	if observed.Account != "claude-b" || observed.AccountBasis != "observed" || observed.AccountNote != "" {
		t.Errorf("observed: %+v", observed)
	}
}
