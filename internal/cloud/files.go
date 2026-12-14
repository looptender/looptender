package cloud

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	SettingsVersion = 1
	settingsFile    = "cloud.json"
	statusFile      = "cloud-status.json"
	lastPayloadFile = "last-payload.json"
	maxFileBytes    = 64 << 10
)

type Settings struct {
	Version     int       `json:"version"`
	Enabled     bool      `json:"enabled"`
	BaseURL     string    `json:"baseURL,omitempty"`
	Masking     Masking   `json:"masking"`
	DeviceID    string    `json:"deviceId,omitempty"`
	DeviceName  string    `json:"deviceName,omitempty"`
	Login       string    `json:"githubLogin,omitempty"`
	ConnectedAt time.Time `json:"connectedAt,omitzero"`
	Seal        string    `json:"seal,omitempty"`
}

func SealFor(s Settings, loopSecret []byte) string {
	s.Seal = ""
	s.Version = SettingsVersion
	s.ConnectedAt = s.ConnectedAt.UTC()
	body, _ := json.Marshal(s)
	k := hmac.New(sha256.New, loopSecret)
	k.Write([]byte("looptender-cloud-settings-key-v1"))
	m := hmac.New(sha256.New, k.Sum(nil))
	m.Write([]byte("looptender-cloud-settings-v1\n"))
	m.Write(body)
	return hex.EncodeToString(m.Sum(nil))
}

func (s Settings) SealedBy(loopSecret []byte) bool {
	if len(loopSecret) < 32 || s.Seal == "" {
		return false
	}
	return hmac.Equal([]byte(s.Seal), []byte(SealFor(s, loopSecret)))
}

func (s Settings) Checked(loopSecret []byte) (Settings, bool) {
	if s.SealedBy(loopSecret) {
		return s, true
	}
	s.Enabled = false
	s.Masking = MaskCounts
	s.Seal = ""
	return s, false
}

func (d Dir) SaveSealed(s Settings, loopSecret []byte) error {
	s.Version = SettingsVersion
	s.Seal = SealFor(s, loopSecret)
	return d.writeJSON(settingsFile, s)
}

type Status struct {
	Version       int       `json:"version"`
	Seq           uint64    `json:"seq"`
	LastAttemptAt time.Time `json:"lastAttemptAt,omitzero"`
	LastPushAt    time.Time `json:"lastPushAt,omitzero"`
	LastDigest    string    `json:"lastDigest,omitempty"`
	Result        string    `json:"result,omitempty"`
	Note          string    `json:"note,omitempty"`
	RetryAt       time.Time `json:"retryAt,omitzero"`
	IgnoredFields []string  `json:"ignoredFields,omitempty"`

	LoopNumbers LoopNumbers `json:"loopNumbers,omitzero"`
}

func DefaultSettings() Settings {
	return Settings{Version: SettingsVersion, Enabled: false, Masking: MaskOrdinal}
}

type Dir struct{ Path string }

func (d Dir) LoadSettings() (Settings, error) {
	s := DefaultSettings()
	ok, err := d.readJSON(settingsFile, &s)
	if err != nil || !ok {
		return DefaultSettings(), err
	}
	if s.Version != SettingsVersion {
		return DefaultSettings(), fmt.Errorf("%s has version %d; this build reads version %d", settingsFile, s.Version, SettingsVersion)
	}
	if !s.Masking.Valid() {
		s.Masking = MaskOrdinal
	}
	return s, nil
}

func (d Dir) SaveSettings(s Settings) error {
	s.Version = SettingsVersion
	s.Seal = ""
	return d.writeJSON(settingsFile, s)
}

func (d Dir) LoadStatus() (Status, error) {
	var st Status
	_, err := d.readJSON(statusFile, &st)
	st.Version = 1
	return st, err
}

func (d Dir) SaveStatus(st Status) error {
	st.Version = 1
	return d.writeJSON(statusFile, st)
}

func (d Dir) SaveLastPayload(body []byte) error {
	return d.writeFile(lastPayloadFile, body)
}

func (d Dir) LastPayload() ([]byte, error) {
	return d.readFile(lastPayloadFile)
}

func (d Dir) Forget() error {
	var errs []error
	for _, name := range []string{statusFile, lastPayloadFile} {
		if err := os.Remove(filepath.Join(d.Path, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (d Dir) readJSON(name string, v any) (bool, error) {
	b, err := d.readFile(name)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return false, fmt.Errorf("%s: %w", name, err)
	}
	return true, nil
}

func (d Dir) readFile(name string) ([]byte, error) {
	f, err := os.Open(filepath.Join(d.Path, name))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxFileBytes {
		return nil, fmt.Errorf("%s is larger than expected", name)
	}
	return b, nil
}

func (d Dir) writeJSON(name string, v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	return d.writeFile(name, buf.Bytes())
}

func (d Dir) writeFile(name string, b []byte) error {
	if err := os.MkdirAll(d.Path, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(d.Path, "."+name+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(d.Path, name))
}

func CheckBaseURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("the service address must be a plain https URL")
	}
	host := u.Hostname()
	loopback := host == "localhost" || host == "127.0.0.1" || host == "::1"
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && loopback:
	default:
		return "", errors.New("the service address must use https (http is allowed only for a service on this machine)")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return u.String(), nil
}
