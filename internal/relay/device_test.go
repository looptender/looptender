package relay

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
)

func TestPairThenPauseAndResume(t *testing.T) {
	f := newFixture(t, "device-a")
	c := pair(f, newAuthenticator(), "Example phone")
	c.connect()
	if m, err := c.roundTrip(c.msg(KindHello)); err != nil || m.Outcome != OutcomeDone {
		t.Fatalf("hello: %v %+v", err, m)
	}
	if m, err := c.roundTrip(c.msg(KindPause)); err != nil || m.Outcome != OutcomeDone {
		t.Fatalf("pause: %v %+v", err, m)
	}
	opts, err := c.prepare("resume")
	if err != nil {
		t.Fatal(err)
	}
	if m, err := c.roundTrip(c.confirmMsg(opts, "resume", nil)); err != nil || m.Outcome != OutcomeDone {
		t.Fatalf("confirm: %v %+v", err, m)
	}
	a := f.dev.Actions()
	if len(a) != 2 || a[0].Kind != KindPause || a[1].Kind != KindConfirm || a[1].Action != "resume" || a[1].Client != "Example phone" {
		t.Fatalf("actions: %+v", a)
	}
}

func TestHostileRelay(t *testing.T) {
	cases := []struct {
		name string
		run  func(f *fixture, c *testClient)
	}{
		{"drop", func(f *fixture, c *testClient) {
			_ = c.seal(c.msg(KindPause))
			if _, err := f.dev.Receive(c.ch, c.seal(c.msg(KindPause))); !errors.Is(err, ErrDecrypt) {
				t.Fatalf("a frame after a dropped one: %v", err)
			}
		}},
		{"delay past expiry", func(f *fixture, c *testClient) {
			frame := c.seal(c.msg(KindPause))
			f.clock.advance(RestrictLifetime + time.Second)
			if _, err := f.dev.Receive(c.ch, frame); !errors.Is(err, ErrExpired) {
				t.Fatalf("delayed pause: %v", err)
			}
		}},
		{"delay a confirm past its challenge", func(f *fixture, c *testClient) {
			opts, err := c.prepare("resume")
			if err != nil {
				t.Fatal(err)
			}
			frame := c.seal(c.confirmMsg(opts, "resume", nil))
			f.clock.advance(PersonOnlyLifetime + time.Second)
			if _, err := f.dev.Receive(c.ch, frame); !errors.Is(err, ErrExpired) {
				t.Fatalf("delayed confirm: %v", err)
			}
		}},
		{"reorder", func(f *fixture, c *testClient) {
			first := c.seal(c.msg(KindPause))
			second := c.seal(c.msg(KindStop))
			if _, err := f.dev.Receive(c.ch, second); !errors.Is(err, ErrDecrypt) {
				t.Fatalf("reordered frame: %v", err)
			}
			if _, err := f.dev.Receive(c.ch, first); !errors.Is(err, ErrChannelClosed) {
				t.Fatalf("frame after a closed channel: %v", err)
			}
		}},
		{"repeat", func(f *fixture, c *testClient) {
			frame := c.seal(c.msg(KindPause))
			if _, err := f.dev.Receive(c.ch, frame); err != nil {
				t.Fatal(err)
			}
			if _, err := f.dev.Receive(c.ch, frame); !errors.Is(err, ErrDecrypt) {
				t.Fatalf("repeated frame: %v", err)
			}
			f.actions(1)
			f.dev.actions = nil
		}},
		{"alter", func(f *fixture, c *testClient) {
			frame := c.seal(c.msg(KindPause))
			frame[40] ^= 1
			if _, err := f.dev.Receive(c.ch, frame); !errors.Is(err, ErrDecrypt) {
				t.Fatalf("altered frame: %v", err)
			}
		}},
		{"inject", func(f *fixture, c *testClient) {
			junk := make([]byte, 1024)
			rand.Read(junk)
			if _, err := f.dev.Receive(c.ch, junk); !errors.Is(err, ErrDecrypt) {
				t.Fatalf("injected frame: %v", err)
			}
		}},
		{"cross-session replay of a frame", func(f *fixture, c *testClient) {
			frame := c.seal(c.msg(KindPause))
			c.connect()
			if _, err := f.dev.Receive(c.ch, frame); !errors.Is(err, ErrDecrypt) {
				t.Fatalf("a frame from an earlier session: %v", err)
			}
		}},
		{"cross-session replay of a whole session", func(f *fixture, c *testClient) {
			first := c.first(nil, nil)
			ch := f.channel(ChannelSession)
			reply, err := f.dev.Receive(ch, first)
			if err != nil {
				t.Fatal(err)
			}
			c.second(reply)
			pause := c.seal(c.msg(KindPause))
			replay := f.channel(ChannelSession)
			if _, err := f.dev.Receive(replay, first); err != nil {
				t.Fatalf("a replayed first message is answered, as Noise allows: %v", err)
			}
			if _, err := f.dev.Receive(replay, pause); !errors.Is(err, ErrDecrypt) {
				t.Fatalf("a replayed pause under new keys: %v", err)
			}
		}},
		{"an assertion carried into another session", func(f *fixture, c *testClient) {
			opts, err := c.prepare("resume")
			if err != nil {
				t.Fatal(err)
			}
			m := c.confirmMsg(opts, "resume", nil)
			c.connect()
			if _, err := c.roundTrip(m); !errors.Is(err, ErrChallengeBinding) {
				t.Fatalf("an assertion from another session: %v", err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, "device-a")
			c := pair(f, newAuthenticator(), "Example phone")
			c.connect()
			tc.run(f, c)
			f.noActions()
		})
	}
}

func TestHostileClientHost(t *testing.T) {
	t.Run("a kept key after revocation", func(t *testing.T) {
		f := newFixture(t, "device-a")
		c := pair(f, newAuthenticator(), "Example phone")
		f.dev.Revoke(c.key())
		c.ch = f.channel(ChannelSession)
		if _, err := f.dev.Receive(c.ch, c.first(nil, nil)); !errors.Is(err, ErrNotPaired) {
			t.Fatalf("revoked key: %v", err)
		}
		f.noActions()
	})
	t.Run("a kept key after expiry, pause included", func(t *testing.T) {
		f := newFixture(t, "device-a")
		c := pair(f, newAuthenticator(), "Example phone")
		f.clock.advance(PairingLifetime + time.Second)
		c.ch = f.channel(ChannelSession)
		if _, err := f.dev.Receive(c.ch, c.first(nil, nil)); !errors.Is(err, ErrNotPaired) {
			t.Fatalf("expired key: %v", err)
		}
		f.noActions()
	})
	t.Run("a pairing that expires during a session", func(t *testing.T) {
		f := newFixture(t, "device-a")
		c := pair(f, newAuthenticator(), "Example phone")
		f.clock.advance(PairingLifetime - time.Minute)
		c.connect()
		f.clock.advance(2 * time.Minute)
		if _, err := c.roundTrip(c.msg(KindPause)); !errors.Is(err, ErrNotPaired) {
			t.Fatalf("pause after expiry: %v", err)
		}
		f.noActions()
	})
	t.Run("a software credential the pairing did not register, claiming user verification", func(t *testing.T) {
		f := newFixture(t, "device-a")
		c := pair(f, newAuthenticator(), "Example phone")
		c.connect()
		opts, err := c.prepare("resume")
		if err != nil {
			t.Fatal(err)
		}
		real := c.cred
		_, forged, err := newAuthenticator().create(createOptionsFor(real), testOrigin)
		if err != nil {
			t.Fatal(err)
		}
		forged.id = real.id
		c.cred = forged
		if _, err := c.roundTrip(c.confirmMsg(opts, "resume", nil)); !errors.Is(err, ErrAssertion) {
			t.Fatalf("forged credential: %v", err)
		}
		f.noActions()
	})
	t.Run("a credential from another pairing", func(t *testing.T) {
		f := newFixture(t, "device-a")
		auth := newAuthenticator()
		phone := pair(f, auth, "Example phone")
		tablet := pair(f, newAuthenticator(), "Example tablet")
		tablet.connect()
		opts, err := tablet.prepare("resume")
		if err != nil {
			t.Fatal(err)
		}
		tablet.cred = phone.cred
		if _, err := tablet.roundTrip(tablet.confirmMsg(opts, "resume", nil)); !errors.Is(err, ErrAssertion) {
			t.Fatalf("another pairing's credential: %v", err)
		}
		f.noActions()
	})
	t.Run("a credential that does not verify the user", func(t *testing.T) {
		f := newFixture(t, "device-a")
		c := pair(f, newAuthenticator(), "Example phone")
		c.connect()
		opts, err := c.prepare("resume")
		if err != nil {
			t.Fatal(err)
		}
		c.cred.noUV = true
		if _, err := c.roundTrip(c.confirmMsg(opts, "resume", nil)); !errors.Is(err, ErrAssertion) {
			t.Fatalf("no user verification: %v", err)
		}
		f.noActions()
	})
}

func TestKnownLimitASoftwareKeyRegisteredAtPairingIsTrusted(t *testing.T) {
	f := newFixture(t, "device-a")
	c := pair(f, newAuthenticator(), "Example phone")
	c.connect()
	opts, err := c.prepare("resume")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.roundTrip(c.confirmMsg(opts, "resume", nil)); err != nil {
		t.Fatalf("attestation none cannot tell a software key made by a hostile page at pairing from a passkey: %v", err)
	}
	f.actions(1)
}

func createOptionsFor(c *softCred) protocol.PublicKeyCredentialCreationOptions {
	return protocol.PublicKeyCredentialCreationOptions{RelyingParty: protocol.RelyingPartyEntity{ID: c.rpID}, User: protocol.UserEntity{ID: c.userHandle}}
}

func TestFraming(t *testing.T) {
	cases := map[string]func(*clientData){
		"cross-origin":                                func(d *clientData) { d.CrossOrigin = true },
		"cross-origin with a top origin":              func(d *clientData) { d.CrossOrigin = true; d.TopOrigin = "https://app.example.test" },
		"a top origin alone":                          func(d *clientData) { d.TopOrigin = "https://app.example.test" },
		"a top origin naming the client's own origin": func(d *clientData) { d.TopOrigin = testOrigin },
		"another origin":                              func(d *clientData) { d.Origin = "https://app.example.test" },
		"a related subdomain":                         func(d *clientData) { d.Origin = "https://sub.client.example.test" },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "device-a")
			c := pair(f, newAuthenticator(), "Example phone")
			c.connect()
			opts, err := c.prepare("resume")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.roundTrip(c.confirmMsg(opts, "resume", edit)); !errors.Is(err, ErrAssertion) {
				t.Fatalf("framed assertion: %v", err)
			}
			f.noActions()
		})
	}
}

