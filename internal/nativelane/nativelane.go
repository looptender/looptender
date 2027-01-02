package nativelane

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

const (
	Version                  = 1
	VersionWithProvider      = 2
	VersionWithLaneGit       = 3
	VersionWithMoves         = 4
	VersionWithClaudeScope   = 5
	VersionWithProviderRule  = 6
	VersionWithProviderStart = 7
)

const (
	MaxLanes     = 200
	MaxFileBytes = 1 << 20
	MaxPrompt    = 256 << 10
	DirName      = "native-lanes"
	fileName     = "lanes.json"
	RecordFile   = DirName + "/" + fileName
	lockName     = "lanes"
	handoffName  = "handoff.json"
	OutDirName   = "out"
	PromptName   = "prompt.md"
	ReportName   = "report.md"
	turnDirName  = "turn"
	worktreeName = "worktree"
)

const (
	EnvHandoff = "LOOPTENDER_LANE_HANDOFF"
	EnvLaneID  = "LOOPTENDER_LANE_ID"
)

const (
	Unknown   = "unknown"
	Running   = "running"
	Settled   = "settled"
	NoHandoff = "no_handoff"
	Errored   = "error"
)

const BackendHeadless = "headless"

var laneID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

func ValidID(id string) bool { return laneID.MatchString(id) }

func ReservedID(id string) bool { return id == RequestsDirName || id == RefusedDirName }

func (f File) HasReservedLane() bool {
	_, a := f.Find(RequestsDirName)
	_, b := f.Find(RefusedDirName)
	return a || b
}

type Lane struct {
	ProviderRule   *ProviderRule `json:"providerRule,omitempty"`
	MoveLogin      string        `json:"moveLogin,omitempty"`
	PendingMove    *PendingMove  `json:"pendingMove,omitempty"`
	MoveSettings   string        `json:"moveSettings,omitempty"`
	Limit          *Limit        `json:"limit,omitempty"`
	Moves          []Move        `json:"moves,omitempty"`
	ID             string        `json:"id"`
	Loop           string        `json:"loop"`
	Route          string        `json:"route"`
	Adapter        string        `json:"adapter"`
	Backend        string        `json:"backend"`
	Repo           string        `json:"repo"`
	Base           string        `json:"base"`
	Branch         string        `json:"branch"`
	Worktree       string        `json:"worktree"`
	SpawnedAt      time.Time     `json:"spawnedAt"`
	State          string        `json:"state"`
	Outcome        string        `json:"outcome,omitempty"`
	ErrorClass     string        `json:"errorClass,omitempty"`
	SettledAt      *time.Time    `json:"settledAt,omitempty"`
	AnnouncedAt    *time.Time    `json:"announcedAt,omitempty"`
	NoticeAttempts int           `json:"noticeAttempts,omitempty"`
	SessionID      string        `json:"sessionId,omitempty"`
	SessionHome    string        `json:"sessionHome,omitempty"`
	ProfileNonce   string        `json:"profileNonce,omitempty"`
	ProfileNetwork bool          `json:"profileNetwork,omitempty"`
}

func (l Lane) LaneRepository() bool { return l.ProfileNonce != "" }

func (l Lane) Finished() bool {
	return l.State == Settled || l.State == NoHandoff || l.State == Errored
}

type File struct {
	Version      int    `json:"version"`
	Enabled      bool   `json:"enabled"`
	MaxActive    int    `json:"maxActive"`
	MaxPerDay    int    `json:"maxPerDay"`
	LaneProvider string `json:"laneProvider,omitempty"`
	LaneGit      bool   `json:"laneGit,omitempty"`
	LaneNetwork  bool   `json:"laneNetwork,omitempty"`
	Lanes        []Lane `json:"lanes"`
}

const LegacyLaneProvider = "claude-code"

func (f File) Provider() string {
	if f.LaneProvider == "" {
		return LegacyLaneProvider
	}
	return f.LaneProvider
}

