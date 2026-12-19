package state

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const (
	UnrecognizedShapesFileName   = "unrecognized-shapes.json"
	UnrecognizedShapesVersion    = 1
	UnrecognizedShapesMaxEntries = 64
	UnrecognizedShapesDedupeKept = 64
	maxUnrecognizedShapesBytes   = 128 << 10
	maxUnrecognizedShapesKeyLen  = 48
	maxUnrecognizedTurnKeyBytes  = 128
)

type UnrecognizedShapeObservation struct {
	Source string
	Kind   string
	Key    string
}

type UnrecognizedShapeEntry struct {
	Source  string    `json:"source"`
	Kind    string    `json:"kind"`
	Key     string    `json:"key"`
	Count   int64     `json:"count"`
	FirstAt time.Time `json:"firstAt"`
	LastAt  time.Time `json:"lastAt"`
}

type UnrecognizedShapes struct {
	Version        int                      `json:"version"`
	Since          time.Time                `json:"since"`
	LastAt         time.Time                `json:"lastAt,omitzero"`
	TotalCount     int64                    `json:"totalCount"`
	OverflowCount  int64                    `json:"overflowCount,omitempty"`
	LastTurnKey    string                   `json:"lastTurnKey,omitempty"`
	RecentTurnKeys []string                 `json:"recentTurnKeys,omitempty"`
	Shapes         []UnrecognizedShapeEntry `json:"shapes"`
}

func ValidUnrecognizedShapeSource(source string) bool {
	switch source {
	case "claude_result", "codex_events", "acp", "bb_status":
		return true
	}
	return false
}

func ValidUnrecognizedShapeKind(kind string) bool {
	switch kind {
	case "event_type", "field", "enum_value", "error_code":
		return true
	}
	return false
}

func SanitizeShapeKey(raw string) string {
	if raw == "" {
		return ""
	}
	if !isSafeShapeToken(raw) {
		return redactShapeKey(raw)
	}
	return raw
}

func redactShapeKey(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return "redacted:" + hex.EncodeToString(sum[:6])
}

func isSafeShapeToken(s string) bool {
	if len(s) == 0 || len(s) > maxUnrecognizedShapesKeyLen {
		return false
	}
	if strings.HasPrefix(s, "/") || strings.Contains(s, "://") || strings.Contains(s, "..") {
		return false
	}
	if !isShapeTokenCharset(s) {
		return false
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "redacted:") {
		return false
	}
	parts := strings.Split(lower, ":")
	for _, p := range parts {
		if strings.HasPrefix(p, "/") {
			return false
		}
		for _, prefix := range []string{
			"sk-", "sk_", "pk_", "rk_",
			"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_", "glpat-",
			"xoxb-", "xoxp-", "xoxa-", "xoxr-",
			"akia", "asia", "aiza", "eyj", "ya29.",
		} {
			if strings.HasPrefix(p, prefix) {
				return false
			}
		}
	}
	if hasOpaqueTokenSegment(s) {
		return false
	}
	return true
}

func hasOpaqueTokenSegment(s string) bool {
	segStart := 0
	for i := 0; i <= len(s); i++ {
		if i < len(s) && s[i] != '.' && s[i] != '_' && s[i] != ':' && s[i] != '/' && s[i] != '-' {
			continue
		}
		seg := s[segStart:i]
		segStart = i + 1
		if len(seg) < 20 {
			continue
		}
		var hasLetter, hasDigit bool
		for j := 0; j < len(seg); j++ {
			c := seg[j]
			if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
				hasLetter = true
			} else if c >= '0' && c <= '9' {
				hasDigit = true
			}
		}
		if hasLetter && hasDigit {
			return true
		}
	}
	return false
}

func isShapeTokenCharset(s string) bool {
	if len(s) == 0 || len(s) > maxUnrecognizedShapesKeyLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == ':' || c == '/' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

func validStoredShapeKey(s string) bool {
	if strings.HasPrefix(s, "redacted:") {
		hexPart := s[len("redacted:"):]
		if len(hexPart) != 12 {
			return false
		}
		for i := 0; i < len(hexPart); i++ {
			c := hexPart[i]
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
				return false
			}
		}
		return true
	}
	return isSafeShapeToken(s)
}

