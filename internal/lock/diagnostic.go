package lock

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// DaemonLease is an opaque cooperating-code capability, not kernel or actor
// attestation. Only a fresh exclusive AcquireNamed(Daemon) can populate it.
// Zero values, shared/HoldFile/inherited locks and unsupported identities cannot.
type DaemonLease struct {
	mu        sync.Mutex
	active    bool
	sample    LeaseSample
	held      *os.File
	directory *os.File
}

// LeaseSample is private transport evidence. Never project its identities or
// acquisition token to CLI/report output. It names no run or conversation.
type LeaseSample struct {
	Acquisition       string    `json:"acquisition"`
	LockIdentity      string    `json:"lockIdentity"`
	DirectoryIdentity string    `json:"directoryIdentity"`
	SampledAt         time.Time `json:"sampledAt"`
}

func (l *Lock) initializeDiagnostic(dir string) {
	directory, err := OpenEvidence(dir, true)
	if err != nil {
		return
	}
	id, err := nativeIdentity(l.f)
	if err != nil || !directory.Unchanged() {
		directory.Close()
		return
	}
	named, err := OpenEvidence(filepath.Join(dir, Daemon+".lock"), false)
	if err != nil {
		directory.Close()
		return
	}
	defer named.Close()
	if id != named.Identity() {
		directory.Close()
		return
	}
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		directory.Close()
		return
	}
	l.directory = directory.f // Retain directory identity for this acquisition.
	l.diagnostic = &DaemonLease{held: l.f, directory: l.directory, active: true, sample: LeaseSample{Acquisition: hex.EncodeToString(nonce[:]), LockIdentity: id, DirectoryIdentity: directory.Identity()}}
}

// DiagnosticLease never upgrades an ineligible lock, including after exec restore.
func (l *Lock) DiagnosticLease() *DaemonLease {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.diagnostic
}
func (l *Lock) RevokeDiagnostic() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.diagnostic.Revoke()
}

// Revoke is irreversible, short, and independent of transport cleanup or IO.
func (l *DaemonLease) Revoke() {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.active = false
	l.mu.Unlock()
}

// Sample linearizes while active. A delayed reply is historical sample-time
// evidence, not a claim about ownership when received or rendered.
func (l *DaemonLease) Sample() (LeaseSample, bool) {
	if l == nil {
		return LeaseSample{}, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.active {
		return LeaseSample{}, false
	}
	s := l.sample
	s.SampledAt = time.Now().UTC()
	return s, true
}
