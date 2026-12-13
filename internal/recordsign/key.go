package recordsign

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/textfile"
)

const (
	PublicName       = "device.json"
	SecretName       = "device.key"
	StoreKeychain    = "keychain"
	StoreFile        = "file"
	KeychainService  = "looptender lane records"
	KeychainAccount  = "device"
	publicFormat     = 1
	maxPublicBytes   = 4 << 10
	keychainTimeout  = 5 * time.Second
	retiredPrefix    = "retired-"
	ReasonNoKey      = "no_key"
	ReasonKeyUnread  = "key_unavailable"
	ReasonKeyDiffers = "key_mismatch"
)

var securityTool = "/usr/bin/security"

var (
	ErrNoKey        = errors.New("recordsign: there is no signing key on this device")
	ErrKeyExists    = errors.New("recordsign: this device already has a signing key")
	ErrKeyMismatch  = errors.New("recordsign: the stored secret does not match the device's public key")
	ErrKeyUnread    = errors.New("recordsign: the signing key could not be read")
	ErrUnsupported  = errors.New("recordsign: signing keys are not supported on this platform")
	ErrPublicFormat = errors.New("recordsign: the device's public key file is not one this build reads")
)

type Key struct {
	priv ed25519.PrivateKey
}

func (k *Key) Public() ed25519.PublicKey {
	return k.priv.Public().(ed25519.PublicKey)
}

func (k Key) String() string {
	if len(k.priv) != ed25519.PrivateKeySize {
		return "recordsign.Key(none)"
	}
	return "recordsign.Key(" + Fingerprint(k.priv.Public().(ed25519.PublicKey)) + ")"
}

func (k Key) Format(f fmt.State, _ rune) { io.WriteString(f, k.String()) }

func (k Key) MarshalJSON() ([]byte, error) {
	return nil, errors.New("recordsign: a key is never encoded")
}

type Public struct {
	Format       int       `json:"format"`
	Alg          string    `json:"alg"`
	PublicKeyHex string    `json:"publicKeyHex"`
	KeySha256    string    `json:"keySha256"`
	Store        string    `json:"store"`
	CreatedAt    time.Time `json:"createdAt"`
}

func (p Public) Fingerprint() string {
	if len(p.KeySha256) < 32 {
		return ""
	}
	return p.KeySha256[:32]
}

type Keychain interface {
	Add(ctx context.Context, secretHex string) error
	Find(ctx context.Context) (string, error)
	Delete(ctx context.Context) error
}

type Store struct {
	Dir      string
	Keychain Keychain
}

func (s Store) kind() string {
	if s.Keychain != nil {
		return StoreKeychain
	}
	return StoreFile
}

func (s Store) Where() string {
	if s.Keychain != nil {
		return `the login Keychain, item "` + KeychainService + `"`
	}
	return filepath.Join(s.Dir, SecretName) + " (mode 0600)"
}

func (s Store) ReadPublic() (Public, error) {
	return s.readPublicFile(PublicName)
}

func (s Store) readPublicFile(name string) (Public, error) {
	b, _, err := textfile.ReadRegularNoFollow(filepath.Join(s.Dir, name), maxPublicBytes)
	if errors.Is(err, textfile.ErrNotExist) {
		return Public{}, ErrNoKey
	}
	if err != nil {
		return Public{}, ErrPublicFormat
	}
	var p Public
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode(&p) != nil || p.Format != publicFormat || p.Alg != "ed25519" {
		return Public{}, ErrPublicFormat
	}
	pub, err := hex.DecodeString(p.PublicKeyHex)
	if err != nil || len(pub) != ed25519.PublicKeySize || KeySha256(pub) != p.KeySha256 || (p.Store != StoreKeychain && p.Store != StoreFile) {
		return Public{}, ErrPublicFormat
	}
	return p, nil
}

func (s Store) ensureDir() error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	fi, err := os.Lstat(s.Dir)
	if err != nil {
		return err
	}
	if !fi.IsDir() || fi.Mode().Perm()&0o077 != 0 {
		return errors.New("recordsign: the key folder is not a private directory")
	}
	return nil
}

func (s Store) Create(ctx context.Context, now time.Time, random io.Reader) (Public, error) {
	if err := s.ensureDir(); err != nil {
		return Public{}, err
	}
	if _, err := os.Lstat(filepath.Join(s.Dir, PublicName)); !errors.Is(err, fs.ErrNotExist) {
		return Public{}, ErrKeyExists
	}
	seed := make([]byte, ed25519.SeedSize)
	if _, err := io.ReadFull(random, seed); err != nil {
		return Public{}, err
	}
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)
	secret := hex.EncodeToString(seed)
	if s.Keychain != nil {
		if err := s.Keychain.Add(ctx, secret); err != nil {
			return Public{}, err
		}
	} else if err := writeExclusive(filepath.Join(s.Dir, SecretName), []byte(secret+"\n"), 0o600); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return Public{}, ErrKeyExists
		}
		return Public{}, err
	}
	p := Public{Format: publicFormat, Alg: "ed25519", PublicKeyHex: hex.EncodeToString(pub), KeySha256: KeySha256(pub), Store: s.kind(), CreatedAt: now.UTC().Truncate(time.Second)}
	b, err := json.Marshal(p)
	if err == nil {
		err = writeExclusive(filepath.Join(s.Dir, PublicName), append(b, '\n'), 0o600)
	}
	if err != nil {
		s.deleteSecret(ctx)
		return Public{}, err
	}
	return p, nil
}

