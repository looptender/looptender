package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const (
	ProbeHistoryFileName   = "probe-history.json"
	ProbeHistoryVersion    = 1
	ProbeHistoryMaxRecent  = 64
	maxProbeHistoryBytes   = 128 << 10
	maxProbeHistoryToken   = 64
	MaxProbeHistoryTokens  = MaxUsageLedgerTokens
	MaxProbeHistoryCostUSD = MaxUsageLedgerCostUSD
)

type ProbeHistoryTokens struct {
	Input      int64 `json:"input,omitempty"`
	Output     int64 `json:"output,omitempty"`
	CacheRead  int64 `json:"cacheRead,omitempty"`
	CacheWrite int64 `json:"cacheWrite,omitempty"`
	Reasoning  int64 `json:"reasoning,omitempty"`
	Total      int64 `json:"total,omitempty"`
}

func (t ProbeHistoryTokens) Sum() int64 {
	var total int64
	total = addTokensSat(total, t.Input)
	total = addTokensSat(total, t.Output)
	total = addTokensSat(total, t.CacheRead)
	total = addTokensSat(total, t.CacheWrite)
	total = addTokensSat(total, t.Reasoning)
	return total
}

func (t ProbeHistoryTokens) valid() bool {
	if t.Input < 0 || t.Output < 0 || t.CacheRead < 0 || t.CacheWrite < 0 || t.Reasoning < 0 || t.Total < 0 {
		return false
	}
	return t.Total == t.Sum()
}

type ProbeHistoryRecord struct {
	At         time.Time
	Candidate  string
	Tier       string
	Kind       string
	Model      string
	OK         bool
	LatencyMs  int64
	ErrorClass string
	Input      *int64
	Output     *int64
	CacheRead  *int64
	CacheWrite *int64
	Reasoning  *int64
	CostUSD    *float64
}

type ProbeHistoryEntry struct {
	At         time.Time           `json:"at"`
	Candidate  string              `json:"candidate"`
	Tier       string              `json:"tier"`
	Kind       string              `json:"kind"`
	Model      string              `json:"model,omitempty"`
	OK         bool                `json:"ok"`
	LatencyMs  int64               `json:"latencyMs,omitempty"`
	ErrorClass string              `json:"errorClass,omitempty"`
	Tokens     *ProbeHistoryTokens `json:"tokens,omitempty"`
	CostUSD    *float64            `json:"costUsd,omitempty"`
}

type ProbeHistory struct {
	Version            int                 `json:"version"`
	Since              time.Time           `json:"since"`
	LastAt             time.Time           `json:"lastAt,omitzero"`
	TotalProbes        int64               `json:"totalProbes"`
	OKProbes           int64               `json:"okProbes,omitempty"`
	FailedProbes       int64               `json:"failedProbes,omitempty"`
	ByTier             map[string]int64    `json:"byTier,omitempty"`
	ByKind             map[string]int64    `json:"byKind,omitempty"`
	ProbesWithUsage    int64               `json:"probesWithUsage,omitempty"`
	ProbesWithoutUsage int64               `json:"probesWithoutUsage,omitempty"`
	ProbesWithCost     int64               `json:"probesWithCost,omitempty"`
	Tokens             ProbeHistoryTokens  `json:"tokens"`
	TotalCostUSD       float64             `json:"totalCostUsd,omitempty"`
	Recent             []ProbeHistoryEntry `json:"recent"`
}

func ValidProbeHistoryTier(tier string) bool {
	switch tier {
	case "scheduled", "exact", "manual":
		return true
	}
	return false
}

func ValidProbeHistoryKind(kind string) bool {
	switch kind {
	case "claude", "codex", "acp", "antigravity", "grok", "command", "custom", "process", "bb", "cursor", "gemini", "opencode", "pi", "other", "unknown":
		return true
	}
	return false
}

func SanitizeProbeHistoryKind(raw string) string {
	k := strings.ToLower(strings.TrimSpace(raw))
	if k == "" {
		return "unknown"
	}
	if ValidProbeHistoryKind(k) {
		return k
	}
	return "other"
}

func SanitizeProbeHistoryToken(raw string) string {
	if raw == "" {
		return ""
	}
	if !isSafeProbeToken(raw) {
		return redactShapeKey(raw)
	}
	return raw
}

