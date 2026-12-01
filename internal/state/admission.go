package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

// AdmissionFileName holds the deferral of new provider work by this
// computer's load, while the loop's checks defer it. It is its own record,
// not a field of state.json, so adding it changes no state format and an
// older build neither reads nor rewrites it. It is removed by the first check
// that admits work again. Nothing decides on it: it is what status, the
// panel and the menu say.
const AdmissionFileName = "admission.json"

const maxAdmissionBytes = 16 << 10

// Deferral is new provider work deferred by this computer's load.
type Deferral struct {
	// Since is the first check of this deferral; CheckedAt the latest.
	Since     time.Time `json:"since"`
	CheckedAt time.Time `json:"checkedAt"`
	Level     string    `json:"level"`
	Load1     float64   `json:"load1"`
	Cores     int       `json:"cores"`
	PerCore   float64   `json:"perCore"`
	DeferAt   string    `json:"deferAt"`
	Reason    string    `json:"reason"`
}

// LoadDeferral reads the record; nil, nil when there is none.
func LoadDeferral(stateDir string) (*Deferral, error) {
	r, err := snapshot.OpenRecord(filepath.Join(stateDir, AdmissionFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(r, maxAdmissionBytes+1))
	r.Close()
	if err != nil {
		return nil, err
	}
	if len(b) > maxAdmissionBytes {
		return nil, fmt.Errorf("%s: too large", AdmissionFileName)
	}
	var d Deferral
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, fmt.Errorf("%s: %w", AdmissionFileName, err)
	}
	return &d, nil
}

// SaveDeferral replaces the record, or removes it when d is nil.
func SaveDeferral(stateDir string, d *Deferral) error {
	path := filepath.Join(stateDir, AdmissionFileName)
	if d == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(stateDir, "."+AdmissionFileName+"-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := snapshot.Write(tmp, append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return snapshot.Replace(name, path)
}
