package config

import "testing"

func TestNativeMovePlanningDoesNotEnableConfiguration(t *testing.T) {
	if _, err := ParseFallbacks([]byte("version: 1\ncandidates:\n  - id: small\n    adapter: claude\n    provider: claude-code\n    lanes: same\n    claude: {workdir: /example/project, model: small}\n")); err == nil {
		t.Fatal("enabled lane moves before the runner is available")
	}
}
