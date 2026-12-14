package relay

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/fxamacker/cbor/v2"
	"github.com/go-webauthn/webauthn/protocol"
)

const (
	testRelay  = "relay.example.test"
	testRPID   = "client.example.test"
	testOrigin = "https://client.example.test"
	testLoop   = "example-app · release prep"
)

type testClock struct{ t time.Time }

func (c *testClock) now() time.Time { return c.t }

func (c *testClock) advance(d time.Duration) { c.t = c.t.Add(d) }

type reviews map[string]string

func (r reviews) get(loop, action string) (string, bool) {
	d, ok := r[loop+"|"+action]
	return d, ok
}

type fixture struct {
	t      *testing.T
	clock  *testClock
	review reviews
	dev    *Device
	static *ecdh.PrivateKey
	nextCh uint32
}

func newFixture(t *testing.T, deviceID string) *fixture {
	t.Helper()
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, clock: &testClock{t: time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)}, review: reviews{testLoop + "|resume": "digest-1", testLoop + "|approve-handoff": "digest-h"}, static: k}
	d, err := NewDevice(DeviceConfig{Static: k, DeviceID: deviceID, RelayAddr: testRelay, Origin: testOrigin, RPID: testRPID, Name: "Example laptop", Review: f.review.get, Now: f.clock.now})
	if err != nil {
		t.Fatal(err)
	}
	f.dev = d
	return f
}

func (f *fixture) channel(kind ChannelKind) uint32 {
	f.t.Helper()
	f.nextCh++
	if err := f.dev.Open(f.nextCh, kind); err != nil {
		f.t.Fatal(err)
	}
	return f.nextCh
}

func (f *fixture) noActions() {
	f.t.Helper()
	if a := f.dev.Actions(); len(a) != 0 {
		f.t.Fatalf("the device took an action: %+v", a)
	}
}

func (f *fixture) actions(n int) {
	f.t.Helper()
	if a := f.dev.Actions(); len(a) != n {
		f.t.Fatalf("want %d actions, got %+v", n, a)
	}
}

type softCred struct {
	id         []byte
	key        *ecdsa.PrivateKey
	count      uint32
	rpID       string
	origin     string
	userHandle []byte
	noUV       bool
	frozen     bool
}

type authenticator struct {
	creds      map[string]*softCred
	frozen     bool
	noUV       bool
	createEdit func(*clientData)
	reuseID    []byte
}

func newAuthenticator() *authenticator { return &authenticator{creds: map[string]*softCred{}} }

var errInvalidState = errors.New("an excluded credential is on this authenticator")

func (a *authenticator) create(opts protocol.PublicKeyCredentialCreationOptions, origin string) ([]byte, *softCred, error) {
	for _, ex := range opts.CredentialExcludeList {
		for _, c := range a.creds {
			if a.reuseID == nil && string(c.id) == string(ex.CredentialID) {
				return nil, nil, errInvalidState
			}
		}
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	id := make([]byte, 16)
	rand.Read(id)
	if a.reuseID != nil {
		id = append([]byte(nil), a.reuseID...)
	}
	c := &softCred{id: id, key: k, rpID: opts.RelyingParty.ID, origin: origin, userHandle: userID(opts.User.ID), noUV: a.noUV, frozen: a.frozen}
	a.creds[c.rpID+"|"+string(c.userHandle)] = c
	return c.createResponse(opts.Challenge, a.createEdit), c, nil
}

func userID(v any) []byte {
	switch x := v.(type) {
	case []byte:
		return append([]byte(nil), x...)
	case protocol.URLEncodedBase64:
		return append([]byte(nil), x...)
	case string:
		b, _ := b64.DecodeString(x)
		return b
	}
	return nil
}

func (a *authenticator) has(c *softCred) bool {
	for _, x := range a.creds {
		if x == c {
			return true
		}
	}
	return false
}

func (c *softCred) cose() []byte {
	b, _ := cbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: c.key.X.FillBytes(make([]byte, 32)), -3: c.key.Y.FillBytes(make([]byte, 32))})
	return b
}

