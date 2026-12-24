package daemoninfo

import (
	"context"
	"strings"
	"testing"
)

func TestTheClaudeFolderIsComparedWithoutBeingShown(t *testing.T) {
	const folder = "/private/example/accounts/example-a"
	dir := t.TempDir()
	s, err := Start(dir, "example-build", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := Query(context.Background(), dir)
	if err != nil || got.ClaudeFolder != nil || got.ClaudeFolder.Is(folder) {
		t.Fatalf("an unset folder must stay unrecorded: %+v %v", got.ClaudeFolder, err)
	}
	s.SetClaudeFolder(folder, true)
	got, err = Query(context.Background(), dir)
	if err != nil || !got.ClaudeFolder.Known() || !got.ClaudeFolder.FromVariable || !got.ClaudeFolder.Is(folder+"/") || got.ClaudeFolder.Is("/private/example/accounts/example-b") {
		t.Fatalf("%+v %v", got.ClaudeFolder, err)
	}
	if raw := rawSnapshot(t, dir); strings.Contains(raw, "example-a") {
		t.Fatalf("the answer shows the folder: %s", raw)
	}
	s.SetClaudeFolder("", true)
	got, err = Query(context.Background(), dir)
	if err != nil || got.ClaudeFolder == nil || got.ClaudeFolder.Known() || got.ClaudeFolder.Is("") {
		t.Fatalf("%+v %v", got.ClaudeFolder, err)
	}
	var none *Server
	none.SetClaudeFolder(folder, false)
}
