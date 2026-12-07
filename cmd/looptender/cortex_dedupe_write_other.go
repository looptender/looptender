//go:build !darwin && !linux

package main

import (
	"errors"

	"github.com/looptender/looptender/internal/cortexdedupe"
)

func writeCortexDedupeProposals(string, []cortexdedupe.Pair, float64) (int, int, error) {
	return 0, 0, errors.New("proposal_write_refused")
}
