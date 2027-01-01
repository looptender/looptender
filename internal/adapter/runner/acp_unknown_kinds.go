package runner

import (
	"encoding/json"

	"github.com/looptender/looptender/internal/adapter"
)

const acpUnknownKindsName = "acp-unknown-update-kinds.json"

var _ adapter.UnrecognizedShapeReader = (*Antigravity)(nil)

func (d Dir) saveACPUnknownKinds(turn string, kinds []string, unnamed bool) error {
	if len(kinds) == 0 && !unnamed {
		return nil
	}
	if kinds == nil {
		kinds = []string{}
	}
	b, err := json.Marshal(struct {
		Version int      `json:"version"`
		Turn    string   `json:"turn"`
		Kinds   []string `json:"kinds"`
		Unnamed bool     `json:"unnamed"`
	}{1, turn, kinds, unnamed})
	if err != nil {
		return err
	}
	_, err = d.publishAntigravityOnce(acpUnknownKindsName, b)
	return err
}

func (d Dir) acpUnknownKinds(turn string) ([]string, bool) {
	fields, err := d.readAntigravityObject(acpUnknownKindsName, 4)
	if err != nil || fields == nil {
		return nil, false
	}
	var recorded string
	var unnamed bool
	var kinds []string
	if string(fields["version"]) != "1" || !acpString(fields, "turn", &recorded) || recorded != turn ||
		!acpFlag(fields, "unnamed", &unnamed) || json.Unmarshal(fields["kinds"], &kinds) != nil || len(kinds) > acpUnknownKindNameLimit {
		return nil, false
	}
	seen := map[string]bool{}
	for _, kind := range kinds {
		if !acpNameableKind(kind) || seen[kind] {
			return nil, false
		}
		seen[kind] = true
	}
	return kinds, unnamed
}

func (a *Antigravity) UnrecognizedShapes() []adapter.UnrecognizedShape {
	turn, ok, err := a.dir.antigravityTurn()
	if err != nil || !ok {
		return nil
	}
	kinds, unnamed := a.dir.antigravityTurnDir(turn).acpUnknownKinds(turn)
	var out []adapter.UnrecognizedShape
	for _, kind := range kinds {
		out = append(out, adapter.UnrecognizedShape{Source: "acp", Kind: "enum_value", Key: "session_update:" + kind})
	}
	if unnamed {
		out = append(out, adapter.UnrecognizedShape{Source: "acp", Kind: "enum_value", Key: "session_update_unnamed"})
	}
	return out
}
