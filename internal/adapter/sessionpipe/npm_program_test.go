package sessionpipe

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/testnpm"
)

func TestAWakeReachesAnNpmProgram(t *testing.T) {
	f := newFixture(t)
	program := testnpm.Install(t, filepath.Join(t.TempDir(), "Example & Person", "npm"), "sessionpipe", "{\"waiting\":[\""+harness+":"+session+"\"]}", true)
	a := New(config.Sessionpipe{Session: harness + ":" + session, EventsFile: f.file, Send: config.SessionpipeSendWakeOnly, CLI: program.Path}, t.TempDir())
	_ = a.Send(t.Context(), "go\nnow", adapter.ModeAuto)
	for until := time.Now().Add(20 * time.Second); len(program.Calls(t)) < 2 && time.Now().Before(until); {
		time.Sleep(50 * time.Millisecond)
	}
	want := []string{"ask", harness + ":" + session, "--quiet", "--json", "--text", "-"}
	if calls := program.Calls(t); len(calls) != 2 || !reflect.DeepEqual(calls[0].Args, []string{"control", "status", "--json"}) || !reflect.DeepEqual(calls[1].Args, want) || calls[1].Stdin != "go\nnow" {
		t.Errorf("calls %q, want the status read and then %q", calls, want)
	}
}
