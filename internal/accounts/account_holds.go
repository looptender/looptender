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
	"github.com/looptender/looptender/internal/snapshot"
)

const (
	AccountHoldsFileName = "account-holds.json"
	accountHoldsSchema   = 1
)

type RestrictedAccount struct {
	Account    string    `json:"account"`
	RecordedAt time.Time `json:"recordedAt"`
}

type AccountHoldsFile struct {
	SchemaVersion      int                          `json:"schemaVersion"`
	RestrictedAccounts map[string]RestrictedAccount `json:"restrictedAccounts,omitempty"`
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
	if d.Decode(&f) != nil || d.Decode(new(any)) != io.EOF || f.SchemaVersion != accountHoldsSchema || len(f.RestrictedAccounts) > MaxEntries {
		return AccountHoldsFile{}, ErrInvalid
	}
	for provider, r := range f.RestrictedAccounts {
		if provider == "" || CanonicalProvider(provider) != provider || !config.ValidAccountID(r.Account) || r.RecordedAt.IsZero() {
			return AccountHoldsFile{}, ErrInvalid
		}
	}
	return f, nil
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
			r.Account = a.Account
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
	f.RestrictedAccounts[r.Provider] = RestrictedAccount{Account: r.Account, RecordedAt: r.RecordedAt}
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
