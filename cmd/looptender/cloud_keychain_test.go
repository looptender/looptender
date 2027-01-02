package main

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/cloud"
)

type cloudToolExit int

func (e cloudToolExit) Error() string { return fmt.Sprintf("exit status %d", int(e)) }
func (e cloudToolExit) ExitCode() int { return int(e) }

func TestCloudCommandsSayWhenTheKeychainCannotBeRead(t *testing.T) {
	r := newCloudRig(t)
	r.connected(t, true, cloud.MaskCounts)
	before := r.settings(t)
	cloudSecretsFor = func(string) cloud.SecretStore {
		return cloud.KeychainStore{Account: "device", Run: func(context.Context, string, ...string) (string, error) {
			return "", fmt.Errorf("keychain: %w", cloudToolExit(51))
		}}
	}
	const locked = "the keychain may be locked"
	if code, out, _ := r.run(t, "status"); code != exitOK || !strings.Contains(out, "could not be checked") || !strings.Contains(out, locked) {
		t.Errorf("status: code %d, output %q", code, out)
	}
	for _, args := range [][]string{{"on"}, {"masking", "names"}} {
		code, out, errs := r.run(t, args...)
		if code != exitFailed || !strings.Contains(errs, locked) || strings.Contains(errs, "not connected") {
			t.Errorf("%v: code %d, output %q, errors %q", args, code, out, errs)
		}
	}
	if after := r.settings(t); after != before {
		t.Errorf("settings changed by a refused command: %+v", after)
	}
	if code, out, _ := r.run(t, "off"); code != exitOK || !strings.Contains(out, locked) {
		t.Errorf("off: code %d, output %q", code, out)
	}
	if r.settings(t).Enabled {
		t.Error("off left sending on")
	}
	if code, out, errs := r.run(t, "disconnect"); code != exitFailed || !strings.Contains(errs, locked) {
		t.Errorf("disconnect: code %d, output %q, errors %q", code, out, errs)
	}
}
