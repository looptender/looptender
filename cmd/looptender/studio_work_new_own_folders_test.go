package main

import (
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestStudioWorkNewPassesTheOwnFoldersSetting(t *testing.T) {
	for _, optIn := range []bool{false, true} {
		env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)
		raw, err := os.ReadFile(env.entry.ConfigPath)
		if err != nil {
			t.Fatal(err)
		}
		cfg := strings.Replace(string(raw), "  claude:\n", "  claude:\n    extra_args: [--add-dir, /example/notes]\n", 1)
		if optIn {
			cfg = strings.Replace(cfg, "  adapter: claude\n", "  adapter: claude\n  lanes_own_folders_only: true\n", 1)
		}
		if err := os.WriteFile(env.entry.ConfigPath, []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
		w := env.post(studioWorkNewPrepare, studioWorkNewPrepareRequest{Parent: env.parentKey, ID: "docs-lane", Repo: env.repo, Base: "origin/main", Branch: "cb/docs-lane", Route: "primary", Brief: "Write fictional API docs."}, env.formToken(), env.session)
		var prep studioWorkNewReply
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &prep) != nil || prep.Preview == nil {
			t.Fatalf("prepare %d %s", w.Code, w.Body.String())
		}
		w = env.post(studioWorkNewConfirm, studioWorkNewConfirmRequest{Action: studioWorkNewAction}, prep.Preview.Form, env.session)
		var conf studioWorkNewReply
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &conf) != nil || conf.Result == nil || conf.Result.Outcome != "done" {
			t.Fatalf("confirm %d %s", w.Code, w.Body.String())
		}
		if len(env.startedAgents) != 1 || env.startedAgents[0].Claude == nil {
			t.Fatalf("started %+v", env.startedAgents)
		}
		if kept := slices.Contains(env.startedAgents[0].Claude.ExtraArgs, "--add-dir"); kept == optIn {
			t.Fatalf("opted in %t: lane args %v", optIn, env.startedAgents[0].Claude.ExtraArgs)
		}
	}
}