func unrecognizedShapesTurnKey(target, turnID string) string {
	sum := sha256.Sum256([]byte(target + "\x00" + turnID))
	return hex.EncodeToString(sum[:16])
}

func (u *UnrecognizedShapes) Record(at time.Time, target, turnID string, shapes []UnrecognizedShapeObservation) bool {
	if at.IsZero() || len(shapes) == 0 {
		return false
	}
	var turnKey string
	if turnID != "" {
		turnKey = unrecognizedShapesTurnKey(target, turnID)
		if u.LastTurnKey == turnKey || slices.Contains(u.RecentTurnKeys, turnKey) {
			return false
		}
	}
	ts := at.UTC()
	var validShapes []UnrecognizedShapeObservation
	for _, s := range shapes {
		if !ValidUnrecognizedShapeSource(s.Source) || !ValidUnrecognizedShapeKind(s.Kind) {
			continue
		}
		key := SanitizeShapeKey(s.Key)
		if key == "" {
			continue
		}
		validShapes = append(validShapes, UnrecognizedShapeObservation{
			Source: s.Source,
			Kind:   s.Kind,
			Key:    key,
		})
	}
	if len(validShapes) == 0 {
		return false
	}
	u.Version = UnrecognizedShapesVersion
	if u.Shapes == nil {
		u.Shapes = []UnrecognizedShapeEntry{}
	}
	if u.Since.IsZero() {
		u.Since = ts
	} else if ts.Before(u.Since) {
		return false
	}
	if ts.After(u.LastAt) {
		u.LastAt = ts
	}
	for _, s := range validShapes {
		idx := -1
		for i := range u.Shapes {
			if u.Shapes[i].Source == s.Source && u.Shapes[i].Kind == s.Kind && u.Shapes[i].Key == s.Key {
				idx = i
				break
			}
		}
		u.TotalCount++
		if idx >= 0 {
			u.Shapes[idx].Count++
			if ts.After(u.Shapes[idx].LastAt) {
				u.Shapes[idx].LastAt = ts
			}
			continue
		}
		if len(u.Shapes) >= UnrecognizedShapesMaxEntries {
			u.OverflowCount++
			continue
		}
		u.Shapes = append(u.Shapes, UnrecognizedShapeEntry{
			Source:  s.Source,
			Kind:    s.Kind,
			Key:     s.Key,
			Count:   1,
			FirstAt: ts,
			LastAt:  ts,
		})
	}
	if turnKey != "" {
		u.LastTurnKey = turnKey
		u.RecentTurnKeys = append(u.RecentTurnKeys, turnKey)
		if drop := len(u.RecentTurnKeys) - UnrecognizedShapesDedupeKept; drop > 0 {
			u.RecentTurnKeys = append([]string(nil), u.RecentTurnKeys[drop:]...)
		}
	}
	return true
}

func (u *UnrecognizedShapes) valid() bool {
	if u == nil || u.Version != UnrecognizedShapesVersion || u.Since.IsZero() {
		return false
	}
	if !u.LastAt.IsZero() && u.LastAt.Before(u.Since) {
		return false
	}
	if u.TotalCount < 0 || u.OverflowCount < 0 {
		return false
	}
	if len(u.Shapes) > UnrecognizedShapesMaxEntries {
		return false
	}
	if len(u.LastTurnKey) > maxUnrecognizedTurnKeyBytes || len(u.RecentTurnKeys) > UnrecognizedShapesDedupeKept {
		return false
	}
	for _, k := range u.RecentTurnKeys {
		if k == "" || len(k) > maxUnrecognizedTurnKeyBytes {
			return false
		}
	}
	seen := make(map[string]struct{}, len(u.Shapes))
	var sum int64
	for _, e := range u.Shapes {
		if !ValidUnrecognizedShapeSource(e.Source) || !ValidUnrecognizedShapeKind(e.Kind) || !validStoredShapeKey(e.Key) {
			return false
		}
		if e.Count <= 0 || e.FirstAt.IsZero() || e.LastAt.IsZero() || e.LastAt.Before(e.FirstAt) {
			return false
		}
		id := e.Source + "\x00" + e.Kind + "\x00" + e.Key
		if _, dup := seen[id]; dup {
			return false
		}
		seen[id] = struct{}{}
		sum += e.Count
	}
	if sum+u.OverflowCount != u.TotalCount {
		return false
	}
	return true
}

