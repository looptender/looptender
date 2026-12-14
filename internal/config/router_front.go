package config

import (
	"github.com/looptender/looptender/internal/userdir"
)

var RouterStateDir = func() (string, error) { return userdir.State("router") }

const routerPointerStateName = "pointer-state.json"

const routerPointerStateLimit = 8 << 20

var openSettingsFile = openSettingsFileNonblocking
