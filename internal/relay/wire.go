package relay

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"
)

const (
	ProtocolVersion = 1
	prologueLabel   = "looptender-relay/1"
	fragmentVersion = "1"
	pskLen          = 32
	tokenLen        = 16
)

var (
	buckets          = []int{1024, 4096, 16384}
	ErrFrameTooLarge = errors.New("relay: a message does not fit the largest frame")
	ErrBadFrame      = errors.New("relay: a frame is malformed")
	ErrBadFragment   = errors.New("relay: the pairing link is malformed")
)

func Prologue(relayAddr, deviceID string) []byte {
	return []byte(prologueLabel + "\x00" + relayAddr + "\x00" + deviceID)
}

const (
	KindHello      = "hello"
	KindPause      = "pause"
	KindStop       = "stop"
	KindPrepare    = "prepare"
	KindConfirm    = "confirm"
	KindPairBegin  = "pair-begin"
	KindPairFinish = "pair-finish"
	KindAck        = "ack"
	KindOptions    = "options"
)

type Message struct {
	ID        string          `json:"id"`
	Kind      string          `json:"kind"`
	Loop      string          `json:"loop,omitempty"`
	Action    string          `json:"action,omitempty"`
	IssuedAt  time.Time       `json:"issuedAt"`
	ExpiresAt time.Time       `json:"expiresAt"`
	Digest    string          `json:"digest,omitempty"`
	Challenge string          `json:"challenge,omitempty"`
	Token     string          `json:"token,omitempty"`
	Body      json.RawMessage `json:"body,omitempty"`
	Outcome   string          `json:"outcome,omitempty"`
	Reason    string          `json:"reason,omitempty"`
}

func Pad(m Message) ([]byte, error) {
	b, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	need := len(b) + 2 + tagLen
	for _, size := range buckets {
		if need <= size {
			out := make([]byte, size-tagLen)
			binary.BigEndian.PutUint16(out, uint16(len(b)))
			copy(out[2:], b)
			return out, nil
		}
	}
	return nil, ErrFrameTooLarge
}

func isBucket(n int) bool {
	for _, size := range buckets {
		if n == size {
			return true
		}
	}
	return false
}

func Unpad(p []byte) (Message, error) {
	var m Message
	ok := false
	for _, size := range buckets {
		if len(p) == size-tagLen {
			ok = true
		}
	}
	if !ok || len(p) < 2 {
		return m, ErrBadFrame
	}
	n := int(binary.BigEndian.Uint16(p))
	if n > len(p)-2 {
		return m, ErrBadFrame
	}
	for _, c := range p[2+n:] {
		if c != 0 {
			return m, ErrBadFrame
		}
	}
	dec := json.NewDecoder(strings.NewReader(string(p[2 : 2+n])))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return m, ErrBadFrame
	}
	if m.ID == "" || m.Kind == "" {
		return m, ErrBadFrame
	}
	return m, nil
}

type Fragment struct {
	RelayAddr    string
	DeviceID     string
	DeviceStatic []byte
	PSK          []byte
	PairingToken []byte
}

var b64 = base64.RawURLEncoding

func (f Fragment) Encode() string {
	v := url.Values{}
	v.Set("v", fragmentVersion)
	v.Set("r", f.RelayAddr)
	v.Set("d", f.DeviceID)
	v.Set("k", b64.EncodeToString(f.DeviceStatic))
	v.Set("p", b64.EncodeToString(f.PSK))
	v.Set("t", b64.EncodeToString(f.PairingToken))
	return v.Encode()
}

func ParseFragment(s string) (Fragment, error) {
	var f Fragment
	v, err := url.ParseQuery(strings.TrimPrefix(s, "#"))
	if err != nil {
		return f, ErrBadFragment
	}
	for k, vals := range v {
		if len(vals) != 1 || !strings.Contains("vrdkpt", k) || len(k) != 1 {
			return f, ErrBadFragment
		}
	}
	if v.Get("v") != fragmentVersion || v.Get("r") == "" || v.Get("d") == "" {
		return f, ErrBadFragment
	}
	f.RelayAddr, f.DeviceID = v.Get("r"), v.Get("d")
	dec := func(key string, n int) ([]byte, error) {
		b, err := b64.DecodeString(v.Get(key))
		if err != nil || len(b) != n {
			return nil, ErrBadFragment
		}
		return b, nil
	}
	if f.DeviceStatic, err = dec("k", keyLen); err != nil {
		return f, err
	}
	if f.PSK, err = dec("p", pskLen); err != nil {
		return f, err
	}
	if f.PairingToken, err = dec("t", tokenLen); err != nil {
		return f, err
	}
	return f, nil
}

const codeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func ComparisonCode(handshakeHash []byte) string {
	h := sha256.Sum256(append([]byte("looptender-relay pairing code\x00"), handshakeHash...))
	v := binary.BigEndian.Uint32(h[:4])
	out := make([]byte, 6)
	for i := range out {
		out[i] = codeAlphabet[v&31]
		v >>= 5
	}
	return string(out)
}

func TokenHash(token []byte) string {
	h := sha256.Sum256(append([]byte("looptender-relay connect token\x00"), token...))
	return b64.EncodeToString(h[:])
}

func lengthPrefixed(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		l := make([]byte, 4)
		binary.BigEndian.PutUint32(l, uint32(len(p)))
		out = append(out, l...)
		out = append(out, p...)
	}
	return out
}

func ChallengeFor(digest, loop, action string, clientStatic, handshakeHash, nonce []byte) []byte {
	h := sha256.Sum256(lengthPrefixed([]byte("looptender-relay challenge v1"), []byte(digest), []byte(loop), []byte(action), clientStatic, handshakeHash, nonce))
	return h[:]
}
