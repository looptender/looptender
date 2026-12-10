package accounts

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

const UsageRefreshName = "usage-refresh.json"

const MaxUsageReads = 64

const (
	UsageReadReported = "reported"
	UsageReadFailed   = "failed"
)

type UsageRefresh struct {
	SchemaVersion int                 `json:"schemaVersion"`
	Off           bool                `json:"off,omitempty"`
	AccountsOff   []string            `json:"accountsOff"`
	Granted       []UsageDefaultGrant `json:"granted"`
	Stopped       []UsageStopped      `json:"stopped"`
	Reads         []UsageRead         `json:"reads"`
}

type UsageDefaultGrant struct {
	ID    string `json:"id"`
	Grant string `json:"grant"`
}

type UsageStopped struct {
	ID     string    `json:"id"`
	Grant  string    `json:"grant"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

type UsageRead struct {
	At      time.Time `json:"at"`
	ID      string    `json:"id"`
	Default bool      `json:"default,omitempty"`
	Outcome string    `json:"outcome"`
	Reason  string    `json:"reason,omitempty"`
}

func validUsageReason(s string) bool {
	if len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z') && r != '_' {
			return false
		}
	}
	return true
}

func validUsageRefresh(f UsageRefresh) bool {
	if f.SchemaVersion != 1 || f.AccountsOff == nil || f.Granted == nil || f.Stopped == nil || f.Reads == nil ||
		len(f.AccountsOff) > MaxEntries || len(f.Granted) > MaxEntries || len(f.Stopped) > MaxEntries || len(f.Reads) > MaxUsageReads {
		return false
	}
	seen := map[string]bool{}
	for _, id := range f.AccountsOff {
		if !validToken(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	seen = map[string]bool{}
	for _, g := range f.Granted {
		if !validToken(g.ID) || !validToken(g.Grant) || seen[g.ID] {
			return false
		}
		seen[g.ID] = true
	}
	seen = map[string]bool{}
	for _, s := range f.Stopped {
		if !validToken(s.ID) || !validToken(s.Grant) || s.Reason == "" || !validUsageReason(s.Reason) || s.At.IsZero() || seen[s.ID] {
			return false
		}
		seen[s.ID] = true
	}
	for _, r := range f.Reads {
		if r.At.IsZero() || !validToken(r.ID) || !validUsageReason(r.Reason) ||
			(r.Outcome != UsageReadReported && r.Outcome != UsageReadFailed) || (r.Outcome == UsageReadReported) != (r.Reason == "") {
			return false
		}
	}
	return true
}

func emptyUsageRefresh() UsageRefresh {
	return UsageRefresh{SchemaVersion: 1, AccountsOff: []string{}, Granted: []UsageDefaultGrant{}, Stopped: []UsageStopped{}, Reads: []UsageRead{}}
}

func LoadUsageRefresh(dir string) (UsageRefresh, error) {
	empty := emptyUsageRefresh()
	if checkDir(dir) != nil {
		return empty, ErrInvalid
	}
	path := filepath.Join(dir, UsageRefreshName)
	st, err := snapshot.LstatRecord(path)
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	if err != nil || !config.PrivateFile(st) || st.Mode()&os.ModeSymlink != 0 || st.Size() > MaxBytes {
		return empty, ErrInvalid
	}
	f, err := snapshot.OpenRecord(path)
	if err != nil {
		return empty, ErrInvalid
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err != nil || len(raw) > MaxBytes {
		return empty, ErrInvalid
	}
	var out UsageRefresh
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if !QuotaJSONUnique(raw) || !quotaCanonicalFields(raw, reflect.TypeOf(out)) || d.Decode(&out) != nil || d.Decode(new(any)) != io.EOF || !validUsageRefresh(out) {
		return empty, ErrInvalid
	}
	return out, nil
}

func UpdateUsageRefresh(dir string, fn func(*UsageRefresh) error) error {
	if checkDir(dir) != nil || checkFile(filepath.Join(dir, "usage-refresh.lock")) != nil {
		return ErrInvalid
	}
	held, err := lock.AcquireNamed(dir, "usage-refresh")
	if err != nil {
		return err
	}
	defer held.Release()
	f, err := LoadUsageRefresh(dir)
	if err != nil {
		return err
	}
	if err = fn(&f); err != nil {
		return err
	}
	if n := len(f.Reads) - MaxUsageReads; n > 0 {
		f.Reads = append([]UsageRead(nil), f.Reads[n:]...)
	}
	if !validUsageRefresh(f) {
		return ErrInvalid
	}
	raw, err := json.Marshal(f)
	if err != nil || len(raw) > MaxBytes {
		return ErrInvalid
	}
	return control.WritePrivateFile(filepath.Join(dir, UsageRefreshName), append(raw, '\n'))
}

func ReplaceUsageRefreshOff(dir string) error {
	if checkDir(dir) != nil || checkFile(filepath.Join(dir, "usage-refresh.lock")) != nil {
		return ErrInvalid
	}
	held, err := lock.AcquireNamed(dir, "usage-refresh")
	if err != nil {
		return err
	}
	defer held.Release()
	f := emptyUsageRefresh()
	f.Off = true
	raw, err := json.Marshal(f)
	if err != nil {
		return ErrInvalid
	}
	return control.WritePrivateFile(filepath.Join(dir, UsageRefreshName), append(raw, '\n'))
}

func (f UsageRefresh) DefaultGrant(id, grant string) bool {
	for _, g := range f.Granted {
		if g.ID == id {
			return g.Grant == grant
		}
	}
	return false
}

func (f UsageRefresh) AccountOff(id string) bool {
	for _, x := range f.AccountsOff {
		if x == id {
			return true
		}
	}
	return false
}

func (f UsageRefresh) StoppedFor(id, grant string) (UsageStopped, bool) {
	for _, s := range f.Stopped {
		if s.ID == id && s.Grant == grant {
			return s, true
		}
	}
	return UsageStopped{}, false
}
