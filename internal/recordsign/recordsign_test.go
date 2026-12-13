package recordsign

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

const (
	exampleSeedHex = "9d61b19deffd5a60ba844af492ec2cc44449c5697b326919703bac031cae7f60"
	exampleCommit  = "3333333333333333333333333333333333333333"
	exampleRecord  = `{"lane":"docs","loop":"example-coordinator","recordVersion":"looptender-lane-record-draft-1"}`
)

var exampleImpl = Implementation{Version: "0.5.0-example", Commit: exampleCommit}

func exampleKey(t *testing.T) *Key {
	t.Helper()
	seed, _ := hex.DecodeString(exampleSeedHex)
	return &Key{priv: ed25519.NewKeyFromSeed(seed)}
}

func fixedNonce() *bytes.Reader { return bytes.NewReader(bytes.Repeat([]byte{0x5a}, 32)) }

func signExample(t *testing.T) []byte {
	t.Helper()
	b, err := Sign(exampleKey(t), []byte(exampleRecord), exampleImpl, fixedNonce())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

const goldenPayload = `{"_type":"https://in-toto.io/Statement/v1","subject":[{"name":"looptender-lane-record","digest":{"sha256":"%s"}}],"predicateType":"https://traceweave.org/predicate/registration/draft-5","predicate":{"registrationVersion":"traceweave-registration-draft-5","contentKind":"other","nonce":"5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a","possession":[{"subjectIndex":0,"scheme":"sha256-salted-possession-v1","sha256":"%s"}],"implementation":{"name":"looptender","version":"0.5.0-example","commit":"3333333333333333333333333333333333333333"},"specCommit":"8e6c4f70576ff1cc9fa904ffd1ca899d5ac91b6e"}}`

func TestStatementIsDraft5WithNoClaims(t *testing.T) {
	var b Bundle
	if err := json.Unmarshal(signExample(t), &b); err != nil {
		t.Fatal(err)
	}
	payload, _ := base64.StdEncoding.DecodeString(b.Envelope.Payload)
	nonce := bytes.Repeat([]byte{0x5a}, 32)
	want := fmt.Sprintf(goldenPayload, sum([]byte(exampleRecord)), possessionDigest(nonce, []byte(exampleRecord)))
	if string(payload) != want {
		t.Fatalf("payload:\n got %s\nwant %s", payload, want)
	}
	if strings.Contains(string(payload), "claims") || strings.Contains(string(payload), "createdAt") {
		t.Fatal("the statement carries a claimed time")
	}
	if b.BundleVersion != BundleVersion || b.TimeEvidence == nil || len(b.TimeEvidence) != 0 {
		t.Fatalf("bundle %+v", b)
	}
	pub := exampleKey(t).Public()
	if b.VerificationMaterial.PublicKeys[0].KeyID != KeySha256(pub)[:16] || b.Envelope.Signatures[0].KeyID != KeySha256(pub)[:16] {
		t.Fatal("keyid is not the first 16 hex digits of the key's SHA-256")
	}
	sig, _ := base64.StdEncoding.DecodeString(b.Envelope.Signatures[0].Sig)
	if !ed25519.Verify(pub, []byte("DSSEv1 28 application/vnd.in-toto+json "+fmt.Sprint(len(payload))+" "+string(payload)), sig) {
		t.Fatal("signature is not over the DSSE PAE of the payload")
	}
}

func TestPossessionDigestMatchesTheSpecFormula(t *testing.T) {
	nonce := bytes.Repeat([]byte{1}, 32)
	art := []byte("abc")
	in := append([]byte("Traceweave-Possession-v1\x00"), nonce...)
	in = append(in, 0, 0, 0, 0, 0, 0, 0, 3)
	in = append(in, art...)
	if possessionDigest(nonce, art) != sum(in) {
		t.Fatal("possession digest differs from SHA256(domain || 0x00 || nonce || len64be || bytes)")
	}
}

func TestCheckAcceptsTheRecordAndRefusesChanges(t *testing.T) {
	bundle := signExample(t)
	if c, err := Check(bundle, []byte(exampleRecord)); err != nil || c.KeySha256 != KeySha256(exampleKey(t).Public()) {
		t.Fatalf("accepted case: %+v %v", c, err)
	}
	changed := []byte(exampleRecord)
	changed[10] ^= 1
	if _, err := Check(bundle, changed); !errors.Is(err, ErrSubjectDiffers) {
		t.Fatalf("a changed byte in the record: %v", err)
	}
	if _, err := Check(bundle[:len(bundle)-7], []byte(exampleRecord)); !errors.Is(err, ErrBundleShape) {
		t.Fatalf("a truncated bundle: %v", err)
	}
	var b Bundle
	json.Unmarshal(bundle, &b)
	other := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, 32)).Public().(ed25519.PublicKey)
	b.VerificationMaterial.PublicKeys[0].PublicKeyHex = hex.EncodeToString(other)
	b.VerificationMaterial.PublicKeys[0].KeyID = keyID(other)
	b.Envelope.Signatures[0].KeyID = keyID(other)
	wrong, _ := json.Marshal(b)
	if _, err := Check(wrong, []byte(exampleRecord)); !errors.Is(err, ErrSignature) {
		t.Fatalf("a wrong key: %v", err)
	}
	if _, err := Check(append(bytes.Clone(bundle), []byte(" {}")...), []byte(exampleRecord)); !errors.Is(err, ErrBundleShape) {
		t.Fatalf("trailing data: %v", err)
	}
	json.Unmarshal(bundle, &b)
	b.Envelope.Signatures[0].KeyID = "0000000000000000"
	hint, _ := json.Marshal(b)
	if _, err := Check(hint, []byte(exampleRecord)); !errors.Is(err, ErrBundleShape) {
		t.Fatalf("a signature keyid naming no listed key: %v", err)
	}
	json.Unmarshal(bundle, &b)
	payload, _ := base64.StdEncoding.DecodeString(b.Envelope.Payload)
	payload[len(payload)-3] ^= 1
	b.Envelope.Payload = base64.StdEncoding.EncodeToString(payload)
	tampered, _ := json.Marshal(b)
	if _, err := Check(tampered, []byte(exampleRecord)); !errors.Is(err, ErrSignature) {
		t.Fatalf("a changed statement: %v", err)
	}
}

