package billingenv

import (
	"runtime"
	"strings"
)

type Variable struct {
	Name    string
	Effect  string
	Routing bool
}

const providerSwitchValue = " Any non-empty value is reported; whether Claude Code treats 0 or false as off for this switch is not documented."

var Claude = []Variable{
	{Name: "CLAUDE_CODE_USE_BEDROCK", Effect: "billed through Amazon Bedrock instead of the signed-in subscription." + providerSwitchValue},
	{Name: "CLAUDE_CODE_USE_VERTEX", Effect: "billed through Google Cloud's Agent Platform instead of the signed-in subscription." + providerSwitchValue},
	{Name: "CLAUDE_CODE_USE_FOUNDRY", Effect: "billed through Microsoft Foundry instead of the signed-in subscription." + providerSwitchValue},
	{Name: "CLAUDE_CODE_USE_ANTHROPIC_AWS", Effect: "billed through Claude Platform on AWS instead of the signed-in subscription." + providerSwitchValue},
	{Name: "CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD", Effect: "billed through Claude Models on Google Cloud instead of the signed-in subscription." + providerSwitchValue},
	{Name: "CLAUDE_CODE_USE_MANTLE", Effect: "billed through the Amazon Bedrock Mantle endpoint instead of the signed-in subscription." + providerSwitchValue},
	{Name: "ANTHROPIC_AUTH_TOKEN", Effect: "billed to that token instead of the signed-in subscription."},
	{Name: "ANTHROPIC_API_KEY", Effect: "billed to that key instead of the signed-in subscription."},
	{Name: "ANTHROPIC_PROFILE", Effect: "billed to that Anthropic profile instead of the signed-in subscription."},
	{Name: "ANTHROPIC_FEDERATION_RULE_ID", Effect: "billed to a Console organization through Workload Identity Federation instead of the signed-in subscription, when ANTHROPIC_ORGANIZATION_ID and an identity token are also set."},
	{Name: "ANTHROPIC_ORGANIZATION_ID", Effect: "billed to a Console organization through Workload Identity Federation instead of the signed-in subscription, when ANTHROPIC_FEDERATION_RULE_ID and an identity token are also set."},
	{Name: "ANTHROPIC_BASE_URL", Routing: true},
}

var Codex = []Variable{
	{Name: "CODEX_API_KEY", Effect: "billed to that key instead of the signed-in subscription."},
}

func WithoutBilling(vars []Variable, environ []string) []string {
	drop := make(map[string]bool, len(vars))
	for _, v := range vars {
		if !v.Routing {
			drop[v.Name] = true
		}
	}
	out := make([]string, 0, len(environ))
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if runtime.GOOS == "windows" {
			name = strings.ToUpper(name)
		}
		if !drop[name] {
			out = append(out, kv)
		}
	}
	return out
}

func Known(name string) bool {
	for _, list := range [][]Variable{Claude, Codex} {
		for _, v := range list {
			if v.Name == name {
				return true
			}
		}
	}
	return false
}

func Inherited(lookup func(string) (string, bool)) []string {
	names := []string{}
	for _, list := range [][]Variable{Claude, Codex} {
		for _, v := range list {
			if value, ok := lookup(v.Name); ok && strings.TrimSpace(value) != "" {
				names = append(names, v.Name)
			}
		}
	}
	return names
}

func OnlyKnown(names []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, name := range names {
		if Known(name) && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}
