//go:build !darwin && !linux

package main

import "errors"

func writeCortexProposalFiles(string, string, []string, func(int) []byte) (int, int, error) {
	return 0, 0, errors.New("proposal_write_refused")
}
