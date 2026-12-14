package remote

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/remote/remotetest"
)

const testHost = "example-studio.example-tailnet.ts.net"

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

var phone = Peer{Login: "person@example.com", Node: "example-phone", Addr: "100.64.0.2:5555"}

func newTestService(t *testing.T) (*Service, *clock, string) {
	t.Helper()
	dir := t.TempDir()
	c := &clock{t: time.Date(2030, 1, 2, 10, 0, 0, 0, time.UTC)}
	s, err := New(Options{Dir: dir, Settings: Settings{Version: 1, Enabled: true, Transport: TransportNode, Host: testHost, AllowedLogins: []string{phone.Login}}, Now: c.now, CanPair: true})
	if err != nil {
		t.Fatal(err)
	}
	return s, c, dir
}

func present() error { return nil }

func pair(t *testing.T, s *Service, k *remotetest.SoftKey, name string) Device {
	t.Helper()
	code, err := s.StartPairing(name)
	if err != nil {
		t.Fatal(err)
	}
	creation, err := s.PairBegin(phone, code)
	if err != nil {
		t.Fatal(err)
	}
	cmp, err := s.PairFinish(phone, code, "Example Browser", bytes.NewReader(k.Create(creation)))
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.ApprovePairing(cmp, present)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func signIn(t *testing.T, s *Service, k *remotetest.SoftKey) *Session {
	t.Helper()
	id, a, err := s.SignInBegin(phone)
	if err != nil {
		t.Fatal(err)
	}
	ss, err := s.SignInFinish(phone, id, bytes.NewReader(k.Get(a)))
	if err != nil {
		t.Fatal(err)
	}
	return ss
}

func TestPairSignInAndConfirm(t *testing.T) {
	s, _, dir := newTestService(t)
	k := remotetest.New(t, testHost)
	d := pair(t, s, k, "Example phone")
	if d.Name != "Example phone" || !bytes.Equal(d.CredentialID, k.ID) {
		t.Fatalf("device %+v", d)
	}
	fi, err := os.Stat(filepath.Join(dir, DevicesFile))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("devices file %v %v", fi, err)
	}
	ss := signIn(t, s, k)
	if _, err := s.Session(ss.ID, phone); err != nil {
		t.Fatal(err)
	}
	cid, a, err := s.ConfirmBegin(ss.ID, phone, strings.Repeat("a", 64), "example-loop", "resume")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.ConfirmFinish(ss.ID, phone, cid, strings.Repeat("a", 64), "example-loop", "resume", bytes.NewReader(k.Get(a)))
	if err != nil {
		t.Fatal(err)
	}
	if got.Device != "Example phone" || got.Key == "" {
		t.Fatalf("confirmed %+v", got)
	}
	entries, _ := s.Audit().Recent(50)
	var actions []string
	for _, e := range entries {
		actions = append(actions, e.Action+":"+e.Outcome)
	}
	want := "pair-start:done pair-finish:waiting pair-approve:done sign-in:done"
	if strings.Join(actions, " ") != want {
		t.Fatalf("audit %v", actions)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, AuditFile))
	if bytes.Contains(raw, []byte(ss.ID)) || bytes.Contains(raw, []byte(ss.Token)) {
		t.Fatal("audit holds a session secret")
	}
}

func TestConfirmRefusesWrongBindingReplayAndExpiry(t *testing.T) {
	s, c, _ := newTestService(t)
	k := remotetest.New(t, testHost)
	pair(t, s, k, "Example phone")
	ss := signIn(t, s, k)
	digest := strings.Repeat("b", 64)

	cid, a, _ := s.ConfirmBegin(ss.ID, phone, digest, "example-loop", "resume")
	body := k.Get(a)
	if _, err := s.ConfirmFinish(ss.ID, phone, cid, strings.Repeat("c", 64), "example-loop", "resume", bytes.NewReader(body)); !errors.Is(err, ErrBinding) {
		t.Fatalf("wrong digest: %v", err)
	}
	if _, err := s.ConfirmFinish(ss.ID, phone, cid, digest, "example-loop", "resume", bytes.NewReader(body)); !errors.Is(err, ErrNoChallenge) {
		t.Fatalf("replay: %v", err)
	}

	cid, a, _ = s.ConfirmBegin(ss.ID, phone, digest, "example-loop", "resume")
	if _, err := s.ConfirmFinish(ss.ID, phone, cid, digest, "other-loop", "resume", bytes.NewReader(k.Get(a))); !errors.Is(err, ErrBinding) {
		t.Fatalf("wrong loop: %v", err)
	}

	cid, a, _ = s.ConfirmBegin(ss.ID, phone, digest, "example-loop", "resume")
	c.advance(ChallengeTTL)
	if _, err := s.ConfirmFinish(ss.ID, phone, cid, digest, "example-loop", "resume", bytes.NewReader(k.Get(a))); !errors.Is(err, ErrNoChallenge) {
		t.Fatalf("expired: %v", err)
	}

	sign := signIn(t, s, k)
	cid, a, _ = s.ConfirmBegin(sign.ID, phone, digest, "example-loop", "resume")
	if _, err := s.ConfirmFinish(ss.ID, phone, cid, digest, "example-loop", "resume", bytes.NewReader(k.Get(a))); !errors.Is(err, ErrBinding) {
		t.Fatalf("other session: %v", err)
	}
}

