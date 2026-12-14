package remote

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/remote/remotetest"
)

func reopen(t *testing.T, dir string) *Service {
	t.Helper()
	s, err := New(Options{Dir: dir, Settings: Settings{Version: 1, Enabled: true, Transport: TransportNode, Host: testHost, AllowedLogins: []string{phone.Login}}})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func editDevices(t *testing.T, dir string, edit func(list []map[string]any) []map[string]any) {
	t.Helper()
	path := filepath.Join(dir, DevicesFile)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file map[string]any
	if err := json.Unmarshal(b, &file); err != nil {
		t.Fatal(err)
	}
	var list []map[string]any
	for _, d := range file["devices"].([]any) {
		list = append(list, d.(map[string]any))
	}
	file["devices"] = edit(list)
	out, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
}

func confirmResume(t *testing.T, s *Service, k *remotetest.SoftKey) (Confirmed, error) {
	t.Helper()
	ss := signIn(t, s, k)
	digest := strings.Repeat("a", 64)
	cid, a, err := s.ConfirmBegin(ss.ID, phone, digest, "example-loop", "resume")
	if err != nil {
		t.Fatal(err)
	}
	return s.ConfirmFinish(ss.ID, phone, cid, digest, "example-loop", "resume", bytes.NewReader(k.Get(a)))
}

func TestPairedListEditedOutsidePairingIsTrustedToday(t *testing.T) {
	s, _, dir := newTestService(t)
	pair(t, s, remotetest.New(t, testHost), "Example phone")

	written := remotetest.New(t, testHost)
	editDevices(t, dir, func(list []map[string]any) []map[string]any {
		return append(list, map[string]any{
			"id": "examplewritten1", "name": "Example phone", "credential_id": written.ID,
			"public_key": written.PublicKey(), "paired_at": time.Date(2030, 1, 1, 9, 0, 0, 0, time.UTC),
		})
	})

	got, err := confirmResume(t, reopen(t, dir), written)
	if err != nil {
		t.Fatalf("a credential written into the list outside pairing was refused: %v; the seal has landed, so this test must now expect a refusal", err)
	}
	if got.Device != "Example phone" || got.Key != CredentialKey(written.ID) {
		t.Fatalf("confirmed %+v", got)
	}
	entries, _ := s.Audit().Recent(100)
	approved := 0
	for _, e := range entries {
		if e.Action == "pair-approve" && e.Outcome == "done" {
			approved++
		}
	}
	if approved != 1 {
		t.Fatalf("pairings approved %d, want only the person's", approved)
	}
}

func TestPairedCredentialReplacedOutsidePairingIsTrustedToday(t *testing.T) {
	s, _, dir := newTestService(t)
	person := remotetest.New(t, testHost)
	d := pair(t, s, person, "Example phone")

	written := remotetest.New(t, testHost)
	editDevices(t, dir, func(list []map[string]any) []map[string]any {
		list[0]["credential_id"], list[0]["public_key"], list[0]["sign_count"] = written.ID, written.PublicKey(), 0
		return list
	})

	s2 := reopen(t, dir)
	got, err := confirmResume(t, s2, written)
	if err != nil {
		t.Fatalf("a credential replaced outside pairing was refused: %v; the seal has landed, so this test must now expect a refusal", err)
	}
	if got.Device != d.Name {
		t.Fatalf("confirmed %+v", got)
	}
	id, a, err := s2.SignInBegin(phone)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s2.SignInFinish(phone, id, bytes.NewReader(person.Get(a))); err == nil {
		t.Fatal("the replaced passkey still signs in")
	}
	if devices := s2.List(); len(devices) != 1 || devices[0].ID != d.ID {
		t.Fatalf("devices %+v", devices)
	}
}
