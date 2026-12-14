package relay

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/protocol/webauthncose"
)

const (
	PairingWindow      = 5 * time.Minute
	PairingLifetime    = 90 * 24 * time.Hour
	RestrictLifetime   = 10 * time.Minute
	PersonOnlyLifetime = 2 * time.Minute
	ClockSkew          = time.Minute
	OutcomeDone        = "done"
	OutcomeDuplicate   = "duplicate"
	OutcomeAwaitCode   = "awaiting-code"
)

var (
	ErrFirstMessagePayload = errors.New("relay: the first handshake message must carry no data")
	ErrNotPaired           = errors.New("relay: this client is not paired, is revoked or has expired")
	ErrNoPairing           = errors.New("relay: no pairing is open")
	ErrPairingUsed         = errors.New("relay: the pairing link was already used")
	ErrPairingCode         = errors.New("relay: the typed code does not match")
	ErrPresence            = errors.New("relay: the presence check did not pass")
	ErrExpired             = errors.New("relay: the message has expired")
	ErrChannelClosed       = errors.New("relay: the channel is closed")
	ErrUnknownKind         = errors.New("relay: unknown message kind")
	ErrNoChallenge         = errors.New("relay: no such challenge")
	ErrChallengeBinding    = errors.New("relay: the challenge belongs to another session, loop or action")
	ErrReviewChanged       = errors.New("relay: the review changed")
	ErrAssertion           = errors.New("relay: the passkey assertion was refused")
	ErrCounter             = errors.New("relay: the passkey's signature counter did not increase")
	ErrNotPersonOnly       = errors.New("relay: that action is not one a passkey confirms")
)

type ChannelKind int

const (
	ChannelSession ChannelKind = iota
	ChannelPairing
)

type Client struct {
	Name         string
	Static       []byte
	CredentialID []byte
	PublicKey    []byte
	UserHandle   []byte
	TokenHash    string
	SignCount    uint32
	Paired       time.Time
	Expires      time.Time
	Revoked      bool
}

func (c Client) active(now time.Time) bool { return !c.Revoked && now.Before(c.Expires) }

type Action struct {
	Kind   string
	Loop   string
	Action string
	Client string
	At     time.Time
}

type DeviceConfig struct {
	Static    *ecdh.PrivateKey
	DeviceID  string
	RelayAddr string
	Origin    string
	RPID      string
	Name      string
	Review    func(loop, action string) (digest string, ok bool)
	Now       func() time.Time
	Random    io.Reader
}

type channel struct {
	kind   ChannelKind
	hs     *Handshake
	send   *CipherState
	recv   *CipherState
	client []byte
	hh     []byte
	authed bool
	closed bool
}

type pendingPairing struct {
	name       string
	psk        []byte
	tokenHash  string
	expires    time.Time
	used       bool
	challenge  []byte
	userHandle []byte
	awaiting   *Client
	code       string
}

type challenge struct {
	value   []byte
	loop    string
	action  string
	digest  string
	client  []byte
	hh      []byte
	expires time.Time
}

type Device struct {
	mu         sync.Mutex
	cfg        DeviceConfig
	clients    []Client
	pending    *pendingPairing
	channels   map[uint32]*channel
	challenges map[string]*challenge
	seen       map[string]time.Time
	actions    []Action
}

var PersonOnlyActions = map[string]bool{"resume": true, "approve-handoff": true}

func NewDevice(cfg DeviceConfig) (*Device, error) {
	if cfg.Static == nil || cfg.DeviceID == "" || cfg.RelayAddr == "" || cfg.Origin == "" || cfg.RPID == "" {
		return nil, errors.New("relay: a device needs a static key, its ID, the relay address and the client origin")
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Random == nil {
		cfg.Random = rand.Reader
	}
	if cfg.Review == nil {
		cfg.Review = func(string, string) (string, bool) { return "", false }
	}
	return &Device{cfg: cfg, channels: map[uint32]*channel{}, challenges: map[string]*challenge{}, seen: map[string]time.Time{}}, nil
}

func (d *Device) random(n int) ([]byte, error) {
	b := make([]byte, n)
	_, err := io.ReadFull(d.cfg.Random, b)
	return b, err
}

func (d *Device) Actions() []Action {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]Action(nil), d.actions...)
}

