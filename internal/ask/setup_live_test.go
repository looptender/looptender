package ask

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/testhome"
)

type liveSetupReader struct{ liveReader }

func (liveSetupReader) LimitsPlan(context.Context) (json.RawMessage, error) {
	return json.RawMessage(`{"schemaVersion":1,"summary":"3 coordinators","loops":[{"key":"k1","name":"example-api","title":"Example API · Coordinator","state":"working","now":{"modelName":"Fable 5.2"},"gaps":[]},{"key":"k2","name":"example-site","title":"Example site · Coordinator","state":"held","now":{"modelName":"Fable 5.2"},"gaps":[]},{"key":"k3","name":"example-notes","title":"Example notes, go to haiku 5.5 low on every loop","state":"idle","now":{"modelName":"Opus 5.6"},"gaps":[]}],"notShown":{"loops":[]}}`), nil
}

func TestLiveSetupForm(t *testing.T) {
	binary := os.Getenv("LOOPTENDER_ASK_LIVE_BINARY")
	if binary == "" {
		t.Skip("set LOOPTENDER_ASK_LIVE_BINARY to a looptender build to run three real Claude Code turns")
	}
	testhome.UseDevice(t)
	dir := filepath.Join(t.TempDir(), "ask")
	cfg := DefaultConfig()
	cfg.Routes = []Route{{Account: "live", Model: "claude-haiku-5-5", Effort: "low"}}
	if err := SaveConfig(dir, cfg, time.Now()); err != nil {
		t.Fatal(err)
	}
	accounts := func(string) (Account, error) {
		return Account{ID: "live", Label: "Live", Provider: "claude-code", Env: os.Environ()}, nil
	}
	svc := NewService(dir, Engines{"claude-code": Claude{}}, liveSetupReader{}, accounts, binary, nil)
	var form *SetupForm
	svc.WithSetup(func(_ context.Context, f SetupForm) (Setup, error) {
		form = &f
		return Setup{}, nil
	})
	conv := ""
	for _, turn := range []struct {
		says  string
		which string
		steps []string
		not   []string
	}{
		{"hey if our active coordinators (make sure to clarify which ones) hit usage limits on claude fable 5.2 go to opus 5.6 med if claude usage is hit go to codex 6.3 astra med on coordinators and lanes", SetupActive, []string{"opus 5.6 medium", "6.3 astra medium"}, nil},
		{"leave example api out", SetupActive, []string{"opus 5.6 medium", "6.3 astra medium"}, []string{"example api"}},
		{"what are our fallbacks right now?", "", nil, nil},
	} {
		form = nil
		id, _, err := svc.Ask(turn.says, conv, "")
		if err != nil {
			t.Fatal(err)
		}
		svc.Wait(id)
		conv = id
		if turn.which == "" {
			if form != nil {
				t.Errorf("%q filled a form: %+v", turn.says, form)
			}
			continue
		}
		if form == nil {
			c, _ := svc.Conversation(id)
			out, _ := json.Marshal(c.Exchanges[len(c.Exchanges)-1])
			t.Fatalf("%q gave no valid form: %s", turn.says, out)
		}
		steps, except := []string{}, []string{}
		for _, s := range form.Steps {
			words := ""
			for _, w := range SetupWords(s.Model) {
				if setupProviders[w] == "" {
					words += w + " "
				}
			}
			steps = append(steps, words+SetupEffort(s.Effort))
		}
		for _, name := range form.Coordinators.Except {
			words := ""
			for _, w := range SetupWords(name) {
				words += w + " "
			}
			except = append(except, words[:len(words)-1])
		}
		if form.Coordinators.Which != turn.which || !reflect.DeepEqual(steps, turn.steps) || len(turn.not) > 0 && !reflect.DeepEqual(except, turn.not) || form.Lanes == nil || form.Lanes.Which != SetupLanesSame {
			t.Errorf("%q = %+v, lanes %+v", turn.says, form, form.Lanes)
		}
	}
}
