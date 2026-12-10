//go:build !darwin && !linux

package main

import (
	"context"
	"errors"
)

type accountClaudeImageCache struct{}

var accountClaudeImages = &accountClaudeImageCache{}

func (*accountClaudeImageCache) verified(context.Context, string) (string, error) {
	return "", errors.New("unverified_cli")
}
