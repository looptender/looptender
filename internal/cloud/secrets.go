package cloud

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type DeviceSecrets struct {
	Token      string
	SigningKey ed25519.PrivateKey
	LoopSecret []byte
}

type SecretStore interface {
	Load() (DeviceSecrets, error)
	Save(DeviceSecrets) error
	Delete() error
}

var (
	ErrNoSecrets   = errors.New("this device has no online Studio secrets")
	tokenPattern   = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	secretsPattern = regexp.MustCompile(`^([A-Za-z0-9_-]{43})\.([0-9a-f]{64})\.([0-9a-f]{64})$`)
)

func NewDeviceKeys() (ed25519.PrivateKey, []byte, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	loop := make([]byte, 32)
	if _, err := rand.Read(loop); err != nil {
		return nil, nil, err
	}
	return priv, loop, nil
}

func (s DeviceSecrets) encode() (string, error) {
	if !tokenPattern.MatchString(s.Token) || len(s.SigningKey) != ed25519.PrivateKeySize || len(s.LoopSecret) != 32 {
		return "", errors.New("device secrets are incomplete")
	}
	return s.Token + "." + hex.EncodeToString(s.SigningKey.Seed()) + "." + hex.EncodeToString(s.LoopSecret), nil
}

func decodeSecrets(raw string) (DeviceSecrets, error) {
	m := secretsPattern.FindStringSubmatch(strings.TrimSpace(raw))
	if m == nil {
		return DeviceSecrets{}, errors.New("stored device secrets are unreadable")
	}
	seed, _ := hex.DecodeString(m[2])
	loop, _ := hex.DecodeString(m[3])
	return DeviceSecrets{Token: m[1], SigningKey: ed25519.NewKeyFromSeed(seed), LoopSecret: loop}, nil
}

func PublicKeyText(k ed25519.PrivateKey) string {
	return base64.RawURLEncoding.EncodeToString(k.Public().(ed25519.PublicKey))
}

type FileStore struct{ Path string }

func (f FileStore) Load() (DeviceSecrets, error) {
	b, err := os.ReadFile(f.Path)
	if errors.Is(err, os.ErrNotExist) {
		return DeviceSecrets{}, ErrNoSecrets
	}
	if err != nil {
		return DeviceSecrets{}, err
	}
	return decodeSecrets(string(b))
}

func (f FileStore) Save(s DeviceSecrets) error {
	raw, err := s.encode()
	if err != nil {
		return err
	}
	return Dir{Path: filepath.Dir(f.Path)}.writeFile(filepath.Base(f.Path), []byte(raw+"\n"))
}

func (f FileStore) Delete() error {
	if err := os.Remove(f.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

type CommandRunner func(ctx context.Context, stdin string, args ...string) (string, error)

type KeychainStore struct {
	Account string
	Run     CommandRunner
}

const (
	keychainService = "looptender-cloud"
	securityTool    = "/usr/bin/security"
)

var keychainAccountPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

func RunSecurity(ctx context.Context, stdin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, securityTool, args...)
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("keychain: %w", err)
	}
	return out.String(), nil
}

func keychainItemMissing(err error) bool {
	var exit interface{ ExitCode() int }
	return errors.As(err, &exit) && exit.ExitCode() == 44
}

func (k KeychainStore) check() error {
	if !keychainAccountPattern.MatchString(k.Account) || k.Run == nil {
		return errors.New("keychain store is not set up")
	}
	return nil
}

func (k KeychainStore) Load() (DeviceSecrets, error) {
	if err := k.check(); err != nil {
		return DeviceSecrets{}, err
	}
	out, err := k.Run(context.Background(), "", "find-generic-password", "-s", keychainService, "-a", k.Account, "-w")
	if keychainItemMissing(err) {
		return DeviceSecrets{}, ErrNoSecrets
	}
	if err != nil {
		return DeviceSecrets{}, fmt.Errorf("this device's online Studio secrets could not be read; the keychain may be locked: %w", err)
	}
	return decodeSecrets(out)
}

func (k KeychainStore) Save(s DeviceSecrets) error {
	if err := k.check(); err != nil {
		return err
	}
	raw, err := s.encode()
	if err != nil {
		return err
	}
	script := fmt.Sprintf("add-generic-password -U -s %s -a %s -w %s\n", keychainService, k.Account, raw)
	_, err = k.Run(context.Background(), script, "-i")
	return err
}

func (k KeychainStore) Delete() error {
	if err := k.check(); err != nil {
		return err
	}
	_, err := k.Run(context.Background(), "", "delete-generic-password", "-s", keychainService, "-a", k.Account)
	if keychainItemMissing(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("this device's online Studio secrets could not be deleted; the keychain may be locked: %w", err)
	}
	return nil
}
