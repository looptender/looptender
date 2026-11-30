package bb

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"

	"github.com/looptender/looptender/internal/adapter"
)

// laneModelEvents is how many events from the start of a lane's log are read
// for its first turn request. BB writes that request first.
const laneModelEvents = 8

// laneModelMaxOutput bounds the output of that read. The first request's
// event carries the lane's first input, which can be long; output over the
// bound is refused before anything is parsed, and the lane is not reported.
const laneModelMaxOutput = 1 << 20

// errLaneLog is the only error a failed log read gives. It carries no
// command output.
var errLaneLog = errors.New("lane log unavailable")

var (
	laneProviderName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}$`)
	laneEffortName   = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,23}$`)
)

// plainName is s when it matches the pattern of a plain name, and "" for
// anything else, so nothing but a short identifier is ever kept.
func plainName(s string, pattern *regexp.Regexp) string {
	if pattern.MatchString(s) {
		return s
	}
	return ""
}

// ReadLaneModel implements adapter.LaneModelReader. The provider is the
// providerId field of the lane's show reply in the last childWork. The model
// and effort are the execution.model and execution.reasoningLevel fields of
// the first client/turn/requested event at the start of the lane's log: the
// typed fields only, never the request's input or any other event's data.
// A BB that reports neither field, or a lane with no turn request yet,
// gives empty values and no error. The request's input arrives inside the
// same event; it is never decoded, kept or returned. A log that cannot be
// read, or whose output is over laneModelMaxOutput, is an error that still
// carries the provider, so the caller can record the lane as not reported.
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
