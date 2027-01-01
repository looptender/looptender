package config

import (
	"strings"
	"testing"
)

func TestNativeMoveSettingOnCurrentHeadlessStepsOnly(t *testing.T) {
	const list = `version: 1
candidates:
  - id: smaller
    adapter: claude
    provider: claude-code
    lanes: same
    claude: {workdir: /example/project, model: small, effort: medium}
`
	fb, err := ParseFallbacks([]byte(list))
	if err != nil || !fb.MovesNativeLanes() {
		t.Fatalf("configured step %v %v", fb, err)
	}
	if _, err := ParseFallbacks([]byte(strings.Replace(list, "lanes: same", "lanes: always", 1))); err == nil {
		t.Fatal("invalid opt-in accepted")
	}
	l := Loop{Agent: Agent{Adapter: "claude", Provider: "claude-code", Group: "first", Claude: &Claude{Workdir: "/example/project", Model: "large", Effort: "medium"}}}
	rt := Route{ID: "small", Provider: "claude-code", Model: "small", Group: "small", Enter: EnterHeadless, Lanes: LanesSame}
	resolved, _ := (&Routes{Version: 1, Routes: []Route{rt}}).Resolve(l)
	if !resolved.MovesNativeLanes() {
		t.Fatal("lost standard step setting")
	}
	if saved, ok := ResolveSaved(l, rt, resolved); !ok || saved.Lanes != "" {
		t.Fatalf("saved route retained authority: %+v", saved)
	}
}
