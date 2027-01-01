package remote

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const auditRotateBytes = 1 << 20

type AuditEntry struct {
	Time    time.Time `json:"time"`
	Device  string    `json:"device,omitempty"`
	Key     string    `json:"key,omitempty"`
	Login   string    `json:"login,omitempty"`
	Action  string    `json:"action"`
	Loop    string    `json:"loop,omitempty"`
	Outcome string    `json:"outcome"`
	Reason  string    `json:"reason,omitempty"`

	Repeated int `json:"repeated,omitempty"`
}

type Audit struct {
	path string
	mu   sync.Mutex
}

func NewAudit(dir string) *Audit { return &Audit{path: filepath.Join(dir, AuditFile)} }

func CredentialKey(credentialID []byte) string {
	if len(credentialID) == 0 {
		return ""
	}
	sum := sha256.Sum256(credentialID)
	return hex.EncodeToString(sum[:6])
}

func (a *Audit) Append(e AuditEntry) error {
	e.Time = e.Time.UTC()
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if fi, err := os.Stat(a.path); err == nil && fi.Size() >= auditRotateBytes {
		if err := os.Rename(a.path, a.path+".1"); err != nil {
			return err
		}
	}
	f, err := snapshot.OpenRegularFile(a.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(append(b, '\n'))
	cerr := f.Close()
	if werr != nil {
		return werr
	}
	return cerr
}

func (a *Audit) Recent(n int) ([]AuditEntry, error) {
	a.mu.Lock()
	b, err := snapshot.ReadFile(a.path)
	a.mu.Unlock()
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []AuditEntry
	start := 0
	for i := 0; i <= len(b); i++ {
		if i < len(b) && b[i] != '\n' {
			continue
		}
		if i > start {
			var e AuditEntry
			if json.Unmarshal(b[start:i], &e) == nil {
				out = append(out, e)
			}
		}
		start = i + 1
	}
	if len(out) > n {
		out = out[len(out)-n:]
	}
	return out, nil
}
