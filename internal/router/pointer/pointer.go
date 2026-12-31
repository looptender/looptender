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
	Kind          string `json:"kind,omitempty"`
	Original      []byte `json:"original"`
	Absent        bool   `json:"absent,omitempty"`
	Written       string `json:"written"`
	BaseURL       string `json:"baseUrl"`
	TrustFile     string `json:"trustFile,omitempty"`
	SecretDigest  string `json:"secretDigest"`
	HeadersBefore string `json:"headersBefore,omitempty"`
	HadHeaders    bool   `json:"hadHeaders,omitempty"`
	HadEnv        bool   `json:"hadEnv,omitempty"`
	Unpointed     bool   `json:"unpointed,omitempty"`
}

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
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
	rec := Record{Original: append([]byte(nil), settings...), Absent: len(bytes.TrimSpace(settings)) == 0, BaseURL: p.BaseURL, TrustFile: p.TrustFile, SecretDigest: digest([]byte(p.Secret))}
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
	rec.HeadersBefore, rec.HadHeaders = headers, had
	if at < 0 {
		if out, err = set(out, top, "env", []byte("{}")); err != nil {
			return nil, Record{}, ErrSettings
		}
	}
	settingsOf := [][2]string{{KeyBaseURL, p.BaseURL}, {KeyHeaders, strings.Join(append(withoutOurs(headers), headerLine(p.Secret)), "\n")}, {KeyFirstParty, "1"}}
	if p.TrustFile != "" {
		settingsOf = append(settingsOf, [2]string{KeyTrust, p.TrustFile})
	}
	for _, kv := range settingsOf {
		if out, err = setEnv(out, kv[0], kv[1]); err != nil {
			return nil, Record{}, ErrSettings
		}
	}
	rec.Written = digest(out)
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
	secret := ""
	for _, line := range strings.Split(headers, "\n") {
		if name, v, ok := strings.Cut(line, ":"); ok && strings.EqualFold(strings.TrimSpace(name), SecretHeader) {
			secret = strings.TrimSpace(v)
		}
	}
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
	_, at, _ := env(settings)
	headers, _, _ := value(settings, at, KeyHeaders)
	out, err := setEnv(settings, KeyBaseURL, ProviderURL)
	if err == nil {
		out, err = setEnv(out, KeyHeaders, strings.Join(append(withoutOurs(headers), headerLine(Unpointed)), "\n"))
	}
	if err != nil {
		return nil, rec, ErrSettings
	}
	untouched := digest(settings) == rec.Written
	rec.Unpointed, rec.Written = true, ""
	if untouched {
		rec.Written = digest(out)
	}
	return out, rec, nil
}

func Remove(settings []byte, rec Record) (out []byte, absent bool, err error) {
	if rec.Kind == KindCodex {
		return removeCodex(settings, rec)
	}
	if digest(settings) == rec.Written {
		return append([]byte(nil), rec.Original...), rec.Absent, nil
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
