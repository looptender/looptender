package factory

import (
	"reflect"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestFactoryBuildsGrokBuildACPOnlyWhenChosen(t *testing.T) {
	work := t.TempDir()
	a, err := New(config.Agent{Adapter: "cursor", Cursor: &config.Cursor{CLI: "grok", Workdir: work, Transport: config.CursorTransportACP}}, t.TempDir(), "primary")
	if err != nil || a.Name() != "cursor" {
		t.Fatalf("acp: %v %v", a, err)
	}
	got := GrokACPCommand(config.Cursor{CLI: "grok", Model: "grok-example"})
	if want := []string{"grok", "agent", "--no-leader", "--model", "grok-example", "stdio"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("command %v", got)
	}
	for _, arg := range append(got, GrokACPCommand(config.Cursor{})...) {
		if strings.Contains(arg, "approve") || strings.Contains(arg, "yolo") || arg == "--leader" {
			t.Fatalf("never always-approve or the shared leader: %v", got)
		}
	}
	print, err := New(config.Agent{Adapter: "cursor", Cursor: &config.Cursor{CLI: "agent", Workdir: work}}, t.TempDir(), "primary")
	if err != nil || print.Name() != "cursor" {
		t.Fatalf("print: %v %v", print, err)
	}
	if reflect.TypeOf(print) == reflect.TypeOf(a) {
		t.Fatal("the print transport keeps its own runner")
	}
}
