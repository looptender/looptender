//go:build unix

package live

import (
	"context"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestEachEndingSignalReachesTheRun(t *testing.T) {
	if len(Signals) != 4 {
		t.Fatalf("signals %v", Signals)
	}
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT} {
		ctx, stop := Notify(context.Background())
		if err := syscall.Kill(syscall.Getpid(), sig); err != nil {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(10 * time.Second):
			t.Errorf("%v did not interrupt the run", sig)
		}
		stop()
	}
}

func TestCommandsRunOutsideTheTerminalsForegroundGroup(t *testing.T) {
	out, err := run(quick, "/bin/sh", "-c", "ps -o pgid= -p $$")
	if err != nil {
		t.Fatal(err)
	}
	group, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		t.Fatal(err)
	}
	if group == syscall.Getpgrp() {
		t.Errorf("the command shares this process's group %d, so a Control-C at the terminal would reach it", group)
	}
}
