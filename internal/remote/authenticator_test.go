package remote

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"testing"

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

type softKey struct {
	t      *testing.T
	rpID   string
	origin string
	id     []byte
	key    *ecdsa.PrivateKey
	count  uint32
	step   uint32
	noUV   bool
	synced bool
}

func newSoftKey(t *testing.T, rpID string) *softKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 16)
	rand.Read(id)
	return &softKey{t: t, rpID: rpID, origin: "https://" + rpID, id: id, key: k, step: 1}
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func (k *softKey) flags() byte {
	f := byte(flagUP)
	if !k.noUV {
		f |= flagUV
	}
	if k.synced {
		f |= flagBE | flagBS
	}
	return f
}

func (k *softKey) authData(extra byte, attested []byte) []byte {
	h := sha256.Sum256([]byte(k.rpID))
	out := append([]byte{}, h[:]...)
	out = append(out, k.flags()|extra)
	c := make([]byte, 4)
	binary.BigEndian.PutUint32(c, k.count)
	out = append(out, c...)
	return append(out, attested...)
}

func (k *softKey) cose() []byte {
	b, err := cbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: k.key.X.FillBytes(make([]byte, 32)), -3: k.key.Y.FillBytes(make([]byte, 32))})
	if err != nil {
		k.t.Fatal(err)
	}
	return b
}

func clientData(typ string, challenge, origin string) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": challenge, "origin": origin, "crossOrigin": false})
	return b
}

func (k *softKey) create(c *protocol.CredentialCreation) []byte {
	attested := make([]byte, 16)
	l := make([]byte, 2)
	binary.BigEndian.PutUint16(l, uint16(len(k.id)))
	attested = append(attested, l...)
	attested = append(attested, k.id...)
	attested = append(attested, k.cose()...)
	att, err := cbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": k.authData(flagAT, attested)})
	if err != nil {
		k.t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{
		"id": b64(k.id), "rawId": b64(k.id), "type": "public-key",
		"response": map[string]any{"clientDataJSON": b64(clientData("webauthn.create", c.Response.Challenge.String(), k.origin)), "attestationObject": b64(att)},
	})
	return body
}

func (k *softKey) assert(challenge string) []byte {
	k.count += k.step
	ad := k.authData(0, nil)
	cd := clientData("webauthn.get", challenge, k.origin)
	h := sha256.Sum256(cd)
	digest := sha256.Sum256(append(append([]byte{}, ad...), h[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, k.key, digest[:])
	if err != nil {
		k.t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{
		"id": b64(k.id), "rawId": b64(k.id), "type": "public-key",
		"response": map[string]any{"clientDataJSON": b64(cd), "authenticatorData": b64(ad), "signature": b64(sig), "userHandle": ""},
	})
	return body
}

func (k *softKey) get(a *protocol.CredentialAssertion) []byte {
	return k.assert(a.Response.Challenge.String())
}