func TestConfirmOnlyForPasskeyActions(t *testing.T) {
	s, _, _ := newTestService(t)
	k := remotetest.New(t, testHost)
	pair(t, s, k, "Example phone")
	ss := signIn(t, s, k)
	for _, action := range []string{"pause", "enroll", "routes", "grant"} {
		if _, _, err := s.ConfirmBegin(ss.ID, phone, strings.Repeat("a", 64), "example-loop", action); err == nil {
			t.Fatalf("%s took a passkey check", action)
		}
	}
	for action, want := range map[string]Need{"pause": NeedSession, "stop": NeedSession, "resume": NeedPasskey, "handoff-accept": NeedPasskey, "enroll": NeedRefused, "advance": NeedRefused, "routes": NeedLocal, "account-connect": NeedLocal} {
		if got := NeedFor(action); got != want {
			t.Fatalf("%s: %v, want %v", action, got, want)
		}
	}
}

func TestConfirmFromAnotherDeviceRefused(t *testing.T) {
	s, _, _ := newTestService(t)
	k1 := remotetest.New(t, testHost)
	k2 := remotetest.New(t, testHost)
	pair(t, s, k1, "Example phone")
	pair(t, s, k2, "Example tablet")
	ss := signIn(t, s, k1)
	cid, a, _ := s.ConfirmBegin(ss.ID, phone, strings.Repeat("a", 64), "example-loop", "resume")
	if _, err := s.ConfirmFinish(ss.ID, phone, cid, strings.Repeat("a", 64), "example-loop", "resume", bytes.NewReader(k2.Get(a))); err == nil {
		t.Fatal("a second device confirmed for the first device's session")
	}
}

func TestNotUserVerifiedRefused(t *testing.T) {
	s, _, _ := newTestService(t)
	k := remotetest.New(t, testHost)
	pair(t, s, k, "Example phone")
	k.NoUV = true
	id, a, _ := s.SignInBegin(phone)
	if _, err := s.SignInFinish(phone, id, bytes.NewReader(k.Get(a))); err == nil {
		t.Fatal("sign-in without user verification")
	}

	s2, _, _ := newTestService(t)
	k2 := remotetest.New(t, testHost)
	k2.NoUV = true
	code, _ := s2.StartPairing("Example phone")
	creation, _ := s2.PairBegin(phone, code)
	if _, err := s2.PairFinish(phone, code, "", bytes.NewReader(k2.Create(creation))); err == nil {
		t.Fatal("pairing without user verification")
	}
}

func TestSignatureCounter(t *testing.T) {
	s, _, _ := newTestService(t)
	synced := remotetest.New(t, testHost)
	synced.Step, synced.Synced = 0, true
	d := pair(t, s, synced, "Example synced phone")
	if !d.Synced {
		t.Fatal("synced flag not kept")
	}
	signIn(t, s, synced)
	signIn(t, s, synced)

	counting := remotetest.New(t, testHost)
	pair(t, s, counting, "Example key")
	signIn(t, s, counting)
	counting.Count -= 2
	id, a, _ := s.SignInBegin(phone)
	if _, err := s.SignInFinish(phone, id, bytes.NewReader(counting.Get(a))); !errors.Is(err, ErrCounter) {
		t.Fatalf("a counter that did not move forward: %v", err)
	}
}

