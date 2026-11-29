package supervise

import (
	"context"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPromptAdmissionNeverSendsRefusedFile(t *testing.T) {
	for _, text := range []string{"x\xff", strings.Repeat("x", config.PromptFileMaxBytes+1)} {
		w := newWorld(t, true, false)
		path := filepath.Join(t.TempDir(), "prompt.md")
		if e := os.WriteFile(path, []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
		w.cfg.Loop.Prompt = "fallback must not escape"
		w.cfg.Loop.PromptFile = path
		p := w.primary(decide.Observation{State: decide.Idle})
		if _, e := Tick(context.Background(), w.cfg, w.opts(t0)); e == nil {
			t.Fatal("composition failure hidden")
		}
		if len(p.sent) != 0 {
			t.Fatal("refused prompt sent")
		}
	}
}
