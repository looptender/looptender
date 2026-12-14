package relay

import (
	"bytes"
	"crypto/ecdh"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

type noiseVector struct {
	Protocol         string   `json:"protocol_name"`
	InitPrologue     string   `json:"init_prologue"`
	InitPSKs         []string `json:"init_psks"`
	InitStatic       string   `json:"init_static"`
	InitEphemeral    string   `json:"init_ephemeral"`
	InitRemoteStatic string   `json:"init_remote_static"`
	RespPrologue     string   `json:"resp_prologue"`
	RespPSKs         []string `json:"resp_psks"`
	RespStatic       string   `json:"resp_static"`
	RespEphemeral    string   `json:"resp_ephemeral"`
	HandshakeHash    string   `json:"handshake_hash"`
	Messages         []struct {
		Payload    string `json:"payload"`
		Ciphertext string `json:"ciphertext"`
	} `json:"messages"`
}

func loadVectors(t *testing.T) []noiseVector {
	t.Helper()
	b, err := os.ReadFile("testdata/noise-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Vectors []noiseVector `json:"vectors"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Vectors) != 2 {
		t.Fatalf("want the IK and IKpsk2 vectors, got %d", len(f.Vectors))
	}
	return f.Vectors
}

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func priv(t *testing.T, s string) *ecdh.PrivateKey {
	t.Helper()
	k, err := ecdh.X25519().NewPrivateKey(unhex(t, s))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestNoiseMatchesPublishedVectors(t *testing.T) {
	for _, v := range loadVectors(t) {
		t.Run(v.Protocol, func(t *testing.T) {
			var ipsk, rpsk []byte
			if len(v.InitPSKs) > 0 {
				ipsk, rpsk = unhex(t, v.InitPSKs[0]), unhex(t, v.RespPSKs[0])
			}
			rs, err := ecdh.X25519().NewPublicKey(unhex(t, v.InitRemoteStatic))
			if err != nil {
				t.Fatal(err)
			}
			ini, err := NewHandshake(HandshakeConfig{Initiator: true, PSK: ipsk, Prologue: unhex(t, v.InitPrologue), Static: priv(t, v.InitStatic), RemoteStatic: rs, ephemeral: priv(t, v.InitEphemeral)})
			if err != nil {
				t.Fatal(err)
			}
			res, err := NewHandshake(HandshakeConfig{PSK: rpsk, Prologue: unhex(t, v.RespPrologue), Static: priv(t, v.RespStatic), ephemeral: priv(t, v.RespEphemeral)})
			if err != nil {
				t.Fatal(err)
			}
			for i, m := range v.Messages[:2] {
				w, r := ini, res
				if i == 1 {
					w, r = res, ini
				}
				ct, err := w.WriteMessage(unhex(t, m.Payload))
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(ct, unhex(t, m.Ciphertext)) {
					t.Fatalf("message %d: ciphertext differs from the vector", i)
				}
				pt, err := r.ReadMessage(ct)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(pt, unhex(t, m.Payload)) {
					t.Fatalf("message %d: payload differs", i)
				}
			}
			if !bytes.Equal(ini.HandshakeHash(), unhex(t, v.HandshakeHash)) || !bytes.Equal(res.HandshakeHash(), unhex(t, v.HandshakeHash)) {
				t.Fatal("handshake hash differs from the vector")
			}
			is, ir := ini.Ciphers()
			rsend, rrecv := res.Ciphers()
			for i, m := range v.Messages[2:] {
				w, r := is, rrecv
				if i%2 == 1 {
					w, r = rsend, ir
				}
				ct, err := w.Encrypt(nil, unhex(t, m.Payload))
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(ct, unhex(t, m.Ciphertext)) {
					t.Fatalf("transport message %d differs from the vector", i)
				}
				pt, err := r.Decrypt(nil, ct)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(pt, unhex(t, m.Payload)) {
					t.Fatalf("transport message %d: payload differs", i)
				}
			}
		})
	}
}