func (s Store) deleteSecret(ctx context.Context) error {
	if s.Keychain != nil {
		return s.Keychain.Delete(ctx)
	}
	err := os.Remove(filepath.Join(s.Dir, SecretName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func (s Store) Load(ctx context.Context) (*Key, Public, error) {
	p, err := s.ReadPublic()
	if err != nil {
		return nil, Public{}, err
	}
	if p.Store != s.kind() {
		return nil, p, ErrKeyUnread
	}
	var secret string
	if s.Keychain != nil {
		secret, err = s.Keychain.Find(ctx)
	} else {
		var b []byte
		b, err = readSecretFile(filepath.Join(s.Dir, SecretName))
		secret = string(b)
	}
	if err != nil {
		return nil, p, ErrKeyUnread
	}
	seed, err := hex.DecodeString(strings.TrimSpace(secret))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, p, ErrKeyUnread
	}
	k := &Key{priv: ed25519.NewKeyFromSeed(seed)}
	if hex.EncodeToString(k.Public()) != p.PublicKeyHex {
		return nil, p, ErrKeyMismatch
	}
	return k, p, nil
}

func (s Store) Retire(ctx context.Context) (Public, error) {
	p, err := s.ReadPublic()
	if err != nil {
		return Public{}, err
	}
	if p.Store != s.kind() {
		return p, ErrKeyUnread
	}
	if err := s.deleteSecret(ctx); err != nil {
		return p, err
	}
	return p, os.Rename(filepath.Join(s.Dir, PublicName), filepath.Join(s.Dir, retiredPrefix+p.Fingerprint()+".json"))
}

func (s Store) Retired() []Public {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil
	}
	var out []Public
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, retiredPrefix) || !strings.HasSuffix(name, ".json") {
			continue
		}
		if p, err := (Store{Dir: s.Dir}).readPublicFile(name); err == nil && name == retiredPrefix+p.Fingerprint()+".json" {
			out = append(out, p)
		}
	}
	return out
}

func LoadReason(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrNoKey):
		return ReasonNoKey
	case errors.Is(err, ErrKeyMismatch):
		return ReasonKeyDiffers
	}
	return ReasonKeyUnread
}

func readSecretFile(path string) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Mode().Perm()&0o077 != 0 {
		return nil, ErrKeyUnread
	}
	b, _, err := textfile.ReadRegularNoFollow(path, 256)
	return b, err
}

func writeExclusive(path string, b []byte, perm os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	return f.Close()
}

type SecurityKeychain struct{}

func security(ctx context.Context, stdin string, args ...string) (string, int, error) {
	ctx, cancel := context.WithTimeout(ctx, keychainTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, securityTool, args...)
	cmd.Dir = string(filepath.Separator)
	cmd.Stdin = strings.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = io.Discard
	err := cmd.Run()
	code := 0
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	}
	return out.String(), code, err
}

func (SecurityKeychain) Add(ctx context.Context, secretHex string) error {
	if _, err := hex.DecodeString(secretHex); err != nil {
		return ErrKeyUnread
	}
	if _, _, err := security(ctx, "", "find-generic-password", "-a", KeychainAccount, "-s", KeychainService); err == nil {
		return ErrKeyExists
	}
	line := `add-generic-password -a ` + KeychainAccount + ` -s "` + KeychainService + `" -w ` + secretHex + "\n"
	if _, _, err := security(ctx, line, "-i"); err != nil {
		return errors.New("recordsign: the Keychain refused the new item")
	}
	if _, _, err := security(ctx, "", "find-generic-password", "-a", KeychainAccount, "-s", KeychainService); err != nil {
		return errors.New("recordsign: the Keychain did not keep the new item")
	}
	return nil
}

func (SecurityKeychain) Find(ctx context.Context) (string, error) {
	out, _, err := security(ctx, "", "find-generic-password", "-a", KeychainAccount, "-s", KeychainService, "-w")
	if err != nil {
		return "", ErrKeyUnread
	}
	return out, nil
}

func (SecurityKeychain) Delete(ctx context.Context) error {
	_, code, err := security(ctx, "", "delete-generic-password", "-a", KeychainAccount, "-s", KeychainService)
	if err != nil && code != 44 {
		return errors.New("recordsign: the Keychain item could not be removed")
	}
	return nil
}

func RandomSource() io.Reader { return rand.Reader }
