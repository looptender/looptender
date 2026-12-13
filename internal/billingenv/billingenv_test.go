package billingenv

import (
	"reflect"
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
