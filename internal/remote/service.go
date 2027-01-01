package remote

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

const (
	PairingTTL      = 5 * time.Minute
	ChallengeTTL    = 2 * time.Minute
	SessionIdle     = 30 * time.Minute
	SessionAbsolute = 12 * time.Hour
	LockoutSpan     = time.Hour
	LockoutFailures = 20
	LockoutFor      = 15 * time.Minute
	StreamsPerSess  = 4
	deviceNameMax   = 64
)

var (
	signInWindow  = window{limit: 10, span: time.Minute}
	confirmWindow = window{limit: 30, span: time.Minute}
)

var (
	ErrOff           = errors.New("remote access is off")
	ErrNotAllowed    = errors.New("this tailnet login is not allowed")
	ErrRateLimited   = errors.New("too many attempts; wait a minute")
	ErrLockedOut     = errors.New("remote sign-in is paused after repeated failures")
	ErrNoPairing     = errors.New("no pairing is open for this code, or it expired")
	ErrPairingState  = errors.New("this pairing is not at that step")
	ErrNoChallenge   = errors.New("unknown or expired challenge")
	ErrBinding       = errors.New("the passkey check is for a different request")
	ErrNoSession     = errors.New("not signed in")
	ErrWrongDevice   = errors.New("the passkey check came from a different device than the session")
	ErrCounter       = errors.New("the passkey's signature counter went backwards")
	ErrNotVerified   = errors.New("the passkey check was not user-verified")
	ErrNeedsPresence = errors.New("pairing needs the local presence check")
	ErrDeviceName    = errors.New("a device name is 1 to 64 characters")
)

type Peer struct {
	Login  string
	Node   string
	Addr   string
	Tagged bool
}

type Options struct {
	Dir      string
	Settings Settings
	Now      func() time.Time
	Random   io.Reader
	CanPair  bool
}

type Service struct {
	dir      string
	settings Settings
	wa       *webauthn.WebAuthn
	audit    *Audit
	repeats  *auditRepeats
	now      func() time.Time
	random   io.Reader
	limits   *limiter

	mu          sync.Mutex
	devices     Devices
	pairing     *pairing
	challenges  map[string]*challenge
	sessions    map[string]*Session
	lockedUntil time.Time

	auditFailed   atomic.Int64
	auditFailedAt atomic.Int64
}

type pairing struct {
	codeHash   [32]byte
	name       string
	expires    time.Time
	reg        *webauthn.SessionData
	device     *Device
	comparison string
}

type challengePurpose int

const (
	purposeSignIn challengePurpose = iota
	purposeConfirm
)

type challenge struct {
	purpose challengePurpose
	data    webauthn.SessionData
	expires time.Time
	session string
	binding string
}

type Session struct {
	ID       string
	DeviceID string
	Login    string
	Created  time.Time
	LastSeen time.Time
	Streams  int
	Token    string
}

func New(o Options) (*Service, error) {
	if o.Settings.Host == "" {
		return nil, errors.New("remote: no public host name")
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}
	random := o.Random
	if random == nil {
		random = rand.Reader
	}
	wa, err := webauthn.New(&webauthn.Config{
		RPID:                  o.Settings.Host,
		RPDisplayName:         "Looptender Studio",
		RPOrigins:             []string{"https://" + o.Settings.Host},
		AttestationPreference: protocol.PreferNoAttestation,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey:      protocol.ResidentKeyRequirementPreferred,
			UserVerification: protocol.VerificationRequired,
		},
		Timeouts: webauthn.TimeoutsConfig{
			Login:        webauthn.TimeoutConfig{Enforce: true, Timeout: ChallengeTTL},
			Registration: webauthn.TimeoutConfig{Enforce: true, Timeout: PairingTTL},
		},
	})
	if err != nil {
		return nil, err
	}
	devices, err := LoadDevices(o.Dir)
	if err != nil {
		return nil, err
	}
	if err := CheckPairable(devices, o.CanPair); err != nil {
		return nil, err
	}
	s := &Service{
		dir: o.Dir, settings: o.Settings, wa: wa, audit: NewAudit(o.Dir), now: now, random: random,
		limits: newLimiter(), devices: devices, challenges: map[string]*challenge{}, sessions: map[string]*Session{},
	}
	s.repeats = newAuditRepeats(now, s.writeAudit)
	return s, nil
}

