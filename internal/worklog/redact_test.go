package worklog

import (
	"strings"
	"testing"
)

func TestRedactPrivateKeyBlocks(t *testing.T) {
	for _, label := range []string{"PRIVATE KEY", "RSA PRIVATE KEY", "ENCRYPTED PRIVATE KEY"} {
		in := "before\n-----BEGIN " + label + "-----\nZmljdGlvbmFsa2V5Ym9keQ==\n-----END " + label + "-----\nafter"
		if got := Redact(in); got != "before\n[REDACTED]\nafter" {
			t.Errorf("%s: %q", label, got)
		}
	}
	if got := SingleLineSummary("-----BEGIN PRIVATE KEY----- ZmljdGlvbmFs -----END PRIVATE KEY-----"); strings.Contains(got, "ZmljdGlvbmFs") {
		t.Errorf("summary: %q", got)
	}
}
