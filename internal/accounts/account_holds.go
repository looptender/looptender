package accounts

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	evdetail "github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

const (
	AccountHoldsFileName = "account-holds.json"
	accountHoldsSchema   = 1
)

type RestrictedAccount struct {
	Account    string    `json:"account"`
	RecordedAt time.Time `json:"recordedAt"`
	Several    bool      `json:"several,omitempty"`
}

const (
	HoldSetBySignal = "signal"
	HoldSetByPerson = "person"
)

type AccountHold struct {
	Account    string           `json:"account"`
	Provider   string           `json:"provider,omitempty"`
	RecordedAt time.Time        `json:"recordedAt"`
	Loop       string           `json:"loop,omitempty"`
	Evidence   *evdetail.Detail `json:"evidence,omitempty"`
	SetBy      string           `json:"setBy"`
}

type AccountHoldsFile struct {
	SchemaVersion      int                          `json:"schemaVersion"`
	RestrictedAccounts map[string]RestrictedAccount `json:"restrictedAccounts,omitempty"`
	Holds              map[string]AccountHold       `json:"holds,omitempty"`
}

func readHoldRecord(path string) (raw []byte, found bool, err error) {
	st, err := snapshot.LstatRecord(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil || !config.PrivateFile(st) || st.Mode()&os.ModeSymlink != 0 || st.Size() > maxProviderRestrictionsBytes {
		return nil, false, ErrInvalid
	}
	opened, err := snapshot.OpenRecord(path)
	if err != nil {
		return nil, false, ErrInvalid
	}
	defer opened.Close()
	info, err := opened.Stat()
	if err != nil || !config.PrivateFile(info) || info.Size() > maxProviderRestrictionsBytes {
		return nil, false, ErrInvalid
	}
	raw, err = io.ReadAll(io.LimitReader(opened, maxProviderRestrictionsBytes+1))
	if err != nil || len(raw) > maxProviderRestrictionsBytes {
		return nil, false, ErrInvalid
	}
	return raw, true, nil
}

func LoadAccountHolds(dir string) (AccountHoldsFile, error) {
	if checkDir(dir) != nil {
		return AccountHoldsFile{}, ErrInvalid
	}
	raw, found, err := readHoldRecord(filepath.Join(dir, AccountHoldsFileName))
	if err != nil {
		return AccountHoldsFile{}, ErrInvalid
	}
	if !found {
		return AccountHoldsFile{SchemaVersion: accountHoldsSchema}, nil
	}
	var f AccountHoldsFile
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&f) != nil || d.Decode(new(any)) != io.EOF || f.SchemaVersion != accountHoldsSchema || len(f.RestrictedAccounts) > MaxEntries || len(f.Holds) > MaxEntries {
		return AccountHoldsFile{}, ErrInvalid
	}
	for provider, r := range f.RestrictedAccounts {
		if provider == "" || CanonicalProvider(provider) != provider || !config.ValidAccountID(r.Account) || r.RecordedAt.IsZero() {
			return AccountHoldsFile{}, ErrInvalid
		}
	}
	for id, h := range f.Holds {
		if h.Account != id || !validAccountHold(h) {
			return AccountHoldsFile{}, ErrInvalid
		}
		if h.Evidence != nil {
			cleaned := evdetail.Clean(*h.Evidence)
			h.Evidence = &cleaned
			f.Holds[id] = h
		}
	}
	return f, nil
}

func validAccountHold(h AccountHold) bool {
	return config.ValidAccountID(h.Account) && CanonicalProvider(h.Provider) == h.Provider && !h.RecordedAt.IsZero() &&
		(h.Loop == "" || Text(h.Loop, 120)) && (h.SetBy == HoldSetBySignal || h.SetBy == HoldSetByPerson)
}

