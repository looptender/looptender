package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/control"
)

type presenceChecker interface {
	Available() error
	Ask(ctx context.Context, ch presenceRequest) (presenceReply, error)
}

type PresenceVerifier = presenceChecker

const (
	presenceProtocol  = "looptender-presence-v1"
	presenceConfirmed = "confirmed"
	presenceTTL       = 2 * time.Minute
	presenceReasonMax = 512
)

type presenceRequest struct {
	V      int    `json:"v"`
	Digest string `json:"digest"`
	Nonce  string `json:"nonce"`
	Key    string `json:"key"`
	Reason string `json:"reason"`
}

type presenceReply struct {
	V       int    `json:"v"`
	Digest  string `json:"digest"`
	Nonce   string `json:"nonce"`
	Outcome string `json:"outcome"`
	MAC     string `json:"mac"`
}

func presenceMAC(key []byte, digest, nonce, outcome string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(presenceProtocol + "\n" + digest + "\n" + nonce + "\n" + outcome))
	return hex.EncodeToString(m.Sum(nil))
}

type presenceChallenge struct {
	req     presenceRequest
	key     []byte
	expires time.Time
	mu      sync.Mutex
	used    bool
}

var presenceHex64 = regexp.MustCompile(`^[0-9a-f]{64}$`)

func newPresenceChallenge(digest, reason string, now time.Time) (*presenceChallenge, error) {
	if !presenceHex64.MatchString(digest) {
		return nil, errors.New("presence check: not a request digest")
	}
	if strings.TrimSpace(reason) == "" || hasControlRune(reason) {
		return nil, errors.New("presence check: reason must be non-empty without control characters")
	}
	reason = cutRunes(reason, presenceReasonMax)
	var nonce, key [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	if _, err := rand.Read(key[:]); err != nil {
		return nil, err
	}
	return &presenceChallenge{
		req:     presenceRequest{V: 1, Digest: digest, Nonce: hex.EncodeToString(nonce[:]), Key: hex.EncodeToString(key[:]), Reason: reason},
		key:     key[:],
		expires: now.Add(presenceTTL),
	}, nil
}

var (
	errPresenceReplay    = errors.New("presence reply already used")
	errPresenceExpired   = errors.New("presence reply arrived after its challenge expired")
	errPresenceMismatch  = errors.New("presence reply is not for this request and challenge")
	errPresenceDeclined  = errors.New("the person did not confirm")
	errPresenceMalformed = errors.New("presence reply is malformed")
)

func (c *presenceChallenge) verify(r presenceReply, now time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.used {
		return errPresenceReplay
	}
	c.used = true
	switch {
	case !now.Before(c.expires):
		return errPresenceExpired
	case r.V != 1 || !presenceHex64.MatchString(r.MAC):
		return errPresenceMalformed
	case r.Digest != c.req.Digest || r.Nonce != c.req.Nonce:
		return errPresenceMismatch
	case !hmac.Equal([]byte(r.MAC), []byte(presenceMAC(c.key, r.Digest, r.Nonce, r.Outcome))):
		return errPresenceMismatch
	case r.Outcome != presenceConfirmed:
		return presenceDeclined{outcome: r.Outcome}
	}
	return nil
}

func decodePresenceReply(b []byte) (presenceReply, error) {
	var r presenceReply
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&r); err != nil {
		return presenceReply{}, errPresenceMalformed
	}
	return r, nil
}

type presenceDeclined struct{ outcome string }

func (e presenceDeclined) Error() string        { return errPresenceDeclined.Error() }
func (e presenceDeclined) Is(target error) bool { return target == errPresenceDeclined }

type presenceUnavailable struct{ why string }

func (e *presenceUnavailable) Error() string { return e.why }

var errNoPresence error = &presenceUnavailable{"this platform has no presence helper"}

func errNoPresenceGrant(why error) string {
	return fmt.Sprintf("Granting a local claim needs the operating system's Touch ID or password check, and its helper is not installed or not usable here (%v). Nothing was changed. Withdrawing and rejecting still work without it.", why)
}

func confirmPresence(ctx context.Context, p presenceChecker, digest string, q control.LocalEnrollRequest, now func() time.Time) error {
	return confirmPresenceFor(ctx, p, digest, presenceReason(q, digest), now)
}

func confirmPresenceFor(ctx context.Context, p presenceChecker, digest, reason string, now func() time.Time) error {
	if err := p.Available(); err != nil {
		return &presenceUnavailable{err.Error()}
	}
	ch, err := newPresenceChallenge(digest, reason, now())
	if err != nil {
		return err
	}
	ctx, cancel := context.WithDeadline(ctx, ch.expires)
	defer cancel()
	r, err := p.Ask(ctx, ch.req)
	if err != nil {
		return err
	}
	return ch.verify(r, now())
}

type noPresence struct{ why error }

func (n noPresence) Available() error {
	if n.why != nil {
		return n.why
	}
	return errNoPresence
}
func (n noPresence) Ask(context.Context, presenceRequest) (presenceReply, error) {
	return presenceReply{}, n.Available()
}

var localPresence presenceChecker = platformPresence()

func presenceReason(q control.LocalEnrollRequest, digest string) string {
	who := cutRunes(q.Principal, 128)
	if who == "" {
		who = "the current owner"
	}
	return "looptender: " + q.Action + " " + who + " (request " + digest[:16] + ") as local owner of " + tailRunes(q.Coordinator.Runtime, 200)
}

func cutRunes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	for max > 0 && !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max]
}

func tailRunes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	i := len(s) - (max - len("…"))
	for i < len(s) && !utf8.RuneStart(s[i]) {
		i++
	}
	return "…" + s[i:]
}

func parsePresencePins(s string) []string {
	if s == "" {
		return nil
	}
	var pins []string
	for _, p := range strings.Split(s, ",") {
		if !presenceCDHash.MatchString(p) {
			return nil
		}
		pins = append(pins, p)
	}
	return pins
}

var presenceCDHash = regexp.MustCompile(`^[0-9a-f]{40}$`)

func presencePinned(cdhash string, pins []string) bool {
	ok := false
	for _, p := range pins {
		if subtle.ConstantTimeCompare([]byte(p), []byte(cdhash)) == 1 {
			ok = true
		}
	}
	return ok
}

func hasControlRune(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func presenceExitCodeForOutcome(outcome string) (int, bool) {
	switch outcome {
	case presenceConfirmed:
		return 0, true
	case "cancelled":
		return 3, true
	case "unavailable":
		return 4, true
	case "failed":
		return 5, true
	default:
		return 0, false
	}
}
