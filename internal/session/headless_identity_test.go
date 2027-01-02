package session

import (
	"errors"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestAntigravityAndACPRoutesHaveAWorkingDirectorySession(t *testing.T) {
	dir := t.TempDir()
	for _, a := range []config.Agent{
		{Adapter: "antigravity", Antigravity: &config.Antigravity{Workdir: dir}},
		{Adapter: "acp", ACP: &config.ACPConfig{Workdir: dir}},
	} {
		id, ok := Of(a)
		if !ok || id.Kind != a.Adapter || id.ID != CleanPath(dir) {
			t.Errorf("%s: identity %+v, %v", a.Adapter, id, ok)
		}
	}
}

func TestTwoACPLoopsInOneFolderTakeTurns(t *testing.T) {
	sessions, work := t.TempDir(), t.TempDir()
	first, _ := Of(config.Agent{Adapter: "acp", ACP: &config.ACPConfig{Command: []string{"example-agent-one"}, Workdir: work}})
	second, _ := Of(config.Agent{Adapter: "acp", ACP: &config.ACPConfig{Command: []string{"example-agent-two"}, Workdir: work}})
	a, err := Take(sessions, first, Holder{Loop: "example-loop-a", PID: 1})
	if err != nil {
		t.Fatal(err)
	}
	var claimed *ClaimedError
	if _, err := Take(sessions, second, Holder{Loop: "example-loop-b", PID: 2}); !errors.As(err, &claimed) || claimed.Holder == nil || claimed.Holder.Loop != "example-loop-a" {
		t.Fatalf("second loop while the first checks: %v", err)
	}
	a.Release()
	b, err := Take(sessions, second, Holder{Loop: "example-loop-b", PID: 2})
	if err != nil {
		t.Fatalf("second loop after the first: %v", err)
	}
	b.Release()
}
