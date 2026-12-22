package state

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAgreementSentRoundTripAndUnusableRecords(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, AgreementSentName)
	if err := SaveAgreementSent(dir, ""); err != nil || LoadAgreementSent(dir) != "" {
		t.Fatalf("nothing sent: %v", err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("a loop with no agreement got a record: %v", err)
	}
	if SaveAgreementSent(dir, "private text") == nil {
		t.Fatal("text was accepted as a revision")
	}
	const revision = "0123456789abcdef"
	if err := SaveAgreementSent(dir, revision); err != nil || LoadAgreementSent(dir) != revision {
		t.Fatalf("round trip: %v %q", err, LoadAgreementSent(dir))
	}
	for _, body := range []string{"{", `{"version":2,"revision":"0123456789abcdef"}`, `{"version":1,"revision":"x"}`, `{"version":1,"revision":"0123456789abcdef","extra":1}`} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := LoadAgreementSent(dir); got != "" {
			t.Errorf("%s read as %q", body, got)
		}
	}
	if err := SaveAgreementSent(dir, revision); err != nil || LoadAgreementSent(dir) != revision {
		t.Fatalf("an unusable record was not replaced: %v", err)
	}
}
