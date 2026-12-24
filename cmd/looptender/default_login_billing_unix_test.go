//go:build !windows

package main

import (
	"context"
	"io"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/daemoninfo"
)

func TestARunningSupervisorReportsItsClaudeFolder(t *testing.T) {
	f, _ := defaultLoginFixture(t, nil)
	folder := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", folder)
	cfg, err := config.Load(f.config)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan int, 1)
	go func() { done <- daemon(env{ctx: ctx, stdout: io.Discard, stderr: io.Discard}, cfg, f.config, true) }()
	waitFor(t, func() bool {
		s, err := daemoninfo.Query(context.Background(), f.state)
		return err == nil && s.ClaudeFolder.Is(folder) && s.ClaudeFolder.FromVariable && s.Phase == "waiting"
	}, "the supervisor's folder")
	cancel()
	<-done
}
