package remotetest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"

	"github.com/fxamacker/cbor/v2"
	"github.com/go-webauthn/webauthn/protocol"
)

const (
	flagUP = 0x01
	flagUV = 0x04
	flagBE = 0x08
	flagBS = 0x10
	flagAT = 0x40
)

type SoftKey struct {
	t      TB
	rpID   string
	origin string
	ID     []byte
	key    *ecdsa.PrivateKey
	Count  uint32
	Step   uint32
	NoUV   bool
	Synced bool
}

type TB interface {
	Helper()
	Fatal(args ...any)
}

func New(t TB, rpID string) *SoftKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 16)
	rand.Read(id)
	return &SoftKey{t: t, rpID: rpID, origin: "https://" + rpID, ID: id, key: k, Step: 1}
}

func B64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func (k *SoftKey) flags() byte {
	f := byte(flagUP)
	if !k.NoUV {
		f |= flagUV
	}
	if k.Synced {
		f |= flagBE | flagBS
	}
	return f
}

func (k *SoftKey) authData(extra byte, attested []byte) []byte {
	h := sha256.Sum256([]byte(k.rpID))
	out := append([]byte{}, h[:]...)
	out = append(out, k.flags()|extra)
	c := make([]byte, 4)
	binary.BigEndian.PutUint32(c, k.Count)
	out = append(out, c...)
	return append(out, attested...)
}

func (k *SoftKey) cose() []byte {
	b, err := cbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: k.key.X.FillBytes(make([]byte, 32)), -3: k.key.Y.FillBytes(make([]byte, 32))})
	if err != nil {
		k.t.Fatal(err)
	}
	return b
}

func (k *SoftKey) PublicKey() []byte { return k.cose() }

func clientData(typ string, challenge, origin string) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": challenge, "origin": origin, "crossOrigin": false})
	return b
}

func (k *SoftKey) Create(c *protocol.CredentialCreation) []byte {
	attested := make([]byte, 16)
	l := make([]byte, 2)
	binary.BigEndian.PutUint16(l, uint16(len(k.ID)))
	attested = append(attested, l...)
	attested = append(attested, k.ID...)
	attested = append(attested, k.cose()...)
	att, err := cbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": k.authData(flagAT, attested)})
	if err != nil {
		k.t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{
		"id": B64(k.ID), "rawId": B64(k.ID), "type": "public-key",
		"response": map[string]any{"clientDataJSON": B64(clientData("webauthn.create", c.Response.Challenge.String(), k.origin)), "attestationObject": B64(att)},
	})
	return body
}

func (k *SoftKey) Assert(challenge string) []byte {
	k.Count += k.Step
	ad := k.authData(0, nil)
	cd := clientData("webauthn.get", challenge, k.origin)
	h := sha256.Sum256(cd)
	digest := sha256.Sum256(append(append([]byte{}, ad...), h[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, k.key, digest[:])
	if err != nil {
		k.t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{
		"id": B64(k.ID), "rawId": B64(k.ID), "type": "public-key",
		"response": map[string]any{"clientDataJSON": B64(cd), "authenticatorData": B64(ad), "signature": B64(sig), "userHandle": ""},
	})
	return body
}

func (k *SoftKey) Get(a *protocol.CredentialAssertion) []byte {
	return k.Assert(a.Response.Challenge.String())
}
