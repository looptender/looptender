package nativelane

import (
	"os"
	"testing"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/testhome"
)

func TestMain(m *testing.M) {
	runner.MaybeRunTurn()
	if mode := os.Getenv("EXAMPLE_LANE_ACP"); mode != "" {
		os.Exit(exampleLaneACP(mode))
	}
	testhome.Main(m)
}
