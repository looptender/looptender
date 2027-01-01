package nativelane

import (
	"testing"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/testhome"
)

func TestMain(m *testing.M) {
	runner.MaybeRunTurn()
	testhome.Main(m)
}
