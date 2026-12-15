package away

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const (
	PhoneScopeName    = "phone-scope.json"
	PhoneScopeVersion = 1
)

var ErrNoPhoneScope = errors.New("no phone scope is saved")

type PhoneScope struct {
	Version   int       `json:"version"`
	Scope     []string  `json:"scope"`
	Projects  []Project `json:"projects,omitempty"`
	ChangedAt time.Time `json:"changedAt"`
	By        By        `json:"by"`
}

func (p PhoneScope) Valid() bool {
	if p.Version != PhoneScopeVersion || p.ChangedAt.IsZero() || p.By.Kind != ByPerson || p.By.Check != CheckSession {
		return false
	}
	if len(p.Scope) == 0 || len(p.Scope) > MaxScopes {
		return false
	}
	r := Record{Scope: p.Scope, Projects: p.Projects}
	projects := 0
	seen := map[string]bool{}
	for _, s := range p.Scope {
		kind, name, err := ParseScope(s)
		if err != nil || seen[s] {
			return false
		}
		seen[s] = true
		if kind == ScopeProject {
			projects++
			if pr, ok := r.project(name); !ok || !keyPattern.MatchString(pr.Key) {
				return false
			}
		}
	}
	return len(p.Projects) == projects
}

func LoadPhoneScope(dir string) (*PhoneScope, error) {
	if err := checkDir(dir, false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	b, err := snapshot.ReadRecord(filepath.Join(dir, PhoneScopeName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var p PhoneScope
	if err != nil || len(b) > maxBytes || json.Unmarshal(b, &p) != nil || !p.Valid() {
		return nil, errors.New("the saved phone scope could not be read")
	}
	return &p, nil
}

func SavePhoneScope(dir string, p PhoneScope) error {
	p.Version = PhoneScopeVersion
	if !p.Valid() {
		return errors.New("refusing to save an invalid phone scope")
	}
	if err := checkDir(dir, true); err != nil {
		return err
	}
	l, err := acquire(dir)
	if err != nil {
		return err
	}
	defer l.Release()
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return snapshot.WriteFileAtomic(filepath.Join(dir, PhoneScopeName), append(b, '\n'), 0o600, true)
}

func ClearPhoneScope(dir string) error {
	if err := checkDir(dir, true); err != nil {
		return err
	}
	l, err := acquire(dir)
	if err != nil {
		return err
	}
	defer l.Release()
	err = os.Remove(filepath.Join(dir, PhoneScopeName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
