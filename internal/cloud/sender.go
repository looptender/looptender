package cloud

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

type Due string

const (
	DueOff       Due = "off"
	DueWaiting   Due = "waiting"
	DueTooSoon   Due = "too_soon"
	DueUnchanged Due = "unchanged"
	DueChanged   Due = "changed"
	DueHeartbeat Due = "heartbeat"
)

func Decide(enabled bool, st Status, change string, now time.Time) Due {
	switch {
	case !enabled:
		return DueOff
	case !st.RetryAt.IsZero() && now.Before(st.RetryAt):
		return DueWaiting
	case !st.LastAttemptAt.IsZero() && now.Sub(st.LastAttemptAt) < PushFloor:
		return DueTooSoon
	case st.LastPushAt.IsZero():
		return DueChanged
	case change != st.LastDigest:
		return DueChanged
	case now.Sub(st.LastPushAt) >= Heartbeat:
		return DueHeartbeat
	default:
		return DueUnchanged
	}
}

func ChangeDigest(p Payload) string {
	p.PushedAt, p.ReadAt = "", ""
	b, _ := json.Marshal(p)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func NextMidnightUTC(now time.Time) time.Time {
	y, m, d := now.UTC().Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, time.UTC)
}

type Sender struct {
	Dir      Dir
	Secrets  SecretStore
	HTTP     func() ClientDoer
	Snapshot func(context.Context) ([]byte, error)
	Now      func() time.Time
	OS       string
	Build    string
}

type ClientDoer interface {
	Push(ctx context.Context, s DeviceSecrets, deviceID string, seq uint64, body []byte) (PushResult, error)
}

type Outcome struct {
	Due     Due
	Result  string
	Note    string
	RetryAt time.Time
}

var ErrSettingsChanged = errors.New("cloud.json was changed outside the looptender cloud commands, so sending is now off; check it with `looptender cloud status` and turn it back on with `looptender cloud on`")

func NextSeq(last uint64, now time.Time) uint64 {
	return max(last+1, uint64(max(0, now.UnixMilli())))
}