func (f File) recordVersion() int {
	for _, l := range f.Lanes {
		if l.ProviderChange() != nil {
			return VersionWithProviderStart
		}
	}
	for _, l := range f.Lanes {
		if l.ProviderRule != nil {
			return VersionWithProviderRule
		}
	}
	for _, l := range f.Lanes {
		if l.Limit != nil && l.Limit.Scope != "" {
			return VersionWithClaudeScope
		}
	}
	for _, l := range f.Lanes {
		if l.MoveLogin != "" || l.MoveSettings != "" || l.Limit != nil || len(l.Moves) > 0 {
			return VersionWithMoves
		}
	}
	if f.LaneGit || f.LaneNetwork {
		return VersionWithLaneGit
	}
	for _, l := range f.Lanes {
		if l.ProfileNonce != "" || l.ProfileNetwork {
			return VersionWithLaneGit
		}
	}
	if f.LaneProvider != "" {
		return VersionWithProvider
	}
	for _, l := range f.Lanes {
		if l.SessionID != "" || l.SessionHome != "" {
			return VersionWithProvider
		}
	}
	return Version
}

var ErrRecord = errors.New("native lanes: the lanes record " + RecordFile + " is unreadable or from a newer build")

func Dir(stateDir string) string { return filepath.Join(stateDir, DirName) }

func LaneDir(stateDir, id string) string { return filepath.Join(Dir(stateDir), id) }

func TurnDir(stateDir, id string) string { return filepath.Join(LaneDir(stateDir, id), turnDirName) }

func OutDir(stateDir, id string) string { return filepath.Join(LaneDir(stateDir, id), OutDirName) }

func HandoffPath(stateDir, id string) string {
	return filepath.Join(OutDir(stateDir, id), handoffName)
}

func LegacyHandoffPath(stateDir, id string) string {
	return filepath.Join(LaneDir(stateDir, id), handoffName)
}

func HandoffFor(stateDir, id string) string {
	if f, exists, err := Load(stateDir); err == nil && exists {
		if l, ok := f.Find(id); ok && l.Limit != nil && l.Limit.Archive != "" {
			path := filepath.Join(OutDir(stateDir, id), l.Limit.Archive)
			if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
				return path
			}
		}
	}

	if _, err := os.Lstat(LegacyHandoffPath(stateDir, id)); err == nil {
		if _, err := os.Lstat(HandoffPath(stateDir, id)); errors.Is(err, fs.ErrNotExist) {
			return LegacyHandoffPath(stateDir, id)
		}
	}
	return HandoffPath(stateDir, id)
}

