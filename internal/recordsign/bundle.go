package recordsign

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
)

const (
	SpecCommit          = "8e6c4f70576ff1cc9fa904ffd1ca899d5ac91b6e"
	BundleVersion       = "traceweave-registration-bundle-draft-5"
	RegistrationVersion = "traceweave-registration-draft-5"
	PredicateType       = "https://traceweave.org/predicate/registration/draft-5"
	StatementType       = "https://in-toto.io/Statement/v1"
	PayloadType         = "application/vnd.in-toto+json"
	PossessionScheme    = "sha256-salted-possession-v1"
	SubjectName         = "looptender-lane-record"
	ContentKind         = "other"
	ImplementationName  = "looptender"
	possessionDomain    = "Traceweave-Possession-v1\x00"
)

var (
	ErrBuildCommit  = errors.New("recordsign: the build's commit is not 40 hex digits")
	ErrBuildVersion = errors.New("recordsign: the build has no version")
	ErrNoSubject    = errors.New("recordsign: nothing to sign")
)

var hex40 = regexp.MustCompile(`^[0-9a-f]{40}$`)

type Implementation struct {
	Version string
	Commit  string
}

type subject struct {
	Name   string            `json:"name"`
	Digest map[string]string `json:"digest"`
}

type possession struct {
	SubjectIndex int    `json:"subjectIndex"`
	Scheme       string `json:"scheme"`
	Sha256       string `json:"sha256"`
}

type implementation struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Commit  string `json:"commit"`
}

type predicate struct {
	RegistrationVersion string         `json:"registrationVersion"`
	ContentKind         string         `json:"contentKind"`
	Nonce               string         `json:"nonce"`
	Possession          []possession   `json:"possession"`
	Implementation      implementation `json:"implementation"`
	SpecCommit          string         `json:"specCommit"`
}

type statement struct {
	Type          string    `json:"_type"`
	Subject       []subject `json:"subject"`
	PredicateType string    `json:"predicateType"`
	Predicate     predicate `json:"predicate"`
}

type Signature struct {
	KeyID string `json:"keyid"`
	Sig   string `json:"sig"`
}

type Envelope struct {
	PayloadType string      `json:"payloadType"`
	Payload     string      `json:"payload"`
	Signatures  []Signature `json:"signatures"`
}

type PublicKeyEntry struct {
	KeyID        string `json:"keyid"`
	Alg          string `json:"alg"`
	PublicKeyHex string `json:"publicKeyHex"`
}

type Material struct {
	PublicKeys []PublicKeyEntry `json:"publicKeys"`
}

type Bundle struct {
	BundleVersion        string            `json:"bundleVersion"`
	Envelope             Envelope          `json:"envelope"`
	VerificationMaterial Material          `json:"verificationMaterial"`
	TimeEvidence         []json.RawMessage `json:"timeEvidence"`
}

func sum(parts ...[]byte) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write(p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func KeySha256(pub ed25519.PublicKey) string { return sum(pub) }

func Fingerprint(pub ed25519.PublicKey) string { return KeySha256(pub)[:32] }

func keyID(pub ed25519.PublicKey) string { return KeySha256(pub)[:16] }

func PAE(payloadType string, body []byte) []byte {
	return fmt.Appendf(nil, "DSSEv1 %d %s %d %s", len(payloadType), payloadType, len(body), body)
}

func possessionDigest(nonce, artifact []byte) string {
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(len(artifact)))
	return sum([]byte(possessionDomain), nonce, n[:], artifact)
}