func TestASecondMachineDoesNotOverwriteTheFirst(t *testing.T) {
	auth := newAuthenticator()
	a := newFixture(t, "device-a")
	b := newFixture(t, "device-b")
	onA := pair(a, auth, "Example phone")
	onB := pair(b, auth, "Example phone")
	if bytes.Equal(onA.cred.userHandle, onB.cred.userHandle) {
		t.Fatal("two pairings share a user handle")
	}
	if !auth.has(onA.cred) || !auth.has(onB.cred) {
		t.Fatal("pairing the second machine overwrote the first machine's passkey")
	}
	for _, c := range []*testClient{onA, onB} {
		c.connect()
		opts, err := c.prepare("resume")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.roundTrip(c.confirmMsg(opts, "resume", nil)); err != nil {
			t.Fatal(err)
		}
	}
	a.actions(1)
	b.actions(1)
}

func TestPairingExcludesThisDevicesCredentials(t *testing.T) {
	f := newFixture(t, "device-a")
	auth := newAuthenticator()
	pair(f, auth, "Example phone")
	again := newTestClient(f, auth, "Example phone again")
	if err := again.pair(); !errors.Is(err, errInvalidState) {
		t.Fatalf("a second pairing from the same authenticator: %v", err)
	}
}

func TestAJunkClientOnTheSameDeviceSocket(t *testing.T) {
	f := newFixture(t, "device-a")
	good := pair(f, newAuthenticator(), "Example phone")
	good.connect()
	junk := f.channel(ChannelSession)
	noise := make([]byte, 96)
	rand.Read(noise)
	if _, err := f.dev.Receive(junk, noise); err == nil {
		t.Fatal("junk was accepted")
	}
	stranger := newTestClient(f, newAuthenticator(), "Stranger")
	sc := f.channel(ChannelSession)
	if _, err := f.dev.Receive(sc, stranger.first(nil, nil)); !errors.Is(err, ErrNotPaired) {
		t.Fatalf("an unpaired client: %v", err)
	}
	if m, err := good.roundTrip(good.msg(KindPause)); err != nil || m.Outcome != OutcomeDone {
		t.Fatalf("the good session after junk on other channels: %v", err)
	}
	f.actions(1)
}