func isSafeProbeToken(s string) bool {
	if len(s) == 0 || len(s) > maxProbeHistoryToken {
		return false
	}
	if strings.Contains(s, "/") || strings.Contains(s, "\\") || strings.Contains(s, "://") || strings.Contains(s, "..") {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == ':' || c == '-'
		if !ok {
			return false
		}
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "redacted:") {
		return false
	}
	parts := strings.Split(lower, ":")
	for _, p := range parts {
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

func validStoredProbeToken(s string) bool {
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
	return isSafeProbeToken(s)
}

func sanitizeProbeErrorClass(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if isSafeProbeToken(raw) {
		return raw
	}
	return "unknown"
}

func (h *ProbeHistory) Record(rec ProbeHistoryRecord) bool {
	if rec.At.IsZero() || !ValidProbeHistoryTier(rec.Tier) {
		return false
	}
	ts := rec.At.UTC()
	h.Version = ProbeHistoryVersion
	if h.Recent == nil {
		h.Recent = []ProbeHistoryEntry{}
	}
	if h.ByTier == nil {
		h.ByTier = map[string]int64{}
	}
	if h.ByKind == nil {
		h.ByKind = map[string]int64{}
	}
	if h.Since.IsZero() || ts.Before(h.Since) {
		h.Since = ts
	}
	if ts.After(h.LastAt) {
		h.LastAt = ts
	}

	cand := SanitizeProbeHistoryToken(rec.Candidate)
	if cand == "" {
		cand = "unknown"
	}
	kind := SanitizeProbeHistoryKind(rec.Kind)
	model := SanitizeProbeHistoryToken(rec.Model)
	errClass := ""
	if !rec.OK {
		errClass = sanitizeProbeErrorClass(rec.ErrorClass)
	}
	latency := rec.LatencyMs
	if latency < 0 {
		latency = 0
	}

	in := sanitizeLedgerTokens(rec.Input)
	out := sanitizeLedgerTokens(rec.Output)
	cacheRead := sanitizeLedgerTokens(rec.CacheRead)
	cacheWrite := sanitizeLedgerTokens(rec.CacheWrite)
	reasoning := sanitizeLedgerTokens(rec.Reasoning)
	cost := sanitizeLedgerCost(rec.CostUSD)

	h.TotalProbes++
	if rec.OK {
		h.OKProbes++
	} else {
		h.FailedProbes++
	}
	h.ByTier[rec.Tier]++
	h.ByKind[kind]++

	var entryTokens *ProbeHistoryTokens
	if in != nil || out != nil || cacheRead != nil || cacheWrite != nil || reasoning != nil {
		var tok ProbeHistoryTokens
		if in != nil {
			tok.Input = *in
			h.Tokens.Input = addTokensSat(h.Tokens.Input, *in)
		}
		if out != nil {
			tok.Output = *out
			h.Tokens.Output = addTokensSat(h.Tokens.Output, *out)
		}
		if cacheRead != nil {
			tok.CacheRead = *cacheRead
			h.Tokens.CacheRead = addTokensSat(h.Tokens.CacheRead, *cacheRead)
		}
		if cacheWrite != nil {
			tok.CacheWrite = *cacheWrite
			h.Tokens.CacheWrite = addTokensSat(h.Tokens.CacheWrite, *cacheWrite)
		}
		if reasoning != nil {
			tok.Reasoning = *reasoning
			h.Tokens.Reasoning = addTokensSat(h.Tokens.Reasoning, *reasoning)
		}
		tok.Total = tok.Sum()
		h.Tokens.Total = h.Tokens.Sum()
		entryTokens = &tok
		h.ProbesWithUsage++
	} else {
		h.ProbesWithoutUsage++
	}

	if cost != nil {
		h.ProbesWithCost++
		h.TotalCostUSD += *cost
	}

	h.Recent = append(h.Recent, ProbeHistoryEntry{
		At:         ts,
		Candidate:  cand,
		Tier:       rec.Tier,
		Kind:       kind,
		Model:      model,
		OK:         rec.OK,
		LatencyMs:  latency,
		ErrorClass: errClass,
		Tokens:     entryTokens,
		CostUSD:    cost,
	})
	if drop := len(h.Recent) - ProbeHistoryMaxRecent; drop > 0 {
		h.Recent = append([]ProbeHistoryEntry(nil), h.Recent[drop:]...)
	}
	return true
}

func (h *ProbeHistory) valid() bool {
	if h == nil || h.Version != ProbeHistoryVersion || h.Since.IsZero() {
		return false
	}
	if !h.LastAt.IsZero() && h.LastAt.Before(h.Since) {
		return false
	}
	if h.TotalProbes < 0 || h.OKProbes < 0 || h.FailedProbes < 0 {
		return false
	}
	if h.OKProbes+h.FailedProbes != h.TotalProbes {
		return false
	}
	if h.ProbesWithUsage < 0 || h.ProbesWithoutUsage < 0 || h.ProbesWithCost < 0 {
		return false
	}
	if h.ProbesWithUsage+h.ProbesWithoutUsage != h.TotalProbes {
		return false
	}
	if h.ProbesWithCost > h.TotalProbes {
		return false
	}
	if math.IsNaN(h.TotalCostUSD) || math.IsInf(h.TotalCostUSD, 0) || h.TotalCostUSD < 0 {
		return false
	}
	if !h.Tokens.valid() {
		return false
	}
	if len(h.Recent) > ProbeHistoryMaxRecent {
		return false
	}
	var tierSum int64
	for k, v := range h.ByTier {
		if !ValidProbeHistoryTier(k) || v <= 0 {
			return false
		}
		tierSum += v
	}
	if tierSum != h.TotalProbes {
		return false
	}
	var kindSum int64
	for k, v := range h.ByKind {
		if !ValidProbeHistoryKind(k) || v <= 0 {
			return false
		}
		kindSum += v
	}
	if kindSum != h.TotalProbes {
		return false
	}
	for _, e := range h.Recent {
		if e.At.IsZero() || !validStoredProbeToken(e.Candidate) || !ValidProbeHistoryTier(e.Tier) || !ValidProbeHistoryKind(e.Kind) {
			return false
		}
		if e.Model != "" && !validStoredProbeToken(e.Model) {
			return false
		}
		if e.LatencyMs < 0 {
			return false
		}
		if e.ErrorClass != "" && !isSafeProbeToken(e.ErrorClass) {
			return false
		}
		if e.Tokens != nil && !e.Tokens.valid() {
			return false
		}
		if e.CostUSD != nil && sanitizeLedgerCost(e.CostUSD) == nil {
			return false
		}
	}
	return true
}

func loadProbeHistoryStrict(stateDir string) (*ProbeHistory, error) {
	f, err := snapshot.OpenRecord(filepath.Join(stateDir, ProbeHistoryFileName))
	if errors.Is(err, os.ErrNotExist) {
		return &ProbeHistory{
			Version: ProbeHistoryVersion,
			ByTier:  map[string]int64{},
			ByKind:  map[string]int64{},
			Recent:  []ProbeHistoryEntry{},
		}, nil
	}
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(f, maxProbeHistoryBytes+1))
	f.Close()
	if err != nil {
		return nil, err
	}
	if len(b) > maxProbeHistoryBytes {
		return nil, fmt.Errorf("%s: too large", ProbeHistoryFileName)
	}
	var h ProbeHistory
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&h); err != nil {
		return nil, fmt.Errorf("%s: %w", ProbeHistoryFileName, err)
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("%s: trailing data", ProbeHistoryFileName)
	}
	if h.Recent == nil {
		h.Recent = []ProbeHistoryEntry{}
	}
	if !h.valid() {
		return nil, fmt.Errorf("%s: invalid record", ProbeHistoryFileName)
	}
	return &h, nil
}