func TestPairingRules(t *testing.T) {
	s, c, _ := newTestService(t)
	k := remotetest.New(t, testHost)
	code, _ := s.StartPairing("Example phone")
	if _, err := s.PairBegin(phone, "wrong"); !errors.Is(err, ErrNoPairing) {
		t.Fatalf("wrong code: %v", err)
	}
	creation, _ := s.PairBegin(phone, code)
	if _, err := s.PairBegin(phone, code); !errors.Is(err, ErrPairingState) {
		t.Fatalf("reused code: %v", err)
	}
	if _, err := s.PairFinish(phone, code, "", bytes.NewReader(k.Create(creation))); !errors.Is(err, ErrNoPairing) {
		t.Fatalf("after reuse: %v", err)
	}

	code, _ = s.StartPairing("Example phone")
	creation, _ = s.PairBegin(phone, code)
	cmp, _ := s.PairFinish(phone, code, "", bytes.NewReader(k.Create(creation)))
	if _, err := s.ApprovePairing(cmp, nil); !errors.Is(err, ErrNeedsPresence) {
		t.Fatalf("no presence: %v", err)
	}
	declined := errors.New("the person did not confirm")
	if _, err := s.ApprovePairing(cmp, func() error { return declined }); !errors.Is(err, declined) {
		t.Fatalf("declined presence: %v", err)
	}
	if len(s.List()) != 0 {
		t.Fatal("paired without presence")
	}
	if _, err := s.ApprovePairing("ZZZZZZ", present); err == nil {
		t.Fatal("wrong comparison code accepted")
	}
	if _, ok := s.Pending(); ok {
		t.Fatal("pairing still open after a wrong comparison code")
	}

	code, _ = s.StartPairing("Example phone")
	c.advance(PairingTTL)
	if _, err := s.PairBegin(phone, code); !errors.Is(err, ErrNoPairing) {
		t.Fatalf("expired code: %v", err)
	}
	if _, err := s.StartPairing(""); !errors.Is(err, ErrDeviceName) {
		t.Fatalf("empty name: %v", err)
	}
}

func TestSessionsEnd(t *testing.T) {
	s, c, _ := newTestService(t)
	k := remotetest.New(t, testHost)
	d := pair(t, s, k, "Example phone")

	ss := signIn(t, s, k)
	c.advance(SessionIdle)
	if _, err := s.Session(ss.ID, phone); !errors.Is(err, ErrNoSession) {
		t.Fatalf("idle: %v", err)
	}

	ss = signIn(t, s, k)
	for i := 0; i < 30; i++ {
		c.advance(SessionIdle - time.Minute)
		if _, err := s.Session(ss.ID, phone); err != nil {
			break
		}
	}
	if _, err := s.Session(ss.ID, phone); !errors.Is(err, ErrNoSession) {
		t.Fatalf("absolute: %v", err)
	}

	ss = signIn(t, s, k)
	other := phone
	other.Login = "someone@example.com"
	if _, err := s.Session(ss.ID, other); err == nil {
		t.Fatal("session used from another login")
	}

	ss = signIn(t, s, k)
	if err := s.Revoke(d.ID, phone); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(ss.ID, phone); !errors.Is(err, ErrNoSession) {
		t.Fatalf("revoked: %v", err)
	}
	if _, _, err := s.SignInBegin(phone); err == nil {
		t.Fatal("sign-in offered with no active device")
	}
}

func TestPeersAndLimits(t *testing.T) {
	s, c, _ := newTestService(t)
	if err := s.AllowPeer(Peer{Login: "someone@example.com"}); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("other login: %v", err)
	}
	if err := s.AllowPeer(Peer{Login: phone.Login, Tagged: true}); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("tagged: %v", err)
	}
	k := remotetest.New(t, testHost)
	pair(t, s, k, "Example phone")
	c.advance(time.Minute)
	var limited bool
	for i := 0; i < 11; i++ {
		if _, _, err := s.SignInBegin(phone); errors.Is(err, ErrRateLimited) {
			limited = true
		}
	}
	if !limited {
		t.Fatal("no rate limit")
	}
	for i := 0; i < LockoutFailures; i++ {
		c.advance(time.Minute)
		_, _ = s.SignInFinish(phone, "unknown", strings.NewReader("{}"))
	}
	c.advance(time.Minute)
	if _, _, err := s.SignInBegin(phone); !errors.Is(err, ErrLockedOut) {
		t.Fatalf("lockout: %v", err)
	}
	c.advance(LockoutFor)
	if _, _, err := s.SignInBegin(phone); err != nil {
		t.Fatalf("after lockout: %v", err)
	}
}

func TestOffRefusesEverything(t *testing.T) {
	dir := t.TempDir()
	s, err := New(Options{Dir: dir, Settings: Settings{Version: 1, Transport: TransportNode, Host: testHost}, CanPair: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SignInBegin(phone); !errors.Is(err, ErrOff) {
		t.Fatalf("off: %v", err)
	}
}

func TestFilesVersioned(t *testing.T) {
	dir := t.TempDir()
	if err := SaveSettings(dir, Settings{Enabled: true, Transport: "funnel"}); err == nil {
		t.Fatal("unknown transport saved")
	}
	if err := os.WriteFile(filepath.Join(dir, SettingsFile), []byte(`{"version":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSettings(dir); !errors.Is(err, ErrUnknownVersion) {
		t.Fatalf("newer settings: %v", err)
	}
	s, err := LoadSettings(t.TempDir())
	if err != nil || s.Enabled || s.Transport != TransportNode {
		t.Fatalf("default settings %+v %v", s, err)
	}
}
