package relay

import (
	"bytes"
	"crypto/ecdh"
	"errors"
	"testing"
	"time"
)

func TestAPasskeyWhoseCounterStaysZeroApprovesOnce(t *testing.T) {
	f := newFixture(t, "device-a")
	auth := newAuthenticator()
	auth.frozen = true
	c := pair(f, auth, "Example phone")
	c.connect()
	opts, err := c.prepare("resume")
	if err != nil {
		t.Fatal(err)
	}
	first := c.confirmMsg(opts, "resume", nil)
	if c.cred.count != 0 {
		t.Fatalf("the authenticator's counter moved to %d", c.cred.count)
	}
	if m, err := c.roundTrip(first); err != nil || m.Outcome != OutcomeDone {
		t.Fatalf("first confirm: %v %+v", err, m)
	}
	again := c.msg(KindConfirm)
	again.Action, again.Challenge, again.Body = first.Action, first.Challenge, first.Body
	if _, err := c.roundTrip(again); !errors.Is(err, ErrNoChallenge) {
		t.Fatalf("the same approval under a new message ID: %v", err)
	}
	f.actions(1)
}

func TestTheSignatureCounterMustRise(t *testing.T) {
	for name, next := range map[string]func(stored uint32) uint32{
		"it stays the same": func(stored uint32) uint32 { return stored - 1 },
		"it goes backwards": func(stored uint32) uint32 { return stored - 3 },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "device-a")
			c := pair(f, newAuthenticator(), "Example phone")
			c.cred.count = 4
			c.connect()
			opts, err := c.prepare("resume")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.roundTrip(c.confirmMsg(opts, "resume", nil)); err != nil {
				t.Fatal(err)
			}
			c.cred.count = next(c.cred.count)
			opts, err = c.prepare("resume")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.roundTrip(c.confirmMsg(opts, "resume", nil)); !errors.Is(err, ErrCounter) {
				t.Fatalf("counter %d after %d: %v", c.cred.count, 5, err)
			}
			f.actions(1)
		})
	}
}

func TestPairingRefusesAFramedOrUnverifiedCredential(t *testing.T) {
	cases := map[string]func(a *authenticator){
		"crossOrigin": func(a *authenticator) { a.createEdit = func(d *clientData) { d.CrossOrigin = true } },
		"crossOrigin and topOrigin": func(a *authenticator) {
			a.createEdit = func(d *clientData) { d.CrossOrigin, d.TopOrigin = true, "https://host.example.test" }
		},
		"topOrigin naming the client's own origin": func(a *authenticator) { a.createEdit = func(d *clientData) { d.TopOrigin = testOrigin } },
		"topOrigin alone": func(a *authenticator) {
			a.createEdit = func(d *clientData) { d.TopOrigin = "https://host.example.test" }
		},
		"no user verification": func(a *authenticator) { a.noUV = true },
	}
	for name, set := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "device-a")
			auth := newAuthenticator()
			set(auth)
			c := newTestClient(f, auth, "Example phone")
			if err := c.pair(); !errors.Is(err, ErrAssertion) {
				t.Fatalf("pairing: %v", err)
			}
			if _, err := f.dev.ConfirmPairing("AAAAAA", func() error { return nil }); !errors.Is(err, ErrNoPairing) {
				t.Fatalf("a pairing awaits its code: %v", err)
			}
			if len(f.dev.Clients()) != 0 {
				t.Fatal("a client was recorded")
			}
		})
	}
}

func TestReconfirmingNeedsPresence(t *testing.T) {
	for name, presence := range map[string]func() error{
		"cancelled": func() error { return errors.New("cancelled") },
		"none":      nil,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "device-a")
			c := pair(f, newAuthenticator(), "Example phone")
			f.clock.advance(PairingLifetime + time.Hour)
			if err := f.dev.Reconfirm(c.key(), presence); !errors.Is(err, ErrPresence) {
				t.Fatalf("reconfirm: %v", err)
			}
			c.ch = f.channel(ChannelSession)
			if _, err := f.dev.Receive(c.ch, c.first(nil, nil)); !errors.Is(err, ErrNotPaired) {
				t.Fatalf("an expired pairing still connects: %v", err)
			}
			f.noActions()
		})
	}
}

func TestAWrongTypedCodeEndsThePairing(t *testing.T) {
	f := newFixture(t, "device-a")
	c := newTestClient(f, newAuthenticator(), "Example phone")
	start, err := f.dev.StartPairing("Example phone")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pairUpToCode(c, start); err != nil {
		t.Fatal(err)
	}
	right := ComparisonCode(c.hs.HandshakeHash())
	wrong := "AAAAAA"
	if wrong == right {
		wrong = "BBBBBB"
	}
	if _, err := f.dev.ConfirmPairing(wrong, func() error { return nil }); !errors.Is(err, ErrPairingCode) {
		t.Fatalf("wrong code: %v", err)
	}
	if _, err := f.dev.ConfirmPairing(right, func() error { return nil }); !errors.Is(err, ErrNoPairing) {
		t.Fatalf("a second guess after a wrong one: %v", err)
	}
	if len(f.dev.Clients()) != 0 {
		t.Fatal("a client was recorded")
	}
}

