package pointer

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const (
	KeyBaseURL    = "ANTHROPIC_BASE_URL"
	KeyHeaders    = "ANTHROPIC_CUSTOM_HEADERS"
	KeyFirstParty = "_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL"
	KeyTrust      = "NODE_EXTRA_CA_CERTS"
)

const SecretHeader = "X-Looptender-Client"

const Unpointed = "unpointed"

const ProviderURL = "https://api.anthropic.com"

var ErrForeign = errors.New("the settings already send this session somewhere else")

var ErrOwnTrust = fmt.Errorf("%w: they already set %s, which has room for one certificate file, and switching needs it for the router's own. Remove %s from the env block of that file by hand, then turn switching on again; you can put it back after turning switching off", ErrForeign, KeyTrust, KeyTrust)

var ErrChanged = errors.New("the pointer in the settings is not the one that was written")

var ErrSettings = errors.New("the settings are not a JSON object")

type Pointer struct {
	BaseURL   string
	Secret    string
	TrustFile string
	Codex     bool
}

type Record struct {
	Kind           string `json:"kind,omitempty"`
	Original       []byte `json:"original,omitempty"`
	OriginalDigest string `json:"originalDigest,omitempty"`
	Inserted       []Cut  `json:"inserted,omitempty"`
	Absent         bool   `json:"absent,omitempty"`
	Written        string `json:"written"`
	Pointed        string `json:"pointed,omitempty"`
	BaseURL        string `json:"baseUrl"`
	TrustFile      string `json:"trustFile,omitempty"`
	SecretDigest   string `json:"secretDigest"`
	HadEnv         bool   `json:"hadEnv,omitempty"`
	Unpointed      bool   `json:"unpointed,omitempty"`
}

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (rec Record) untouched(settings []byte) bool {
	d := digest(settings)
	return d == rec.Written || d == rec.Pointed
}

func quoted(s string) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.Encode(s)
	return bytes.TrimRight(buf.Bytes(), "\n")
}

func env(settings []byte) (top, at int, err error) {
	if !json.Valid(settings) {
		return 0, 0, ErrSettings
	}
	top = skipSpace(settings, 0)
	if top >= len(settings) || settings[top] != '{' {
		return 0, 0, ErrSettings
	}
	m, ok, err := find(settings, top, "env")
	if err != nil {
		return 0, 0, ErrSettings
	}
	if !ok {
		return top, -1, nil
	}
	if settings[m.valStart] != '{' {
		return 0, 0, ErrSettings
	}
	return top, m.valStart, nil
}

func value(settings []byte, at int, key string) (string, bool, error) {
	if at < 0 {
		return "", false, nil
	}
	m, ok, err := find(settings, at, key)
	if err != nil || !ok {
		return "", false, err
	}
	var s string
	if json.Unmarshal(settings[m.valStart:m.valEnd], &s) != nil {
		return "", false, ErrSettings
	}
	return s, true, nil
}

func setEnv(settings []byte, key, v string) ([]byte, error) {
	_, at, err := env(settings)
	if err != nil {
		return nil, err
	}
	return set(settings, at, key, quoted(v))
}

func headerLine(v string) string { return SecretHeader + ": " + v }

func withoutOurs(v string) []string {
	var keep []string
	for _, line := range strings.Split(v, "\n") {
		name, _, _ := strings.Cut(line, ":")
		if strings.TrimSpace(line) != "" && !strings.EqualFold(strings.TrimSpace(name), SecretHeader) {
			keep = append(keep, line)
		}
	}
	return keep
}

func secretIn(headers string) string {
	secret := ""
	for _, line := range strings.Split(headers, "\n") {
		if name, v, ok := strings.Cut(line, ":"); ok && strings.EqualFold(strings.TrimSpace(name), SecretHeader) {
			secret = strings.TrimSpace(v)
		}
	}
	return secret
}

func inString(s string) []byte {
	q := quoted(s)
	return q[1 : len(q)-1]
}