func LoadProbeHistory(stateDir string) (*ProbeHistory, bool) {
	f, err := snapshot.OpenRecord(filepath.Join(stateDir, ProbeHistoryFileName))
	if err != nil {
		return nil, false
	}
	b, err := io.ReadAll(io.LimitReader(f, maxProbeHistoryBytes+1))
	f.Close()
	if err != nil || len(b) > maxProbeHistoryBytes {
		return nil, false
	}
	var h ProbeHistory
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&h) != nil || d.Decode(new(any)) != io.EOF {
		return nil, false
	}
	if h.Recent == nil {
		h.Recent = []ProbeHistoryEntry{}
	}
	if !h.valid() {
		return nil, false
	}
	return &h, true
}

func SaveProbeHistory(stateDir string, h *ProbeHistory) error {
	if h == nil {
		return errors.New("probe history is nil")
	}
	cp := *h
	cp.Version = ProbeHistoryVersion
	cp.Since = cp.Since.UTC()
	if !cp.LastAt.IsZero() {
		cp.LastAt = cp.LastAt.UTC()
	}
	if cp.Recent == nil {
		cp.Recent = []ProbeHistoryEntry{}
	}
	if !cp.valid() {
		return fmt.Errorf("%s: invalid record", ProbeHistoryFileName)
	}
	b, err := json.Marshal(cp)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(stateDir, "."+ProbeHistoryFileName+"-*")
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
	return snapshot.Replace(name, filepath.Join(stateDir, ProbeHistoryFileName))
}

func RecordProbeHistory(stateDir string, rec ProbeHistoryRecord) error {
	if rec.At.IsZero() || !ValidProbeHistoryTier(rec.Tier) {
		return nil
	}
	h, err := loadProbeHistoryStrict(stateDir)
	if err != nil {
		return err
	}
	if !h.Record(rec) {
		return nil
	}
	return SaveProbeHistory(stateDir, h)
}
