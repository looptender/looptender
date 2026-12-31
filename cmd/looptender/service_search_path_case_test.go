package main

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestServicePathCheckIgnoresCaseForAFolderNotThereYet(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("file names differ by case here")
	}
	root := t.TempDir()
	cfg := &config.Config{Loop: config.Loop{StateDir: filepath.Join(root, "state"), Agent: config.Agent{Claude: &config.Claude{Workdir: filepath.Join(root, "Project")}}}}
	if !agentWritableFolders(cfg).check(filepath.Join(root, "project", "bin"), "").any() {
		t.Fatal("another spelling of the folder was accepted")
	}
}