func addHeader(settings []byte, secret string) ([]byte, error) {
	_, at, err := env(settings)
	if err != nil {
		return nil, err
	}
	headers, had, err := value(settings, at, KeyHeaders)
	if err != nil {
		return nil, err
	}
	if !had {
		return setEnv(settings, KeyHeaders, headerLine(secret))
	}
	m, _, err := find(settings, at, KeyHeaders)
	if err != nil {
		return nil, err
	}
	line := headerLine(secret)
	if headers != "" && !strings.HasSuffix(headers, "\n") {
		line = "\n" + line
	}
	return splice(settings, m.valEnd-1, m.valEnd-1, inString(line)), nil
}

func replaceSecret(settings []byte, secret string) ([]byte, error) {
	_, at, err := env(settings)
	if err != nil {
		return nil, err
	}
	headers, _, err := value(settings, at, KeyHeaders)
	if err != nil {
		return nil, err
	}
	m, _, err := find(settings, at, KeyHeaders)
	if err != nil {
		return nil, err
	}
	old, raw := inString(headerLine(secretIn(headers))), settings[m.valStart:m.valEnd]
	if bytes.Count(raw, old) == 1 {
		i := m.valStart + bytes.Index(raw, old)
		return splice(settings, i, i+len(old), inString(headerLine(secret))), nil
	}
	return setEnv(settings, KeyHeaders, strings.Join(append(withoutOurs(headers), headerLine(secret)), "\n"))
}

func hasOurs(v string) bool {
	for _, line := range strings.Split(v, "\n") {
		if name, _, ok := strings.Cut(line, ":"); ok && strings.EqualFold(strings.TrimSpace(name), SecretHeader) {
			return true
		}
	}
	return false
}

func Point(settings []byte, p Pointer) ([]byte, Record, error) {
	if p.Codex {
		return pointCodex(settings, p)
	}
	if p.BaseURL == "" || p.Secret == "" || strings.ContainsAny(p.Secret, "\r\n") {
		return nil, Record{}, errors.New("a pointer needs an address and a secret")
	}
	rec := Record{Absent: len(bytes.TrimSpace(settings)) == 0, BaseURL: p.BaseURL, TrustFile: p.TrustFile, SecretDigest: digest([]byte(p.Secret))}
	out := settings
	if rec.Absent {
		out = []byte("{}\n")
	}
	top, at, err := env(out)
	if err != nil {
		return nil, Record{}, err
	}
	rec.HadEnv = at >= 0
	for _, key := range []string{KeyBaseURL, KeyFirstParty, KeyTrust} {
		if _, there, err := value(out, at, key); err != nil {
			return nil, Record{}, err
		} else if there && key == KeyTrust && p.TrustFile != "" {
			return nil, Record{}, ErrOwnTrust
		} else if there && key != KeyTrust {
			return nil, Record{}, fmt.Errorf("%w: %s is already set", ErrForeign, key)
		}
	}
	headers, had, err := value(out, at, KeyHeaders)
	if err != nil {
		return nil, Record{}, err
	}
	if had && hasOurs(headers) {
		return nil, Record{}, fmt.Errorf("%w: %s already carries %s", ErrForeign, KeyHeaders, SecretHeader)
	}
	var cuts []Cut
	step := func(next []byte, err error) error {
		if err != nil {
			return ErrSettings
		}
		out, cuts = next, track(cuts, out, next)
		return nil
	}
	if at < 0 {
		if err := step(set(out, top, "env", []byte("{}"))); err != nil {
			return nil, Record{}, err
		}
	}
	if err := step(setEnv(out, KeyBaseURL, p.BaseURL)); err != nil {
		return nil, Record{}, err
	}
	if err := step(addHeader(out, p.Secret)); err != nil {
		return nil, Record{}, err
	}
	settingsOf := [][2]string{{KeyFirstParty, "1"}}
	if p.TrustFile != "" {
		settingsOf = append(settingsOf, [2]string{KeyTrust, p.TrustFile})
	}
	for _, kv := range settingsOf {
		if err := step(setEnv(out, kv[0], kv[1])); err != nil {
			return nil, Record{}, err
		}
	}
	rec.Pointed = digest(out)
	if !rec.Absent && onlyInserted(cuts) {
		rec.OriginalDigest, rec.Inserted = digest(settings), cuts
	}
	return out, rec, nil
}