func (d *Device) Clients() []Client {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]Client(nil), d.clients...)
}

type PairingStart struct {
	Fragment  Fragment
	TokenHash string
	Expires   time.Time
}

func (d *Device) StartPairing(name string) (PairingStart, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	psk, err := d.random(pskLen)
	if err != nil {
		return PairingStart{}, err
	}
	token, err := d.random(tokenLen)
	if err != nil {
		return PairingStart{}, err
	}
	p := &pendingPairing{name: name, psk: psk, tokenHash: TokenHash(token), expires: d.cfg.Now().Add(PairingWindow)}
	d.pending = p
	f := Fragment{RelayAddr: d.cfg.RelayAddr, DeviceID: d.cfg.DeviceID, DeviceStatic: d.cfg.Static.PublicKey().Bytes(), PSK: psk, PairingToken: token}
	return PairingStart{Fragment: f, TokenHash: p.tokenHash, Expires: p.expires}, nil
}

func (d *Device) Open(id uint32, kind ChannelKind) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	cfg := HandshakeConfig{Static: d.cfg.Static, Prologue: Prologue(d.cfg.RelayAddr, d.cfg.DeviceID), Random: d.cfg.Random}
	if kind == ChannelPairing {
		p := d.pending
		if p == nil || !d.cfg.Now().Before(p.expires) {
			return ErrNoPairing
		}
		if p.used {
			return ErrPairingUsed
		}
		cfg.PSK = p.psk
	}
	hs, err := NewHandshake(cfg)
	if err != nil {
		return err
	}
	d.channels[id] = &channel{kind: kind, hs: hs}
	return nil
}

func (d *Device) Close(id uint32) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closeLocked(id)
}

func (d *Device) closeLocked(id uint32) {
	if c, ok := d.channels[id]; ok {
		c.closed = true
		delete(d.channels, id)
	}
}

func (d *Device) Receive(id uint32, frame []byte) ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	c, ok := d.channels[id]
	if !ok || c.closed {
		return nil, ErrChannelClosed
	}
	out, err := d.receive(c, frame)
	if err != nil {
		d.closeLocked(id)
		return nil, err
	}
	return out, nil
}

func (d *Device) clientIndex(static []byte) int {
	for i, c := range d.clients {
		if bytes.Equal(c.Static, static) {
			return i
		}
	}
	return -1
}

func (d *Device) receive(c *channel, frame []byte) ([]byte, error) {
	now := d.cfg.Now()
	if !c.hs.Done() {
		payload, err := c.hs.ReadMessage(frame)
		if err != nil {
			return nil, err
		}
		if len(payload) != 0 {
			return nil, ErrFirstMessagePayload
		}
		static := c.hs.RemoteStatic()
		if c.kind == ChannelPairing {
			p := d.pending
			if p == nil || p.used || !now.Before(p.expires) {
				return nil, ErrNoPairing
			}
		} else {
			i := d.clientIndex(static)
			if i < 0 || !d.clients[i].active(now) {
				return nil, ErrNotPaired
			}
		}
		reply, err := c.hs.WriteMessage(nil)
		if err != nil {
			return nil, err
		}
		c.send, c.recv = c.hs.Ciphers()
		c.client = static
		c.hh = c.hs.HandshakeHash()
		return reply, nil
	}
	if !isBucket(len(frame)) {
		return nil, ErrBadFrame
	}
	plain, err := c.recv.Decrypt(nil, frame)
	if err != nil {
		return nil, err
	}
	m, err := Unpad(plain)
	if err != nil {
		return nil, err
	}
	if c.kind == ChannelSession {
		i := d.clientIndex(c.client)
		if i < 0 || !d.clients[i].active(now) {
			return nil, ErrNotPaired
		}
	} else if !c.authed {
		p := d.pending
		if p == nil || p.used || !now.Before(p.expires) {
			return nil, ErrPairingUsed
		}
		p.used = true
	}
	c.authed = true
	reply, err := d.handle(c, m, now)
	if err != nil {
		return nil, err
	}
	p, err := Pad(reply)
	if err != nil {
		return nil, err
	}
	return c.send.Encrypt(nil, p)
}

