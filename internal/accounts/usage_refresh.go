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

// UsageRefreshName is the record of usage updates that are on by default:
// the device switch, the accounts a person turned off, which polling grants
// were issued by default rather than by a person, the accounts whose default
// updates stopped after failures, and the last automatic reads. It is its
// own file so that usage-polling.json keeps the layout an earlier build
// reads; an earlier build neither reads nor writes this one. Nothing in it
// is read by a supervision decision.
const UsageRefreshName = "usage-refresh.json"

// MaxUsageReads bounds the automatic reads kept for a person to see.
const MaxUsageReads = 64

// Outcomes of an automatic read.
const (
	UsageReadReported = "reported"
	UsageReadFailed   = "failed"
)

// UsageRefresh is the file's content.
type UsageRefresh struct {
	SchemaVersion int `json:"schemaVersion"`
	// Off turns default usage updates off for this device. Grants a person
	// made themselves are not affected.
	Off bool `json:"off,omitempty"`
	// AccountsOff are the catalog IDs a person turned updates off for.
	AccountsOff []string `json:"accountsOff"`
	// Granted names the polling grants issued by default, by catalog ID and
	// the grant's own token: a grant not listed here was made by a person.
	Granted []UsageDefaultGrant `json:"granted"`
	// Stopped are default grants whose reads stopped after failures, until a
	// person turns updates on again or the selection changes.
	Stopped []UsageStopped `json:"stopped"`
	// Reads are the last automatic reads, oldest first.
	Reads []UsageRead `json:"reads"`
}

type UsageDefaultGrant struct {
	ID    string `json:"id"`
	Grant string `json:"grant"`
}

// UsageStopped records why default updates stopped for one grant. Reason is
// a fixed local code, never provider text.
type UsageStopped struct {
	ID     string    `json:"id"`
	Grant  string    `json:"grant"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

// UsageRead is one automatic read: when, for which catalog ID, by which kind
// of grant, and how it ended. Reason is a fixed local code, empty on success.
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

// LoadUsageRefresh reads the record. A missing file is the empty record:
// default updates on, nothing turned off. A file that is unsafe, oversized,
// malformed or of another version is ErrInvalid, and a caller then grants
// and reads nothing by default.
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

// UpdateUsageRefresh changes the record under its own lock. Reads beyond
// MaxUsageReads are dropped oldest first before it is saved.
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

// ReplaceUsageRefreshOff replaces the record, whatever it holds and whether
// or not it can be read, with a new one that says default updates are off
// for this device and nothing else. It is the way out of a record that
// cannot be read: the person's intent, off, is kept; everything else the old
// record said is gone.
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

// DefaultGrant reports whether grant is the default grant on record for id.
func (f UsageRefresh) DefaultGrant(id, grant string) bool {
	for _, g := range f.Granted {
		if g.ID == id {
			return g.Grant == grant
		}
	}
	return false
}

// AccountOff reports whether a person turned updates off for id.
func (f UsageRefresh) AccountOff(id string) bool {
	for _, x := range f.AccountsOff {
		if x == id {
			return true
		}
	}
	return false
}

// StoppedFor returns why default updates stopped for this grant, if they did.
func (f UsageRefresh) StoppedFor(id, grant string) (UsageStopped, bool) {
	for _, s := range f.Stopped {
		if s.ID == id && s.Grant == grant {
			return s, true
		}
	}
	return UsageStopped{}, false
}
