package main

import (
	"slices"
	"strconv"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/registry"
)

type studioReviewAtLimit struct {
	Key     string         `json:"key"`
	Loop    string         `json:"loop"`
	AtLimit *studioAtLimit `json:"atLimit,omitempty"`
	Problem string         `json:"problem,omitempty"`
	Text    string         `json:"text,omitempty"`
}

const (
	studioReviewLoopUnread    = "configuration_unavailable"
	studioReviewRecordsUnread = "records_unavailable"
)

var studioReviewAtLimitProblems = map[string]string{
	studioReviewLoopUnread:    "This loop's configuration cannot be read, so it is not known whether it gains this route or what it would do at a limit.",
	studioReviewRecordsUnread: "This loop gains this route, but its settings or records cannot be read now, so what it would do at a limit is not known.",
}

func studioAddLoopLines(out routeChangeOut) []string {
	if out.loopsUnknown {
		return []string{"The loops on this device cannot be read, so it is not known which of them gain this route."}
	}
	gain, unread := 0, 0
	for _, lp := range out.Loops {
		switch {
		case lp.Problem != "":
			unread++
		case !slices.Equal(lp.Before, lp.After):
			gain++
		}
	}
	lines := []string{"Loops that follow the default order and gain this route at their next check: " + strconv.Itoa(gain) + "."}
	if unread > 0 {
		lines = append(lines, "Loops whose configuration cannot be read, so it is not known whether they gain this route: "+strconv.Itoa(unread)+".")
	}
	return lines
}

func (c *panelChanges) studioStandardAddAtLimit(out routeChangeOut, now time.Time) []studioReviewAtLimit {
	reviewed := map[config.SourceKind][]byte{config.SourceStandardRoutes: out.next}
	var rows []studioReviewAtLimit
	for _, lp := range out.Loops {
		switch {
		case lp.Problem != "":
			rows = append(rows, studioReviewAtLimitProblem(lp.entry, studioReviewLoopUnread))
		case !slices.Equal(lp.Before, lp.After):
			rows = append(rows, c.studioReviewAtLimitOf(lp.entry, reviewed, now))
		}
	}
	return rows
}

func (c *panelChanges) studioOwnAddAtLimit(entry registry.Entry, p *fallbackAddPlan, now time.Time) []studioReviewAtLimit {
	reviewed := map[config.SourceKind][]byte{config.SourceFallbacks: p.fallbacksYAML}
	if p.configYAML != nil {
		reviewed[config.SourceConfig] = p.configYAML
	}
	return []studioReviewAtLimit{c.studioReviewAtLimitOf(entry, reviewed, now)}
}

func (c *panelChanges) studioReviewAtLimitOf(entry registry.Entry, reviewed map[config.SourceKind][]byte, now time.Time) studioReviewAtLimit {
	if _, ok := clientConfig(entry); !ok {
		return studioReviewAtLimitProblem(entry, studioReviewRecordsUnread)
	}
	cfg, err := config.LoadReviewed(entry.ConfigPath, reviewed)
	if err != nil {
		return studioReviewAtLimitProblem(entry, studioReviewRecordsUnread)
	}
	facts := atLimitFactsRead(entry, cfg, now)
	if facts == nil {
		return studioReviewAtLimitProblem(entry, studioReviewRecordsUnread)
	}
	var switching *studioSwitching
	if facts.claudeDir != "" && c.reader != nil {
		switching = routerSwitchingRecorded(c.reader.routerDir, c.reader.accountsDir)
	}
	return studioReviewAtLimit{Key: dockKey(entry.ID), Loop: entry.Loop, AtLimit: studioAtLimitOf(facts, switching, false)}
}

func studioReviewAtLimitProblem(entry registry.Entry, problem string) studioReviewAtLimit {
	return studioReviewAtLimit{Key: dockKey(entry.ID), Loop: entry.Loop, Problem: problem, Text: studioReviewAtLimitProblems[problem]}
}

func atLimitFactsRead(entry registry.Entry, cfg *config.Config, now time.Time) *atLimitFacts {
	ctl, issue := clientControl(entry, cfg)
	if issue != "" {
		return nil
	}
	var reg *health.Registry
	if currentRoutes(cfg) != nil {
		loaded, err := health.Load(cfg.Loop.StateDir)
		if err != nil {
			return nil
		}
		reg = loaded
	}
	return atLimitFactsOf(cfg, reg, clientControlsOf(ctl), now)
}