func RecordAccountHold(dir string, h AccountHold) error {
	h.Provider = CanonicalProvider(h.Provider)
	h.RecordedAt = h.RecordedAt.UTC()
	if !Text(h.Loop, 120) {
		h.Loop = ""
	}
	if h.Evidence != nil {
		cleaned := evdetail.Clean(*h.Evidence)
		h.Evidence = &cleaned
	}
	if !validAccountHold(h) || checkDir(dir) != nil || os.MkdirAll(dir, 0o700) != nil {
		return ErrInvalid
	}
	return updateAccountHolds(dir, func(f *AccountHoldsFile) (bool, error) {
		if _, held := f.Holds[h.Account]; held {
			return false, nil
		}
		if len(f.Holds) >= MaxEntries {
			return false, ErrInvalid
		}
		if f.Holds == nil {
			f.Holds = map[string]AccountHold{}
		}
		f.Holds[h.Account] = h
		return true, nil
	})
}

func ClearAccountHold(dir, account string) (removed AccountHold, cleared bool, err error) {
	return ClearReviewedHold(dir, account, nil)
}

func ClearReviewedHold(dir, account string, reviewed func(AccountHold) bool) (removed AccountHold, cleared bool, err error) {
	if !config.ValidAccountID(account) || checkDir(dir) != nil {
		return AccountHold{}, false, ErrInvalid
	}
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return AccountHold{}, false, nil
	} else if err != nil {
		return AccountHold{}, false, ErrInvalid
	}
	err = updateAccountHolds(dir, func(f *AccountHoldsFile) (bool, error) {
		removed, cleared = f.Holds[account]
		if cleared && reviewed != nil && !reviewed(removed) {
			return false, ErrHoldChanged
		}
		delete(f.Holds, account)
		return cleared, nil
	})
	if err != nil {
		return AccountHold{}, false, err
	}
	return removed, cleared, nil
}

func updateAccountHolds(dir string, change func(*AccountHoldsFile) (bool, error)) error {
	if checkFile(filepath.Join(dir, "provider-restrictions.lock")) != nil {
		return ErrInvalid
	}
	held, err := lock.AcquireNamed(dir, "provider-restrictions")
	if err != nil {
		return err
	}
	defer held.Release()
	f, err := LoadAccountHolds(dir)
	if err != nil {
		return err
	}
	changed, err := change(&f)
	if err != nil || !changed {
		return err
	}
	return saveAccountHolds(dir, f)
}

func saveAccountHolds(dir string, f AccountHoldsFile) error {
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil || len(raw) > maxProviderRestrictionsBytes {
		return ErrInvalid
	}
	return control.WritePrivateFile(filepath.Join(dir, AccountHoldsFileName), append(raw, '\n'))
}

func nameRestrictedAccounts(dir string, f ProviderRestrictionsFile) {
	if len(f.Restrictions) == 0 {
		return
	}
	holds, err := LoadAccountHolds(dir)
	if err != nil {
		return
	}
	for provider, r := range f.Restrictions {
		if a, ok := holds.RestrictedAccounts[provider]; ok && a.RecordedAt.Equal(r.RecordedAt) {
			r.Account, r.Several = a.Account, a.Several
			f.Restrictions[provider] = r
		}
	}
}

func saveRestrictedAccount(dir string, r ProviderRestriction) error {
	if !config.ValidAccountID(r.Account) {
		return nil
	}
	f, err := LoadAccountHolds(dir)
	if err != nil {
		return err
	}
	if f.RestrictedAccounts == nil {
		f.RestrictedAccounts = map[string]RestrictedAccount{}
	}
	f.RestrictedAccounts[r.Provider] = RestrictedAccount{Account: r.Account, RecordedAt: r.RecordedAt, Several: r.Several}
	return saveAccountHolds(dir, f)
}

func forgetRestrictedAccount(dir, provider string) {
	f, err := LoadAccountHolds(dir)
	if err != nil {
		return
	}
	if _, ok := f.RestrictedAccounts[provider]; !ok {
		return
	}
	delete(f.RestrictedAccounts, provider)
	_ = saveAccountHolds(dir, f)
}
