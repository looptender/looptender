package remote

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const (
	SettingsFile = "remote.json"
	DevicesFile  = "remote-devices.json"
	AuditFile    = "remote-audit.jsonl"
	NodeDir      = "remote-node-v1"

	settingsVersion = 1
	devicesVersion  = 1

	TransportNode  = "node"
	TransportServe = "serve"
)

var ErrUnknownVersion = errors.New("remote: file written by a newer build")

type Settings struct {
	Version       int      `json:"version"`
	Enabled       bool     `json:"enabled"`
	Transport     string   `json:"transport"`
	ServePort     int      `json:"serve_port,omitempty"`
	Host          string   `json:"host,omitempty"`
	AllowedLogins []string `json:"allowed_logins,omitempty"`
}

type Device struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	CredentialID   []byte     `json:"credential_id"`
	PublicKey      []byte     `json:"public_key"`
	AAGUID         []byte     `json:"aaguid,omitempty"`
	SignCount      uint32     `json:"sign_count"`
	BackupEligible bool       `json:"backup_eligible"`
	Synced         bool       `json:"synced"`
	Browser        string     `json:"browser,omitempty"`
	PairedAt       time.Time  `json:"paired_at"`
	LastUsed       time.Time  `json:"last_used,omitempty"`
	RevokedAt      *time.Time `json:"revoked_at,omitempty"`
}

func (d Device) Active() bool { return d.RevokedAt == nil }

var ErrListWithoutPairing = errors.New("remote: this build cannot pair a device, so it does not trust a paired-device list")

func CheckPairable(d Devices, canPair bool) error {
	if canPair {
		return nil
	}
	n := 0
	for _, x := range d.Devices {
		if x.Active() {
			n++
		}
	}
	if n == 0 {
		return nil
	}
	return fmt.Errorf("%w: %s lists %d active device(s), and this build could not have paired them", ErrListWithoutPairing, DevicesFile, n)
}

type Devices struct {
	Version    int      `json:"version"`
	UserHandle []byte   `json:"user_handle"`
	Devices    []Device `json:"devices"`
}

func LoadSettings(dir string) (Settings, error) {
	var s Settings
	ok, err := readJSON(filepath.Join(dir, SettingsFile), &s)
	if err != nil {
		return Settings{}, err
	}
	if !ok {
		return Settings{Version: settingsVersion, Transport: TransportNode}, nil
	}
	if s.Version != settingsVersion {
		return Settings{}, fmt.Errorf("%w: %s version %d", ErrUnknownVersion, SettingsFile, s.Version)
	}
	if s.Transport == "" {
		s.Transport = TransportNode
	}
	return s, nil
}

func SaveSettings(dir string, s Settings) error {
	s.Version = settingsVersion
	if s.Transport != TransportNode && s.Transport != TransportServe {
		return fmt.Errorf("remote: unknown transport %q", s.Transport)
	}
	return writeJSON(filepath.Join(dir, SettingsFile), s)
}

func LoadDevices(dir string) (Devices, error) {
	var d Devices
	ok, err := readJSON(filepath.Join(dir, DevicesFile), &d)
	if err != nil {
		return Devices{}, err
	}
	if !ok {
		handle := make([]byte, 32)
		if _, err := rand.Read(handle); err != nil {
			return Devices{}, err
		}
		return Devices{Version: devicesVersion, UserHandle: handle}, nil
	}
	if d.Version != devicesVersion {
		return Devices{}, fmt.Errorf("%w: %s version %d", ErrUnknownVersion, DevicesFile, d.Version)
	}
	if len(d.UserHandle) == 0 {
		return Devices{}, fmt.Errorf("remote: %s has no user handle", DevicesFile)
	}
	return d, nil
}

func SaveDevices(dir string, d Devices) error {
	d.Version = devicesVersion
	return writeJSON(filepath.Join(dir, DevicesFile), d)
}

func readJSON(path string, v any) (bool, error) {
	b, err := snapshot.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return false, fmt.Errorf("remote: %s: %w", filepath.Base(path), err)
	}
	return true, nil
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return snapshot.WriteFileAtomic(path, append(b, '\n'), 0o600, true)
}
