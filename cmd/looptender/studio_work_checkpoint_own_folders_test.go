package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
)

func TestStudioWorkCheckpointSuccessorPassesTheOwnFoldersSetting(t *testing.T) {
	for _, optIn := range []bool{false, true} {
		carriesAgreement := expectLaneAgreement(t)
		origDeps := lanesNativeDeps
		t.Cleanup(func() { lanesNativeDeps = origDeps })
		h, sess, key, laneID, stateDir, _ := setupStudioCheckpointPanel(t, true, nativelane.Lane{ID: "spawn-src", State: nativelane.Settled})
		cfgPath := filepath.Join(filepath.Dir(stateDir), "keepgoing.yaml")
		raw, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		cfg := string(raw)
		start, end := strings.Index(cfg, "  adapter: bb\n"), strings.Index(cfg, "  prompt: ")
		if start < 0 || end < start {
			t.Fatalf("unexpected fixture configuration:\n%s", cfg)
		}
		loop := "  adapter: claude\n  provider: claude-code\n  claude: {workdir: /private/example/app, cli: /example/bin/claude, model: example-sonnet, extra_args: [--add-dir, /example/notes]}\n"
		if optIn {
			loop += "  lanes_own_folders_only: true\n"
		}
		cfg = cfg[:start] + loop + cfg[end:]
		cfg = strings.Replace(cfg, "  fallbacks: fallbacks.yaml\n", "", 1)
		cfg = strings.Replace(cfg, "    failover_on: [rate_limit]\n", "    failover_on: []\n", 1)
		if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := config.Load(cfgPath); err != nil {
			t.Fatalf("rewritten configuration: %v\n%s", err, cfg)
		}
		routesPath, err := config.StandardRoutesPath()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(routesPath), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(routesPath, []byte("version: 1\nredundancy: {min_healthy: 1, span: provider}\nprobe: {every: 4h, ttl: 6h}\nroutes:\n  - id: claude-cont\n    provider: claude-code\n    model: example-sonnet\n    effort: medium\n    group: claude-cont-limit\n    enter: headless\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		var started []config.Agent
		lanesNativeDeps = nativelane.Deps{
			Now: func() time.Time { return dockNow },
			Git: func(context.Context, string, ...string) error { return nil },
			Start: func(_ context.Context, a config.Agent, _, _ string) error {
				started = append(started, a)
				return nil
			},
		}
		base := "api/v2/work/" + key + "/lanes/" + laneID
		wPrep := studioLocalRequest(h, sess, http.MethodPost, base+"/checkpoint/prepare", studioWorkCheckpointPrepareRequest{Route: "claude-cont", SpawnSuccessor: true, SuccessorID: "spawn-dst", SuccessorBranch: "lt/spawn-dst"})
		var prep studioWorkCheckpointReply
		if wPrep.Code != http.StatusOK || json.Unmarshal(wPrep.Body.Bytes(), &prep) != nil || prep.Preview == nil {
			t.Fatalf("prepare: %d %s", wPrep.Code, wPrep.Body.String())
		}
		wConf := studioLocalRequest(h, sess, http.MethodPost, base+"/checkpoint/confirm", studioWorkCheckpointConfirmRequest{Form: prep.Form})
		var conf studioWorkCheckpointReply
		if wConf.Code != http.StatusOK || json.Unmarshal(wConf.Body.Bytes(), &conf) != nil || conf.Result == nil || conf.Result.SuccessorLane == nil {
			t.Fatalf("confirm: %d %s", wConf.Code, wConf.Body.String())
		}
		if len(started) != 1 || started[0].Claude == nil {
			t.Fatalf("started %+v", started)
		}
		if kept := slices.Contains(started[0].Claude.ExtraArgs, "--add-dir"); kept == optIn {
			t.Fatalf("opted in %t: successor args %v", optIn, started[0].Claude.ExtraArgs)
		}
		carriesAgreement(stateDir, "spawn-dst")
	}
}