func (c *softCred) authData(extra byte, attested []byte) []byte {
	h := sha256.Sum256([]byte(c.rpID))
	out := append([]byte{}, h[:]...)
	flags := byte(0x01)
	if !c.noUV {
		flags |= 0x04
	}
	out = append(out, flags|extra)
	n := make([]byte, 4)
	binary.BigEndian.PutUint32(n, c.count)
	out = append(out, n...)
	return append(out, attested...)
}

type clientData struct {
	Type        string `json:"type"`
	Challenge   string `json:"challenge"`
	Origin      string `json:"origin"`
	CrossOrigin bool   `json:"crossOrigin"`
	TopOrigin   string `json:"topOrigin,omitempty"`
}

func (c *softCred) createResponse(challenge []byte, edit func(*clientData)) []byte {
	attested := make([]byte, 16)
	l := make([]byte, 2)
	binary.BigEndian.PutUint16(l, uint16(len(c.id)))
	attested = append(attested, l...)
	attested = append(attested, c.id...)
	attested = append(attested, c.cose()...)
	att, _ := cbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": c.authData(0x40, attested)})
	data := clientData{Type: "webauthn.create", Challenge: b64.EncodeToString(challenge), Origin: c.origin}
	if edit != nil {
		edit(&data)
	}
	cd, _ := json.Marshal(data)
	body, _ := json.Marshal(map[string]any{
		"id": b64.EncodeToString(c.id), "rawId": b64.EncodeToString(c.id), "type": "public-key",
		"response": map[string]any{"clientDataJSON": b64.EncodeToString(cd), "attestationObject": b64.EncodeToString(att)},
	})
	return body
}

func (c *softCred) assert(challenge []byte, edit func(*clientData)) []byte {
	if !c.frozen {
		c.count++
	}
	ad := c.authData(0, nil)
	data := clientData{Type: "webauthn.get", Challenge: b64.EncodeToString(challenge), Origin: c.origin}
	if edit != nil {
		edit(&data)
	}
	cd, _ := json.Marshal(data)
	h := sha256.Sum256(cd)
	digest := sha256.Sum256(append(append([]byte{}, ad...), h[:]...))
	sig, _ := ecdsa.SignASN1(rand.Reader, c.key, digest[:])
	body, _ := json.Marshal(map[string]any{
		"id": b64.EncodeToString(c.id), "rawId": b64.EncodeToString(c.id), "type": "public-key",
		"response": map[string]any{"clientDataJSON": b64.EncodeToString(cd), "authenticatorData": b64.EncodeToString(ad), "signature": b64.EncodeToString(sig), "userHandle": b64.EncodeToString(c.userHandle)},
	})
	return body
}

type testClient struct {
	t        *testing.T
	f        *fixture
	static   *ecdh.PrivateKey
	device   *ecdh.PublicKey
	prologue []byte
	hs       *Handshake
	send     *CipherState
	recv     *CipherState
	auth     *authenticator
	cred     *softCred
	name     string
	ch       uint32
	seq      int
}

func (c *testClient) key() []byte { return c.static.PublicKey().Bytes() }

func newTestClient(f *fixture, auth *authenticator, name string) *testClient {
	f.t.Helper()
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		f.t.Fatal(err)
	}
	return &testClient{t: f.t, f: f, static: k, device: f.static.PublicKey(), prologue: Prologue(testRelay, f.dev.cfg.DeviceID), auth: auth, name: name}
}

func (c *testClient) first(psk, payload []byte) []byte {
	c.t.Helper()
	hs, err := NewHandshake(HandshakeConfig{Initiator: true, PSK: psk, Prologue: c.prologue, Static: c.static, RemoteStatic: c.device})
	if err != nil {
		c.t.Fatal(err)
	}
	c.hs = hs
	m, err := hs.WriteMessage(payload)
	if err != nil {
		c.t.Fatal(err)
	}
	return m
}

func (c *testClient) second(reply []byte) {
	c.t.Helper()
	if _, err := c.hs.ReadMessage(reply); err != nil {
		c.t.Fatal(err)
	}
	c.send, c.recv = c.hs.Ciphers()
}

