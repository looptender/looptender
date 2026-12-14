package billingenv

import (
	"reflect"
	"strings"
	"testing"
)

func TestWithoutBillingKeepsRoutingAndUnlistedNames(t *testing.T) {
	environ := []string{
		"ANTHROPIC_API_KEY=stand-in",
		"EXAMPLE_KEEP=1",
		"CLAUDE_CODE_USE_MANTLE=1",
		"ANTHROPIC_BASE_URL=https://gateway.example.com",
		"ANTHROPIC_PROFILE=example-profile",
		"CLAUDE_CODE_OAUTH_TOKEN=stand-in",
		"NO_EQUALS_SIGN",
	}
	got := WithoutBilling(Claude, environ)
	want := []string{"EXAMPLE_KEEP=1", "ANTHROPIC_BASE_URL=https://gateway.example.com", "CLAUDE_CODE_OAUTH_TOKEN=stand-in", "NO_EQUALS_SIGN"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("kept %d entries, want %d", len(got), len(want))
	}
}

func TestListsHaveUniqueNamesAndEffects(t *testing.T) {
	seen := map[string]bool{}
	for _, list := range [][]Variable{Claude, Codex} {
		for _, v := range list {
			if v.Name == "" || seen[v.Name] {
				t.Fatalf("empty or repeated name %q", v.Name)
			}
			seen[v.Name] = true
			if v.Routing == (v.Effect != "") {
				t.Fatalf("%s: a billing variable needs an effect and a routing one has none", v.Name)
			}
		}
	}
}

func TestInheritedRecordsListedNonEmptyNamesOnly(t *testing.T) {
	const value = "stand-in-billing-value-1111"
	environ := map[string]string{
		"ANTHROPIC_API_KEY":       value,
		"CODEX_API_KEY":           value,
		"ANTHROPIC_BASE_URL":      "https://gateway.example.com",
		"ANTHROPIC_AUTH_TOKEN":    "  ",
		"CLAUDE_CODE_OAUTH_TOKEN": value,
		"EXAMPLE_UNLISTED":        value,
	}
	got := Inherited(func(name string) (string, bool) {
		v, ok := environ[name]
		return v, ok
	})
	want := []string{"ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL", "CODEX_API_KEY"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for _, name := range got {
		if !Known(name) || strings.ContainsAny(name, "=:/ ") {
			t.Fatalf("recorded %q, which is not a listed name", name)
		}
	}
	if none := Inherited(func(string) (string, bool) { return "", false }); none == nil || len(none) != 0 {
		t.Fatalf("an empty set must be recorded as empty, not missing: %#v", none)
	}
}

func TestOnlyKnownDropsUnlistedAndRepeatedNames(t *testing.T) {
	got := OnlyKnown([]string{"CODEX_API_KEY", "ANTHROPIC_API_KEY=stand-in", "EXAMPLE_UNLISTED", "CODEX_API_KEY", "stand-in-billing-value-1111"})
	if !reflect.DeepEqual(got, []string{"CODEX_API_KEY"}) {
		t.Fatalf("got %v", got)
	}
}
