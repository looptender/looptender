package runner

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
)

const antigravityFactsName = "acp-turn-facts.json"

type AntigravityUsageBucket struct {
	ID        string
	Remaining float64
	Resets    time.Time
}

const (
	antigravityUsageClaimName = "acp-usage-claim.json"
	antigravityUsageCheckName = "acp-usage-check.json"
	antigravityUsageCheckWait = 2 * time.Minute
)

type antigravityFacts struct {
	turn, model           string
	refused, modelBlocked bool
	modeFailure           string
	promptError           bool
	errorCode             int
	endedAt               time.Time
	quotaExceeded         bool
	quotaResetsAt         time.Time
	authRequired          bool
	sessionNotFound       bool
	unopenable            bool
}

func (d Dir) saveAntigravityFacts(f antigravityFacts) error {
	if !config.ValidAntigravityOption(f.model) {
		f.model = ""
	}
	if !f.promptError {
		f.errorCode = 0
	}
	f.quotaExceeded = f.quotaExceeded && f.errorCode == acpQuotaExceededCode
	var resets int64
	if f.quotaExceeded && !f.quotaResetsAt.IsZero() {
		resets = f.quotaResetsAt.UnixMilli()
	}
	b, err := json.Marshal(struct {
		Version       int    `json:"version"`
		Turn          string `json:"turn"`
		Model         string `json:"model"`
		Refused       bool   `json:"refused"`
		ModeFailure   string `json:"modeFailure,omitempty"`
		ModelBlocked  bool   `json:"modelBlocked"`
		PromptError   bool   `json:"promptError"`
		ErrorCode     int    `json:"errorCode"`
		EndedAtMs     int64  `json:"endedAtMs"`
		QuotaExceeded bool   `json:"quotaExceeded"`
		ResetsAtMs    int64  `json:"resetsAtMs"`
		AuthRequired  bool   `json:"authRequired,omitempty"`
		NotFound      bool   `json:"sessionNotFound,omitempty"`
		Unopenable    bool   `json:"sessionUnopenable,omitempty"`
	}{1, f.turn, f.model, f.refused, f.modeFailure, f.modelBlocked, f.promptError, f.errorCode, f.endedAt.UnixMilli(), f.quotaExceeded, resets, f.authRequired, f.sessionNotFound && !f.authRequired, f.unopenable && !f.authRequired && !f.sessionNotFound})
	if err != nil {
		return err
	}
	_, err = d.publishAntigravityOnce(antigravityFactsName, b)
	return err
}

func acpFlag(fields map[string]json.RawMessage, key string, v *bool) bool {
	switch string(fields[key]) {
	case "true":
		*v = true
	case "false":
		*v = false
	default:
		return false
	}
	return true
}

func acpInt(fields map[string]json.RawMessage, key string, v *int64) bool {
	n, err := strconv.ParseInt(string(fields[key]), 10, 64)
	if err != nil {
		return false
	}
	*v = n
	return true
}

func (d Dir) antigravityFacts(turn string) (antigravityFacts, bool) {
	fields, err := d.readAntigravityObject(antigravityFactsName, 11)
	auth := err == nil && fields != nil
	if err != nil {
		fields, err = d.readAntigravityObject(antigravityFactsName, 10)
	}
	quota := err == nil
	if err != nil {
		fields, err = d.readAntigravityObject(antigravityFactsName, 8)
	}
	if err != nil || fields == nil {
		return antigravityFacts{}, false
	}
	var f antigravityFacts
	if _, mode := fields["modeFailure"]; auth && mode {
		if !acpString(fields, "modeFailure", &f.modeFailure) || (f.modeFailure != "mode_reset_required" && f.modeFailure != "mode_unavailable" && f.modeFailure != "mode_not_confirmed") {
			return antigravityFacts{}, false
		}
	} else if _, lost := fields["sessionNotFound"]; auth && lost {
		if !acpFlag(fields, "sessionNotFound", &f.sessionNotFound) || !f.sessionNotFound {
			return antigravityFacts{}, false
		}
	} else if _, shut := fields["sessionUnopenable"]; auth && shut {
		if !acpFlag(fields, "sessionUnopenable", &f.unopenable) || !f.unopenable {
			return antigravityFacts{}, false
		}
	} else if auth && (!acpFlag(fields, "authRequired", &f.authRequired) || !f.authRequired) {
		return antigravityFacts{}, false
	}
	var code, ended, resets int64
	if quota && (!acpFlag(fields, "quotaExceeded", &f.quotaExceeded) || !acpInt(fields, "resetsAtMs", &resets) || resets < 0) {
		return antigravityFacts{}, false
	}
	if !acpString(fields, "turn", &f.turn) || f.turn != turn || !acpString(fields, "model", &f.model) ||
		(f.model != "" && !config.ValidAntigravityOption(f.model)) ||
		!acpFlag(fields, "refused", &f.refused) || !acpFlag(fields, "modelBlocked", &f.modelBlocked) ||
		!acpFlag(fields, "promptError", &f.promptError) || !acpInt(fields, "errorCode", &code) ||
		!acpInt(fields, "endedAtMs", &ended) || ended <= 0 || code < math.MinInt32 || code > math.MaxInt32 {
		return antigravityFacts{}, false
	}
	f.errorCode, f.endedAt = int(code), time.UnixMilli(ended)
	if f.quotaExceeded && (!f.promptError || f.errorCode != acpQuotaExceededCode) || resets > 0 && !f.quotaExceeded {
		return antigravityFacts{}, false
	}
	if resets > 0 {
		f.quotaResetsAt = time.UnixMilli(resets).UTC()
	}
	return f, true
}