func TestWrongPrologue(t *testing.T) {
	for name, prologue := range map[string][]byte{
		"another relay":   Prologue("other.example.test", "device-a"),
		"another device":  Prologue(testRelay, "device-b"),
		"another version": []byte("looptender-relay/2\x00" + testRelay + "\x00device-a"),
		"no prologue":     nil,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "device-a")
			c := pair(f, newAuthenticator(), "Example phone")
			c.prologue = prologue
			c.ch = f.channel(ChannelSession)
			if _, err := f.dev.Receive(c.ch, c.first(nil, nil)); !errors.Is(err, ErrDecrypt) {
				t.Fatalf("wrong prologue: %v", err)
			}
			f.noActions()
		})
	}
}

func TestDataInTheFirstHandshakeMessage(t *testing.T) {
	t.Run("session", func(t *testing.T) {
		f := newFixture(t, "device-a")
		c := pair(f, newAuthenticator(), "Example phone")
		p, err := Pad(c.msg(KindPause))
		if err != nil {
			t.Fatal(err)
		}
		c.ch = f.channel(ChannelSession)
		if _, err := f.dev.Receive(c.ch, c.first(nil, p)); !errors.Is(err, ErrFirstMessagePayload) {
			t.Fatalf("payload in the first message: %v", err)
		}
		f.noActions()
	})
	t.Run("pairing", func(t *testing.T) {
		f := newFixture(t, "device-a")
		start, err := f.dev.StartPairing("Example phone")
		if err != nil {
			t.Fatal(err)
		}
		c := newTestClient(f, newAuthenticator(), "Example phone")
		c.ch = f.channel(ChannelPairing)
		if _, err := f.dev.Receive(c.ch, c.first(start.Fragment.PSK, []byte("pair-begin"))); !errors.Is(err, ErrFirstMessagePayload) {
			t.Fatalf("payload in the first pairing message: %v", err)
		}
		if len(f.dev.Clients()) != 0 {
			t.Fatal("a client was recorded")
		}
	})
}

