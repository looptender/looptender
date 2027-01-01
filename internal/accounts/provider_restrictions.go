package accounts

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	evdetail "github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/lock"
)

const (
	ProviderRestrictionsFileName = "provider-restrictions.json"
	providerRestrictionsSchema   = 1
	maxProviderRestrictionsBytes = 64 << 10
)

var canonicalProviderPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}$`)

func CanonicalProvider(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "":
		return ""
	case "claude", "claude-code", "claude_code", "anthropic":
		return "claude-code"
	case "codex", "openai":
		return "codex"
	case "antigravity", "agy":
		return "antigravity"
	case "cursor", "grok":
		return "cursor"
	}
	if !canonicalProviderPattern.MatchString(s) {
		return ""
	}
	return s
}

type ProviderRestriction struct {
	Provider   string           `json:"provider"`
	RecordedAt time.Time        `json:"recordedAt"`
	Loop       string           `json:"loop,omitempty"`
	Evidence   *evdetail.Detail `json:"evidence,omitempty"`
	Account    string           `json:"-"`
	Several    bool             `json:"-"`
}

type ProviderRestrictionsFile struct {
	SchemaVersion int                            `json:"schemaVersion"`
	Restrictions  map[string]ProviderRestriction `json:"restrictions"`
}

func ProviderRestrictionFor(f ProviderRestrictionsFile, provider string) (ProviderRestriction, bool) {
	prov := CanonicalProvider(provider)
	if prov == "" || f.Restrictions == nil {
		return ProviderRestriction{}, false
	}
	r, ok := f.Restrictions[prov]
	return r, ok
}

func LoadProviderRestrictions(dir string) (ProviderRestrictionsFile, error) {
	if checkDir(dir) != nil {
		return ProviderRestrictionsFile{}, ErrInvalid
	}
	raw, found, err := readHoldRecord(filepath.Join(dir, ProviderRestrictionsFileName))
	if err != nil {
		return ProviderRestrictionsFile{}, ErrInvalid
	}
	if !found {
		return ProviderRestrictionsFile{SchemaVersion: providerRestrictionsSchema, Restrictions: map[string]ProviderRestriction{}}, nil
	}
	var f ProviderRestrictionsFile
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&f) != nil || d.Decode(new(any)) != io.EOF || f.SchemaVersion != providerRestrictionsSchema || f.Restrictions == nil || len(f.Restrictions) > MaxEntries {
		return ProviderRestrictionsFile{}, ErrInvalid
	}
	for k, r := range f.Restrictions {
		prov := CanonicalProvider(k)
		if prov == "" || prov != k || CanonicalProvider(r.Provider) != k || r.RecordedAt.IsZero() {
			return ProviderRestrictionsFile{}, ErrInvalid
		}
		if r.Loop != "" && !Text(r.Loop, 120) {
			return ProviderRestrictionsFile{}, ErrInvalid
		}
		if r.Evidence != nil {
			cleaned := evdetail.Clean(*r.Evidence)
			r.Evidence = &cleaned
			f.Restrictions[k] = r
		}
	}
	nameRestrictedAccounts(dir, f)
	return f, nil
}

func RecordProviderRestriction(dir string, r ProviderRestriction) error {
	prov := CanonicalProvider(r.Provider)
	if prov == "" || r.RecordedAt.IsZero() || checkDir(dir) != nil {
		return ErrInvalid
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ErrInvalid
	}
	if checkFile(filepath.Join(dir, "provider-restrictions.lock")) != nil {
		return ErrInvalid
	}
	held, err := lock.AcquireNamed(dir, "provider-restrictions")
	if err != nil {
		return err
	}
	defer held.Release()
	f, err := LoadProviderRestrictions(dir)
	if err != nil {
		return err
	}
	r.Provider = prov
	r.RecordedAt = r.RecordedAt.UTC()
	if !Text(r.Loop, 120) {
		r.Loop = ""
	}
	if r.Evidence != nil {
		cleaned := evdetail.Clean(*r.Evidence)
		r.Evidence = &cleaned
	}
	existing, recorded := f.Restrictions[prov]
	another := recorded && existing.Account != "" && !existing.Several && r.Account != existing.Account
	if recorded {
		if !existing.RecordedAt.IsZero() {
			r.RecordedAt = existing.RecordedAt
		}
		if existing.Loop != "" {
			r.Loop = existing.Loop
		}
		if existing.Evidence != nil && (r.Evidence == nil || !decide.WiderRestriction(*existing.Evidence, *r.Evidence)) {
			r.Evidence = existing.Evidence
		}
		r.Account, r.Several = existing.Account, existing.Several || another
	}
	f.Restrictions[prov] = r
	if len(f.Restrictions) > MaxEntries {
		return ErrInvalid
	}
	if err := saveProviderRestrictions(dir, f); err != nil {
		return err
	}
	if recorded && !another {
		return nil
	}
	return saveRestrictedAccount(dir, r)
}

var ErrHoldChanged = errors.New("the hold changed since it was reviewed")

func ClearProviderRestriction(dir, provider string) (ProviderRestriction, bool, error) {
	return ClearReviewedRestriction(dir, provider, nil)
}

func ClearReviewedRestriction(dir, provider string, reviewed func(ProviderRestriction) bool) (ProviderRestriction, bool, error) {
	prov := CanonicalProvider(provider)
	if prov == "" || checkDir(dir) != nil {
		return ProviderRestriction{}, false, ErrInvalid
	}
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return ProviderRestriction{}, false, nil
	} else if err != nil {
		return ProviderRestriction{}, false, ErrInvalid
	}
	if checkFile(filepath.Join(dir, "provider-restrictions.lock")) != nil {
		return ProviderRestriction{}, false, ErrInvalid
	}
	held, err := lock.AcquireNamed(dir, "provider-restrictions")
	if err != nil {
		return ProviderRestriction{}, false, err
	}
	defer held.Release()
	f, err := LoadProviderRestrictions(dir)
	if err != nil {
		return ProviderRestriction{}, false, err
	}
	existing, ok := f.Restrictions[prov]
	if !ok {
		return ProviderRestriction{}, false, nil
	}
	if reviewed != nil && !reviewed(existing) {
		return ProviderRestriction{}, false, ErrHoldChanged
	}
	delete(f.Restrictions, prov)
	if err := saveProviderRestrictions(dir, f); err != nil {
		return ProviderRestriction{}, false, ErrInvalid
	}
	forgetRestrictedAccount(dir, prov)
	return existing, true, nil
}

type Narrowing struct {
	Found       bool
	Verdict     decide.NarrowVerdict
	Restriction ProviderRestriction
	Narrowed    bool
}

func ReviewNarrowing(dir, provider string) (Narrowing, error) {
	prov := CanonicalProvider(provider)
	if prov == "" {
		return Narrowing{}, ErrInvalid
	}
	if _, err := LoadAccountHolds(dir); err != nil {
		return Narrowing{}, ErrInvalid
	}
	f, err := LoadProviderRestrictions(dir)
	if err != nil {
		return Narrowing{}, ErrInvalid
	}
	r, found := f.Restrictions[prov]
	if !found {
		return Narrowing{}, nil
	}
	return Narrowing{Found: true, Restriction: r, Verdict: NarrowVerdictOf(r)}, nil
}

func NarrowVerdictOf(r ProviderRestriction) decide.NarrowVerdict {
	var d evdetail.Detail
	if r.Evidence != nil {
		d = *r.Evidence
	}
	return decide.NarrowRestriction(d, r.Account != "", r.Several)
}

func NarrowProviderRestriction(dir, provider, account string) (Narrowing, error) {
	return NarrowReviewedRestriction(dir, provider, account, nil)
}

func NarrowReviewedRestriction(dir, provider, account string, reviewed func(ProviderRestriction) bool) (Narrowing, error) {
	prov := CanonicalProvider(provider)
	if prov == "" || checkDir(dir) != nil {
		return Narrowing{}, ErrInvalid
	}
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return Narrowing{}, nil
	} else if err != nil {
		return Narrowing{}, ErrInvalid
	}
	if checkFile(filepath.Join(dir, "provider-restrictions.lock")) != nil {
		return Narrowing{}, ErrInvalid
	}
	held, err := lock.AcquireNamed(dir, "provider-restrictions")
	if err != nil {
		return Narrowing{}, err
	}
	defer held.Release()
	n, err := ReviewNarrowing(dir, prov)
	if err != nil || !n.Found || n.Verdict != decide.NarrowAllowed || n.Restriction.Account != account {
		return n, err
	}
	if reviewed != nil && !reviewed(n.Restriction) {
		return n, ErrHoldChanged
	}
	holds, err := LoadAccountHolds(dir)
	if err != nil {
		return n, err
	}
	if _, already := holds.Holds[account]; !already {
		if len(holds.Holds) >= MaxEntries {
			return n, ErrInvalid
		}
		if holds.Holds == nil {
			holds.Holds = map[string]AccountHold{}
		}
		r := n.Restriction
		holds.Holds[account] = AccountHold{Account: account, Provider: prov, RecordedAt: r.RecordedAt, Loop: r.Loop, Evidence: r.Evidence, SetBy: HoldSetByPerson}
		if err := saveAccountHolds(dir, holds); err != nil {
			return n, err
		}
	}
	f, err := LoadProviderRestrictions(dir)
	if err != nil {
		return n, err
	}
	delete(f.Restrictions, prov)
	if err := saveProviderRestrictions(dir, f); err != nil {
		return n, err
	}
	forgetRestrictedAccount(dir, prov)
	n.Narrowed = true
	return n, nil
}

func saveProviderRestrictions(dir string, f ProviderRestrictionsFile) error {
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil || len(raw) > maxProviderRestrictionsBytes {
		return ErrInvalid
	}
	return control.WritePrivateFile(filepath.Join(dir, ProviderRestrictionsFileName), append(raw, '\n'))
}
