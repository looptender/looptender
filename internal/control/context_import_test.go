package control

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestContextImportRecordRoundTripAndDelivery(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2030, 1, 4, 9, 0, 0, 0, time.UTC)
	if r, err := LoadContextImport(dir); r != nil || err != nil {
		t.Fatalf("%+v %v", r, err)
	}
	if err := SaveContextImport(dir, ContextImportRecord{RunID: "20300104T090000Z", State: ContextImportRequested, RequestedAt: at, RequestedBy: "person"}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(dir, ContextImportFileName)); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", info, err)
	}
	if err := MarkContextImportDelivered(dir, "20300104T080000Z", "bb", "abcd1234", at); err != nil {
		t.Fatal(err)
	}
	if r, _ := LoadContextImport(dir); r.State != ContextImportRequested {
		t.Fatal("another run's delivery was applied")
	}
	if err := MarkContextImportDelivered(dir, "20300104T090000Z", "bb", "abcd1234", at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	r, err := LoadContextImport(dir)
	if err != nil || r.State != ContextImportDelivered || r.ConversationDigest != "abcd1234" || !r.DeliveredAt.Equal(at.Add(time.Hour)) {
		t.Fatalf("%+v %v", r, err)
	}
	for _, bad := range []string{`{"version":2}`, `{"version":1,"runId":"../x","state":"requested","requestedAt":"2030-01-04T09:00:00Z","requestedBy":"person"}`, `{"version":1,"runId":"20300104T090000Z","state":"delivered","requestedAt":"2030-01-04T09:00:00Z","requestedBy":"person"}`} {
		if err := os.WriteFile(filepath.Join(dir, ContextImportFileName), []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadContextImport(dir); err != ErrContextImportUnreadable {
			t.Fatalf("%s: %v", bad, err)
		}
	}
	if ContextImportDigest("thr_example") == ContextImportDigest("thr_other") || len(ContextImportDigest("thr_example")) != 8 || ContextImportDigest("") != "" {
		t.Fatal("digest")
	}
}
