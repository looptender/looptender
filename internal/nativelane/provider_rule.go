package nativelane

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

type ProviderRule struct {
	TaskDigest string            `json:"taskDigest"`
	TaskBytes  int               `json:"taskBytes"`
	TrailingLF int               `json:"trailingLF,omitempty"`
	SameLogin  bool              `json:"sameLogin,omitempty"`
	Steps      map[string]string `json:"steps"`
}

func taskDigest(task string) string {
	sum := sha256.Sum256([]byte(task))
	return hex.EncodeToString(sum[:])
}

func validRuleDigest(value string) bool {
	b, err := hex.DecodeString(value)
	return err == nil && len(b) == sha256.Size
}

func (l Lane) validProviderRule() bool {
	rule := l.ProviderRule
	if rule == nil {
		return l.PendingMove == nil || l.PendingMove.FromSession == ""
	}
	if l.MoveSettings == "" || l.LaneRepository() || !validRuleDigest(rule.TaskDigest) || rule.TaskBytes <= 0 || rule.TaskBytes > MaxPrompt || rule.TrailingLF < 0 || rule.TrailingLF > MaxPrompt-rule.TaskBytes || len(rule.Steps) == 0 {
		return false
	}
	for id, settings := range rule.Steps {
		if !config.ValidRouteID(id) || id == state.Primary || !validRuleDigest(settings) {
			return false
		}
	}
	if p := l.PendingMove; p != nil {
		if p.FromSession == "" {
			return rule.SameLogin && rule.Steps[p.To] == ""
		}
		return p.FromSession == l.SessionID && rule.Steps[p.To] == p.Settings
	}
	return true
}

func (l Lane) originalTask(dir string) (string, bool) {
	if l.ProviderRule == nil || !l.validProviderRule() || !ValidID(l.ID) {
		return "", false
	}
	root, err := os.OpenRoot(LaneDir(dir, l.ID))
	if err != nil {
		return "", false
	}
	defer root.Close()
	fi, err := root.Lstat(PromptName)
	if err != nil || !fi.Mode().IsRegular() {
		return "", false
	}
	f, err := root.Open(PromptName)
	if err != nil {
		return "", false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(fi, info) {
		return "", false
	}
	r := l.ProviderRule
	body := make([]byte, r.TaskBytes)
	if _, err := io.ReadFull(f, body); err != nil {
		return "", false
	}
	task := string(body) + strings.Repeat("\n", r.TrailingLF)
	if taskDigest(task) != r.TaskDigest {
		return "", false
	}
	return task, true
}

func providerPermission(a config.Agent, handoff string) string {
	switch {
	case a.Adapter == "claude" && a.Claude != nil:
		args := a.Claude.ExtraArgs
		for _, arg := range args {
			name, _, _ := strings.Cut(arg, "=")
			if strings.HasPrefix(name, "-") && name != "--allowedTools" && name != "--allowed-tools" {
				return ""
			}
		}
		own := ClaudeHandoffRules(ClaudeRulePath(filepath.Dir(handoff)))
		for _, rule := range ClaudeToolRules(args, "--allowedTools", "--allowed-tools") {
			if !slices.Contains(own, rule) {
				return ""
			}
		}
		return config.HeadlessPermissionWord("claude", a.Claude.PermissionMode)
	case a.Adapter == "codex" && a.Codex != nil:
		return config.HeadlessPermissionWord("codex", a.Codex.Sandbox)
	}
	return ""
}

func providerSettings(a config.Agent, handoff string, getenv func(string) string) string {
	provider := RouteProvider(a)
	if a.Provider != "" && a.Provider != provider || CheckRoute(a, provider) != nil || a.BillingBasis().API() || !state.PlainModelName(a.Model()) || providerPermission(a, handoff) == "" || loginOf(a, getenv) == "" {
		return ""
	}
	for key := range routeEnvironment(a) {
		if accounts.LoginSelector(provider, []string{key}) != "" {
			return ""
		}
	}
	return settingsAtSpawn(a, getenv)
}

func providerTarget(c config.Candidate, source config.Agent, l Lane, dir string, getenv func(string) string) (config.Agent, string) {
	if c.Disabled || c.Lanes != config.LanesNewProvider || c.Adapter == l.Adapter || c.Provider != RouteProvider(c.Agent) || c.Effort() == "" || !c.EffortReadable() || !slices.Contains(config.RouteEfforts(c.Provider), c.Effort()) {
		return config.Agent{}, ""
	}
	handoff := HandoffPath(dir, l.ID)
	requested := c.Agent
	var word string
	switch {
	case requested.Claude != nil && requested.Adapter == "claude":
		word = config.HeadlessPermissionWord("claude", requested.Claude.PermissionMode)
	case requested.Codex != nil && requested.Adapter == "codex":
		word = config.HeadlessPermissionWord("codex", requested.Codex.Sandbox)
	}
	current := providerPermission(source, handoff)
	if current == "" || word == "" {
		return config.Agent{}, ""
	}
	mode, ok := config.HeadlessPermissionMode(c.Adapter, config.LowerPermission(current, word))
	if !ok {
		return config.Agent{}, ""
	}
	if requested.Claude != nil {
		claude := *requested.Claude
		claude.PermissionMode = mode
		requested.Claude = &claude
	} else {
		codex := *requested.Codex
		codex.Sandbox = mode
		requested.Codex = &codex
	}
	dest, err := LaneAgentWith(requested, l.Worktree, handoff, l.ID, true)
	if err != nil {
		return config.Agent{}, ""
	}
	settings := providerSettings(dest, handoff, getenv)
	if settings == "" {
		return config.Agent{}, ""
	}
	return dest, digestSettings([]string{word, settings})
}

func grantProviderSteps(r Request, l Lane, agent config.Agent, task string, getenv func(string) string) *ProviderRule {
	if r.MoveRoutes == nil || l.MoveLogin == "" || providerSettings(agent, HandoffPath(r.StateDir, l.ID), getenv) == "" {
		return nil
	}
	var steps map[string]string
	for _, c := range r.MoveRoutes.Candidates {
		if _, settings := providerTarget(c, agent, l, r.StateDir, getenv); settings != "" {
			if steps == nil {
				steps = map[string]string{}
			}
			steps[c.ID] = settings
		}
	}
	if len(steps) == 0 {
		return nil
	}
	n := len(strings.TrimRight(task, "\n"))
	return &ProviderRule{TaskDigest: taskDigest(task), TaskBytes: n, TrailingLF: len(task) - n, Steps: steps, SameLogin: r.MoveRoutes.MovesNativeLanes()}
}
