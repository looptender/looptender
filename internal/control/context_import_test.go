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
	later := at.Add(time.Hour)
	delivered := ContextImportRecord{RunID: "20300104T090000Z", State: ContextImportDelivered, RequestedAt: at, RequestedBy: "person", Target: "primary", Conversation: "0123456789abcdef", Harness: "bb", ConversationDigest: "abcd1234", DeliveredAt: &later}
	if err := SaveContextImport(dir, delivered); err != nil {
		t.Fatal(err)
	}
	r, err := LoadContextImport(dir)
	if err != nil || r.State != ContextImportDelivered || r.ConversationDigest != "abcd1234" || r.Conversation != "0123456789abcdef" || r.DeliveredAt == nil || !r.DeliveredAt.Equal(later) {
		t.Fatalf("%+v %v", r, err)
	}
	notSent := ContextImportRecord{RunID: "20300104T090000Z", State: ContextImportNotSent, RequestedAt: at, RequestedBy: "person", Target: "primary", NotSentAt: &later, NotSentReason: ContextImportConversationChanged}
	if err := SaveContextImport(dir, notSent); err != nil {
		t.Fatal(err)
	}
	if r, err := LoadContextImport(dir); err != nil || r.State != ContextImportNotSent || r.NotSentReason != ContextImportConversationChanged {
		t.Fatalf("%+v %v", r, err)
	}
	for _, bad := range []string{`{"version":2}`, `{"version":1,"runId":"../x","state":"requested","requestedAt":"2030-01-04T09:00:00Z","requestedBy":"person"}`, `{"version":1,"runId":"20300104T090000Z","state":"delivered","requestedAt":"2030-01-04T09:00:00Z","requestedBy":"person"}`, `{"version":1,"runId":"20300104T090000Z","state":"not_sent","requestedAt":"2030-01-04T09:00:00Z","requestedBy":"person"}`, `{"version":1,"runId":"20300104T090000Z","state":"requested","requestedAt":"2030-01-04T09:00:00Z","requestedBy":"person","conversation":"not-hex"}`} {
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