func (c *testClient) msg(kind string) Message {
	c.seq++
	now := c.f.clock.now()
	life := RestrictLifetime
	if kind == KindPrepare || kind == KindConfirm {
		life = PersonOnlyLifetime
	}
	return Message{ID: fmt.Sprintf("%s-%d-%d", c.name, c.ch, c.seq), Kind: kind, Loop: testLoop, IssuedAt: now, ExpiresAt: now.Add(life)}
}

func (c *testClient) seal(m Message) []byte {
	c.t.Helper()
	p, err := Pad(m)
	if err != nil {
		c.t.Fatal(err)
	}
	out, err := c.send.Encrypt(nil, p)
	if err != nil {
		c.t.Fatal(err)
	}
	return out
}

func (c *testClient) open(frame []byte) Message {
	c.t.Helper()
	p, err := c.recv.Decrypt(nil, frame)
	if err != nil {
		c.t.Fatal(err)
	}
	m, err := Unpad(p)
	if err != nil {
		c.t.Fatal(err)
	}
	return m
}

func (c *testClient) roundTrip(m Message) (Message, error) {
	c.t.Helper()
	reply, err := c.f.dev.Receive(c.ch, c.seal(m))
	if err != nil {
		return Message{}, err
	}
	return c.open(reply), nil
}

func (c *testClient) connect() {
	c.t.Helper()
	c.ch = c.f.channel(ChannelSession)
	reply, err := c.f.dev.Receive(c.ch, c.first(nil, nil))
	if err != nil {
		c.t.Fatal(err)
	}
	c.second(reply)
}

func pair(f *fixture, auth *authenticator, name string) *testClient {
	f.t.Helper()
	c := newTestClient(f, auth, name)
	if err := c.pair(); err != nil {
		f.t.Fatal(err)
	}
	return c
}

func (c *testClient) pair() error {
	c.t.Helper()
	start, err := c.f.dev.StartPairing(c.name)
	if err != nil {
		return err
	}
	return pairWithStart(c, start)
}

func pairWithStart(c *testClient, start PairingStart) error {
	c.t.Helper()
	cred, err := pairUpToCode(c, start)
	if err != nil {
		return err
	}
	if _, err := c.f.dev.ConfirmPairing(ComparisonCode(c.hs.HandshakeHash()), func() error { return nil }); err != nil {
		return err
	}
	c.cred = cred
	c.f.dev.Close(c.ch)
	return nil
}

func pairUpToCode(c *testClient, start PairingStart) (*softCred, error) {
	c.t.Helper()
	frag, err := ParseFragment(start.Fragment.Encode())
	if err != nil {
		return nil, err
	}
	if TokenHash(frag.PairingToken) != start.TokenHash {
		return nil, errors.New("the pairing token in the link is not the one registered")
	}
	c.ch = c.f.channel(ChannelPairing)
	reply, err := c.f.dev.Receive(c.ch, c.first(frag.PSK, nil))
	if err != nil {
		return nil, err
	}
	c.second(reply)
	opts, err := c.roundTrip(c.msg(KindPairBegin))
	if err != nil {
		return nil, err
	}
	var co protocol.PublicKeyCredentialCreationOptions
	if err := json.Unmarshal(opts.Body, &co); err != nil {
		return nil, err
	}
	body, cred, err := c.auth.create(co, testOrigin)
	if err != nil {
		return nil, err
	}
	finish := c.msg(KindPairFinish)
	token := make([]byte, tokenLen)
	rand.Read(token)
	finish.Token = b64.EncodeToString(token)
	finish.Body = body
	if _, err := c.roundTrip(finish); err != nil {
		return nil, err
	}
	return cred, nil
}

func (c *testClient) prepare(action string) (Message, error) {
	c.t.Helper()
	m := c.msg(KindPrepare)
	m.Action = action
	m.Digest, _ = c.f.review.get(testLoop, action)
	return c.roundTrip(m)
}

func (c *testClient) confirmMsg(opts Message, action string, edit func(*clientData)) Message {
	c.t.Helper()
	var ro protocol.PublicKeyCredentialRequestOptions
	if err := json.Unmarshal(opts.Body, &ro); err != nil {
		c.t.Fatal(err)
	}
	m := c.msg(KindConfirm)
	m.Action = action
	m.Challenge = opts.Challenge
	m.Body = c.cred.assert(ro.Challenge, edit)
	return m
}