func TestSigningRefusesAnUnstampedBuild(t *testing.T) {
	for _, impl := range []Implementation{
		{Version: "dev"},
		{Version: "dev", Commit: strings.Repeat("a", 64)},
		{Version: "dev", Commit: strings.ToUpper(exampleCommit[:40])[:39] + "Z"},
		{Commit: exampleCommit},
	} {
		if _, err := Sign(exampleKey(t), []byte(exampleRecord), impl, fixedNonce()); err == nil {
			t.Errorf("signed with %+v", impl)
		}
	}
	if _, err := Sign(exampleKey(t), []byte(exampleRecord), exampleImpl, bytes.NewReader(make([]byte, 32))); err == nil {
		t.Error("signed with an all-zero nonce")
	}
	if _, err := Sign(nil, []byte(exampleRecord), exampleImpl, fixedNonce()); !errors.Is(err, ErrNoKey) {
		t.Errorf("no key: %v", err)
	}
}

func TestTheKeyIsNeverPrintedOrEncoded(t *testing.T) {
	k := exampleKey(t)
	holder := struct{ K *Key }{k}
	for _, s := range []string{fmt.Sprint(k), fmt.Sprintf("%v %+v %#v %s %#v %+v %d %x %q", k, holder, holder, k, k, *k, *k, *k, *k), fmt.Sprintf("%#v %v", []Key{*k}, map[string]Key{"k": *k})} {
		if strings.Contains(s, exampleSeedHex) || strings.Contains(s, exampleSeedHex[:16]) || strings.Contains(s, "0x9d, 0x61") || strings.Contains(s, "priv") {
			t.Fatalf("formatted key shows the seed: %s", s)
		}
	}
	for _, v := range []any{holder, *k, []Key{*k}} {
		if b, err := json.Marshal(v); err == nil {
			t.Fatalf("a key was encoded: %s", b)
		}
	}
}

func TestCheckRefusesAStatementNamingOtherBytes(t *testing.T) {
	k := exampleKey(t)
	nonce := bytes.Repeat([]byte{0x5a}, 32)
	st := statement{
		Type:          StatementType,
		Subject:       []subject{{Name: SubjectName, Digest: map[string]string{"sha256": sum([]byte("other bytes"))}}},
		PredicateType: PredicateType,
		Predicate: predicate{RegistrationVersion: RegistrationVersion, ContentKind: ContentKind, Nonce: hex.EncodeToString(nonce),
			Possession:     []possession{{SubjectIndex: 0, Scheme: PossessionScheme, Sha256: possessionDigest(nonce, []byte(exampleRecord))}},
			Implementation: implementation{Name: ImplementationName, Version: "x", Commit: exampleCommit}, SpecCommit: SpecCommit},
	}
	payload, _ := json.Marshal(st)
	pub := k.Public()
	b, _ := json.Marshal(Bundle{BundleVersion: BundleVersion,
		Envelope:             Envelope{PayloadType: PayloadType, Payload: base64.StdEncoding.EncodeToString(payload), Signatures: []Signature{{KeyID: keyID(pub), Sig: base64.StdEncoding.EncodeToString(ed25519.Sign(k.priv, PAE(PayloadType, payload)))}}},
		VerificationMaterial: Material{PublicKeys: []PublicKeyEntry{{KeyID: keyID(pub), Alg: "ed25519", PublicKeyHex: hex.EncodeToString(pub)}}},
		TimeEvidence:         []json.RawMessage{}})
	if _, err := Check(b, []byte(exampleRecord)); !errors.Is(err, ErrSubjectDiffers) {
		t.Fatalf("a statement naming other bytes: %v", err)
	}
}
