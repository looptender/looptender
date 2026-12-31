package ask

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const (
	ConfigVersion = 1
	configName    = "config.json"

	DefaultToolCalls     = 8
	DefaultSeconds       = 120
	DefaultPerDay        = 60
	DefaultKeepDays      = 30
	DefaultConversations = 500

	MaxRoutes        = 8
	maxToolCallsCap  = 32
	maxSecondsCap    = 600
	maxPerDayCap     = 1000
	maxKeepDaysCap   = 365
	maxConversations = 5000
)

var (
	ErrConfigVersion = errors.New("ask: config.json is from a newer build")
	routeToken       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,95}$`)
)

type Route struct {
	Account string `json:"account"`
	Model   string `json:"model"`
	Effort  string `json:"effort,omitempty"`
}

type Caps struct {
	ToolCalls int `json:"toolCalls"`
	Seconds   int `json:"seconds"`
	PerDay    int `json:"perDay"`
}

type Retention struct {
	Days          int  `json:"days"`
	Conversations int  `json:"conversations"`
	DontKeep      bool `json:"dontKeep"`
}

type Config struct {
	Version   int       `json:"version"`
	Routes    []Route   `json:"routes"`
	Caps      Caps      `json:"caps"`
	Retention Retention `json:"retention"`
	UpdatedAt time.Time `json:"updatedAt,omitempty"`
}

func DefaultConfig() Config {
	return Config{
		Version:   ConfigVersion,
		Routes:    []Route{},
		Caps:      Caps{ToolCalls: DefaultToolCalls, Seconds: DefaultSeconds, PerDay: DefaultPerDay},
		Retention: Retention{Days: DefaultKeepDays, Conversations: DefaultConversations},
	}
}

func (c Config) Off() bool { return len(c.Routes) == 0 }

func (c Config) Timeout() time.Duration { return time.Duration(c.Caps.Seconds) * time.Second }

func (c Config) Validate() error {
	if len(c.Routes) > MaxRoutes {
		return fmt.Errorf("ask: at most %d routes", MaxRoutes)
	}
	for i, r := range c.Routes {
		if !routeToken.MatchString(r.Account) || !routeToken.MatchString(r.Model) || (r.Effort != "" && !routeToken.MatchString(r.Effort)) {
			return fmt.Errorf("ask: route %d is not a valid account, model and effort", i+1)
		}
	}
	if err := within("tool calls per question", c.Caps.ToolCalls, maxToolCallsCap); err != nil {
		return err
	}
	if err := within("seconds per question", c.Caps.Seconds, maxSecondsCap); err != nil {
		return err
	}
	if err := within("questions per day", c.Caps.PerDay, maxPerDayCap); err != nil {
		return err
	}
	if err := within("days kept", c.Retention.Days, maxKeepDaysCap); err != nil {
		return err
	}
	return within("conversations kept", c.Retention.Conversations, maxConversations)
}

func within(name string, v, max int) error {
	if v < 1 || v > max {
		return fmt.Errorf("ask: %s must be between 1 and %d", name, max)
	}
	return nil
}

func LoadConfig(dir string) (Config, error) {
	b, err := snapshot.ReadFile(filepath.Join(dir, configName))
	if errors.Is(err, os.ErrNotExist) {
		return DefaultConfig(), nil
	}
	if err != nil {
		return Config{}, err
	}
	c := DefaultConfig()
	if err := json.Unmarshal(b, &c); err != nil {
		return Config{}, fmt.Errorf("ask: config.json is unreadable: %w", err)
	}
	if c.Version > ConfigVersion {
		return Config{}, ErrConfigVersion
	}
	if c.Routes == nil {
		c.Routes = []Route{}
	}
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

func SaveConfig(dir string, c Config, now time.Time) error {
	c.Version = ConfigVersion
	c.UpdatedAt = now.UTC()
	if err := c.Validate(); err != nil {
		return err
	}
	return writeJSON(dir, configName, c)
}

func writeJSON(dir, name string, v any) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+name+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, name))
}
