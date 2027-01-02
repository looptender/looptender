package config

import (
	"encoding/json"

	"github.com/looptender/looptender/internal/billing"
)

type AccountPermissions struct {
	Mode   string
	Allow  []string
	Refuse []string
}

func ReadAccountPermissions(dir string) (AccountPermissions, error) {
	raw, err := ReadClaudeSettingsFile(dir, "settings.json")
	if err != nil || raw == nil {
		return AccountPermissions{}, err
	}
	var top *struct {
		Permissions struct {
			DefaultMode string   `json:"defaultMode"`
			Allow       []string `json:"allow"`
			Ask         []string `json:"ask"`
			Deny        []string `json:"deny"`
		} `json:"permissions"`
	}
	if json.Unmarshal(raw, &top) != nil || top == nil {
		return AccountPermissions{}, billing.ErrSettings
	}
	p := top.Permissions
	return AccountPermissions{Mode: p.DefaultMode, Allow: p.Allow, Refuse: append(p.Deny, p.Ask...)}, nil
}
