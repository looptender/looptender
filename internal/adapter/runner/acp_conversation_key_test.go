package runner

import (
	"os"
	"testing"
)

func TestACPProfilesReportTheSavedSessionAsTheConversationKey(t *testing.T) {
	for _, profile := range []string{ACPProfileGeneric, ACPProfileGrok} {
		t.Run(profile, func(t *testing.T) {
			a := NewAntigravity(AntigravityConfig{Profile: profile}, t.TempDir())
			if key, known := a.ConversationKey(); key != "" || !known {
				t.Fatalf("before any turn: key=%q known=%v", key, known)
			}
			if err := a.dir.rememberAntigravitySession("example-acp-session-01"); err != nil {
				t.Fatal(err)
			}
			if key, known := a.ConversationKey(); key != "example-acp-session-01" || !known {
				t.Fatalf("saved session: key=%q known=%v", key, known)
			}
			if err := os.Remove(a.dir.path(antigravitySessionName)); err != nil {
				t.Fatal(err)
			}
			if key, known := a.ConversationKey(); key != "" || !known {
				t.Fatalf("after the saved session is gone: key=%q known=%v", key, known)
			}
		})
	}
}
