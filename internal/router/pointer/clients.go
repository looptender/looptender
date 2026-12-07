package pointer

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"sync"
)

type Clients struct {
	mu      sync.Mutex
	Digests map[string]string `json:"digests"`
}

func newSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func secretDigest(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func (c *Clients) Issue(client string) (string, error) {
	secret, err := newSecret()
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Digests == nil {
		c.Digests = map[string]string{}
	}
	c.Digests[client] = secretDigest(secret)
	return secret, nil
}

func (c *Clients) Rotate(client string) error {
	_, err := c.Issue(client)
	return err
}

func (c *Clients) Lookup(secret string) (client string, ok bool) {
	if secret == "" {
		return "", false
	}
	want := secretDigest(secret)
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, have := range c.Digests {
		if subtle.ConstantTimeCompare([]byte(have), []byte(want)) == 1 {
			client, ok = id, true
		}
	}
	return client, ok
}
