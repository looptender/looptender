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

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	evdetail "github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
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
	p := filepath.Join(dir, ProviderRestrictionsFileName)
	st, err := snapshot.LstatRecord(p)
	if errors.Is(err, os.ErrNotExist) {
		return ProviderRestrictionsFile{SchemaVersion: providerRestrictionsSchema, Restrictions: map[string]ProviderRestriction{}}, nil
	}
	if err != nil || !config.PrivateFile(st) || st.Mode()&os.ModeSymlink != 0 || st.Size() > maxProviderRestrictionsBytes {
		return ProviderRestrictionsFile{}, ErrInvalid
	}
	opened, err := snapshot.OpenRecord(p)
	if err != nil {
		return ProviderRestrictionsFile{}, ErrInvalid
	}
	defer opened.Close()
	info, err := opened.Stat()
	if err != nil || !config.PrivateFile(info) || info.Size() > maxProviderRestrictionsBytes {
		return ProviderRestrictionsFile{}, ErrInvalid
	}
	raw, err := io.ReadAll(io.LimitReader(opened, maxProviderRestrictionsBytes+1))
	if err != nil || len(raw) > maxProviderRestrictionsBytes {
		return ProviderRestrictionsFile{}, ErrInvalid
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
	if existing, ok := f.Restrictions[prov]; ok {
		if !existing.RecordedAt.IsZero() {
			r.RecordedAt = existing.RecordedAt
		}
		if existing.Loop != "" {
			r.Loop = existing.Loop
		}
		if existing.Evidence != nil {
			r.Evidence = existing.Evidence
		}
	}
	f.Restrictions[prov] = r
	if len(f.Restrictions) > MaxEntries {
		return ErrInvalid
	}
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil || len(raw) > maxProviderRestrictionsBytes {
		return ErrInvalid
	}
	return control.WritePrivateFile(filepath.Join(dir, ProviderRestrictionsFileName), append(raw, '\n'))
}

func ClearProviderRestriction(dir, provider string) (ProviderRestriction, bool, error) {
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
	delete(f.Restrictions, prov)
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil || len(raw) > maxProviderRestrictionsBytes {
		return ProviderRestriction{}, false, ErrInvalid
	}
	if err := control.WritePrivateFile(filepath.Join(dir, ProviderRestrictionsFileName), append(raw, '\n')); err != nil {
		return ProviderRestriction{}, false, ErrInvalid
	}
	return existing, true, nil
}