func (s *Service) Audit() *Audit { return s.audit }

func (s *Service) Origin() string { return "https://" + s.settings.Host }

func (s *Service) Host() string { return s.settings.Host }

func (s *Service) record(e AuditEntry) { s.repeats.record(e) }

func (s *Service) writeAudit(e AuditEntry) bool {
	if s.audit.Append(e) != nil {
		s.auditFailed.Add(1)
		s.auditFailedAt.Store(e.Time.UnixNano())
		return false
	}
	return true
}

func (s *Service) CloseAudit() { s.repeats.close() }

func (s *Service) AuditFailures() (int, time.Time) {
	n := int(s.auditFailed.Load())
	if n == 0 {
		return 0, time.Time{}
	}
	return n, time.Unix(0, s.auditFailedAt.Load()).UTC()
}

func (s *Service) token(n int) (string, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(s.random, b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (s *Service) AllowPeer(p Peer) error {
	if !s.settings.Enabled {
		return ErrOff
	}
	if p.Tagged || p.Login == "" {
		return ErrNotAllowed
	}
	if len(s.settings.AllowedLogins) > 0 && !slices.Contains(s.settings.AllowedLogins, p.Login) {
		return ErrNotAllowed
	}
	return nil
}

type user struct{ s *Service }

func (u user) WebAuthnID() []byte          { return u.s.devices.UserHandle }
func (u user) WebAuthnName() string        { return "person" }
func (u user) WebAuthnDisplayName() string { return "Looptender person" }
func (u user) WebAuthnCredentials() []webauthn.Credential {
	var out []webauthn.Credential
	for _, d := range u.s.devices.Devices {
		if !d.Active() {
			continue
		}
		out = append(out, webauthn.Credential{
			ID:              d.CredentialID,
			PublicKey:       d.PublicKey,
			AttestationType: "none",
			Flags:           webauthn.CredentialFlags{UserPresent: true, UserVerified: true, BackupEligible: d.BackupEligible, BackupState: d.Synced},
			Authenticator:   webauthn.Authenticator{AAGUID: d.AAGUID, SignCount: d.SignCount},
		})
	}
	return out
}

func validDeviceName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > deviceNameMax || strings.ContainsAny(name, "\n\r\t") {
		return "", ErrDeviceName
	}
	return name, nil
}

func (s *Service) StartPairing(name string) (string, error) {
	name, err := validDeviceName(name)
	if err != nil {
		return "", err
	}
	code, err := s.token(16)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pairing = &pairing{codeHash: sha256.Sum256([]byte(code)), name: name, expires: s.now().Add(PairingTTL)}
	s.record(AuditEntry{Action: "pair-start", Device: name, Outcome: "done"})
	return code, nil
}

func (s *Service) openPairing(code string) (*pairing, error) {
	if s.pairing == nil {
		return nil, ErrNoPairing
	}
	h := sha256.Sum256([]byte(code))
	if subtle.ConstantTimeCompare(h[:], s.pairing.codeHash[:]) != 1 {
		return nil, ErrNoPairing
	}
	if !s.now().Before(s.pairing.expires) {
		s.pairing = nil
		return nil, ErrNoPairing
	}
	return s.pairing, nil
}

func (s *Service) PairBegin(p Peer, code string) (*protocol.CredentialCreation, error) {
	if err := s.gate(p); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	pr, err := s.openPairing(code)
	if err != nil {
		s.fail(p, "pair-begin", err)
		return nil, err
	}
	if pr.reg != nil {
		s.pairing = nil
		s.fail(p, "pair-begin", ErrPairingState)
		return nil, ErrPairingState
	}
	var exclude []protocol.CredentialDescriptor
	for _, c := range (user{s}).WebAuthnCredentials() {
		exclude = append(exclude, c.Descriptor())
	}
	creation, data, err := s.wa.BeginRegistration(user{s}, webauthn.WithExclusions(exclude), webauthn.WithConveyancePreference(protocol.PreferNoAttestation))
	if err != nil {
		return nil, err
	}
	pr.reg = data
	return creation, nil
}

func (s *Service) PairFinish(p Peer, code, browser string, body io.Reader) (string, error) {
	if err := s.gateFinish(p); err != nil {
		return "", err
	}
	parsed, perr := protocol.ParseCredentialCreationResponseBody(body)
	s.mu.Lock()
	defer s.mu.Unlock()
	pr, err := s.openPairing(code)
	if err != nil {
		s.fail(p, "pair-finish", err)
		return "", err
	}
	if pr.reg == nil || pr.device != nil {
		s.pairing = nil
		s.fail(p, "pair-finish", ErrPairingState)
		return "", ErrPairingState
	}
	if perr != nil {
		s.pairing = nil
		s.fail(p, "pair-finish", perr)
		return "", perr
	}
	cred, err := s.wa.CreateCredential(user{s}, *pr.reg, parsed)
	if err != nil {
		s.pairing = nil
		s.fail(p, "pair-finish", err)
		return "", err
	}
	if !cred.Flags.UserVerified {
		s.pairing = nil
		s.fail(p, "pair-finish", ErrNotVerified)
		return "", ErrNotVerified
	}
	id, err := s.token(9)
	if err != nil {
		return "", err
	}
	pr.device = &Device{
		ID: id, Name: pr.name, CredentialID: cred.ID, PublicKey: cred.PublicKey, AAGUID: cred.Authenticator.AAGUID,
		SignCount: cred.Authenticator.SignCount, BackupEligible: cred.Flags.BackupEligible, Synced: cred.Flags.BackupState,
		Browser: cutBrowser(browser),
	}
	pr.comparison = comparisonCode(cred.ID)
	s.record(AuditEntry{Action: "pair-finish", Device: pr.name, Key: CredentialKey(cred.ID), Login: p.Login, Outcome: "waiting"})
	return pr.comparison, nil
}

type PendingPairing struct {
	Name       string
	Browser    string
	Synced     bool
	Comparison string
	Expires    time.Time
}

func (s *Service) Pending() (PendingPairing, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pairing == nil || !s.now().Before(s.pairing.expires) {
		return PendingPairing{}, false
	}
	out := PendingPairing{Name: s.pairing.name, Expires: s.pairing.expires}
	if d := s.pairing.device; d != nil {
		out.Browser, out.Synced, out.Comparison = d.Browser, d.Synced, s.pairing.comparison
	}
	return out, true
}

func (s *Service) ApprovePairing(comparison string, presence func() error) (Device, error) {
	s.mu.Lock()
	pr := s.pairing
	if pr == nil || pr.device == nil || !s.now().Before(pr.expires) {
		s.mu.Unlock()
		return Device{}, ErrNoPairing
	}
	if subtle.ConstantTimeCompare([]byte(strings.ToUpper(comparison)), []byte(pr.comparison)) != 1 {
		s.pairing = nil
		s.mu.Unlock()
		s.record(AuditEntry{Action: "pair-approve", Device: pr.name, Outcome: "refused", Reason: "comparison code did not match"})
		return Device{}, ErrBinding
	}
	s.mu.Unlock()
	if presence == nil {
		return Device{}, ErrNeedsPresence
	}
	if err := presence(); err != nil {
		s.record(AuditEntry{Action: "pair-approve", Device: pr.name, Outcome: "refused", Reason: err.Error()})
		return Device{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pairing != pr {
		return Device{}, ErrNoPairing
	}
	s.pairing = nil
	d := *pr.device
	d.PairedAt = s.now().UTC()
	next := s.devices
	next.Devices = append(slices.Clone(s.devices.Devices), d)
	if err := SaveDevices(s.dir, next); err != nil {
		return Device{}, err
	}
	s.devices = next
	s.record(AuditEntry{Action: "pair-approve", Device: d.Name, Key: CredentialKey(d.CredentialID), Outcome: "done"})
	return d, nil
}

func (s *Service) CancelPairing() {
	s.mu.Lock()
	s.pairing = nil
	s.mu.Unlock()
}

func (s *Service) List() []Device {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.devices.Devices)
}

func (s *Service) Revoke(id string, by Peer) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.devices.Devices, func(d Device) bool { return d.ID == id && d.Active() })
	if i < 0 {
		return fmt.Errorf("no paired device %q", id)
	}
	next := s.devices
	next.Devices = slices.Clone(s.devices.Devices)
	t := s.now().UTC()
	next.Devices[i].RevokedAt = &t
	if err := SaveDevices(s.dir, next); err != nil {
		return err
	}
	s.devices = next
	for k, ss := range s.sessions {
		if ss.DeviceID == id {
			delete(s.sessions, k)
		}
	}
	s.record(AuditEntry{Action: "device-revoke", Device: next.Devices[i].Name, Key: CredentialKey(next.Devices[i].CredentialID), Login: by.Login, Outcome: "done"})
	return nil
}

