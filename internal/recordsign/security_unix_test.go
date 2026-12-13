//go:build unix

package recordsign

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKeychainSecretGoesOnlyOnStandardInput(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	script := filepath.Join(dir, "security")
	os.WriteFile(script, []byte(`#!/bin/sh
printf 'argv:%s\n' "$*" >> "`+log+`"
if [ "$1" = "-i" ]; then printf 'stdin:' >> "`+log+`"; cat >> "`+log+`"; touch "`+dir+`/added"; exit 0; fi
if [ "$1" = "find-generic-password" ]; then
  [ -f "`+dir+`/added" ] || exit 44
  case "$*" in *-w*) echo 00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff;; esac
fi
exit 0
`), 0o700)
	old := securityTool
	securityTool = script
	t.Cleanup(func() { securityTool = old })
	secret := strings.Repeat("ab", 32)
	if err := (SecurityKeychain{}).Add(context.Background(), secret); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(log)
	var stdin bool
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "argv:") && strings.Contains(line, secret) {
			t.Fatalf("the secret is on a command line: %s", line)
		}
		if strings.HasPrefix(line, "stdin:add-generic-password -a device -s \"looptender lane records\" -w "+secret) {
			stdin = true
		}
	}
	if !stdin {
		t.Fatalf("the secret did not go on standard input: %s", b)
	}
	if err := (SecurityKeychain{}).Add(context.Background(), secret); err != ErrKeyExists {
		t.Fatalf("an existing item was not refused: %v", err)
	}
	got, err := (SecurityKeychain{}).Find(context.Background())
	if err != nil || strings.TrimSpace(got) != "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff" {
		t.Fatalf("find: %q %v", got, err)
	}
}
