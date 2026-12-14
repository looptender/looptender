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

func limitHolds(t *testing.T, step string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v; a paired-list edit made outside pairing is now refused, so the documented limit in docs/design/remote.md#threat-model no longer holds: update the docs and make this test expect the refusal", step, err)
	}
}

func reopen(t *testing.T, dir string) *Service {
	t.Helper()
	s, err := New(Options{Dir: dir, Settings: Settings{Version: 1, Enabled: true, Transport: TransportNode, Host: testHost, AllowedLogins: []string{phone.Login}}, CanPair: true})
	limitHolds(t, "reopen the edited list", err)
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

func trySignIn(s *Service, k *remotetest.SoftKey) (*Session, error) {
	id, a, err := s.SignInBegin(phone)
	if err != nil {
		return nil, err
	}
	return s.SignInFinish(phone, id, bytes.NewReader(k.Get(a)))
}

func confirmResume(t *testing.T, s *Service, k *remotetest.SoftKey) Confirmed {
	t.Helper()
	ss, err := trySignIn(s, k)
	limitHolds(t, "sign in with the edited credential", err)
	digest := strings.Repeat("a", 64)
	cid, a, err := s.ConfirmBegin(ss.ID, phone, digest, "example-loop", "resume")
	limitHolds(t, "begin a resume confirmation", err)
	got, err := s.ConfirmFinish(ss.ID, phone, cid, digest, "example-loop", "resume", bytes.NewReader(k.Get(a)))
	limitHolds(t, "confirm a resume", err)
	return got
}

func audited(t *testing.T, s *Service, action, device, key string) int {
	t.Helper()
	entries, err := s.Audit().Recent(100)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range entries {
		if e.Action == action && e.Outcome == "done" && (device == "" || e.Device == device) && (key == "" || e.Key == key) {
			n++
		}
	}
	return n
}

func plant(k *remotetest.SoftKey) map[string]any {
	return map[string]any{
		"id": "examplewritten1", "name": "Example phone", "credential_id": k.ID,
		"public_key": k.PublicKey(), "paired_at": time.Date(2030, 1, 1, 9, 0, 0, 0, time.UTC),
	}
}

func TestLimitPairedListAddedOutsidePairingIsTrusted(t *testing.T) {
	s, _, dir := newTestService(t)
	pair(t, s, remotetest.New(t, testHost), "Example phone")

	written := remotetest.New(t, testHost)
	editDevices(t, dir, func(list []map[string]any) []map[string]any { return append(list, plant(written)) })

	s2 := reopen(t, dir)
	got := confirmResume(t, s2, written)
	key := CredentialKey(written.ID)
	if got.Device != "Example phone" || got.Key != key {
		t.Fatalf("confirmed %+v", got)
	}
	if n := audited(t, s2, "sign-in", "Example phone", key); n != 1 {
		t.Fatalf("sign-ins audited under the chosen name: %d", n)
	}
	if n := audited(t, s2, "pair-approve", "", ""); n != 1 {
		t.Fatalf("pairings approved %d, want only the person's", n)
	}
	if n := audited(t, s2, "pair-approve", "", key); n != 0 {
		t.Fatalf("a pairing was recorded for the written credential")
	}
}

func TestLimitPairedCredentialReplacedOutsidePairingIsTrusted(t *testing.T) {
	s, _, dir := newTestService(t)
	person := remotetest.New(t, testHost)
	d := pair(t, s, person, "Example phone")

	written := remotetest.New(t, testHost)
	editDevices(t, dir, func(list []map[string]any) []map[string]any {
		list[0]["credential_id"], list[0]["public_key"], list[0]["sign_count"] = written.ID, written.PublicKey(), 0
		return list
	})

	s2 := reopen(t, dir)
	if got := confirmResume(t, s2, written); got.Device != d.Name {
		t.Fatalf("confirmed %+v", got)
	}
	if n := audited(t, s2, "sign-in", d.Name, CredentialKey(written.ID)); n != 1 {
		t.Fatalf("sign-ins audited under the person's device: %d", n)
	}
	if _, err := trySignIn(s2, person); err == nil {
		t.Fatal("the replaced passkey still signs in")
	}
	if devices := s2.List(); len(devices) != 1 || devices[0].ID != d.ID || devices[0].Name != d.Name {
		t.Fatalf("devices %+v", devices)
	}
}

func TestPairedListEditWhileServingIsOverwrittenAtNextSave(t *testing.T) {
	s, _, dir := newTestService(t)
	person := remotetest.New(t, testHost)
	pair(t, s, person, "Example phone")

	written := remotetest.New(t, testHost)
	editDevices(t, dir, func(list []map[string]any) []map[string]any { return append(list, plant(written)) })

	if _, err := trySignIn(s, written); err == nil {
		t.Fatal("the running service took a credential written after it started")
	}
	signIn(t, s, person)
	d, err := LoadDevices(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Devices) != 1 {
		t.Fatalf("the edit survived the running service's save: %+v", d.Devices)
	}
}
