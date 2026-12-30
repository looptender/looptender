package control

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestAModelSwitchGrantCoversOneRequestOfOneLoop(t *testing.T) {
	was := ModelSwitchGrantDir
	grants := filepath.Join(t.TempDir(), "grants")
	ModelSwitchGrantDir = func() (string, error) { return grants, nil }
	t.Cleanup(func() { ModelSwitchGrantDir = was })
	const name = "model-switch-request.json"
	dir, other := t.TempDir(), t.TempDir()
	request := []byte("{\"id\":\"ms-example\"}\n")
	if err := ModelSwitchGranted(dir, request); !errors.Is(err, ErrModelSwitchNotGranted) {
		t.Fatal(err)
	}
	if err := IssueModelSwitch(dir, name, request); err != nil {
		t.Fatal(err)
	}
	if err := ModelSwitchGranted(dir, request); err != nil {
		t.Fatal(err)
	}
	if err := ModelSwitchGranted(other, request); !errors.Is(err, ErrModelSwitchNotGranted) {
		t.Fatalf("another loop: %v", err)
	}
	changed := []byte("{\"id\":\"ms-other\"}\n")
	if err := ModelSwitchGranted(dir, changed); !errors.Is(err, ErrModelSwitchNotGranted) {
		t.Fatalf("changed request: %v", err)
	}
	if err := ConsumeModelSwitch(dir, name, changed); err == nil {
		t.Fatal("took a request other than the one it read")
	}
	if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(b) != string(request) {
		t.Fatalf("%q %v", b, err)
	}
	if err := ConsumeModelSwitch(dir, name, request); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := ModelSwitchGranted(dir, request); !errors.Is(err, ErrModelSwitchNotGranted) {
		t.Fatalf("a used grant: %v", err)
	}
}
