//go:build unix

package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/looptender/looptender/internal/registry"
)

func TestTheStatusReaderNamesTheLoopsProject(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	dir := filepath.Join(f.dir, "registry")
	file, err := registry.Load(dir)
	if err != nil || len(file.Entries) != 1 {
		t.Fatalf("registry = %+v %v", file, err)
	}
	item := readTelegramStatusItem(context.Background(), telegramPollConfig{RegistryDir: dir, DaemonQuery: inspectDaemon}, file.Entries[0], awayT0)
	if item.Project != "example-app" {
		t.Fatalf("project = %q", item.Project)
	}
}
