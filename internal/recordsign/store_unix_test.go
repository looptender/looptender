//go:build unix

package recordsign

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFileStoreKeepsTheSecretPrivate(t *testing.T) {
	ctx := context.Background()
	s := Store{Dir: filepath.Join(t.TempDir(), "records-key")}
	if _, _, err := s.Load(ctx); !errors.Is(err, ErrNoKey) || LoadReason(err) != ReasonNoKey {
		t.Fatalf("no key: %v", err)
	}
	now := time.Date(2030, 1, 2, 3, 4, 5, 6, time.UTC)
	p, err := s.Create(ctx, now, bytes.NewReader(bytes.Repeat([]byte{9}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]os.FileMode{"": 0o700, SecretName: 0o600, PublicName: 0o600} {
		fi, err := os.Lstat(filepath.Join(s.Dir, name))
		if err != nil || fi.Mode().Perm() != want {
			t.Errorf("%q mode %v, want %v (%v)", name, fi.Mode().Perm(), want, err)
		}
	}
	pubBytes, _ := os.ReadFile(filepath.Join(s.Dir, PublicName))
	secret, _ := os.ReadFile(filepath.Join(s.Dir, SecretName))
	if bytes.Contains(pubBytes, bytes.TrimSpace(secret)) {
		t.Fatal("the public file holds the secret")
	}
	if _, err := s.Create(ctx, now, bytes.NewReader(bytes.Repeat([]byte{8}, 32))); !errors.Is(err, ErrKeyExists) {
		t.Fatalf("second key: %v", err)
	}
	k, got, err := s.Load(ctx)
	if err != nil || got != p || hex.EncodeToString(k.Public()) != p.PublicKeyHex || p.CreatedAt != now.Truncate(time.Second) {
		t.Fatalf("load: %+v %v", got, err)
	}
	os.Chmod(filepath.Join(s.Dir, SecretName), 0o644)
	if _, _, err := s.Load(ctx); LoadReason(err) != ReasonKeyUnread {
		t.Fatalf("a group-readable secret was used: %v", err)
	}
	os.Remove(filepath.Join(s.Dir, SecretName))
	os.WriteFile(filepath.Join(s.Dir, SecretName), []byte(hex.EncodeToString(bytes.Repeat([]byte{4}, 32))+"\n"), 0o600)
	if _, _, err := s.Load(ctx); LoadReason(err) != ReasonKeyDiffers {
		t.Fatalf("a replaced secret was used: %v", err)
	}
	os.Remove(filepath.Join(s.Dir, SecretName))
	target := filepath.Join(t.TempDir(), "elsewhere")
	os.WriteFile(target, secret, 0o600)
	os.Symlink(target, filepath.Join(s.Dir, SecretName))
	if _, _, err := s.Load(ctx); LoadReason(err) != ReasonKeyUnread {
		t.Fatalf("a linked secret was followed: %v", err)
	}
	os.Remove(filepath.Join(s.Dir, SecretName))
	os.WriteFile(filepath.Join(s.Dir, SecretName), secret, 0o600)
	if _, err := s.Retire(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(s.Dir, SecretName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("retire left the secret")
	}
	if _, err := os.Lstat(filepath.Join(s.Dir, retiredPrefix+p.Fingerprint()+".json")); err != nil {
		t.Fatal("retire dropped the public key")
	}
	if _, _, err := s.Load(ctx); !errors.Is(err, ErrNoKey) {
		t.Fatalf("after retire: %v", err)
	}
	if r := s.Retired(); len(r) != 1 || r[0].KeySha256 != p.KeySha256 {
		t.Fatalf("retired keys: %+v", r)
	}
	b, err := os.ReadFile(filepath.Join(s.Dir, "retired-"+p.Fingerprint()+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir, "retired-00000000000000000000000000000000.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if r := s.Retired(); len(r) != 1 {
		t.Fatalf("a retired-key file named for another key was listed: %+v", r)
	}
}

func TestAKeyFolderOthersCanReadIsRefused(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "records-key")
	os.Mkdir(dir, 0o755)
	if _, err := (Store{Dir: dir}).Create(context.Background(), time.Now(), bytes.NewReader(bytes.Repeat([]byte{9}, 32))); err == nil {
		t.Fatal("created a key in a folder others can read")
	}
	if _, err := os.Lstat(filepath.Join(dir, SecretName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a secret was written")
	}
}

type fakeKeychain struct {
	secret   string
	findErr  error
	added    int
	deleted  int
	addError error
}

func (f *fakeKeychain) Add(_ context.Context, s string) error {
	if f.addError != nil {
		return f.addError
	}
	f.secret = s
	f.added++
	return nil
}

func (f *fakeKeychain) Find(context.Context) (string, error) {
	if f.findErr != nil {
		return "", f.findErr
	}
	return f.secret + "\n", nil
}

func (f *fakeKeychain) Delete(context.Context) error { f.secret = ""; f.deleted++; return nil }

func TestKeychainStoreKeepsNoSecretOnDisk(t *testing.T) {
	ctx := context.Background()
	kc := &fakeKeychain{}
	s := Store{Dir: filepath.Join(t.TempDir(), "records-key"), Keychain: kc}
	p, err := s.Create(ctx, time.Now(), bytes.NewReader(bytes.Repeat([]byte{9}, 32)))
	if err != nil || p.Store != StoreKeychain {
		t.Fatalf("%+v %v", p, err)
	}
	entries, _ := os.ReadDir(s.Dir)
	if len(entries) != 1 || entries[0].Name() != PublicName {
		t.Fatalf("files beside the public key: %v", entries)
	}
	if _, _, err := s.Load(ctx); err != nil {
		t.Fatal(err)
	}
	kc.findErr = errors.New("locked")
	if _, _, err := s.Load(ctx); LoadReason(err) != ReasonKeyUnread {
		t.Fatalf("locked keychain: %v", err)
	}
	if _, _, err := (Store{Dir: s.Dir}).Load(ctx); LoadReason(err) != ReasonKeyUnread {
		t.Fatalf("a file store read a Keychain key: %v", err)
	}
	kc.findErr = nil
	if _, err := s.Retire(ctx); err != nil || kc.deleted != 1 || kc.secret != "" {
		t.Fatalf("retire left the Keychain item: %v, deleted %d", err, kc.deleted)
	}
	if _, _, err := s.Load(ctx); !errors.Is(err, ErrNoKey) {
		t.Fatalf("after retire: %v", err)
	}
	failing := Store{Dir: filepath.Join(t.TempDir(), "records-key"), Keychain: &fakeKeychain{addError: errors.New("refused")}}
	if _, err := failing.Create(ctx, time.Now(), bytes.NewReader(bytes.Repeat([]byte{9}, 32))); err == nil {
		t.Fatal("created with a refusing Keychain")
	}
	if _, err := failing.ReadPublic(); !errors.Is(err, ErrNoKey) {
		t.Fatal("a public key was written for a key the Keychain refused")
	}
}
