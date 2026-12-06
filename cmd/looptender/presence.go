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
	"unicode/utf8"

	"github.com/looptender/looptender/internal/control"
)

// presenceChecker is the operating system's user-presence check (on macOS,
// LocalAuthentication's device-owner check: Touch ID, or the login password
// where Touch ID is unavailable). Granting a local claim asks it: in the
// dock, in addition to the person's click; a terminal never grants.
// Removing authority never asks it.
//
// The checker only carries a challenge to the check and its reply back.
// Whether a reply counts is decided by confirmPresence, which issues the
// challenge and verifies the reply; a checker cannot approve by itself.
type presenceChecker interface {
	// Available says why this machine and build cannot ask, or nil.
	Available() error
	// Ask puts the challenge to the person and returns the check's reply.
	Ask(ctx context.Context, ch presenceRequest) (presenceReply, error)
}

// Protocol looptender-presence-v1, shared with the macOS helper in
// integrations/macos/Sources/LooptenderPresence. The key is one-time and is
// sent only after the helper's code signature was verified.
const (
	presenceProtocol  = "looptender-presence-v1"
	presenceConfirmed = "confirmed"
	presenceTTL       = 2 * time.Minute // room for the system prompt
	presenceReasonMax = 512
)

// presenceRequest is what the helper reads.
type presenceRequest struct {
	V      int    `json:"v"`
	Digest string `json:"digest"`
	Nonce  string `json:"nonce"`
	Key    string `json:"key"`
	Reason string `json:"reason"`
}

// presenceReply is what the helper writes.
type presenceReply struct {
	V       int    `json:"v"`
	Digest  string `json:"digest"`
	Nonce   string `json:"nonce"`
	Outcome string `json:"outcome"`
	MAC     string `json:"mac"`
}

// presenceMAC binds an outcome to one request digest and one challenge.
func presenceMAC(key []byte, digest, nonce, outcome string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(presenceProtocol + "\n" + digest + "\n" + nonce + "\n" + outcome))
	return hex.EncodeToString(m.Sum(nil))
}

// presenceChallenge is one question to the check, for one request digest.
// It verifies one reply, once, before it expires.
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

// verify accepts r only when it answers this challenge (same digest, same
// nonce, a MAC under this challenge's key), says confirmed, arrives before
// the challenge expires and is the first reply verified. The challenge is
// spent by the first call, whatever its result.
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
		return errPresenceDeclined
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

// presenceUnavailable says why no check can be asked here.
type presenceUnavailable struct{ why string }

func (e *presenceUnavailable) Error() string { return e.why }

var errNoPresence error = &presenceUnavailable{"this platform has no presence helper"}

// errNoPresenceGrant refuses every grant in the dock
// while no presence check can be asked. Granting fails closed.
func errNoPresenceGrant(why error) string {
	return fmt.Sprintf("Granting a local claim needs the operating system's Touch ID or password check, and its helper is not installed or not usable here (%v). Nothing was changed. Withdrawing and rejecting still work without it.", why)
}

// confirmPresence asks the check about the request with this digest and
// returns nil only for a fresh, single-use, verified confirmation of that
// digest. Any other result, including an unavailable check, is a refusal.
func confirmPresence(ctx context.Context, p presenceChecker, digest string, q control.LocalEnrollRequest, now func() time.Time) error {
	if err := p.Available(); err != nil {
		return &presenceUnavailable{err.Error()}
	}
	ch, err := newPresenceChallenge(digest, presenceReason(q, digest), now())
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

// noPresence is every platform without a helper, and a darwin build that
// pins none. Every grant is refused (fail closed).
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

// localPresence is the platform's check (presence_helper_darwin.go,
// presence_helper_other.go). It is replaced only by tests, with a fake
// defined in a _test.go file. No flag, environment variable or
// configuration selects it.
var localPresence presenceChecker = platformPresence()

// presenceReason is shown in the system prompt: what is granted, to whom,
// the start of the digest the dock showed, and the loop's runtime. The
// digest comes before the runtime, and a long runtime keeps its end (the
// loop's own directories), so the prompt always names the request.
func presenceReason(q control.LocalEnrollRequest, digest string) string {
	who := cutRunes(q.Principal, 128)
	if who == "" {
		who = "the current owner"
	}
	return "looptender: " + q.Action + " " + who + " (request " + digest[:16] + ") as local owner of " + tailRunes(q.Coordinator.Runtime, 200)
}

// cutRunes keeps at most max bytes of s from its start, on a rune boundary.
func cutRunes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	for max > 0 && !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max]
}

// tailRunes keeps at most max bytes of s from its end, on a rune boundary,
// marking the cut with a leading ellipsis.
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

// parsePresencePins reads the build's pinned helper code hashes. Anything
// malformed pins nothing, so a bad build trusts no helper.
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
