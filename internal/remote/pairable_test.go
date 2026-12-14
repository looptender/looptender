package remote

import (
	"errors"
	"testing"

	"github.com/looptender/looptender/internal/remote/remotetest"
)

func openWith(dir string, canPair bool) error {
	_, err := New(Options{Dir: dir, Settings: Settings{Version: 1, Enabled: true, Transport: TransportNode, Host: testHost, AllowedLogins: []string{phone.Login}}, CanPair: canPair})
	return err
}

func TestListWithoutPairingIsRefused(t *testing.T) {
	s, _, dir := newTestService(t)
	if err := openWith(dir, false); err != nil {
		t.Fatalf("a missing list was refused: %v", err)
	}
	pair(t, s, remotetest.New(t, testHost), "Example phone")
	d := pair(t, s, remotetest.New(t, testHost), "Example tablet")

	if err := openWith(dir, false); !errors.Is(err, ErrListWithoutPairing) {
		t.Fatalf("a list with active devices on a build that cannot pair: %v", err)
	}
	if err := openWith(dir, true); err != nil {
		t.Fatalf("a build that can pair refused the list: %v", err)
	}

	if err := s.Revoke(d.ID, phone); err != nil {
		t.Fatal(err)
	}
	if err := openWith(dir, false); !errors.Is(err, ErrListWithoutPairing) {
		t.Fatalf("one active device left was accepted: %v", err)
	}
	for _, x := range s.List() {
		if x.Active() {
			if err := s.Revoke(x.ID, phone); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := openWith(dir, false); err != nil {
		t.Fatalf("a list with every device revoked was refused: %v", err)
	}
}

func TestCheckPairable(t *testing.T) {
	if err := CheckPairable(Devices{}, false); err != nil {
		t.Fatal(err)
	}
	active := Devices{Devices: []Device{{ID: "example1"}}}
	if err := CheckPairable(active, true); err != nil {
		t.Fatal(err)
	}
	if err := CheckPairable(active, false); !errors.Is(err, ErrListWithoutPairing) {
		t.Fatalf("got %v", err)
	}
}
