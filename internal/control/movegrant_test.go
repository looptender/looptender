package control

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func grantWorld(t *testing.T) (string, string) {
	t.Helper()
	base := t.TempDir()
	grants := filepath.Join(base, "move-grants")
	old := MoveGrantDir
	MoveGrantDir = func() (string, error) { return grants, nil }
	t.Cleanup(func() { MoveGrantDir = old })
	stateDir := filepath.Join(base, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	return stateDir, grants
}

func TestAnIssuedMoveIsClaimedOnceAndOnlyAsIssued(t *testing.T) {
	at := time.Date(2030, 3, 4, 12, 0, 0, 0, time.UTC)
	req := MoveRequest{ID: "move-example", Route: "example-codex", From: "primary", RequestedAt: at}
	for _, c := range []struct {
		name  string
		claim MoveRequest
		now   time.Time
		want  error
	}{
		{"as issued", req, at.Add(time.Minute), nil},
		{"another id", MoveRequest{ID: "move-other", Route: req.Route, From: req.From, RequestedAt: at}, at.Add(time.Minute), ErrMoveNotIssued},
		{"another route", MoveRequest{ID: req.ID, Route: "example-other", From: req.From, RequestedAt: at}, at.Add(time.Minute), ErrMoveNotIssued},
		{"another from", MoveRequest{ID: req.ID, Route: req.Route, From: "example-other", RequestedAt: at}, at.Add(time.Minute), ErrMoveNotIssued},
		{"a later requestedAt", MoveRequest{ID: req.ID, Route: req.Route, From: req.From, RequestedAt: at.Add(time.Hour)}, at.Add(time.Minute), ErrMoveNotIssued},
		{"past the expiry Studio set", req, at.Add(30 * time.Minute), ErrMoveGrantExpiry},
		{"before it was issued", req, at.Add(-time.Second), ErrMoveGrantExpiry},
	} {
		t.Run(c.name, func(t *testing.T) {
			stateDir, _ := grantWorld(t)
			if err := IssueMove(stateDir, req, 30*time.Minute); err != nil {
				t.Fatal(err)
			}
			if m, err := LoadMove(stateDir); err != nil || m == nil || *m != req {
				t.Fatalf("request = %+v, %v", m, err)
			}
			if err := ClaimMoveGrant(stateDir, c.claim, c.now); !errors.Is(err, c.want) {
				t.Fatalf("claim = %v, want %v", err, c.want)
			}
			if c.want == nil {
				if err := ClaimMoveGrant(stateDir, c.claim, c.now); !errors.Is(err, ErrMoveNotIssued) {
					t.Fatalf("a claimed grant was claimed again: %v", err)
				}
			}
		})
	}
}

func TestAMoveWithNoGrantOrAnotherLoopsGrantIsNotIssued(t *testing.T) {
	at := time.Date(2030, 3, 4, 12, 0, 0, 0, time.UTC)
	req := MoveRequest{ID: "move-example", Route: "example-codex", From: "primary", RequestedAt: at}
	stateDir, _ := grantWorld(t)
	if err := ClaimMoveGrant(stateDir, req, at); !errors.Is(err, ErrMoveNotIssued) {
		t.Fatalf("no grant directory: %v", err)
	}
	other := filepath.Join(filepath.Dir(stateDir), "other-state")
	os.MkdirAll(other, 0o700)
	if err := IssueMove(other, req, 30*time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := SaveMove(stateDir, req); err != nil {
		t.Fatal(err)
	}
	if err := ClaimMoveGrant(stateDir, req, at.Add(time.Minute)); !errors.Is(err, ErrMoveNotIssued) {
		t.Fatalf("another loop's grant was accepted: %v", err)
	}
	if err := ClaimMoveGrant(other, req, at.Add(time.Minute)); err != nil {
		t.Fatalf("the other loop's own grant: %v", err)
	}
}

func TestMoveGrantsArePrivateAndWithdrawn(t *testing.T) {
	at := time.Date(2030, 3, 4, 12, 0, 0, 0, time.UTC)
	req := MoveRequest{ID: "move-example", Route: "example-codex", From: "primary", RequestedAt: at}
	stateDir, grants := grantWorld(t)
	if err := IssueMove(stateDir, req, 30*time.Minute); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(grants)
		if err != nil || info.Mode().Perm() != 0o700 {
			t.Fatalf("grant directory mode = %v, %v", info, err)
		}
		entries, _ := os.ReadDir(grants)
		if len(entries) != 1 {
			t.Fatalf("grants = %v", entries)
		}
		if fi, _ := entries[0].Info(); fi.Mode().Perm() != 0o600 {
			t.Fatalf("grant mode = %v", fi.Mode())
		}
		os.Chmod(grants, 0o755)
		if err := ClaimMoveGrant(stateDir, req, at.Add(time.Minute)); err == nil || errors.Is(err, ErrMoveNotIssued) {
			t.Fatalf("a shared grant directory was trusted: %v", err)
		}
		os.Chmod(grants, 0o700)
	}
	if err := WithdrawMove(stateDir, req.ID); err != nil {
		t.Fatal(err)
	}
	if m, _ := LoadMove(stateDir); m != nil {
		t.Fatalf("request left after withdrawal: %+v", m)
	}
	if err := ClaimMoveGrant(stateDir, req, at.Add(time.Minute)); !errors.Is(err, ErrMoveNotIssued) {
		t.Fatalf("grant left after withdrawal: %v", err)
	}
}

func TestRenewingPersonThreadsResetsTheCountAndReplacesACorruptFile(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2030, 3, 4, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		if err := CountPersonThread(dir, 1, at); err != nil {
			t.Fatal(err)
		}
	}
	p, err := RenewPersonThreads(dir, at.Add(time.Hour))
	if err != nil || p.Created != 0 || p.Renewals != 1 || !p.RenewedAt.Equal(at.Add(time.Hour)) || !p.LastAt.Equal(at) {
		t.Fatalf("renewed = %+v, %v", p, err)
	}
	os.WriteFile(filepath.Join(dir, PersonThreadsFileName), []byte("{broken"), 0o600)
	if _, err := LoadPersonThreads(dir); err == nil {
		t.Fatal("a corrupt count was read")
	}
	if err := CountPersonThread(dir, 1, at); err == nil {
		t.Fatal("a corrupt count was counted on")
	}
	if p, err := RenewPersonThreads(dir, at.Add(2*time.Hour)); err != nil || p.Created != 0 || p.Renewals != 1 {
		t.Fatalf("renewing a corrupt count = %+v, %v", p, err)
	}
	if p, err := LoadPersonThreads(dir); err != nil || p.Created != 0 {
		t.Fatalf("after renewal = %+v, %v", p, err)
	}
}