func (s Sender) PushOnce(ctx context.Context) (Outcome, error) {
	settings, err := s.Dir.LoadSettings()
	if err != nil {
		return Outcome{}, err
	}
	if !settings.Enabled {
		return Outcome{Due: DueOff, Result: "off"}, nil
	}
	st, err := s.Dir.LoadStatus()
	if err != nil {
		return Outcome{}, err
	}
	now := s.Now().UTC()
	if !st.RetryAt.IsZero() && now.Before(st.RetryAt) {
		return Outcome{Due: DueWaiting, Result: st.Result, Note: st.Note, RetryAt: st.RetryAt}, nil
	}
	if !st.LastAttemptAt.IsZero() && now.Sub(st.LastAttemptAt) < PushFloor {
		return Outcome{Due: DueTooSoon, Result: st.Result, Note: st.Note}, nil
	}
	secrets, err := s.Secrets.Load()
	if err != nil {
		return Outcome{}, fmt.Errorf("sending is on but %w", err)
	}
	if checked, ok := settings.Checked(secrets.LoopSecret); !ok {
		if err := s.Dir.SaveSettings(checked); err != nil {
			return Outcome{}, errors.Join(ErrSettingsChanged, err)
		}
		return Outcome{Due: DueOff, Result: "off", Note: ErrSettingsChanged.Error()}, ErrSettingsChanged
	}
	raw, err := s.Snapshot(ctx)
	if err != nil {
		return Outcome{}, err
	}
	snap, err := ParseSnapshot(raw)
	if err != nil {
		return Outcome{}, err
	}
	snap.Build = s.Build
	p, err := Build(snap, Device{ID: settings.DeviceID, Name: settings.DeviceName, OS: s.OS, LoopSecret: secrets.LoopSecret, Numbers: &st.LoopNumbers}, settings.Masking, now)
	if err != nil {
		return Outcome{}, err
	}
	change := ChangeDigest(p)
	due := Decide(true, st, change, now)
	if due != DueChanged && due != DueHeartbeat {
		return Outcome{Due: due, Result: st.Result, Note: st.Note}, nil
	}
	body, err := Encode(p)
	if err != nil {
		st.LastAttemptAt, st.Result, st.Note = now, "refused_locally", err.Error()
		return Outcome{Due: due, Result: st.Result, Note: st.Note}, errors.Join(err, s.Dir.SaveStatus(st))
	}
	st.Seq = NextSeq(st.Seq, now)
	st.LastAttemptAt = now
	if err := s.Dir.SaveStatus(st); err != nil {
		return Outcome{}, err
	}
	if err := s.Dir.SaveLastPayload(body); err != nil {
		return Outcome{}, err
	}
	r, perr := s.HTTP().Push(ctx, secrets, settings.DeviceID, st.Seq, body)
	st.IgnoredFields = r.Ignored
	switch {
	case perr != nil:
		st.Result, st.Note, st.RetryAt = "failed", oneLine(perr.Error()), now.Add(MinRetry)
	case r.Revoked:
		settings.Enabled = false
		st.Result, st.Note, st.RetryAt = "revoked", "The service no longer accepts this device. Sending is off and this device's online Studio secrets were deleted.", time.Time{}
		if err := s.Dir.SaveSettings(settings); err != nil {
			return Outcome{}, err
		}
		if err := s.Secrets.Delete(); err != nil {
			st.Note += " Deleting the secrets failed: " + oneLine(err.Error())
		}
	case r.Accepted:
		st.Result, st.Note, st.RetryAt, st.LastPushAt, st.LastDigest = "accepted", "", time.Time{}, now, change
	case r.Paused:
		until := now.Add(r.RetryAfter)
		if m := NextMidnightUTC(now); until.Before(m) {
			until = m
		}
		st.Result, st.RetryAt = "paused", until
		st.Note = "Online Studio paused by its host until " + until.Format(time.RFC3339) + "."
	default:
		st.Result, st.RetryAt = "refused", now.Add(r.RetryAfter)
		st.Note = fmt.Sprintf("The service did not accept the push (HTTP %d); next try after %s.", r.HTTPStatus, st.RetryAt.Format(time.RFC3339))
	}
	if err := s.Dir.SaveStatus(st); err != nil {
		return Outcome{}, err
	}
	return Outcome{Due: due, Result: st.Result, Note: st.Note, RetryAt: st.RetryAt}, nil
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

type Confirm func(ctx context.Context, digest string, preview []byte, account string) error

type Connector struct {
	Dir      Dir
	Secrets  SecretStore
	Client   Client
	Snapshot func(context.Context) ([]byte, error)
	Now      func() time.Time
	Sleep    func(context.Context, time.Duration) error
	Out      io.Writer
	OS       string
	Build    string
	Confirm  Confirm

	ShowPayload bool
}

var ErrAlreadyConnected = errors.New("this device is already connected; disconnect it first")

func (c Connector) Connect(ctx context.Context, name string, m Masking, expectLogin string) error {
	settings, err := c.Dir.LoadSettings()
	if err != nil {
		return err
	}
	if settings.Enabled {
		return ErrAlreadyConnected
	}
	if !m.Valid() {
		return fmt.Errorf("unknown masking level %q", m)
	}
	if !LoginPattern.MatchString(expectLogin) {
		return fmt.Errorf("the GitHub account to connect to is not a GitHub login: %q", expectLogin)
	}
	name = label(name)
	sentName := ""
	if m == MaskNames {
		sentName = name
	}
	platform := pick(PushFields().Enum("device", "os"), c.OS, "")
	if platform == "" {
		return fmt.Errorf("this platform (%s) cannot connect to the online Studio", c.OS)
	}
	start, err := c.Client.StartDevice(ctx, sentName, platform)
	if err != nil {
		return err
	}
	fmt.Fprintf(c.Out, "Open %s, sign in with GitHub as %s and enter the code %s.\nApprove only if the page shows the match code %s.\n", start.VerificationURI, expectLogin, start.UserCode, start.MatchCode)
	deadline := c.Now().Add(start.ExpiresIn)
	var poll DevicePoll
	for {
		if err := c.Sleep(ctx, start.Interval); err != nil {
			return err
		}
		if poll, err = c.Client.PollDevice(ctx, start.DeviceCode); err != nil {
			return err
		}
		if poll.Status == "approved" {
			break
		}
		if poll.Status != "pending" || c.Now().After(deadline) {
			return fmt.Errorf("the connection was not approved (%s); nothing was stored", map[bool]string{true: poll.Status, false: "expired"}[poll.Status != "pending"])
		}
	}
	key, loop, err := NewDeviceKeys()
	if err != nil {
		return err
	}
	secrets := DeviceSecrets{Token: poll.Token, SigningKey: key, LoopSecret: loop}
	abandon := func(cause error) error {
		_ = c.Client.Disconnect(context.WithoutCancel(ctx), secrets)
		return cause
	}
	if !strings.EqualFold(poll.Login, expectLogin) {
		return abandon(fmt.Errorf("the code was approved by the GitHub account %s, not %s; this device was disconnected again and nothing was stored", poll.Login, expectLogin))
	}
	raw, err := c.Snapshot(ctx)
	if err != nil {
		return abandon(err)
	}
	snap, err := ParseSnapshot(raw)
	if err != nil {
		return abandon(err)
	}
	snap.Build = c.Build
	p, err := Build(snap, Device{ID: poll.DeviceID, Name: name, OS: c.OS, LoopSecret: loop}, m, c.Now())
	if err != nil {
		return abandon(err)
	}
	preview, err := Encode(p)
	if err != nil {
		return abandon(err)
	}
	summary, err := Describe(preview, m)
	if err != nil {
		return abandon(err)
	}
	fmt.Fprintf(c.Out, "Approved by GitHub account %s.\n%s", poll.Login, summary)
	if c.ShowPayload {
		fmt.Fprintf(c.Out, "The full payload:\n%s\n", preview)
	} else {
		fmt.Fprintln(c.Out, "  The full payload: add --show-payload to this command.")
	}
	sum := sha256.Sum256(preview)
	if err := c.Confirm(ctx, hex.EncodeToString(sum[:]), preview, poll.Login); err != nil {
		return abandon(fmt.Errorf("not confirmed, nothing was stored: %w", err))
	}
	if err := c.Client.BindKey(ctx, secrets, poll.DeviceID); err != nil {
		return abandon(err)
	}
	if err := c.Secrets.Save(secrets); err != nil {
		return abandon(err)
	}
	if err := c.Dir.Forget(); err != nil {
		return abandon(err)
	}
	settings = Settings{Version: SettingsVersion, Enabled: true, BaseURL: c.Client.BaseURL, Masking: m, DeviceID: poll.DeviceID, DeviceName: name, Login: poll.Login, ConnectedAt: c.Now().UTC()}
	if err := c.Dir.SaveSealed(settings, loop); err != nil {
		_ = c.Secrets.Delete()
		return abandon(err)
	}
	return nil
}

func Disconnect(ctx context.Context, d Dir, secrets SecretStore, client Client) (string, error) {
	settings, err := d.LoadSettings()
	if err != nil {
		settings = DefaultSettings()
	}
	note := "Disconnected: sending is off and this device's online Studio secrets are deleted."
	s, lerr := secrets.Load()
	switch {
	case lerr == nil && client.BaseURL != "":
		if err := client.Disconnect(ctx, s); err != nil {
			note += " The service could not be told (" + oneLine(err.Error()) + "); its token stays valid there until you revoke this device in the online Studio."
		}
	case lerr != nil && !errors.Is(lerr, ErrNoSecrets):
		note = "Sending is off. " + oneLine(lerr.Error()) + ", so the service was not told; its token stays valid there until you revoke this device in the online Studio."
	}
	settings.Enabled = false
	settings.DeviceID = ""
	errs := []error{d.SaveSettings(settings), secrets.Delete(), d.Forget()}
	return note, errors.Join(errs...)
}

type OffDoer interface {
	Off(ctx context.Context, s DeviceSecrets, deviceID string, seq uint64, body []byte) (OffResult, error)
}

type OffTold string

const (
	OffNotConnected OffTold = "not_connected"
	OffUnsealed     OffTold = "unsealed"
	OffNotSent      OffTold = "not_sent"
	OffAccepted     OffTold = "accepted"
	OffRevoked      OffTold = "revoked"
	OffNotAccepted  OffTold = "not_accepted"
	OffUnreachable  OffTold = "unreachable"
)

var OffNoteWait = 5 * time.Second

func TellOff(ctx context.Context, d Dir, store SecretStore, client func(baseURL string) OffDoer, now time.Time) (OffTold, error) {
	settings, err := d.LoadSettings()
	if err != nil {
		return OffNotSent, fmt.Errorf("reading %s: %w", settingsFile, err)
	}
	if settings.DeviceID == "" {
		return OffNotConnected, nil
	}
	secrets, err := store.Load()
	switch {
	case errors.Is(err, ErrNoSecrets):
		return OffNotConnected, nil
	case err != nil:
		return OffNotSent, fmt.Errorf("reading this device's secrets: %w", err)
	}
	if _, sealed := settings.Checked(secrets.LoopSecret); !sealed || settings.BaseURL == "" || len(secrets.SigningKey) == 0 {
		return OffUnsealed, nil
	}
	st, err := d.LoadStatus()
	if err != nil {
		return OffNotSent, fmt.Errorf("reading %s: %w", statusFile, err)
	}
	st.Seq = NextSeq(st.Seq, now)
	if err := d.SaveStatus(st); err != nil {
		return OffNotSent, fmt.Errorf("writing %s: %w", statusFile, err)
	}
	ctx, cancel := context.WithTimeout(ctx, OffNoteWait)
	defer cancel()
	r, err := client(settings.BaseURL).Off(ctx, secrets, settings.DeviceID, st.Seq, OffNote(now))
	switch {
	case err != nil:
		return OffUnreachable, err
	case r.Revoked:
		st.Result, st.Note, st.RetryAt = "revoked", "The service no longer accepts this device. Sending is off and this device's online Studio secrets were deleted.", time.Time{}
		return OffRevoked, errors.Join(store.Delete(), d.SaveStatus(st))
	case r.Accepted:
		return OffAccepted, nil
	default:
		return OffNotAccepted, fmt.Errorf("the service answered HTTP %d", r.HTTPStatus)
	}
}
