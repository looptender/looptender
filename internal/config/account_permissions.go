package config

import (
	"encoding/json"
	"io"

	"github.com/looptender/looptender/internal/billing"
)

type AccountPermissions struct {
	Mode   string
	Allow  []string
	Refuse []string
}

func ReadAccountPermissions(dir string) (AccountPermissions, error) {
	f, _, err := openAccountSettings(dir)
	if err != nil || f == nil {
		return AccountPermissions{}, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, billing.MaxSettingsBytes+1))
	if err != nil {
		return AccountPermissions{}, err
	}
	if len(raw) > billing.MaxSettingsBytes {
		return AccountPermissions{}, billing.ErrSettings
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