func ack(m Message, outcome string) Message {
	return Message{ID: m.ID, Kind: KindAck, Outcome: outcome, IssuedAt: m.IssuedAt, ExpiresAt: m.ExpiresAt}
}

func checkLifetime(m Message, now time.Time, max time.Duration) error {
	if m.ExpiresAt.Before(m.IssuedAt) || m.ExpiresAt.Sub(m.IssuedAt) > max {
		return ErrExpired
	}
	if m.IssuedAt.After(now.Add(ClockSkew)) || !now.Before(m.ExpiresAt) {
		return ErrExpired
	}
	return nil
}

func (d *Device) dedupe(client []byte, m Message, now time.Time) bool {
	for key, exp := range d.seen {
		if !now.Before(exp) {
			delete(d.seen, key)
		}
	}
	key := b64.EncodeToString(client) + "\x00" + m.ID
	if _, ok := d.seen[key]; ok {
		return true
	}
	d.seen[key] = m.ExpiresAt
	return false
}

func (d *Device) handle(c *channel, m Message, now time.Time) (Message, error) {
	if c.kind == ChannelPairing {
		return d.handlePairing(c, m, now)
	}
	switch m.Kind {
	case KindHello:
		return ack(m, OutcomeDone), nil
	case KindPause, KindStop:
		if err := checkLifetime(m, now, RestrictLifetime); err != nil {
			return Message{}, err
		}
		if m.Loop == "" {
			return Message{}, ErrBadFrame
		}
		if d.dedupe(c.client, m, now) {
			return ack(m, OutcomeDuplicate), nil
		}
		cl := d.clients[d.clientIndex(c.client)]
		d.actions = append(d.actions, Action{Kind: m.Kind, Loop: m.Loop, Client: cl.Name, At: now})
		return ack(m, OutcomeDone), nil
	case KindPrepare:
		return d.prepare(c, m, now)
	case KindConfirm:
		return d.confirm(c, m, now)
	}
	return Message{}, ErrUnknownKind
}

func (d *Device) prepare(c *channel, m Message, now time.Time) (Message, error) {
	if err := checkLifetime(m, now, PersonOnlyLifetime); err != nil {
		return Message{}, err
	}
	if !PersonOnlyActions[m.Action] {
		return Message{}, ErrNotPersonOnly
	}
	digest, ok := d.cfg.Review(m.Loop, m.Action)
	if !ok || digest != m.Digest {
		return Message{}, ErrReviewChanged
	}
	nonce, err := d.random(32)
	if err != nil {
		return Message{}, err
	}
	value := ChallengeFor(digest, m.Loop, m.Action, c.client, c.hh, nonce)
	key := b64.EncodeToString(value)
	d.challenges[key] = &challenge{value: value, loop: m.Loop, action: m.Action, digest: digest, client: c.client, hh: c.hh, expires: now.Add(PersonOnlyLifetime)}
	cl := d.clients[d.clientIndex(c.client)]
	opts := protocol.PublicKeyCredentialRequestOptions{
		Challenge:          value,
		Timeout:            int(PersonOnlyLifetime / time.Millisecond),
		RelyingPartyID:     d.cfg.RPID,
		AllowedCredentials: []protocol.CredentialDescriptor{{Type: protocol.PublicKeyCredentialType, CredentialID: cl.CredentialID}},
		UserVerification:   protocol.VerificationRequired,
	}
	body, err := json.Marshal(opts)
	if err != nil {
		return Message{}, err
	}
	return Message{ID: m.ID, Kind: KindOptions, Challenge: key, Body: body, IssuedAt: now, ExpiresAt: now.Add(PersonOnlyLifetime)}, nil
}

