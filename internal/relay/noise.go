package relay

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
)

const (
	ProtocolIK      = "Noise_IK_25519_AESGCM_SHA256"
	ProtocolIKpsk2  = "Noise_IKpsk2_25519_AESGCM_SHA256"
	keyLen          = 32
	tagLen          = 16
	MaxNoiseMessage = 65535
)

var (
	ErrDecrypt        = errors.New("relay: a frame did not decrypt")
	ErrHandshakeOrder = errors.New("relay: a handshake message out of order")
	ErrNonceExhausted = errors.New("relay: the session ran out of nonces")
	ErrPSKLength      = errors.New("relay: a pre-shared key must be 32 bytes")
)

type cipherState struct {
	k      [keyLen]byte
	hasKey bool
	n      uint64
}

func (c *cipherState) init(k []byte) {
	copy(c.k[:], k)
	c.hasKey = true
	c.n = 0
}

func (c *cipherState) aead() (cipher.AEAD, error) {
	b, err := aes.NewCipher(c.k[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

func nonce(n uint64) []byte {
	out := make([]byte, 12)
	binary.BigEndian.PutUint64(out[4:], n)
	return out
}

func (c *cipherState) encrypt(ad, plaintext []byte) ([]byte, error) {
	if !c.hasKey {
		return append([]byte(nil), plaintext...), nil
	}
	if c.n == ^uint64(0) {
		return nil, ErrNonceExhausted
	}
	g, err := c.aead()
	if err != nil {
		return nil, err
	}
	out := g.Seal(nil, nonce(c.n), plaintext, ad)
	c.n++
	return out, nil
}

func (c *cipherState) decrypt(ad, ciphertext []byte) ([]byte, error) {
	if !c.hasKey {
		return append([]byte(nil), ciphertext...), nil
	}
	if c.n == ^uint64(0) {
		return nil, ErrNonceExhausted
	}
	g, err := c.aead()
	if err != nil {
		return nil, err
	}
	out, err := g.Open(nil, nonce(c.n), ciphertext, ad)
	if err != nil {
		return nil, ErrDecrypt
	}
	c.n++
	return out, nil
}

type symmetricState struct {
	cs cipherState
	ck [keyLen]byte
	h  [keyLen]byte
}

func (s *symmetricState) init(name string) {
	if len(name) <= keyLen {
		copy(s.h[:], name)
	} else {
		s.h = sha256.Sum256([]byte(name))
	}
	s.ck = s.h
}

func hmacSHA256(key []byte, data ...[]byte) []byte {
	m := hmac.New(sha256.New, key)
	for _, d := range data {
		m.Write(d)
	}
	return m.Sum(nil)
}

func hkdf(ck, ikm []byte, outputs int) [][]byte {
	temp := hmacSHA256(ck, ikm)
	o1 := hmacSHA256(temp, []byte{1})
	o2 := hmacSHA256(temp, o1, []byte{2})
	if outputs == 2 {
		return [][]byte{o1, o2}
	}
	o3 := hmacSHA256(temp, o2, []byte{3})
	return [][]byte{o1, o2, o3}
}

func (s *symmetricState) mixKey(ikm []byte) {
	out := hkdf(s.ck[:], ikm, 2)
	copy(s.ck[:], out[0])
	s.cs.init(out[1])
}

func (s *symmetricState) mixHash(data []byte) {
	h := sha256.New()
	h.Write(s.h[:])
	h.Write(data)
	copy(s.h[:], h.Sum(nil))
}

func (s *symmetricState) mixKeyAndHash(ikm []byte) {
	out := hkdf(s.ck[:], ikm, 3)
	copy(s.ck[:], out[0])
	s.mixHash(out[1])
	s.cs.init(out[2])
}

func (s *symmetricState) encryptAndHash(plaintext []byte) ([]byte, error) {
	out, err := s.cs.encrypt(s.h[:], plaintext)
	if err != nil {
		return nil, err
	}
	s.mixHash(out)
	return out, nil
}

func (s *symmetricState) decryptAndHash(ciphertext []byte) ([]byte, error) {
	out, err := s.cs.decrypt(s.h[:], ciphertext)
	if err != nil {
		return nil, err
	}
	s.mixHash(ciphertext)
	return out, nil
}

func (s *symmetricState) split() (*CipherState, *CipherState) {
	out := hkdf(s.ck[:], nil, 2)
	a, b := &CipherState{}, &CipherState{}
	a.c.init(out[0])
	b.c.init(out[1])
	return a, b
}

type CipherState struct{ c cipherState }

func (c *CipherState) Encrypt(ad, plaintext []byte) ([]byte, error) {
	return c.c.encrypt(ad, plaintext)
}

func (c *CipherState) Decrypt(ad, ciphertext []byte) ([]byte, error) {
	return c.c.decrypt(ad, ciphertext)
}

type HandshakeConfig struct {
	Initiator    bool
	PSK          []byte
	Prologue     []byte
	Static       *ecdh.PrivateKey
	RemoteStatic *ecdh.PublicKey
	Random       io.Reader
	ephemeral    *ecdh.PrivateKey
}

type Handshake struct {
	ss        symmetricState
	initiator bool
	psk       []byte
	s         *ecdh.PrivateKey
	e         *ecdh.PrivateKey
	rs        *ecdh.PublicKey
	re        *ecdh.PublicKey
	random    io.Reader
	step      int
	send      *CipherState
	recv      *CipherState
}

func NewHandshake(cfg HandshakeConfig) (*Handshake, error) {
	if cfg.Static == nil {
		return nil, errors.New("relay: a handshake needs a static key")
	}
	if cfg.PSK != nil && len(cfg.PSK) != keyLen {
		return nil, ErrPSKLength
	}
	h := &Handshake{initiator: cfg.Initiator, psk: cfg.PSK, s: cfg.Static, e: cfg.ephemeral, random: cfg.Random}
	if h.random == nil {
		h.random = rand.Reader
	}
	name := ProtocolIK
	if cfg.PSK != nil {
		name = ProtocolIKpsk2
	}
	h.ss.init(name)
	h.ss.mixHash(cfg.Prologue)
	if cfg.Initiator {
		if cfg.RemoteStatic == nil {
			return nil, errors.New("relay: the initiator must know the responder's static key")
		}
		h.rs = cfg.RemoteStatic
		h.ss.mixHash(h.rs.Bytes())
	} else {
		h.ss.mixHash(h.s.PublicKey().Bytes())
	}
	return h, nil
}

func (h *Handshake) Done() bool { return h.step == 2 }

func (h *Handshake) HandshakeHash() []byte { return append([]byte(nil), h.ss.h[:]...) }

func (h *Handshake) RemoteStatic() []byte {
	if h.rs == nil {
		return nil
	}
	return h.rs.Bytes()
}

func (h *Handshake) Ciphers() (send, recv *CipherState) { return h.send, h.recv }

func (h *Handshake) dh(priv *ecdh.PrivateKey, pub *ecdh.PublicKey) ([]byte, error) {
	return priv.ECDH(pub)
}

func (h *Handshake) mixDH(priv *ecdh.PrivateKey, pub *ecdh.PublicKey) error {
	k, err := h.dh(priv, pub)
	if err != nil {
		return err
	}
	h.ss.mixKey(k)
	return nil
}

func (h *Handshake) writeE(out []byte) ([]byte, error) {
	if h.e == nil {
		e, err := ecdh.X25519().GenerateKey(h.random)
		if err != nil {
			return nil, err
		}
		h.e = e
	}
	pub := h.e.PublicKey().Bytes()
	h.ss.mixHash(pub)
	if h.psk != nil {
		h.ss.mixKey(pub)
	}
	return append(out, pub...), nil
}

func (h *Handshake) readE(msg []byte) ([]byte, error) {
	if len(msg) < keyLen {
		return nil, ErrDecrypt
	}
	re, err := ecdh.X25519().NewPublicKey(msg[:keyLen])
	if err != nil {
		return nil, ErrDecrypt
	}
	h.re = re
	h.ss.mixHash(msg[:keyLen])
	if h.psk != nil {
		h.ss.mixKey(msg[:keyLen])
	}
	return msg[keyLen:], nil
}

func (h *Handshake) finish() {
	a, b := h.ss.split()
	if h.initiator {
		h.send, h.recv = a, b
	} else {
		h.send, h.recv = b, a
	}
	h.step = 2
}

func (h *Handshake) WriteMessage(payload []byte) ([]byte, error) {
	switch {
	case h.initiator && h.step == 0:
		out, err := h.writeE(nil)
		if err != nil {
			return nil, err
		}
		if err := h.mixDH(h.e, h.rs); err != nil {
			return nil, err
		}
		enc, err := h.ss.encryptAndHash(h.s.PublicKey().Bytes())
		if err != nil {
			return nil, err
		}
		out = append(out, enc...)
		if err := h.mixDH(h.s, h.rs); err != nil {
			return nil, err
		}
		p, err := h.ss.encryptAndHash(payload)
		if err != nil {
			return nil, err
		}
		h.step = 1
		return append(out, p...), nil
	case !h.initiator && h.step == 1:
		out, err := h.writeE(nil)
		if err != nil {
			return nil, err
		}
		if err := h.mixDH(h.e, h.re); err != nil {
			return nil, err
		}
		if err := h.mixDH(h.e, h.rs); err != nil {
			return nil, err
		}
		if h.psk != nil {
			h.ss.mixKeyAndHash(h.psk)
		}
		p, err := h.ss.encryptAndHash(payload)
		if err != nil {
			return nil, err
		}
		h.finish()
		return append(out, p...), nil
	}
	return nil, ErrHandshakeOrder
}

func (h *Handshake) ReadMessage(msg []byte) ([]byte, error) {
	if len(msg) > MaxNoiseMessage {
		return nil, ErrDecrypt
	}
	switch {
	case !h.initiator && h.step == 0:
		rest, err := h.readE(msg)
		if err != nil {
			return nil, err
		}
		if err := h.mixDH(h.s, h.re); err != nil {
			return nil, ErrDecrypt
		}
		if len(rest) < keyLen+tagLen {
			return nil, ErrDecrypt
		}
		rsBytes, err := h.ss.decryptAndHash(rest[:keyLen+tagLen])
		if err != nil {
			return nil, err
		}
		rs, err := ecdh.X25519().NewPublicKey(rsBytes)
		if err != nil {
			return nil, ErrDecrypt
		}
		h.rs = rs
		if err := h.mixDH(h.s, h.rs); err != nil {
			return nil, ErrDecrypt
		}
		p, err := h.ss.decryptAndHash(rest[keyLen+tagLen:])
		if err != nil {
			return nil, err
		}
		h.step = 1
		return p, nil
	case h.initiator && h.step == 1:
		rest, err := h.readE(msg)
		if err != nil {
			return nil, err
		}
		if err := h.mixDH(h.e, h.re); err != nil {
			return nil, ErrDecrypt
		}
		if err := h.mixDH(h.s, h.re); err != nil {
			return nil, ErrDecrypt
		}
		if h.psk != nil {
			h.ss.mixKeyAndHash(h.psk)
		}
		p, err := h.ss.decryptAndHash(rest)
		if err != nil {
			return nil, err
		}
		h.finish()
		return p, nil
	}
	return nil, ErrHandshakeOrder
}
