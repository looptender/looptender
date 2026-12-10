//go:build !darwin && !linux

package main

import (
	"errors"
	"os"
)

func accountClaudeQuotaOpen(string) (*os.File, error) {
	return nil, errors.New("unverified_cli")
}