func (d *Device) confirm(c *channel, m Message, now time.Time) (Message, error) {
	ch, ok := d.challenges[m.Challenge]
	if !ok {
		return Message{}, ErrNoChallenge
	}
	delete(d.challenges, m.Challenge)
	if !now.Before(ch.expires) {
		return Message{}, ErrExpired
	}
	if err := checkLifetime(m, now, PersonOnlyLifetime); err != nil {
		return Message{}, err
	}
	if !bytes.Equal(ch.client, c.client) || !bytes.Equal(ch.hh, c.hh) || ch.loop != m.Loop || ch.action != m.Action {
		return Message{}, ErrChallengeBinding
	}
	digest, ok := d.cfg.Review(ch.loop, ch.action)
	if !ok || digest != ch.digest {
		return Message{}, ErrReviewChanged
	}
	i := d.clientIndex(c.client)
	cl := d.clients[i]
	parsed, err := protocol.ParseCredentialRequestResponseBytes(m.Body)
	if err != nil {
		return Message{}, ErrAssertion
	}
	if !bytes.Equal(parsed.RawID, cl.CredentialID) {
		return Message{}, ErrAssertion
	}
	if uh := parsed.Response.UserHandle; len(uh) > 0 && !bytes.Equal(uh, cl.UserHandle) {
		return Message{}, ErrAssertion
	}
	err = parsed.Verify(b64.EncodeToString(ch.value), d.cfg.RPID, "", []string{d.cfg.Origin}, nil, nil, protocol.TopOriginExplicitVerificationMode, false, true, true, cl.PublicKey, protocol.SignaturePolicy{})
	if err != nil {
		return Message{}, fmt.Errorf("%w: %v", ErrAssertion, err)
	}
	got := parsed.Response.AuthenticatorData.Counter
	if (cl.SignCount != 0 || got != 0) && got <= cl.SignCount {
		return Message{}, ErrCounter
	}
	if d.dedupe(c.client, m, now) {
		return ack(m, OutcomeDuplicate), nil
	}
	d.clients[i].SignCount = got
	d.actions = append(d.actions, Action{Kind: KindConfirm, Loop: ch.loop, Action: ch.action, Client: cl.Name, At: now})
	return ack(m, OutcomeDone), nil
}

