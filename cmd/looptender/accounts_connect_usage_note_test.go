package main

import (
	"strings"
	"testing"
)

func TestAccountConnectUsageNoteSaysUpdatesAreOnByDefault(t *testing.T) {
	for _, want := range []string{"Sign-in does not establish available usage", "on by default", "looptender accounts usage-polling --id ACCOUNT_ID --disable", "Pause polling"} {
		if !strings.Contains(accountConnectUsageNote, want) {
			t.Errorf("the note lacks %q: %s", want, accountConnectUsageNote)
		}
	}
	if strings.Contains(accountConnectUsageNote, "opt-in") {
		t.Errorf("the note still calls usage updates an opt-in: %s", accountConnectUsageNote)
	}
}
