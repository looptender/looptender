package sessionpipe

import (
	"bytes"
	"encoding/json"

	"github.com/looptender/looptender/internal/config"
)

type HookEvidence int

const (
	HooksNotSeen HookEvidence = iota
	HooksSilent
	HooksRun
)

func ReadHookEvidence(path, session string) (HookEvidence, error) {
	harness, id, ok := config.SplitSessionpipeRef(session)
	if !ok {
		return HooksNotSeen, nil
	}
	lines, _, err := tailLines(path)
	if err != nil {
		return HooksNotSeen, err
	}
	ran, bareEnds := false, 0
	for _, line := range lines {
		if len(line) > MaxLine || len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var e event
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		if e.Tier == nil || *e.Tier != 0 || e.Protocol == nil || *e.Protocol != 1 {
			return HooksNotSeen, ErrNotTierZero
		}
		if e.Harness.Name != harness || e.Session.ID != id {
			continue
		}
		if e.Type == "turn.ended" {
			bareEnds++
			continue
		}
		ran, bareEnds = true, 0
	}
	switch {
	case bareEnds > 1:
		return HooksSilent, nil
	case ran:
		return HooksRun, nil
	}
	return HooksNotSeen, nil
}