func Sign(k *Key, record []byte, impl Implementation, random io.Reader) ([]byte, error) {
	if k == nil || len(k.priv) != ed25519.PrivateKeySize {
		return nil, ErrNoKey
	}
	if len(record) == 0 {
		return nil, ErrNoSubject
	}
	if !hex40.MatchString(impl.Commit) {
		return nil, ErrBuildCommit
	}
	if impl.Version == "" {
		return nil, ErrBuildVersion
	}
	nonce := make([]byte, 32)
	if _, err := io.ReadFull(random, nonce); err != nil {
		return nil, err
	}
	zero := true
	for _, b := range nonce {
		zero = zero && b == 0
	}
	if zero {
		return nil, errors.New("recordsign: the random source gave an all-zero nonce")
	}
	st := statement{
		Type:          StatementType,
		Subject:       []subject{{Name: SubjectName, Digest: map[string]string{"sha256": sum(record)}}},
		PredicateType: PredicateType,
		Predicate: predicate{
			RegistrationVersion: RegistrationVersion,
			ContentKind:         ContentKind,
			Nonce:               hex.EncodeToString(nonce),
			Possession:          []possession{{SubjectIndex: 0, Scheme: PossessionScheme, Sha256: possessionDigest(nonce, record)}},
			Implementation:      implementation{Name: ImplementationName, Version: impl.Version, Commit: impl.Commit},
			SpecCommit:          SpecCommit,
		},
	}
	payload, err := json.Marshal(st)
	if err != nil {
		return nil, err
	}
	pub := k.Public()
	sig := ed25519.Sign(k.priv, PAE(PayloadType, payload))
	b := Bundle{
		BundleVersion: BundleVersion,
		Envelope: Envelope{
			PayloadType: PayloadType,
			Payload:     base64.StdEncoding.EncodeToString(payload),
			Signatures:  []Signature{{KeyID: keyID(pub), Sig: base64.StdEncoding.EncodeToString(sig)}},
		},
		VerificationMaterial: Material{PublicKeys: []PublicKeyEntry{{KeyID: keyID(pub), Alg: "ed25519", PublicKeyHex: hex.EncodeToString(pub)}}},
		TimeEvidence:         []json.RawMessage{},
	}
	return json.Marshal(b)
}

type Checked struct {
	KeySha256     string
	SubjectSha256 string
}

var (
	ErrBundleShape    = errors.New("recordsign: not a draft-5 lane-record bundle")
	ErrSignature      = errors.New("recordsign: the signature does not verify under the key the bundle lists")
	ErrSubjectDiffers = errors.New("recordsign: the bundle names other bytes than the record")
)

func Check(bundle, record []byte) (Checked, error) {
	var b Bundle
	dec := json.NewDecoder(bytes.NewReader(bundle))
	dec.DisallowUnknownFields()
	if dec.Decode(&b) != nil || dec.Decode(new(any)) != io.EOF || b.BundleVersion != BundleVersion || b.Envelope.PayloadType != PayloadType ||
		len(b.Envelope.Signatures) != 1 || len(b.VerificationMaterial.PublicKeys) != 1 {
		return Checked{}, ErrBundleShape
	}
	k := b.VerificationMaterial.PublicKeys[0]
	pub, err := hex.DecodeString(k.PublicKeyHex)
	if err != nil || len(pub) != ed25519.PublicKeySize || k.Alg != "ed25519" || k.KeyID != keyID(pub) || b.Envelope.Signatures[0].KeyID != k.KeyID {
		return Checked{}, ErrBundleShape
	}
	payload, err := base64.StdEncoding.DecodeString(b.Envelope.Payload)
	if err != nil {
		return Checked{}, ErrBundleShape
	}
	sig, err := base64.StdEncoding.DecodeString(b.Envelope.Signatures[0].Sig)
	if err != nil || !ed25519.Verify(pub, PAE(PayloadType, payload), sig) {
		return Checked{}, ErrSignature
	}
	var st statement
	dec = json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	if dec.Decode(&st) != nil || st.Type != StatementType || st.PredicateType != PredicateType || len(st.Subject) != 1 ||
		st.Predicate.RegistrationVersion != RegistrationVersion || len(st.Predicate.Possession) != 1 {
		return Checked{}, ErrBundleShape
	}
	c := Checked{KeySha256: KeySha256(pub), SubjectSha256: st.Subject[0].Digest["sha256"]}
	if record != nil {
		nonce, err := hex.DecodeString(st.Predicate.Nonce)
		if c.SubjectSha256 != sum(record) || err != nil || st.Predicate.Possession[0].Sha256 != possessionDigest(nonce, record) {
			return c, ErrSubjectDiffers
		}
	}
	return c, nil
}