func TestPairingRules(t *testing.T) {
	t.Run("the link is single use", func(t *testing.T) {
		f := newFixture(t, "device-a")
		start, _ := f.dev.StartPairing("Example phone")
		c := newTestClient(f, newAuthenticator(), "Example phone")
		ch := f.channel(ChannelPairing)
		reply, err := f.dev.Receive(ch, c.first(start.Fragment.PSK, nil))
		if err != nil {
			t.Fatal(err)
		}
		c.ch = ch
		c.second(reply)
		if _, err := c.roundTrip(c.msg(KindPairBegin)); err != nil {
			t.Fatal(err)
		}
		if err := f.dev.Open(99, ChannelPairing); !errors.Is(err, ErrPairingUsed) {
			t.Fatalf("a second pairing channel: %v", err)
		}
	})
	t.Run("the link expires", func(t *testing.T) {
		f := newFixture(t, "device-a")
		f.dev.StartPairing("Example phone")
		f.clock.advance(PairingWindow + time.Second)
		if err := f.dev.Open(1, ChannelPairing); !errors.Is(err, ErrNoPairing) {
			t.Fatalf("an expired link: %v", err)
		}
	})
	t.Run("a wrong secret", func(t *testing.T) {
		f := newFixture(t, "device-a")
		start, _ := f.dev.StartPairing("Example phone")
		c := newTestClient(f, newAuthenticator(), "Example phone")
		other := make([]byte, 32)
		rand.Read(other)
		ch := f.channel(ChannelPairing)
		reply, err := f.dev.Receive(ch, c.first(other, nil))
		if err != nil {
			t.Fatalf("the first message carries no proof of the secret, so the device answers it: %v", err)
		}
		if _, err := c.hs.ReadMessage(reply); !errors.Is(err, ErrDecrypt) {
			t.Fatalf("a client with the wrong secret read the device's answer: %v", err)
		}
		guess := make([]byte, 1024)
		rand.Read(guess)
		if _, err := f.dev.Receive(ch, guess); !errors.Is(err, ErrDecrypt) {
			t.Fatalf("a frame from a client with the wrong secret: %v", err)
		}
		real := newTestClient(f, newAuthenticator(), "Example phone")
		if err := pairWithStart(real, start); err != nil {
			t.Fatalf("the person could not pair after a wrong-secret attempt: %v", err)
		}
	})
	for name, confirm := range map[string]func(d *Device, code string) error{
		"a wrong typed code": func(d *Device, code string) error {
			_, err := d.ConfirmPairing("AAAAAA", func() error { return nil })
			return err
		},
		"no presence": func(d *Device, code string) error {
			_, err := d.ConfirmPairing(code, func() error { return errors.New("cancelled") })
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "device-a")
			c := newTestClient(f, newAuthenticator(), "Example phone")
			start, _ := f.dev.StartPairing("Example phone")
			c.ch = f.channel(ChannelPairing)
			reply, err := f.dev.Receive(c.ch, c.first(start.Fragment.PSK, nil))
			if err != nil {
				t.Fatal(err)
			}
			c.second(reply)
			opts, _ := c.roundTrip(c.msg(KindPairBegin))
			var co protocol.PublicKeyCredentialCreationOptions
			if err := json.Unmarshal(opts.Body, &co); err != nil {
				t.Fatal(err)
			}
			body, _, err := c.auth.create(co, testOrigin)
			if err != nil {
				t.Fatal(err)
			}
			fin := c.msg(KindPairFinish)
			fin.Token = b64.EncodeToString(make([]byte, tokenLen))
			fin.Body = body
			if _, err := c.roundTrip(fin); err != nil {
				t.Fatal(err)
			}
			if err := confirm(f.dev, ComparisonCode(c.hs.HandshakeHash())); err == nil {
				t.Fatal("pairing was confirmed")
			}
			if len(f.dev.Clients()) != 0 {
				t.Fatal("a client was recorded")
			}
		})
	}
	t.Run("re-confirming renews an expired pairing", func(t *testing.T) {
		f := newFixture(t, "device-a")
		c := pair(f, newAuthenticator(), "Example phone")
		f.clock.advance(PairingLifetime + time.Hour)
		if err := f.dev.Reconfirm(c.key(), func() error { return nil }); err != nil {
			t.Fatal(err)
		}
		c.connect()
		if _, err := c.roundTrip(c.msg(KindPause)); err != nil {
			t.Fatal(err)
		}
	})
}

