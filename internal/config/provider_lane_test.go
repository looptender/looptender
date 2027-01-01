package config

import (
	"strings"
	"testing"
)

func TestProviderLaneRuleIsSeparateFromResume(t *testing.T) {
	const list = `version: 1
candidates:
  - id: next
    adapter: claude
    provider: claude-code
    lanes: new-provider
    claude: {workdir: /example/project, model: example, effort: high, permission_mode: acceptEdits}
`
	fb, err := ParseFallbacks([]byte(list))
	if err != nil || fb.Candidates[0].Lanes != LanesNewProvider || fb.MovesNativeLanes() {
		t.Fatal("provider rule was lost or enabled resume", err)
	}
	for _, bad := range []string{strings.Replace(list, "effort: high, ", "", 1), strings.Replace(list, "lanes: new-provider", "billing: metered\n    lanes: new-provider", 1), strings.Replace(list, "lanes: new-provider", "lanes: other", 1)} {
		if _, err := ParseFallbacks([]byte(bad)); err == nil {
			t.Fatal("accepted invalid provider rule")
		}
	}
	if validLanes(LanesNewProvider) {
		t.Fatal("provider rule accepted on a BB step")
	}
}
