package ask

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const (
	conversationVersion = 1
	conversationsDir    = "conversations"
	usageName           = "usage.json"
	usageVersion        = 1
	usageDays           = 14
)

var (
	idPattern       = regexp.MustCompile(`^[a-f0-9]{16}$`)
	ErrNoSuchThread = errors.New("ask: no such conversation")
)

func NewID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func ValidID(id string) bool { return idPattern.MatchString(id) }

type RouteLabel struct {
	Account  string `json:"account"`
	Label    string `json:"label"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Effort   string `json:"effort,omitempty"`
}

type Exchange struct {
	ID            string           `json:"id"`
	Question      string           `json:"question"`
	AskedAt       time.Time        `json:"askedAt"`
	AnsweredAt    *time.Time       `json:"answeredAt,omitempty"`
	Route         RouteLabel       `json:"route"`
	RouteIndex    int              `json:"routeIndex"`
	Outcome       Outcome          `json:"outcome"`
	Answer        *Answer          `json:"answer,omitempty"`
	ErrorClass    string           `json:"errorClass,omitempty"`
	Reason        string           `json:"reason,omitempty"`
	Detail        string           `json:"detail,omitempty"`
	ToolCalls     int              `json:"toolCalls"`
	Usage         TurnUsage        `json:"usage"`
	LimitResetsAt *time.Time       `json:"limitResetsAt,omitempty"`
	RerunOf       string           `json:"rerunOf,omitempty"`
	Prepared      *PreparedOutcome `json:"prepared,omitempty"`
}

const (
	PreparedConfirmed = "confirmed"
	PreparedCancelled = "cancelled"
	PreparedRefused   = "refused"
	PreparedChanged   = "changed"
	PreparedUncertain = "uncertain"
)

type PreparedOutcome struct {
	Outcome string    `json:"outcome"`
	At      time.Time `json:"at"`
}

type Conversation struct {
	Version   int        `json:"version"`
	ID        string     `json:"id"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
	Exchanges []Exchange `json:"exchanges"`
}

type Store struct{ dir string }

func NewStore(askDir string) *Store { return &Store{dir: filepath.Join(askDir, conversationsDir)} }

func (s *Store) Save(c Conversation) error {
	if !ValidID(c.ID) {
		return ErrNoSuchThread
	}
	c.Version = conversationVersion
	return writeJSON(s.dir, c.ID+".json", c)
}

func (s *Store) Load(id string) (Conversation, error) {
	if !ValidID(id) {
		return Conversation{}, ErrNoSuchThread
	}
	b, err := snapshot.ReadFile(filepath.Join(s.dir, id+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return Conversation{}, ErrNoSuchThread
	}
	if err != nil {
		return Conversation{}, err
	}
	var c Conversation
	if err := json.Unmarshal(b, &c); err != nil || c.Version > conversationVersion || c.ID != id {
		return Conversation{}, fmt.Errorf("ask: conversation %s is unreadable", id)
	}
	return c, nil
}

type stored struct {
	id string
	at time.Time
}

func (s *Store) list() ([]stored, error) {
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []stored
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !ValidID(id) || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, stored{id: id, at: info.ModTime()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].at.After(out[j].at) })
	return out, nil
}

func (s *Store) Prune(now time.Time, r Retention) (int, error) {
	all, err := s.list()
	if err != nil {
		return 0, err
	}
	cutoff := now.Add(-time.Duration(r.Days) * 24 * time.Hour)
	removed := 0
	for i, c := range all {
		if i >= r.Conversations || c.at.Before(cutoff) {
			if err := os.Remove(filepath.Join(s.dir, c.id+".json")); err == nil {
				removed++
			}
		}
	}
	return removed, nil
}

func (s *Store) Clear() (int, error) {
	all, err := s.list()
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, c := range all {
		if err := os.Remove(filepath.Join(s.dir, c.id+".json")); err == nil {
			removed++
		}
	}
	return removed, nil
}

func (s *Store) Count() int {
	all, _ := s.list()
	return len(all)
}

type DayUsage struct {
	Questions    int            `json:"questions"`
	ByAccount    map[string]int `json:"byAccount"`
	InputTokens  int64          `json:"inputTokens"`
	OutputTokens int64          `json:"outputTokens"`
	ListPriceUSD float64        `json:"listPriceUSD"`
}

type UsageFile struct {
	Version int                  `json:"version"`
	Days    map[string]*DayUsage `json:"days"`
	Limits  map[string]time.Time `json:"limits"`
}

func dayKey(t time.Time) string { return t.UTC().Format("2006-01-02") }

func RouteKey(r Route) string { return r.Account + "|" + r.Model }

func LoadUsage(askDir string) (UsageFile, error) {
	u := UsageFile{Version: usageVersion, Days: map[string]*DayUsage{}, Limits: map[string]time.Time{}}
	b, err := snapshot.ReadFile(filepath.Join(askDir, usageName))
	if errors.Is(err, os.ErrNotExist) {
		return u, nil
	}
	if err != nil {
		return u, err
	}
	if err := json.Unmarshal(b, &u); err != nil || u.Version > usageVersion {
		return UsageFile{Version: usageVersion, Days: map[string]*DayUsage{}, Limits: map[string]time.Time{}}, fmt.Errorf("ask: usage.json is unreadable")
	}
	if u.Days == nil {
		u.Days = map[string]*DayUsage{}
	}
	if u.Limits == nil {
		u.Limits = map[string]time.Time{}
	}
	return u, nil
}

func (u *UsageFile) Today(now time.Time) *DayUsage {
	k := dayKey(now)
	d := u.Days[k]
	if d == nil {
		d = &DayUsage{ByAccount: map[string]int{}}
		u.Days[k] = d
	}
	if d.ByAccount == nil {
		d.ByAccount = map[string]int{}
	}
	return d
}

func (u *UsageFile) QuestionsToday(now time.Time) int {
	if d := u.Days[dayKey(now)]; d != nil {
		return d.Questions
	}
	return 0
}

func (u *UsageFile) Record(now time.Time, account string, use TurnUsage) {
	d := u.Today(now)
	d.Questions++
	if account != "" {
		d.ByAccount[account]++
	}
	d.InputTokens += use.InputTokens + use.CachedTokens
	d.OutputTokens += use.OutputTokens
	if use.ListPriceUSD != nil {
		d.ListPriceUSD += *use.ListPriceUSD
	}
}

func (u *UsageFile) LimitedUntil(r Route, now time.Time) (time.Time, bool) {
	t, ok := u.Limits[RouteKey(r)]
	return t, ok && t.After(now)
}

func SaveUsage(askDir string, u UsageFile, now time.Time) error {
	cutoff := dayKey(now.Add(-usageDays * 24 * time.Hour))
	for k := range u.Days {
		if k < cutoff {
			delete(u.Days, k)
		}
	}
	for k, t := range u.Limits {
		if !t.After(now) {
			delete(u.Limits, k)
		}
	}
	u.Version = usageVersion
	return writeJSON(askDir, usageName, u)
}
