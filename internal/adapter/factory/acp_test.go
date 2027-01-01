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

func TestGenericACPConfigCarriesModelAndEffort(t *testing.T) {
	got := GenericACPConfig(config.ACPConfig{Command: []string{"example-acp-agent"}, Workdir: "/example/project", Model: "example-model-large", Effort: "high"})
	if got.Model != "example-model-large" || got.Effort != "high" || got.Workdir != "/example/project" || len(got.Command) != 1 {
		t.Fatalf("GenericACPConfig = %+v", got)
	}
	if unset := GenericACPConfig(config.ACPConfig{Command: []string{"example-acp-agent"}, Workdir: "/example/project"}); unset.Model != "" || unset.Effort != "" {
		t.Fatalf("GenericACPConfig = %+v", unset)
	}
}
