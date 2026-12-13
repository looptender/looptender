package schedule

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/turnaudit"
)

const (
	JobAgent   = "agent"
	JobCommand = "command"

	CommandCortexAuditTurns = "cortex-audit-turns"

	CommandMaxTimeout      = 30 * time.Minute
	CommandDefaultMaxCost  = turnaudit.DefaultMaxCostUSD
	CommandHardMaxCost     = turnaudit.HardMaxCostUSD
	ReasonStoppedAtCostCap = "stopped_at_cost_cap"
	ReasonDisabled         = "disabled"
	commandAuditWindow     = "24h"
)

var Commands = []string{CommandCortexAuditTurns}

type Project struct {
	Slug      string `json:"slug"`
	MemoryDir string `json:"memory_dir"`
}

type ProjectLookup func(slug string) (Project, error)

var Projects ProjectLookup = func(string) (Project, error) {
	return Project{}, errors.New("no Cortex project lookup is set")
}

func (s Schedule) IsCommand() bool { return s.JobKind == JobCommand }

func CheckMaxCost(v float64) error {
	if !(v > 0) || v > CommandHardMaxCost || math.IsInf(v, 0) {
		return fmt.Errorf("the cost cap must be above 0 and at most %.2f US dollars", CommandHardMaxCost)
	}
	return nil
}

func checkDaily(t Trigger) error {
	switch t.Kind {
	case KindEvery:
		if d, err := time.ParseDuration(t.Every); err != nil || d != 24*time.Hour {
			return errors.New("a command schedule runs once a day: use --every 24h or a daily --cron such as \"30 6 * * *\"")
		}
	case KindCron:
		f := strings.Fields(t.Cron)
		if len(f) != 5 || f[2] != "*" || f[3] != "*" || f[4] != "*" || !plainNumber(f[0]) || !plainNumber(f[1]) {
			return errors.New("a command schedule runs once a day: its --cron names one minute and one hour, such as \"30 6 * * *\"")
		}
	default:
		return errors.New("a command schedule needs a trigger")
	}
	return nil
}

func plainNumber(s string) bool {
	if s == "" || len(s) > 2 {
		return false
	}
	_, err := strconv.Atoi(s)
	return err == nil && !strings.HasPrefix(s, "+") && !strings.HasPrefix(s, "-")
}

func (s Schedule) checkCommandDefinition() error {
	if !slices.Contains(Commands, s.Command) {
		return fmt.Errorf("command %q is not one Looptender runs; the commands are: %s", s.Command, strings.Join(Commands, ", "))
	}
	if s.Route != "" || s.PromptFile != "" || s.PromptSHA256 != "" || s.Workdir != "" {
		return errors.New("a command schedule takes no route, prompt file or working directory")
	}
	if !control.ValidCortexSlug(s.Slug) {
		return errors.New("--slug must be a registered Cortex project slug matching [a-z0-9][a-z0-9-]{0,47}")
	}
	if err := CheckMaxCost(s.MaxCostUSD); err != nil {
		return err
	}
	if err := checkDaily(s.Trigger); err != nil {
		return err
	}
	if d, err := ParseTimeout(s.Timeout); err != nil || d > CommandMaxTimeout {
		return fmt.Errorf("a command schedule's timeout is at most %s", CommandMaxTimeout)
	}
	return nil
}

func (s Schedule) commandArgs() []string {
	return []string{"cortex", "audit", "turns", "--since", commandAuditWindow, "--slug", s.Slug,
		"--max-cost-usd", strconv.FormatFloat(s.MaxCostUSD, 'f', -1, 64), "--json"}
}

func (s Schedule) resolveCommand() (Resolved, error) {
	if err := s.checkCommandDefinition(); err != nil {
		return Resolved{}, err
	}
	p, err := Projects(s.Slug)
	if err != nil {
		return Resolved{}, err
	}
	if p.Slug != s.Slug || !filepath.IsAbs(p.MemoryDir) {
		return Resolved{}, errors.New("the Cortex project did not resolve to an absolute memory directory")
	}
	args := s.commandArgs()
	raw, _ := json.Marshal(struct {
		JobKind, Name, Command, Missed, Timeout string
		Args                                    []string
		Project                                 Project
		MaxCostUSD                              float64
		Trigger                                 Trigger
	}{JobCommand, s.Name, s.Command, s.Missed, s.Timeout, args, p, s.MaxCostUSD, s.Trigger})
	sum := sha256.Sum256(raw)
	return Resolved{Revision: "r" + hex.EncodeToString(sum[:8]), Command: args, Project: &p}, nil
}

type commandReport struct {
	Summary *struct {
		StoppedAtCap bool `json:"stoppedAtCap"`
	} `json:"summary"`
}

func readCommandResult(code int, stdout []byte) (completed, partial bool) {
	if code != 0 {
		return false, false
	}
	var r commandReport
	if json.Unmarshal(bytes.TrimSpace(stdout), &r) != nil || r.Summary == nil {
		return false, false
	}
	return true, r.Summary.StoppedAtCap
}

func (s Schedule) CommandLine() []string { return s.commandArgs() }
