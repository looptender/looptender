//go:build !darwin && !linux

package main

import "github.com/looptender/looptender/internal/cortexskills"

func scanCortexSkills(roots []cortexskills.Root) ([]cortexskills.Root, []cortexskills.Observation) {
	for i := range roots {
		roots[i].Code = "platform_unsupported"
	}
	return roots, nil
}
