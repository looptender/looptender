package main

import "github.com/looptender/looptender/internal/cortexdedupe"

func writeCortexDedupeProposals(dir string, pairs []cortexdedupe.Pair, threshold float64) (written, existing int, err error) {
	names := make([]string, len(pairs))
	for i, p := range pairs {
		names[i] = p.File
	}
	return writeCortexProposalFiles(dir, cortexdedupe.ProposalDir, names, func(i int) []byte {
		return cortexdedupe.ProposalJSON(pairs[i], threshold)
	})
}