type antigravityUsageCheck struct {
	turn     string
	readAt   time.Time
	read     bool
	spent    bool
	resetsAt time.Time
	window   string
}

func (d Dir) saveAntigravityUsageCheck(name string, c antigravityUsageCheck) (bool, error) {
	var resets int64
	if !c.resetsAt.IsZero() {
		resets = c.resetsAt.UnixMilli()
	}
	b, err := json.Marshal(struct {
		Version    int    `json:"version"`
		Turn       string `json:"turn"`
		ReadAtMs   int64  `json:"readAtMs"`
		Read       bool   `json:"read"`
		Spent      bool   `json:"spent"`
		ResetsAtMs int64  `json:"resetsAtMs"`
		Window     string `json:"window"`
	}{1, c.turn, c.readAt.UnixMilli(), c.read, c.spent, resets, c.window})
	if err != nil {
		return false, err
	}
	return d.publishAntigravityOnce(name, b)
}

func (d Dir) antigravityUsageCheck(name, turn string) (antigravityUsageCheck, bool, error) {
	fields, err := d.readAntigravityObject(name, 7)
	if err != nil {
		return antigravityUsageCheck{}, false, err
	}
	if fields == nil {
		return antigravityUsageCheck{}, false, nil
	}
	var c antigravityUsageCheck
	var readAt, resets int64
	if !acpString(fields, "turn", &c.turn) || c.turn != turn ||
		!acpInt(fields, "readAtMs", &readAt) || readAt <= 0 || !acpFlag(fields, "read", &c.read) ||
		!acpFlag(fields, "spent", &c.spent) || !acpInt(fields, "resetsAtMs", &resets) || resets < 0 ||
		!acpString(fields, "window", &c.window) || (c.window != "" && c.window != "five_hour" && c.window != "seven_day") ||
		(c.spent && (!c.read || resets == 0 || c.window == "")) {
		return antigravityUsageCheck{}, false, errAntigravityRecords
	}
	c.readAt = time.UnixMilli(readAt)
	if resets > 0 {
		c.resetsAt = time.UnixMilli(resets)
	}
	return c, true, nil
}