func TestPairBeginRunsOnce(t *testing.T) {
	f := newFixture(t, "device-a")
	c := newTestClient(f, newAuthenticator(), "Example phone")
	start, _ := f.dev.StartPairing("Example phone")
	c.ch = f.channel(ChannelPairing)
	reply, err := f.dev.Receive(c.ch, c.first(start.Fragment.PSK, nil))
	if err != nil {
		t.Fatal(err)
	}
	c.second(reply)
	if _, err := c.roundTrip(c.msg(KindPairBegin)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.roundTrip(c.msg(KindPairBegin)); !errors.Is(err, ErrPairingUsed) {
		t.Fatalf("a second pair-begin: %v", err)
	}
}

func TestPairingRefusesACredentialThisDeviceAlreadyHolds(t *testing.T) {
	f := newFixture(t, "device-a")
	first := pair(f, newAuthenticator(), "Example phone")
	auth := newAuthenticator()
	auth.reuseID = first.cred.id
	c := newTestClient(f, auth, "Example tablet")
	if err := c.pair(); !errors.Is(err, ErrAssertion) {
		t.Fatalf("a credential ID already paired: %v", err)
	}
	if len(f.dev.Clients()) != 1 {
		t.Fatalf("clients: %+v", f.dev.Clients())
	}
}

func TestRevokingEndsOpenSessionsAtOnce(t *testing.T) {
	f := newFixture(t, "device-a")
	c := pair(f, newAuthenticator(), "Example phone")
	c.connect()
	frame := c.seal(c.msg(KindPause))
	if !f.dev.Revoke(c.key()) {
		t.Fatal("nothing revoked")
	}
	if _, err := f.dev.Receive(c.ch, frame); !errors.Is(err, ErrChannelClosed) {
		t.Fatalf("a frame on the revoked client's open channel: %v", err)
	}
	f.noActions()
}

func TestDuplicatesAreCountedPerClient(t *testing.T) {
	f := newFixture(t, "device-a")
	phone := pair(f, newAuthenticator(), "Example phone")
	laptop := pair(f, newAuthenticator(), "Example laptop")
	for _, c := range []*testClient{phone, laptop} {
		c.connect()
		m := c.msg(KindPause)
		m.ID = "shared-message-id"
		if r, err := c.roundTrip(m); err != nil || r.Outcome != OutcomeDone {
			t.Fatalf("%s: %v %+v", c.name, err, r)
		}
	}
	f.actions(2)
}

func TestRevokeAndReconfirmNameTheClientByKeyNotName(t *testing.T) {
	f := newFixture(t, "device-a")
	first := pair(f, newAuthenticator(), "Example phone")
	second := pair(f, newAuthenticator(), "Example phone")
	f.clock.advance(PairingLifetime + time.Hour)
	if err := f.dev.Reconfirm(second.key(), func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	first.ch = f.channel(ChannelSession)
	if _, err := f.dev.Receive(first.ch, first.first(nil, nil)); !errors.Is(err, ErrNotPaired) {
		t.Fatalf("reconfirming the second renewed the first: %v", err)
	}
	second.connect()
	if !f.dev.Revoke(first.key()) {
		t.Fatal("nothing revoked")
	}
	if r, err := second.roundTrip(second.msg(KindPause)); err != nil || r.Outcome != OutcomeDone {
		t.Fatalf("revoking the first ended the second: %v %+v", err, r)
	}
	for _, cl := range f.dev.Clients() {
		if bytes.Equal(cl.Static, second.key()) && cl.Revoked {
			t.Fatal("the second was revoked")
		}
	}
}

func TestATransportFrameOfAnUnpaddedSizeIsRefusedBeforeDecryption(t *testing.T) {
	for _, size := range []int{0, 16, 1023, 1025, 4097, 16385, 70000} {
		f := newFixture(t, "device-a")
		c := pair(f, newAuthenticator(), "Example phone")
		c.connect()
		if _, err := f.dev.Receive(c.ch, make([]byte, size)); !errors.Is(err, ErrBadFrame) {
			t.Fatalf("size %d: %v", size, err)
		}
		f.noActions()
	}
}

func TestLowOrderKeysAreRefused(t *testing.T) {
	t.Run("an all-zero ephemeral key in the first message", func(t *testing.T) {
		f := newFixture(t, "device-a")
		c := pair(f, newAuthenticator(), "Example phone")
		c.ch = f.channel(ChannelSession)
		msg := c.first(nil, nil)
		copy(msg[:32], make([]byte, 32))
		if _, err := f.dev.Receive(c.ch, msg); !errors.Is(err, ErrDecrypt) {
			t.Fatalf("zero ephemeral: %v", err)
		}
		f.noActions()
	})
	t.Run("an all-zero device key at the client", func(t *testing.T) {
		f := newFixture(t, "device-a")
		c := newTestClient(f, newAuthenticator(), "Example phone")
		zero, err := ecdh.X25519().NewPublicKey(make([]byte, 32))
		if err != nil {
			t.Fatal(err)
		}
		hs, err := NewHandshake(HandshakeConfig{Initiator: true, Prologue: c.prologue, Static: c.static, RemoteStatic: zero})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := hs.WriteMessage(nil); err == nil {
			t.Fatalf("handshake towards a zero key: %v", err)
		}
	})
}
