package cloud

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

type toolExit int

func (e toolExit) Error() string { return fmt.Sprintf("exit status %d", int(e)) }
func (e toolExit) ExitCode() int { return int(e) }

func TestKeychainFailureIsNotAMissingItem(t *testing.T) {
	store := func(code int) KeychainStore {
		return KeychainStore{Account: "device", Run: func(context.Context, string, ...string) (string, error) {
			return "", fmt.Errorf("keychain: %w", toolExit(code))
		}}
	}
	if _, err := store(44).Load(); !errors.Is(err, ErrNoSecrets) {
		t.Errorf("load of a missing item: %v", err)
	}
	if err := store(44).Delete(); err != nil {
		t.Errorf("delete of a missing item: %v", err)
	}
	if _, err := store(51).Load(); err == nil || errors.Is(err, ErrNoSecrets) {
		t.Errorf("load from an unreadable keychain: %v", err)
	}
	if err := store(51).Delete(); err == nil {
		t.Error("delete from an unreadable keychain reported success")
	}
}