func loadUnrecognizedShapesStrict(stateDir string) (*UnrecognizedShapes, error) {
	f, err := snapshot.OpenRecord(filepath.Join(stateDir, UnrecognizedShapesFileName))
	if errors.Is(err, os.ErrNotExist) {
		return &UnrecognizedShapes{Version: UnrecognizedShapesVersion, Shapes: []UnrecognizedShapeEntry{}}, nil
	}
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(f, maxUnrecognizedShapesBytes+1))
	f.Close()
	if err != nil {
		return nil, err
	}
	if len(b) > maxUnrecognizedShapesBytes {
		return nil, fmt.Errorf("%s: too large", UnrecognizedShapesFileName)
	}
	var u UnrecognizedShapes
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&u); err != nil {
		return nil, fmt.Errorf("%s: %w", UnrecognizedShapesFileName, err)
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("%s: trailing data", UnrecognizedShapesFileName)
	}
	if u.Shapes == nil {
		u.Shapes = []UnrecognizedShapeEntry{}
	}
	if !u.valid() {
		return nil, fmt.Errorf("%s: invalid record", UnrecognizedShapesFileName)
	}
	return &u, nil
}

func LoadUnrecognizedShapes(stateDir string) (*UnrecognizedShapes, bool) {
	f, err := snapshot.OpenRecord(filepath.Join(stateDir, UnrecognizedShapesFileName))
	if err != nil {
		return nil, false
	}
	b, err := io.ReadAll(io.LimitReader(f, maxUnrecognizedShapesBytes+1))
	f.Close()
	if err != nil || len(b) > maxUnrecognizedShapesBytes {
		return nil, false
	}
	var u UnrecognizedShapes
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&u) != nil || d.Decode(new(any)) != io.EOF {
		return nil, false
	}
	if u.Shapes == nil {
		u.Shapes = []UnrecognizedShapeEntry{}
	}
	if !u.valid() {
		return nil, false
	}
	return &u, true
}

func SaveUnrecognizedShapes(stateDir string, u *UnrecognizedShapes) error {
	if u == nil {
		return errors.New("unrecognized shapes is nil")
	}
	cp := *u
	cp.Version = UnrecognizedShapesVersion
	cp.Since = cp.Since.UTC()
	if !cp.LastAt.IsZero() {
		cp.LastAt = cp.LastAt.UTC()
	}
	if cp.Shapes == nil {
		cp.Shapes = []UnrecognizedShapeEntry{}
	}
	if !cp.valid() {
		return fmt.Errorf("%s: invalid record", UnrecognizedShapesFileName)
	}
	b, err := json.Marshal(cp)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(stateDir, "."+UnrecognizedShapesFileName+"-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := snapshot.Write(tmp, append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := snapshot.Sync(tmp); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return snapshot.Replace(name, filepath.Join(stateDir, UnrecognizedShapesFileName))
}

func RecordUnrecognizedShapes(stateDir string, at time.Time, target, turnID string, shapes []UnrecognizedShapeObservation) error {
	if at.IsZero() || len(shapes) == 0 {
		return nil
	}
	u, err := loadUnrecognizedShapesStrict(stateDir)
	if err != nil {
		return err
	}
	if !u.Record(at, target, turnID, shapes) {
		return nil
	}
	return SaveUnrecognizedShapes(stateDir, u)
}
