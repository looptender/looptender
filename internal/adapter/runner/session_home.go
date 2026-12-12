package runner

import (
	"encoding/json"
	"os"
	"strings"

	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/textfile"
)

const (
	sessionHomeName  = "session-home.json"
	sessionHomeLimit = 8192
)

type SessionHome struct {
	Version int    `json:"version"`
	Name    string `json:"name"`
	Value   string `json:"value"`
}

func turnAccountValue(name string, routeEnv map[string]string) string {
	if v, ok := routeEnv[name]; ok {
		return v
	}
	return os.Getenv(name)
}

func (d Dir) recordSessionHome(name string, routeEnv map[string]string) {
	value := turnAccountValue(name, routeEnv)
	b, _ := json.Marshal(SessionHome{Version: 1, Name: name, Value: value})
	if strings.ContainsAny(value, "\n\x00") || snapshot.WriteFileAtomic(d.path(sessionHomeName), append(b, '\n'), 0o600, true) != nil {
		_ = os.Remove(d.path(sessionHomeName))
	}
}

func (d Dir) SessionHome(name string) (string, bool) {
	b, _, err := textfile.ReadRegularNoFollow(d.path(sessionHomeName), sessionHomeLimit)
	if err != nil {
		return "", false
	}
	var h SessionHome
	if json.Unmarshal(b, &h) != nil || h.Version != 1 || h.Name != name || strings.ContainsAny(h.Value, "\n\x00") {
		return "", false
	}
	return h.Value, true
}

func (d Dir) GrokSessionHome() (string, bool) {
	return d.grokSessionHome()
}