func TestMessageRules(t *testing.T) {
	cases := map[string]func(f *fixture, c *testClient) error{
		"a pause that claims too long a life": func(f *fixture, c *testClient) error {
			m := c.msg(KindPause)
			m.ExpiresAt = m.IssuedAt.Add(RestrictLifetime + time.Second)
			_, err := c.roundTrip(m)
			return err
		},
		"a pause from the future": func(f *fixture, c *testClient) error {
			m := c.msg(KindPause)
			m.IssuedAt = m.IssuedAt.Add(ClockSkew + time.Minute)
			m.ExpiresAt = m.IssuedAt.Add(time.Minute)
			_, err := c.roundTrip(m)
			return err
		},
		"a prepare for an action no passkey confirms": func(f *fixture, c *testClient) error {
			_, err := c.prepare("grant")
			return err
		},
		"a review that changed before confirm": func(f *fixture, c *testClient) error {
			opts, err := c.prepare("resume")
			if err != nil {
				return nil
			}
			f.review[testLoop+"|resume"] = "digest-2"
			_, err = c.roundTrip(c.confirmMsg(opts, "resume", nil))
			return err
		},
		"a confirm for another action": func(f *fixture, c *testClient) error {
			opts, err := c.prepare("resume")
			if err != nil {
				return nil
			}
			_, err = c.roundTrip(c.confirmMsg(opts, "approve-handoff", nil))
			return err
		},
		"a challenge used twice": func(f *fixture, c *testClient) error {
			opts, err := c.prepare("resume")
			if err != nil {
				return nil
			}
			first := c.confirmMsg(opts, "resume", nil)
			first.Body = []byte(`{}`)
			if _, err := c.roundTrip(first); err == nil {
				return nil
			}
			c.connect()
			_, err = c.roundTrip(c.confirmMsg(opts, "resume", nil))
			return err
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "device-a")
			c := pair(f, newAuthenticator(), "Example phone")
			c.connect()
			if err := run(f, c); err == nil {
				t.Fatal("accepted")
			}
			f.noActions()
		})
	}
	t.Run("a resent pause after reconnecting acts once", func(t *testing.T) {
		f := newFixture(t, "device-a")
		c := pair(f, newAuthenticator(), "Example phone")
		c.connect()
		m := c.msg(KindPause)
		if _, err := c.roundTrip(m); err != nil {
			t.Fatal(err)
		}
		c.connect()
		r, err := c.roundTrip(m)
		if err != nil || r.Outcome != OutcomeDuplicate {
			t.Fatalf("resent: %v %+v", err, r)
		}
		f.actions(1)
	})
}

