package bb

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"

	"github.com/looptender/looptender/internal/adapter"
)

const laneModelEvents = 8

const laneModelMaxOutput = 1 << 20

var errLaneLog = errors.New("lane log unavailable")

var (
	laneProviderName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}$`)
	laneEffortName   = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,23}$`)
)

func plainName(s string, pattern *regexp.Regexp) string {
	if pattern.MatchString(s) {
		return s
	}
	return ""
}

func (a *Adapter) ReadLaneModel(ctx context.Context, id string) (adapter.LaneModel, error) {
	provider, direct := a.childProviders[id]
	if !direct || !childIDPattern.MatchString(id) || id == a.cfg.Thread {
		return adapter.LaneModel{}, errors.New("not a verified direct lane of this check")
	}
	m := adapter.LaneModel{Provider: provider}
	out, err := a.run(ctx, "", "thread", "log", id, "--json", "--limit", strconv.Itoa(laneModelEvents))
	if err != nil || ctx.Err() != nil || len(out) > laneModelMaxOutput {
		return m, errLaneLog
	}
	var events []event
	if json.Unmarshal(out, &events) != nil {
		return m, errLaneLog
	}
	for _, e := range events {
		if e.Type != "client/turn/requested" {
			continue
		}
		var d struct {
			Execution struct {
				Model  string `json:"model"`
				Effort string `json:"reasoningLevel"`
			} `json:"execution"`
		}
		if json.Unmarshal(e.Data, &d) == nil {
			m.Model = plainName(d.Execution.Model, requestModelName)
			m.Effort = plainName(d.Execution.Effort, laneEffortName)
		}
		break
	}
	return m, nil
}
