package runner

import (
	"context"
	"encoding/json"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
)

const antigravityFactsName = "acp-turn-facts.json"

type AntigravityUsageBucket struct {
	ID        string
	Remaining float64
	ResetsAt  time.Time
}

type antigravityFacts struct {
	turn, model           string
	refused, modelBlocked bool
}

func (d Dir) saveAntigravityFacts(f antigravityFacts) error {
	if !config.ValidAntigravityOption(f.model) {
		f.model = ""
	}
	b, err := json.Marshal(struct {
		Version      int    `json:"version"`
		Turn         string `json:"turn"`
		Model        string `json:"model"`
		Refused      bool   `json:"refused"`
		ModelBlocked bool   `json:"modelBlocked"`
	}{1, f.turn, f.model, f.refused, f.modelBlocked})
	if err != nil {
		return err
	}
	_, err = d.publishAntigravityOnce(antigravityFactsName, b)
	return err
}

func (d Dir) antigravityFacts(turn string) (antigravityFacts, bool) {
	fields, err := d.readAntigravityObject(antigravityFactsName, 5)
	if err != nil || fields == nil {
		return antigravityFacts{}, false
	}
	var f antigravityFacts
	flag := func(key string, v *bool) bool {
		switch string(fields[key]) {
		case "true":
			*v = true
		case "false":
		default:
			return false
		}
		return true
	}
	if !acpString(fields, "turn", &f.turn) || f.turn != turn || !acpString(fields, "model", &f.model) ||
		(f.model != "" && !config.ValidAntigravityOption(f.model)) ||
		!flag("refused", &f.refused) || !flag("modelBlocked", &f.modelBlocked) {
		return antigravityFacts{}, false
	}
	return f, true
}

func (a *Antigravity) classifyFailed(ctx context.Context, v antigravityView, failed decide.Observation) decide.Observation {
	if a.cfg.Profile == ACPProfileGrok {
		return a.classifyGrok(v, failed)
	}
	if !v.hasTurn {
		return failed
	}
	facts, ok := v.turnDir.antigravityFacts(v.turn)
	if !ok {
		return failed
	}
	exit := failed.Evidence.ExitCode
	switch {
	case facts.refused:
		failed.ErrorClass = decide.ErrRefused
		failed.Evidence = evidence.Clean(evidence.Detail{Source: "antigravity_acp", Code: "refusal", ExitCode: exit})
		return failed
	case facts.modelBlocked:
		return failed
	}
	family := config.AntigravityModelFamily(facts.model)
	if family == "" || a.cfg.ReadUsage == nil {
		return failed
	}
	buckets, err := a.cfg.ReadUsage(ctx)
	if err != nil {
		return failed
	}
	limits, window := AntigravityFamilyLimit(buckets, family, time.Now())
	if !limits.Blocked {
		return failed
	}
	failed.ErrorClass, failed.ResetsAt, failed.LimitWindow = decide.ErrRateLimit, limits.ResetsAt, window
	failed.Evidence = evidence.Clean(evidence.Detail{Source: "antigravity_usage", Code: "usage_limit_reached", ExitCode: exit})
	return failed
}

func AntigravityFamilyLimit(buckets []AntigravityUsageBucket, family string, now time.Time) (Limits, decide.LimitWindow) {
	var l Limits
	var window decide.LimitWindow
	weekly := false
	label := map[string]string{"gemini": "Gemini", "3p": "Claude and GPT"}[family]
	if label == "" {
		return l, window
	}
	for _, b := range buckets {
		var key, words string
		switch b.ID {
		case family + "-5h":
			key, words = "five_hour", label+" 5-hour limit"
		case family + "-weekly":
			key, words = "seven_day", label+" weekly limit"
		default:
			continue
		}
		l.Windows = append(l.Windows, LimitWindow{Name: b.ID, UsedPercent: usedPercent(b.Remaining), ResetsAt: b.ResetsAt})
		if b.Remaining != 0 || !b.ResetsAt.After(now) {
			continue
		}
		l.Blocked = true
		if b.ResetsAt.After(l.ResetsAt) {
			l.ResetsAt = b.ResetsAt
		}
		if !weekly {
			window = decide.CleanLimitWindow(key, words, "")
			weekly = key == "seven_day"
		}
	}
	return l, window
}

func usedPercent(remaining float64) int {
	switch {
	case remaining <= 0:
		return 100
	case remaining >= 1:
		return 0
	}
	return int((1 - remaining) * 100)
}