func (s *Service) EndAllSessions() {
	s.mu.Lock()
	s.sessions = map[string]*Session{}
	s.challenges = map[string]*challenge{}
	s.pairing = nil
	s.mu.Unlock()
}

func (s *Service) gate(p Peer) error { return s.check(p, true) }

func (s *Service) gateFinish(p Peer) error { return s.check(p, false) }

func (s *Service) check(p Peer, count bool) error {
	if err := s.AllowPeer(p); err != nil {
		s.record(AuditEntry{Action: "connect", Login: p.Login, Outcome: "refused", Reason: err.Error()})
		return err
	}
	now := s.now()
	s.mu.Lock()
	locked := now.Before(s.lockedUntil)
	s.mu.Unlock()
	if locked {
		s.record(AuditEntry{Action: "connect", Login: p.Login, Outcome: "refused", Reason: ErrLockedOut.Error()})
		return ErrLockedOut
	}
	if count && (!s.limits.allow("login:"+p.Login, signInWindow, now) || !s.limits.allow("addr:"+p.Addr, signInWindow, now)) {
		s.record(AuditEntry{Action: "connect", Login: p.Login, Outcome: "refused", Reason: ErrRateLimited.Error()})
		return ErrRateLimited
	}
	return nil
}

func (s *Service) fail(p Peer, action string, err error) {
	now := s.now()
	s.limits.add("failures", now)
	if s.limits.count("failures", LockoutSpan, now) >= LockoutFailures {
		s.lockedUntil = now.Add(LockoutFor)
	}
	s.record(AuditEntry{Action: action, Login: p.Login, Outcome: "refused", Reason: err.Error()})
}

