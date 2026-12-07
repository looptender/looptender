package inbox

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	FileName = "inbox.jsonl"
	LockName = "inbox"

	SchemaVersion = 1

	KindPeerOverdue = "peer_overdue"

	SeverityInfo    = "info"
	SeverityWarning = "warning"
	SeverityError   = "error"

	DefaultCooldown = 24 * time.Hour

	MaxItems = 256
	MaxBytes = 256 * 1024

	maxReadBytes    = 512 * 1024
	maxSummaryBytes = 240
	lockWaitLimit   = 250 * time.Millisecond
)

var (
	ErrInvalid = errors.New("shared inbox unavailable or invalid")

	idPattern   = regexp.MustCompile(`^inbox_[0-9a-f]{32}$`)
	kindPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	keyPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_:.-]{0,127}$`)
	loopPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	winDriveRE  = regexp.MustCompile(`(^|[\s(])[A-Za-z]:[/\\]`)
)

type Item struct {
	Version     int        `json:"version"`
	Op          string     `json:"op,omitempty"`
	ID          string     `json:"id,omitempty"`
	Kind        string     `json:"kind"`
	Key         string     `json:"key"`
	At          time.Time  `json:"at"`
	EpisodeFrom *time.Time `json:"episodeFrom,omitempty"`
	SourceLoop  string     `json:"sourceLoop"`
	SubjectLoop string     `json:"subjectLoop"`
	Summary     string     `json:"summary,omitempty"`
	Severity    string     `json:"severity,omitempty"`
	Notified    bool       `json:"notified,omitempty"`
	Cleared     bool       `json:"cleared,omitempty"`
	ClearedAt   *time.Time `json:"clearedAt,omitempty"`
}

type ClaimRequest struct {
	Kind        string
	Key         string
	EpisodeFrom time.Time
	SourceLoop  string
	SubjectLoop string
	Summary     string
	Severity    string
}

type ClaimOptions struct {
	Now        time.Time
	Cooldown   time.Duration
	WantNotify bool
}

type ClaimOutcome struct {
	Item     Item
	Recorded bool
	Notify   bool
}

func Dir() (string, error) {
	return userdir.State()
}

func Path() (string, error) {
	return userdir.State(FileName)
}

func validSummary(s string) bool {
	if s == "" || len(s) > maxSummaryBytes || !utf8.ValidString(s) {
		return false
	}
	if strings.ContainsAny(s, "\x00\r\n\t@") {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	if strings.Contains(s, "/") || strings.Contains(s, `\`) || winDriveRE.MatchString(s) {
		return false
	}
	return true
}

func validSeverity(s string) bool {
	return s == SeverityInfo || s == SeverityWarning || s == SeverityError
}

func validRecord(it Item) bool {
	if it.Version != SchemaVersion || it.At.IsZero() {
		return false
	}
	if !kindPattern.MatchString(it.Kind) || !keyPattern.MatchString(it.Key) {
		return false
	}
	if !loopPattern.MatchString(it.SourceLoop) || !loopPattern.MatchString(it.SubjectLoop) {
		return false
	}
	switch it.Op {
	case "", "item":
		if !idPattern.MatchString(it.ID) || !validSummary(it.Summary) || !validSeverity(it.Severity) {
			return false
		}
	case "clear", "notify":
	default:
		return false
	}
	return true
}

func checkDir(dir string) error {
	if dir == "" {
		return ErrInvalid
	}
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.IsDir() || (runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		return ErrInvalid
	}
	return nil
}

func checkPrivateFile(path string) (bool, os.FileInfo, error) {
	info, err := snapshot.LstatRecord(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil, nil
	}
	if err != nil || !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		return false, nil, ErrInvalid
	}
	return true, info, nil
}

func acquireLock(dir string) (*lock.Lock, error) {
	if err := checkDir(dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, ErrInvalid
	}
	if err := checkDir(dir); err != nil {
		return nil, err
	}
	if _, _, err := checkPrivateFile(filepath.Join(dir, LockName+".lock")); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(lockWaitLimit)
	for {
		held, err := lock.AcquireNamed(dir, LockName)
		if err == nil {
			return held, nil
		}
		if !errors.Is(err, lock.ErrHeld) {
			return nil, ErrInvalid
		}
		if time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type episodeKey struct {
	kind string
	key  string
}

func loadRaw(dir string) ([]Item, int64, error) {
	if err := checkDir(dir); err != nil {
		return nil, 0, err
	}
	path := filepath.Join(dir, FileName)
	exists, info, err := checkPrivateFile(path)
	if err != nil || !exists {
		return nil, 0, err
	}
	f, err := snapshot.OpenRecord(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, ErrInvalid
	}
	defer f.Close()

	finfo, serr := f.Stat()
	if serr != nil || !os.SameFile(info, finfo) || !finfo.Mode().IsRegular() || (runtime.GOOS != "windows" && finfo.Mode().Perm()&0o077 != 0) || finfo.Size() > maxReadBytes {
		return nil, 0, ErrInvalid
	}

	data, err := io.ReadAll(io.LimitReader(f, maxReadBytes+1))
	if err != nil || len(data) > maxReadBytes {
		return nil, 0, ErrInvalid
	}

	var records []Item
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 4096), 64*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var it Item
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.DisallowUnknownFields()
		if dec.Decode(&it) != nil || dec.Decode(new(any)) != io.EOF {
			continue
		}
		if !validRecord(it) {
			continue
		}
		records = append(records, it)
	}
	if sc.Err() != nil {
		return nil, 0, ErrInvalid
	}
	return records, finfo.Size(), nil
}

func project(records []Item) []Item {
	var items []Item
	openIdx := map[episodeKey]int{}
	for _, r := range records {
		ek := episodeKey{kind: r.Kind, key: r.Key}
		switch r.Op {
		case "clear":
			if idx, ok := openIdx[ek]; ok {
				at := r.At.UTC()
				items[idx].Cleared = true
				items[idx].ClearedAt = &at
				delete(openIdx, ek)
			}
			continue
		case "notify":
			if idx, ok := openIdx[ek]; ok {
				items[idx].Notified = true
			}
			continue
		}
		if idx, ok := openIdx[ek]; ok {
			items[idx].Cleared = true
			at := r.At.UTC()
			items[idx].ClearedAt = &at
			delete(openIdx, ek)
		}
		item := r
		item.Op = "item"
		if !item.Cleared {
			openIdx[ek] = len(items)
		}
		items = append(items, item)
	}
	return items
}

func List(dir string, includeCleared bool) ([]Item, error) {
	records, _, err := loadRaw(dir)
	if err != nil {
		return nil, err
	}
	projected := project(records)
	if includeCleared {
		return projected, nil
	}
	active := make([]Item, 0, len(projected))
	for _, it := range projected {
		if !it.Cleared {
			active = append(active, it)
		}
	}
	return active, nil
}

func compactAndSave(dir string, items []Item) error {
	keep := make([]Item, len(items))
	copy(keep, items)
	for i := range keep {
		keep[i].Op = "item"
	}
	dropOldestClearedOrFirst := func() bool {
		if len(keep) == 0 {
			return false
		}
		for i, it := range keep {
			if it.Cleared {
				keep = append(keep[:i], keep[i+1:]...)
				return true
			}
		}
		keep = keep[1:]
		return true
	}
	for len(keep) > MaxItems {
		if !dropOldestClearedOrFirst() {
			break
		}
	}
	encodeAll := func() ([]byte, error) {
		var buf bytes.Buffer
		for _, it := range keep {
			b, err := json.Marshal(it)
			if err != nil {
				return nil, err
			}
			buf.Write(b)
			buf.WriteByte('\n')
		}
		return buf.Bytes(), nil
	}
	data, err := encodeAll()
	if err != nil {
		return err
	}
	for len(data) > MaxBytes && dropOldestClearedOrFirst() {
		data, err = encodeAll()
		if err != nil {
			return err
		}
	}
	return snapshot.WriteFileAtomic(filepath.Join(dir, FileName), data, 0o600, true)
}

func appendOrCompact(dir string, records []Item, next Item) error {
	if err := checkDir(dir); err != nil {
		return err
	}
	path := filepath.Join(dir, FileName)
	if _, _, err := checkPrivateFile(path); err != nil {
		return err
	}
	projected := project(append(records, next))
	return compactAndSave(dir, projected)
}

func Claim(dir string, req ClaimRequest, opts ClaimOptions) (ClaimOutcome, error) {
	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	cooldown := opts.Cooldown
	if cooldown == 0 {
		cooldown = DefaultCooldown
	}
	if !validSummary(req.Summary) {
		return ClaimOutcome{}, fmt.Errorf("%w: invalid item summary", ErrInvalid)
	}
	summary := strings.Join(strings.Fields(req.Summary), " ")
	candidate := Item{
		Version:     SchemaVersion,
		Op:          "item",
		ID:          "inbox_00000000000000000000000000000000",
		Kind:        req.Kind,
		Key:         req.Key,
		At:          now,
		SourceLoop:  req.SourceLoop,
		SubjectLoop: req.SubjectLoop,
		Summary:     summary,
		Severity:    req.Severity,
		Notified:    opts.WantNotify,
	}
	if !req.EpisodeFrom.IsZero() {
		ef := req.EpisodeFrom.UTC()
		candidate.EpisodeFrom = &ef
	}
	if !validRecord(candidate) {
		return ClaimOutcome{}, fmt.Errorf("%w: invalid item fields", ErrInvalid)
	}

	held, err := acquireLock(dir)
	if err != nil {
		return ClaimOutcome{}, err
	}
	defer held.Release()

	records, _, err := loadRaw(dir)
	if err != nil {
		return ClaimOutcome{}, err
	}
	projected := project(records)
	for i := len(projected) - 1; i >= 0; i-- {
		prev := projected[i]
		if prev.Kind != req.Kind || prev.Key != req.Key {
			continue
		}
		if prev.Cleared {
			break
		}
		if !req.EpisodeFrom.IsZero() && req.EpisodeFrom.After(prev.At) && !req.EpisodeFrom.After(now) {
			break
		}
		if cooldown < 0 || now.Before(prev.At) || now.Sub(prev.At) < cooldown {
			if opts.WantNotify && !prev.Notified {
				notify := Item{
					Version:     SchemaVersion,
					Op:          "notify",
					Kind:        req.Kind,
					Key:         req.Key,
					At:          now,
					SourceLoop:  req.SourceLoop,
					SubjectLoop: req.SubjectLoop,
				}
				if err := appendOrCompact(dir, records, notify); err != nil {
					return ClaimOutcome{}, err
				}
				prev.Notified = true
				return ClaimOutcome{Item: prev, Recorded: false, Notify: true}, nil
			}
			return ClaimOutcome{Item: prev, Recorded: false, Notify: false}, nil
		}
		break
	}

	var rawID [16]byte
	if _, err := rand.Read(rawID[:]); err != nil {
		return ClaimOutcome{}, fmt.Errorf("%w: could not generate id", ErrInvalid)
	}
	candidate.ID = "inbox_" + hex.EncodeToString(rawID[:])
	if err := appendOrCompact(dir, records, candidate); err != nil {
		return ClaimOutcome{}, err
	}
	return ClaimOutcome{Item: candidate, Recorded: true, Notify: opts.WantNotify}, nil
}

func Clear(dir, kind, key string, resumedAt time.Time, sourceLoop, subjectLoop string, now time.Time) (bool, error) {
	if !kindPattern.MatchString(kind) || !keyPattern.MatchString(key) || !loopPattern.MatchString(sourceLoop) || !loopPattern.MatchString(subjectLoop) {
		return false, fmt.Errorf("%w: invalid clear fields", ErrInvalid)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	if err := checkDir(dir); err != nil {
		return false, err
	}
	exists, _, err := checkPrivateFile(filepath.Join(dir, FileName))
	if err != nil || !exists {
		return false, err
	}

	held, err := acquireLock(dir)
	if err != nil {
		return false, err
	}
	defer held.Release()

	records, _, err := loadRaw(dir)
	if err != nil {
		return false, err
	}
	projected := project(records)
	var open *Item
	for i := len(projected) - 1; i >= 0; i-- {
		it := &projected[i]
		if it.Kind == kind && it.Key == key {
			if !it.Cleared {
				open = it
			}
			break
		}
	}
	if open == nil {
		return false, nil
	}
	if !resumedAt.IsZero() && !resumedAt.After(open.At) {
		return false, nil
	}
	clr := Item{
		Version:     SchemaVersion,
		Op:          "clear",
		Kind:        kind,
		Key:         key,
		At:          now,
		SourceLoop:  sourceLoop,
		SubjectLoop: subjectLoop,
	}
	if err := appendOrCompact(dir, records, clr); err != nil {
		return false, err
	}
	return true, nil
}
