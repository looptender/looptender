package factory

import (
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestFactoryBuildsGenericACPRunner(t *testing.T) {
	a, err := New(config.Agent{
		Adapter: "acp",
		ACP: &config.ACPConfig{
			Command: []string{"example-acp-agent", "--stdio"},
			Workdir: t.TempDir(),
			Env:     map[string]string{"EXAMPLE_ENV": "1"},
		},
	}, t.TempDir(), "primary")
	if err != nil || a.Name() != "acp" {
		t.Fatalf("factory.New acp: adapter=%v err=%v", a, err)
	}
	if _, err := New(config.Agent{Adapter: "acp"}, t.TempDir(), "primary"); err == nil {
		t.Fatal("factory.New acp without settings succeeded, want error")
	}
}