func (s *Service) LockedUntil() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lockedUntil
}

func (s *Service) SignInBegin(p Peer) (string, *protocol.CredentialAssertion, error) {
	if err := s.gate(p); err != nil {
		return "", nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len((user{s}).WebAuthnCredentials()) == 0 {
		return "", nil, errors.New("no device is paired")
	}
	assertion, data, err := s.wa.BeginLogin(user{s}, webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return "", nil, err
	}
	id, err := s.token(16)
	if err != nil {
		return "", nil, err
	}
	s.addChallenge(id, &challenge{purpose: purposeSignIn, data: *data, expires: s.now().Add(ChallengeTTL)})
	return id, assertion, nil
}

func (s *Service) SignInFinish(p Peer, challengeID string, body io.Reader) (*Session, error) {
	if err := s.gateFinish(p); err != nil {
		return nil, err
	}
	parsed, perr := protocol.ParseCredentialRequestResponseBody(body)
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := s.takeChallenge(challengeID, purposeSignIn)
	if ch == nil {
		s.fail(p, "sign-in", ErrNoChallenge)
		return nil, ErrNoChallenge
	}
	if perr != nil {
		s.fail(p, "sign-in", perr)
		return nil, perr
	}
	d, err := s.validateAssertion(ch, parsed)
	if err != nil {
		s.fail(p, "sign-in", err)
		return nil, err
	}
	id, err := s.token(32)
	if err != nil {
		return nil, err
	}
	tok, err := s.token(32)
	if err != nil {
		return nil, err
	}
	now := s.now()
	ss := &Session{ID: id, DeviceID: d.ID, Login: p.Login, Created: now, LastSeen: now, Token: tok}
	s.sessions[id] = ss
	s.record(AuditEntry{Action: "sign-in", Device: d.Name, Key: CredentialKey(d.CredentialID), Login: p.Login, Outcome: "done"})
	return ss, nil
}

func (s *Service) addChallenge(id string, ch *challenge) {
	for k, old := range s.challenges {
		if !s.now().Before(old.expires) {
			delete(s.challenges, k)
		}
	}
	s.challenges[id] = ch
}

func (s *Service) takeChallenge(id string, purpose challengePurpose) *challenge {
	ch, ok := s.challenges[id]
	delete(s.challenges, id)
	if !ok || ch.purpose != purpose || !s.now().Before(ch.expires) {
		return nil
	}
	return ch
}

func (s *Service) validateAssertion(ch *challenge, parsed *protocol.ParsedCredentialAssertionData) (Device, error) {
	i := slices.IndexFunc(s.devices.Devices, func(d Device) bool { return d.Active() && bytes.Equal(d.CredentialID, parsed.RawID) })
	if i < 0 {
		return Device{}, errors.New("this passkey is not paired")
	}
	cred, err := s.wa.ValidateLogin(user{s}, ch.data, parsed)
	if err != nil {
		return Device{}, err
	}
	if !cred.Flags.UserVerified {
		return Device{}, ErrNotVerified
	}
	stored := s.devices.Devices[i].SignCount
	got := cred.Authenticator.SignCount
	if (stored != 0 || got != 0) && got <= stored {
		return Device{}, ErrCounter
	}
	next := s.devices
	next.Devices = slices.Clone(s.devices.Devices)
	next.Devices[i].SignCount = got
	next.Devices[i].Synced = cred.Flags.BackupState
	next.Devices[i].LastUsed = s.now().UTC()
	if err := SaveDevices(s.dir, next); err != nil {
		return Device{}, err
	}
	s.devices = next
	return next.Devices[i], nil
}

func (s *Service) Session(id string, p Peer) (*Session, error) {
	if err := s.AllowPeer(p); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ss, ok := s.sessions[id]
	if !ok {
		return nil, ErrNoSession
	}
	now := s.now()
	active := slices.ContainsFunc(s.devices.Devices, func(d Device) bool { return d.ID == ss.DeviceID && d.Active() })
	if !active || ss.Login != p.Login || now.Sub(ss.LastSeen) >= SessionIdle || now.Sub(ss.Created) >= SessionAbsolute {
		delete(s.sessions, id)
		return nil, ErrNoSession
	}
	ss.LastSeen = now
	cp := *ss
	return &cp, nil
}

func (s *Service) DeviceName(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.devices.Devices {
		if d.ID == id {
			return d.Name
		}
	}
	return ""
}

func (s *Service) SignOut(id string) {
	s.mu.Lock()
	ss := s.sessions[id]
	delete(s.sessions, id)
	s.mu.Unlock()
	if ss != nil {
		s.record(AuditEntry{Action: "sign-out", Device: s.DeviceName(ss.DeviceID), Login: ss.Login, Outcome: "done"})
	}
}

func (s *Service) OpenStream(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	ss, ok := s.sessions[id]
	if !ok || ss.Streams >= StreamsPerSess {
		return false
	}
	ss.Streams++
	return true
}

func (s *Service) CloseStream(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ss, ok := s.sessions[id]; ok && ss.Streams > 0 {
		ss.Streams--
	}
}

func Binding(digest, loop, action string) string {
	return digest + "\n" + loop + "\n" + action
}

func confirmChallenge(nonce []byte, session, binding string) []byte {
	h := sha256.New()
	h.Write([]byte("looptender-remote-confirm-v1\n"))
	h.Write(nonce)
	h.Write([]byte("\n" + session + "\n" + binding))
	return h.Sum(nil)
}

func (s *Service) ConfirmBegin(sessionID string, p Peer, digest, loop, action string) (string, *protocol.CredentialAssertion, error) {
	id, assertion, err := s.confirmBegin(sessionID, p, digest, loop, action)
	if err != nil {
		s.mu.Lock()
		var deviceID string
		if ss, ok := s.sessions[sessionID]; ok {
			deviceID = ss.DeviceID
		}
		s.mu.Unlock()
		s.record(AuditEntry{Action: "confirm " + action, Device: s.DeviceName(deviceID), Login: p.Login, Loop: loop, Outcome: "refused", Reason: err.Error()})
	}
	return id, assertion, err
}

func (s *Service) confirmBegin(sessionID string, p Peer, digest, loop, action string) (string, *protocol.CredentialAssertion, error) {
	if NeedFor(action) != NeedPasskey {
		return "", nil, fmt.Errorf("%q does not take a passkey check here", action)
	}
	ss, err := s.Session(sessionID, p)
	if err != nil {
		return "", nil, err
	}
	if !s.limits.allow("confirm:"+ss.ID, confirmWindow, s.now()) {
		return "", nil, ErrRateLimited
	}
	nonce := make([]byte, 32)
	if _, err := io.ReadFull(s.random, nonce); err != nil {
		return "", nil, err
	}
	binding := Binding(digest, loop, action)
	s.mu.Lock()
	defer s.mu.Unlock()
	var allow []protocol.CredentialDescriptor
	for _, d := range s.devices.Devices {
		if d.ID == ss.DeviceID && d.Active() {
			allow = append(allow, protocol.CredentialDescriptor{Type: protocol.PublicKeyCredentialType, CredentialID: d.CredentialID})
		}
	}
	if len(allow) == 0 {
		return "", nil, ErrNoSession
	}
	assertion, data, err := s.wa.BeginLogin(user{s}, webauthn.WithUserVerification(protocol.VerificationRequired),
		webauthn.WithChallenge(confirmChallenge(nonce, ss.ID, binding)), webauthn.WithAllowedCredentials(allow))
	if err != nil {
		return "", nil, err
	}
	id, err := s.token(16)
	if err != nil {
		return "", nil, err
	}
	s.addChallenge(id, &challenge{purpose: purposeConfirm, data: *data, expires: s.now().Add(ChallengeTTL), session: ss.ID, binding: binding})
	return id, assertion, nil
}

type Confirmed struct {
	Device string
	Key    string
	Login  string
}

func (s *Service) ConfirmFinish(sessionID string, p Peer, challengeID, digest, loop, action string, body io.Reader) (Confirmed, error) {
	ss, err := s.Session(sessionID, p)
	if err != nil {
		return Confirmed{}, err
	}
	parsed, perr := protocol.ParseCredentialRequestResponseBody(body)
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := s.takeChallenge(challengeID, purposeConfirm)
	if ch == nil {
		s.fail(p, "confirm "+action, ErrNoChallenge)
		return Confirmed{}, ErrNoChallenge
	}
	if ch.session != ss.ID || ch.binding != Binding(digest, loop, action) {
		s.fail(p, "confirm "+action, ErrBinding)
		return Confirmed{}, ErrBinding
	}
	if perr != nil {
		s.fail(p, "confirm "+action, perr)
		return Confirmed{}, perr
	}
	d, err := s.validateAssertion(ch, parsed)
	if err != nil {
		s.fail(p, "confirm "+action, err)
		return Confirmed{}, err
	}
	if d.ID != ss.DeviceID {
		s.fail(p, "confirm "+action, ErrWrongDevice)
		return Confirmed{}, ErrWrongDevice
	}
	return Confirmed{Device: d.Name, Key: CredentialKey(d.CredentialID), Login: p.Login}, nil
}

func (s *Service) Record(e AuditEntry) { s.record(e) }

func comparisonCode(credentialID []byte) string {
	sum := sha256.Sum256(append([]byte("looptender-remote-pair-v1\n"), credentialID...))
	return base32.StdEncoding.EncodeToString(sum[:])[:6]
}

func cutBrowser(ua string) string {
	ua = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, ua)
	if len(ua) > 120 {
		ua = ua[:120]
	}
	return ua
}