func (d *Device) handlePairing(c *channel, m Message, now time.Time) (Message, error) {
	p := d.pending
	if p == nil || !now.Before(p.expires) {
		return Message{}, ErrNoPairing
	}
	switch m.Kind {
	case KindPairBegin:
		if p.challenge != nil {
			return Message{}, ErrPairingUsed
		}
		challengeValue, err := d.random(32)
		if err != nil {
			return Message{}, err
		}
		handle, err := d.random(32)
		if err != nil {
			return Message{}, err
		}
		p.challenge, p.userHandle = challengeValue, handle
		var exclude []protocol.CredentialDescriptor
		for _, cl := range d.clients {
			if cl.active(now) {
				exclude = append(exclude, protocol.CredentialDescriptor{Type: protocol.PublicKeyCredentialType, CredentialID: cl.CredentialID})
			}
		}
		opts := protocol.PublicKeyCredentialCreationOptions{
			RelyingParty:          protocol.RelyingPartyEntity{ID: d.cfg.RPID, CredentialEntity: protocol.CredentialEntity{Name: "Looptender relay"}},
			User:                  protocol.UserEntity{ID: protocol.URLEncodedBase64(handle), DisplayName: "Looptender on " + d.cfg.Name, CredentialEntity: protocol.CredentialEntity{Name: "looptender-" + d.cfg.DeviceID}},
			Challenge:             challengeValue,
			Parameters:            []protocol.CredentialParameter{{Type: protocol.PublicKeyCredentialType, Algorithm: webauthncose.AlgES256}},
			Timeout:               int(PairingWindow / time.Millisecond),
			CredentialExcludeList: exclude,
			AuthenticatorSelection: protocol.AuthenticatorSelection{
				ResidentKey:      protocol.ResidentKeyRequirementRequired,
				UserVerification: protocol.VerificationRequired,
			},
			Attestation: protocol.PreferNoAttestation,
		}
		body, err := json.Marshal(opts)
		if err != nil {
			return Message{}, err
		}
		return Message{ID: m.ID, Kind: KindOptions, Body: body, IssuedAt: now, ExpiresAt: p.expires}, nil
	case KindPairFinish:
		if p.challenge == nil || p.awaiting != nil {
			return Message{}, ErrPairingUsed
		}
		token, err := b64.DecodeString(m.Token)
		if err != nil || len(token) != tokenLen {
			return Message{}, ErrBadFrame
		}
		pcc, err := protocol.ParseCredentialCreationResponseBytes(m.Body)
		if err != nil {
			return Message{}, ErrAssertion
		}
		params := []protocol.CredentialParameter{{Type: protocol.PublicKeyCredentialType, Algorithm: webauthncose.AlgES256}}
		if _, err := pcc.Verify(b64.EncodeToString(p.challenge), d.cfg.RPID, []string{d.cfg.Origin}, nil, nil, protocol.TopOriginExplicitVerificationMode, false, true, true, nil, params, protocol.AttestationPolicy{}, protocol.SignaturePolicy{}); err != nil {
			return Message{}, fmt.Errorf("%w: %v", ErrAssertion, err)
		}
		att := pcc.Response.AttestationObject.AuthData
		for _, cl := range d.clients {
			if cl.active(now) && bytes.Equal(cl.CredentialID, att.AttData.CredentialID) {
				return Message{}, ErrAssertion
			}
		}
		p.awaiting = &Client{
			Name:         p.name,
			Static:       c.client,
			CredentialID: att.AttData.CredentialID,
			PublicKey:    att.AttData.CredentialPublicKey,
			UserHandle:   p.userHandle,
			TokenHash:    TokenHash(token),
			SignCount:    att.Counter,
		}
		p.code = ComparisonCode(c.hh)
		return ack(m, OutcomeAwaitCode), nil
	}
	return Message{}, ErrUnknownKind
}

func (d *Device) ConfirmPairing(typed string, presence func() error) (Client, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p := d.pending
	now := d.cfg.Now()
	if p == nil || p.awaiting == nil || !now.Before(p.expires) {
		return Client{}, ErrNoPairing
	}
	if subtle.ConstantTimeCompare([]byte(strings.ToUpper(strings.TrimSpace(typed))), []byte(p.code)) != 1 {
		d.pending = nil
		return Client{}, ErrPairingCode
	}
	if presence == nil || presence() != nil {
		return Client{}, ErrPresence
	}
	cl := *p.awaiting
	cl.Paired = now
	cl.Expires = now.Add(PairingLifetime)
	d.clients = append(d.clients, cl)
	d.pending = nil
	return cl, nil
}

func (d *Device) Revoke(static []byte) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	found := false
	for i := range d.clients {
		if bytes.Equal(d.clients[i].Static, static) && !d.clients[i].Revoked {
			d.clients[i].Revoked = true
			found = true
			for id, c := range d.channels {
				if bytes.Equal(c.client, d.clients[i].Static) {
					d.closeLocked(id)
				}
			}
		}
	}
	return found
}

func (d *Device) Reconfirm(static []byte, presence func() error) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if presence == nil || presence() != nil {
		return ErrPresence
	}
	now := d.cfg.Now()
	for i := range d.clients {
		if bytes.Equal(d.clients[i].Static, static) && !d.clients[i].Revoked {
			d.clients[i].Expires = now.Add(PairingLifetime)
			return nil
		}
	}
	return ErrNotPaired
}
