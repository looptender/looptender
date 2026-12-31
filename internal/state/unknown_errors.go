package state

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	UnknownErrorsName     = "unknown-errors.json"
	UnknownErrorsVersion  = 1
	UnknownErrorsMaxKinds = 50
	NotACode              = "not a code"
	maxUnknownErrorsBytes = 64 << 10
)

var (
	appVersionPattern = regexp.MustCompile(`^[0-9][0-9A-Za-z.+_-]{0,39}$`)
	idShape           = regexp.MustCompile(`(?i)^thr_|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	appNamePattern    = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)
)

type UnknownErrorKind struct {
	App        string `json:"app"`
	Provider   string `json:"provider,omitempty"`
	Type       string `json:"type,omitempty"`
	Code       string `json:"code,omitempty"`
	HTTPStatus int    `json:"httpStatus,omitempty"`
	ExitCode   *int   `json:"exitCode,omitempty"`
}

type UnknownErrorEntry struct {
	UnknownErrorKind
	Version string    `json:"version,omitempty"`
	Count   int64     `json:"count"`
	FirstAt time.Time `json:"firstAt"`
	LastAt  time.Time `json:"lastAt"`
}

type UnknownErrors struct {
	Version  int                 `json:"version"`
	LastTurn string              `json:"lastTurn,omitempty"`
	LastAt   time.Time           `json:"lastAt,omitzero"`
	Dropped  int64               `json:"dropped,omitempty"`
	Kinds    []UnknownErrorEntry `json:"kinds"`
}

func CodeOnly(raw string) string {
	if raw == "" || raw == NotACode || SanitizeShapeKey(raw) == raw && !looksLikeAnID(raw) {
		return raw
	}
	return NotACode
}

func looksLikeAnID(raw string) bool {
	if strings.ContainsAny(raw, "/\\:") || idShape.MatchString(raw) {
		return true
	}
	return slices.ContainsFunc(strings.FieldsFunc(raw, func(r rune) bool { return r == '_' || r == '-' || r == '.' }), func(part string) bool {
		return len(part) >= 10 && strings.ContainsAny(part, "0123456789")
	})
}

func CleanAppVersion(raw string) string {
	if appVersionPattern.MatchString(raw) {
		return raw
	}
	return ""
}

func (k UnknownErrorKind) clean() UnknownErrorKind {
	k.Type, k.Code = CodeOnly(k.Type), CodeOnly(k.Code)
	if !appNamePattern.MatchString(k.App) {
		k.App = "other"
	}
	if !appNamePattern.MatchString(k.Provider) {
		k.Provider = ""
	}
	if k.HTTPStatus < 100 || k.HTTPStatus > 599 {
		k.HTTPStatus = 0
	}
	return k
}

func (k UnknownErrorKind) same(o UnknownErrorKind) bool {
	exits := k.ExitCode == nil && o.ExitCode == nil || k.ExitCode != nil && o.ExitCode != nil && *k.ExitCode == *o.ExitCode
	k.ExitCode, o.ExitCode = nil, nil
	return exits && k == o
}

func (u *UnknownErrors) Counted(turn string, lastSendAt time.Time, newError bool) bool {
	if turn != "" {
		return turn == u.LastTurn
	}
	return !newError && !u.LastAt.IsZero() && !lastSendAt.After(u.LastAt)
}

func (u *UnknownErrors) Record(kind UnknownErrorKind, version, turn string, at time.Time) {
	kind, at = kind.clean(), at.UTC()
	u.Version, u.LastTurn, u.LastAt = UnknownErrorsVersion, turn, at
	i := slices.IndexFunc(u.Kinds, func(e UnknownErrorEntry) bool { return e.same(kind) })
	if i < 0 {
		if len(u.Kinds) >= UnknownErrorsMaxKinds {
			oldest := 0
			for j, e := range u.Kinds {
				if e.LastAt.Before(u.Kinds[oldest].LastAt) {
					oldest = j
				}
			}
			u.Kinds = slices.Delete(u.Kinds, oldest, oldest+1)
			u.Dropped++
		}
		u.Kinds = append(u.Kinds, UnknownErrorEntry{UnknownErrorKind: kind, FirstAt: at, LastAt: at})
		i = len(u.Kinds) - 1
	}
	e := &u.Kinds[i]
	e.Count++
	e.LastAt = at
	if v := CleanAppVersion(version); v != "" {
		e.Version = v
	}
}

func (u *UnknownErrors) SetVersion(kind UnknownErrorKind, version string) bool {
	kind, version = kind.clean(), CleanAppVersion(version)
	i := slices.IndexFunc(u.Kinds, func(e UnknownErrorEntry) bool { return e.same(kind) })
	if i < 0 || version == "" || u.Kinds[i].Version == version {
		return false
	}
	u.Kinds[i].Version = version
	return true
}

func (u *UnknownErrors) valid() bool {
	if u.Version != UnknownErrorsVersion || len(u.Kinds) > UnknownErrorsMaxKinds || u.Dropped < 0 || len(u.LastTurn) > 64 {
		return false
	}
	for _, e := range u.Kinds {
		if !e.same(e.clean()) || e.Version != CleanAppVersion(e.Version) || e.Count < 1 || e.FirstAt.IsZero() || e.LastAt.Before(e.FirstAt) {
			return false
		}
	}
	return true
}

func LoadUnknownErrors(stateDir string) (*UnknownErrors, error) {
	u := UnknownErrors{Version: UnknownErrorsVersion}
	found, err := loadRecordUpTo(stateDir, UnknownErrorsName, &u, maxUnknownErrorsBytes)
	if err != nil {
		return nil, err
	}
	if found && !u.valid() {
		return nil, fmt.Errorf("%s: invalid record", UnknownErrorsName)
	}
	return &u, nil
}

func SaveUnknownErrors(stateDir string, u *UnknownErrors) error {
	if u == nil || !u.valid() {
		return errors.New(UnknownErrorsName + ": invalid record")
	}
	return saveSmallRecord(stateDir, UnknownErrorsName, u)
}