func ours(settings []byte, rec Record) (bool, error) {
	_, at, err := env(settings)
	if err != nil {
		return false, err
	}
	base, hasBase, err := value(settings, at, KeyBaseURL)
	if err != nil {
		return false, err
	}
	headers, _, err := value(settings, at, KeyHeaders)
	if err != nil {
		return false, err
	}
	secret := secretIn(headers)
	if rec.Unpointed {
		return hasBase && base == ProviderURL && secret == Unpointed, nil
	}
	return hasBase && base == rec.BaseURL && digest([]byte(secret)) == rec.SecretDigest, nil
}

func Unpoint(settings []byte, rec Record) ([]byte, Record, error) {
	if rec.Kind == KindCodex {
		return unpointCodex(settings, rec)
	}
	if rec.Unpointed {
		if is, err := ours(settings, rec); err != nil || !is {
			return nil, rec, ErrChanged
		}
		return settings, rec, nil
	}
	if is, err := ours(settings, rec); err != nil || !is {
		return nil, rec, ErrChanged
	}
	base, err := setEnv(settings, KeyBaseURL, ProviderURL)
	if err != nil {
		return nil, rec, ErrSettings
	}
	out, err := replaceSecret(base, Unpointed)
	if err != nil {
		return nil, rec, ErrSettings
	}
	next := rec
	next.Unpointed, next.Written, next.Pointed, next.OriginalDigest, next.Inserted = true, "", "", "", nil
	switch {
	case !rec.untouched(settings):
	case len(rec.Original) > 0:
		next.Written = digest(out)
	default:
		next.Pointed = digest(out)
		if rec.OriginalDigest == "" || !within(rec.Inserted, len(settings)) {
			break
		}
		if cuts := track(track(rec.Inserted, settings, base), base, out); onlyInserted(cuts) {
			next.OriginalDigest, next.Inserted = rec.OriginalDigest, cuts
		}
	}
	return out, next, nil
}

func Remove(settings []byte, rec Record) (out []byte, absent bool, err error) {
	if rec.Kind == KindCodex {
		return removeCodex(settings, rec)
	}
	if rec.untouched(settings) {
		if rec.Absent {
			return nil, true, nil
		}
		if len(rec.Original) > 0 {
			return append([]byte(nil), rec.Original...), false, nil
		}
		if out, ok := restore(settings, rec); ok {
			return out, false, nil
		}
	}
	_, at, err := env(settings)
	if err != nil {
		return nil, false, err
	}
	if at < 0 {
		return settings, false, nil
	}
	out = settings
	drop := func(key string, is func(string) bool) error {
		_, at, err := env(out)
		if err != nil || at < 0 {
			return err
		}
		v, there, err := value(out, at, key)
		if err != nil || !there || !is(v) {
			return err
		}
		out, err = remove(out, at, key)
		return err
	}
	if err := drop(KeyBaseURL, func(v string) bool { return v == rec.BaseURL || v == ProviderURL }); err != nil {
		return nil, false, err
	}
	if err := drop(KeyFirstParty, func(v string) bool { return v == "1" }); err != nil {
		return nil, false, err
	}
	if rec.TrustFile != "" {
		if err := drop(KeyTrust, func(v string) bool { return v == rec.TrustFile }); err != nil {
			return nil, false, err
		}
	}
	_, at, _ = env(out)
	if headers, there, err := value(out, at, KeyHeaders); err != nil {
		return nil, false, err
	} else if there {
		if rest := withoutOurs(headers); len(rest) == 0 && hasOurs(headers) {
			out, err = remove(out, at, KeyHeaders)
		} else if hasOurs(headers) {
			out, err = setEnv(out, KeyHeaders, strings.Join(rest, "\n"))
		}
		if err != nil {
			return nil, false, ErrSettings
		}
	}
	if top, at, err := env(out); err == nil && at >= 0 && !rec.HadEnv {
		if list, _, err := members(out, at); err == nil && len(list) == 0 {
			if out, err = remove(out, top, "env"); err != nil {
				return nil, false, ErrSettings
			}
		}
	}
	return out, false, nil
}
