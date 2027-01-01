//go:build !darwin && !linux

package main

import (
	"context"
	"errors"
)

type accountClaudeImageCache struct{}

var accountClaudeImages = &accountClaudeImageCache{}

func (*accountClaudeImageCache) verified(context.Context, string) (string, func() error, func(), error) {
	return "", nil, nil, errors.New("unverified_cli")
}

func accountClaudeLauncherSafe(string, string) bool { return false }
