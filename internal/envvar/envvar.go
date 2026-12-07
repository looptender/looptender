package envvar

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const (
	Prefix       = "LOOPTENDER_"
	LegacyPrefix = "KEEPGOING_"
)

type Var string

const (
	SessionDir    Var = "SESSION_DIR"
	RegistryDir   Var = "REGISTRY_DIR"
	RoutesFile    Var = "ROUTES_FILE"
	PanelOpener   Var = "PANEL_OPENER"
	NetProbe      Var = "NET_PROBE"
	NetProbeURL   Var = "NET_PROBE_URL"
	WebhookURL    Var = "WEBHOOK_URL"
	WebhookSecret Var = "WEBHOOK_SECRET"
	CortexRoot    Var = "CORTEX_ROOT"
)

const (
	Mode       Var = "MODE"
	ProbeTier  Var = "PROBE_TIER"
	ProbeModel Var = "PROBE_MODEL"
	Candidate  Var = "CANDIDATE"
)

var Set = []Var{SessionDir, RegistryDir, RoutesFile, CortexRoot, PanelOpener, NetProbe, NetProbeURL, WebhookURL, WebhookSecret}

var Locations = []Var{SessionDir, RegistryDir, RoutesFile, CortexRoot}

func (v Var) Name() string { return Prefix + string(v) }

func (v Var) Legacy() string { return LegacyPrefix + string(v) }

func (v Var) Lookup() (value, name string) {
	if s := os.Getenv(v.Name()); s != "" {
		return s, v.Name()
	}
	if s := os.Getenv(v.Legacy()); s != "" {
		return s, v.Legacy()
	}
	return "", ""
}

func (v Var) Get() string {
	s, _ := v.Lookup()
	return s
}

func (v Var) Disagrees() bool {
	a, b := os.Getenv(v.Name()), os.Getenv(v.Legacy())
	return a != "" && b != "" && a != b
}

var ErrDisagree = errors.New("set to different places")

func (v Var) Path() (value, name string, err error) {
	a, b := os.Getenv(v.Name()), os.Getenv(v.Legacy())
	if a != "" && b != "" && filepath.Clean(a) != filepath.Clean(b) {
		return "", "", &disagreement{v}
	}
	value, name = v.Lookup()
	return value, name, nil
}

type disagreement struct{ v Var }

func (d *disagreement) Error() string {
	return d.v.Name() + " and " + d.v.Legacy() + " are " + ErrDisagree.Error() + "; unset one of them"
}

func (d *disagreement) Unwrap() error { return ErrDisagree }

func (v Var) Pairs(value string) []string {
	return []string{v.Name() + "=" + value, v.Legacy() + "=" + value}
}

func (v Var) Both(into map[string]string, value string) map[string]string {
	if into == nil {
		into = map[string]string{}
	}
	into[v.Name()], into[v.Legacy()] = value, value
	return into
}

func LegacyOf(name string) (string, bool) {
	rest, ok := strings.CutPrefix(name, Prefix)
	if !ok {
		return "", false
	}
	for _, v := range Set {
		if string(v) == rest {
			return v.Legacy(), true
		}
	}
	return "", false
}

var SupervisorSession = []string{
	"BB_THREAD_ID", "BB_THREAD_STORAGE", "BB_PROJECT_ID", "BB_ENVIRONMENT_ID",
	"CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_MESSAGING_SOCKET", "CLAUDE_CODE_MESSAGING_TOKEN", "CLAUDE_PID", "CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT",
}

func IsSupervisorSession(name string) bool {
	for _, n := range SupervisorSession {
		if strings.EqualFold(name, n) {
			return true
		}
	}
	return false
}

func WithoutSupervisorSession(environ []string) []string {
	env := make([]string, 0, len(environ))
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if !IsSupervisorSession(name) {
			env = append(env, kv)
		}
	}
	return env
}