func TestWireFormat(t *testing.T) {
	for _, n := range []int{10, 900, 3000, 12000} {
		m := Message{ID: "m", Kind: KindHello, Reason: strings.Repeat("x", n)}
		p, err := Pad(m)
		if err != nil {
			t.Fatal(err)
		}
		if l := len(p) + tagLen; l != 1024 && l != 4096 && l != 16384 {
			t.Fatalf("size %d is not a bucket", l)
		}
		if back, err := Unpad(p); err != nil || back.Reason != m.Reason {
			t.Fatalf("round trip: %v", err)
		}
	}
	if _, err := Pad(Message{ID: "m", Kind: KindHello, Reason: strings.Repeat("x", 17000)}); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatal("an oversize message was padded")
	}
	p, _ := Pad(Message{ID: "m", Kind: KindHello})
	p[len(p)-1] = 1
	if _, err := Unpad(p); !errors.Is(err, ErrBadFrame) {
		t.Fatal("non-zero padding was accepted")
	}
	k, _ := ecdh.X25519().GenerateKey(rand.Reader)
	f := Fragment{RelayAddr: testRelay, DeviceID: "device-a", DeviceStatic: k.PublicKey().Bytes(), PSK: make([]byte, 32), PairingToken: make([]byte, 16)}
	back, err := ParseFragment("#" + f.Encode())
	if err != nil || back.DeviceID != "device-a" || !bytes.Equal(back.DeviceStatic, f.DeviceStatic) {
		t.Fatalf("fragment round trip: %v", err)
	}
	for _, bad := range []string{"v=2&" + f.Encode()[4:], f.Encode() + "&x=1", strings.Replace(f.Encode(), "t=", "t=AA", 1)} {
		if _, err := ParseFragment(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	hh := make([]byte, 32)
	if a, b := ComparisonCode(hh), ComparisonCode(hh); a != b || len(a) != 6 {
		t.Fatal("comparison code")
	}
	if PairingToken := TokenHash([]byte("a")); PairingToken == TokenHash([]byte("b")) {
		t.Fatal("token hash")
	}
}

func TestPackageImportsNothingThatActsOnLoops(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(".", e.Name()), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range file.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if strings.HasPrefix(path, "github.com/looptender/") {
				t.Fatalf("%s imports %s: the relay protocol must not reach supervision", e.Name(), path)
			}
		}
	}
}
