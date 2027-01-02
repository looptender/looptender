package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
)

const chatPasteHeading = "Paste this into the chat once, so that its agent knows its loop."

func chatText(cfg *config.Config, sh initShell, cfgPath string) string {
	if _, _, ok := observedSessionRef(cfg); !ok {
		return ""
	}
	lines := []string{"The Looptender loop for this chat is " + sh.path(cfgPath) + ". To see its state, run `" + sh.command(cfgPath, "status") + "`."}
	if routes := observedLaneRoutesReady(cfg); len(routes) > 0 {
		lines = append(lines, "To work in parallel, start Looptender lanes with `"+sh.command(cfgPath, "lanes", "spawn")+"` (`"+sh.program()+" lanes spawn --help` lists the options; its --route is "+strings.Join(routes, " or ")+"), then run `"+sh.command(cfgPath, "lanes", "wait")+"` in the background to get their results.")
	}
	if cfg.Loop.Agent.WakesObserved() && waitReachesChat(cfg.Loop.Agent.Sessionpipe.Session) {
		lines = append(lines, sessionpipe.ListenWords)
	}
	return strings.Join(lines, "\n")
}

func observedLaneRoutesReady(cfg *config.Config) []string {
	if _, err := observedLaneProvider(cfg); err != nil {
		return nil
	}
	f, exists, err := nativelane.Load(cfg.Loop.StateDir)
	if err != nil || !exists || !f.Enabled {
		return nil
	}
	var ids []string
	for _, r := range lanesReviewRoutes(cfg, f.Provider()) {
		if r.err == nil && r.laneOnly {
			ids = append(ids, r.id)
		}
	}
	return ids
}

func printChatText(w io.Writer, heading string, cfg *config.Config, sh initShell, cfgPath string) {
	if text := chatText(cfg, sh, cfgPath); text != "" {
		if strings.Contains(text, sessionpipe.ListenWords) {
			heading += " A wake is sent to the chat only while sessionpipe wait runs in it."
		}
		fmt.Fprintf(w, "%s\n\n  %s\n\n", heading, strings.ReplaceAll(text, "\n", "\n  "))
	}
}

func printLanesAreOff(w io.Writer, cfg *config.Config, sh initShell, cfgPath string) {
	if harness, _, ok := observedSessionRef(cfg); !ok || harness != claudeCodeHarness || len(observedLaneRoutesReady(cfg)) > 0 {
		return
	}
	printInitStep(w, "Lanes, for work in parallel, are off. Turning them on is your step, in a terminal of your own: add lane_routes and progress.repositories to the configuration (docs/native-lanes.md shows how), then run this. It prints the text to paste into the chat again, with the lane commands:",
		sh.command(cfgPath, "lanes", "enable")+" --max-active <number> --max-per-day <number>")
}
