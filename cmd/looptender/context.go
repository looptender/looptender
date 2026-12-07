package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/loopcontext"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

func contextCmd(e env, cfg *config.Config, cfgPath string, now time.Time, asJSON bool) int {
	v := loopcontext.Build(readContextInput(cfg, cfgPath, now))
	if asJSON {
		b, _ := json.MarshalIndent(v, "", "  ")
		fmt.Fprintln(e.stdout, string(b))
	} else {
		fmt.Fprint(e.stdout, v.Text())
	}
	if len(v.Unavailable) > 0 {
		return exitFailed
	}
	return exitOK
}

func readContextInput(cfg *config.Config, cfgPath string, now time.Time) loopcontext.Input {
	l := cfg.Loop
	if abs, err := filepath.Abs(cfgPath); err == nil {
		cfgPath = abs
	}
	var ctl *control.File
	if c, err := control.Load(l.StateDir); err == nil {
		ctl = &c
	}
	var st *state.File
	if s, err := state.Load(l.StateDir); err == nil {
		st = &s
	}
	in := supervise.ContextInput(cfg, initCommandPrefix(), commandQuote(cfgPath), ctl, st, now)
	in.Caller = os.Getenv("BB_THREAD_ID")
	return in
}