func Load(stateDir string) (f File, exists bool, err error) {
	p := filepath.Join(Dir(stateDir), fileName)
	fi, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return File{Version: Version}, false, nil
	}
	if err != nil {
		return File{}, false, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > MaxFileBytes {
		return File{}, true, ErrRecord
	}
	b, err := snapshot.ReadFile(p)
	if err != nil {
		return File{}, true, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode(&f) != nil || f.Version != f.recordVersion() || len(f.Lanes) > MaxLanes || !f.validLaneGit() {
		return File{}, true, ErrRecord
	}
	seen := map[string]bool{}
	for _, l := range f.Lanes {
		if !ValidID(l.ID) || seen[l.ID] || !validSession(l) || !validLaneProfile(l) || !l.validMoves() {
			return File{}, true, ErrRecord
		}
		seen[l.ID] = true
	}
	return f, true, nil
}

func save(stateDir string, f File) error {
	for _, l := range f.Lanes {
		if !l.validMoves() {
			return ErrRecord
		}
	}
	f.Version = f.recordVersion()
	if f.Lanes == nil {
		f.Lanes = []Lane{}
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if len(b)+1 > MaxFileBytes {
		return ErrRecord
	}
	if err := os.MkdirAll(Dir(stateDir), 0o700); err != nil {
		return err
	}
	return snapshot.WriteFileAtomic(filepath.Join(Dir(stateDir), fileName), append(b, '\n'), 0o600, true)
}

var lockWait = 5 * time.Second

func update(stateDir string, fn func(*File) (bool, error)) error {
	if err := os.MkdirAll(Dir(stateDir), 0o700); err != nil {
		return err
	}
	var held *lock.Lock
	for deadline := time.Now().Add(lockWait); ; time.Sleep(10 * time.Millisecond) {
		l, err := lock.AcquireNamed(Dir(stateDir), lockName)
		if err == nil {
			held = l
			break
		}
		if !errors.Is(err, lock.ErrHeld) || time.Now().After(deadline) {
			return fmt.Errorf("native lanes: the lanes record is busy: %w", err)
		}
	}
	defer held.Release()
	f, _, err := Load(stateDir)
	if err != nil {
		return err
	}
	write, err := fn(&f)
	if err != nil || !write {
		return err
	}
	return save(stateDir, f)
}

func ValidCaps(maxActive, maxPerDay int) error {
	if maxActive < 1 || maxActive > 50 || maxPerDay < 1 || maxPerDay > 500 {
		return errors.New("native lanes: --max-active must be 1-50 and --max-per-day 1-500")
	}
	return nil
}

type GitOptions struct {
	On      bool
	Network bool
}

func (f File) validLaneGit() bool {
	switch {
	case f.LaneNetwork && !f.LaneGit:
		return false
	case f.LaneGit && f.LaneProvider != "codex":
		return false
	}
	return true
}

func validLaneProfile(l Lane) bool {
	switch {
	case l.ProfileNonce == "":
		return !l.ProfileNetwork
	case l.Adapter != "codex":
		return false
	}
	_, err := CodexLaneProfileName(l.ProfileNonce)
	return err == nil
}

func Enable(stateDir string, maxActive, maxPerDay int, provider string) error {
	return EnableWith(stateDir, maxActive, maxPerDay, provider, GitOptions{})
}

func EnableWith(stateDir string, maxActive, maxPerDay int, provider string, git GitOptions) error {
	return EnableChecked(stateDir, maxActive, maxPerDay, provider, git, nil)
}

func EnableChecked(stateDir string, maxActive, maxPerDay int, provider string, git GitOptions, check func(File) error) error {
	if err := ValidCaps(maxActive, maxPerDay); err != nil {
		return err
	}
	if !SupportedProvider(provider) {
		return fmt.Errorf("native lanes: lanes on %q are not supported yet", provider)
	}
	if git.Network && !git.On {
		return errors.New("native lanes: lane network needs lane Git")
	}
	if git.On && provider != "codex" {
		return errors.New("native lanes: lane Git is for Codex lanes only")
	}
	return update(stateDir, func(f *File) (bool, error) {
		if check != nil {
			if err := check(*f); err != nil {
				return false, err
			}
		}
		f.Enabled, f.MaxActive, f.MaxPerDay, f.LaneProvider = true, maxActive, maxPerDay, provider
		f.LaneGit, f.LaneNetwork = git.On, git.Network
		if provider == LegacyLaneProvider {
			f.LaneProvider = ""
		}
		return true, nil
	})
}

func Disable(stateDir string) error {
	return update(stateDir, func(f *File) (bool, error) {
		f.Enabled = false
		return true, nil
	})
}

func (f File) Find(id string) (Lane, bool) {
	for _, l := range f.Lanes {
		if l.ID == id {
			return l, true
		}
	}
	return Lane{}, false
}

type Counts struct {
	Running, Settled, Unannounced, Unknown int
}

func (f File) Count() Counts {
	var c Counts
	for _, l := range f.Lanes {
		switch {
		case l.State == Running:
			c.Running++
		case l.State == Unknown:
			c.Unknown++
		case l.Finished():
			c.Settled++
			if l.AnnouncedAt == nil {
				c.Unannounced++
			}
		}
	}
	return c
}
