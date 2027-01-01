package main

import "github.com/looptender/looptender/internal/config"

const grokAuthenticateNoEffect = "cursor.authenticate has no effect: looptender never starts a Grok Build sign-in."

func grokLoginCommand(a config.Agent) string {
	if a.Cursor == nil || a.Cursor.Env["GROK_HOME"] == "" {
		return "grok login"
	}
	return "GROK_HOME=" + shellQuote(a.Cursor.Env["GROK_HOME"]) + " grok login"
}

func grokAuthenticateWarnings(cfg *config.Config) []string {
	set := func(a config.Agent) bool { return a.Cursor != nil && a.Cursor.Authenticate }
	var out []string
	if set(cfg.Loop.Agent) {
		out = append(out, grokAuthenticateNoEffect+" Remove it from this loop.")
	}
	if cfg.FallbackSet != nil {
		for _, c := range cfg.FallbackSet.Candidates {
			if set(c.Agent) {
				out = append(out, grokAuthenticateNoEffect+" Remove it from route "+c.ID+".")
			}
		}
	}
	return out
}