func (a *Antigravity) classifyFailed(ctx context.Context, v antigravityView, failed decide.Observation) decide.Observation {
	switch a.cfg.Profile {
	case ACPProfileGrok:
		return a.classifyGrok(v, failed)
	case ACPProfileGeneric:
		return a.classifyGenericACP(v, failed)
	}
	if !v.hasTurn || (v.hasHold && v.hold.NeedsUser) {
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
	case facts.modeFailure != "":
		failed.Evidence = evidence.Clean(evidence.Detail{Source: "antigravity_acp", Code: facts.modeFailure, ExitCode: exit})
		return failed
	case facts.modelBlocked:
		failed.Evidence = evidence.Clean(evidence.Detail{Source: "antigravity_acp", Code: "model_not_allowed", ExitCode: exit})
		return failed
	case facts.sessionNotFound:
		failed.SessionLost = !v.reset
		failed.Evidence = evidence.Clean(evidence.Detail{Source: "antigravity_acp", Code: "not_found_error", ExitCode: exit})
		return failed
	case facts.authRequired:
		failed.Evidence = evidence.Clean(evidence.Detail{Source: "antigravity_acp", Code: "unauthenticated", ExitCode: exit})
		return failed
	case facts.unopenable:
		failed.Evidence = evidence.Clean(evidence.Detail{Source: "antigravity_acp", Code: "conversation_unopenable", ExitCode: exit})
		return failed
	case !facts.promptError:
		return failed
	case facts.quotaExceeded:
		failed.ErrorClass = decide.ErrRateLimit
		if at, ok := acpFutureReset(facts.quotaResetsAt, time.Now()); ok {
			failed.ResetsAt = at
		} else {
			failed.ResetUnknown = true
		}
		failed.Evidence = evidence.Clean(evidence.Detail{Source: "antigravity_acp", Code: "quota_exceeded", ExitCode: exit})
		return failed
	}
	check, ok := a.usageAfterPromptError(ctx, v.turnDir, facts)
	if !ok || !check.spent || !check.resetsAt.After(time.Now()) {
		return failed
	}
	label := map[string]string{"gemini": "Gemini", "3p": "Claude and GPT"}[config.AntigravityModelFamily(facts.model)]
	words := map[string]string{"five_hour": " 5-hour limit", "seven_day": " weekly limit"}[check.window]
	failed.LimitWindow = decide.CleanLimitWindow(check.window, label+words, "")
	failed.Evidence = evidence.Clean(evidence.Detail{Source: "antigravity_usage", Code: "usage_limit_reached", ExitCode: exit})
	return failed
}

func (a *Antigravity) usageAfterPromptError(ctx context.Context, dir Dir, facts antigravityFacts) (antigravityUsageCheck, bool) {
	check, found, err := dir.antigravityUsageCheck(antigravityUsageCheckName, facts.turn)
	if err != nil {
		return antigravityUsageCheck{}, false
	}
	if found {
		return check, check.read && check.readAt.After(facts.endedAt)
	}
	if _, claimed, err := dir.antigravityUsageCheck(antigravityUsageClaimName, facts.turn); err != nil || claimed {
		return antigravityUsageCheck{}, false
	}
	family := config.AntigravityModelFamily(facts.model)
	if family == "" || a.cfg.ReadUsage == nil {
		return antigravityUsageCheck{}, false
	}
	now := time.Now()
	if !now.After(facts.endedAt) || now.Sub(facts.endedAt) > antigravityUsageCheckWait {
		return antigravityUsageCheck{}, false
	}
	if won, err := dir.saveAntigravityUsageCheck(antigravityUsageClaimName, antigravityUsageCheck{turn: facts.turn, readAt: now}); err != nil || !won {
		return antigravityUsageCheck{}, false
	}
	buckets, err := a.cfg.ReadUsage(ctx)
	readAt := time.Now()
	if err != nil {
		return antigravityUsageCheck{}, false
	}
	room := AntigravityFamilyLimit(buckets, family, readAt)
	check = antigravityUsageCheck{turn: facts.turn, readAt: readAt, read: true, spent: room.Spent, resetsAt: room.Resets, window: room.Window.Key}
	if won, err := dir.saveAntigravityUsageCheck(antigravityUsageCheckName, check); err != nil || !won {
		return antigravityUsageCheck{}, false
	}
	return check, true
}

type AntigravityFamilyRoom struct {
	Spent  bool
	Resets time.Time
	Window decide.LimitWindow
}

func AntigravityFamilyLimit(buckets []AntigravityUsageBucket, family string, now time.Time) AntigravityFamilyRoom {
	var r AntigravityFamilyRoom
	weekly := false
	label := map[string]string{"gemini": "Gemini", "3p": "Claude and GPT"}[family]
	if label == "" {
		return r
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
		if b.Remaining != 0 || !b.Resets.After(now) {
			continue
		}
		r.Spent = true
		if b.Resets.After(r.Resets) {
			r.Resets = b.Resets
		}
		if !weekly {
			r.Window = decide.CleanLimitWindow(key, words, "")
			weekly = key == "seven_day"
		}
	}
	return r
}
