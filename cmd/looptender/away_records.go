package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/cortexjournal"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/telegram"
)

const awayTailBytes = 2 << 20

type awayChannel struct {
	Name string
	Send func(ctx context.Context, text string) error
}

type awayNoticed struct {
	Channel string `json:"channel"`
	Outcome string `json:"outcome"`
}

var awayTelegramChannel = func() *awayChannel {
	dir, err := resolveTelegramDir("")
	if err != nil {
		return nil
	}
	rec, paired, err := telegram.LoadPairing(dir)
	if err != nil || !paired {
		return nil
	}
	return &awayChannel{Name: "Telegram", Send: func(ctx context.Context, text string) error {
		token, err := telegram.LoadToken(dir)
		if err != nil {
			return err
		}
		client, err := telegram.NewClient(telegram.ClientConfig{Token: token, BaseURL: strings.TrimSpace(os.Getenv(telegram.APIURLEnv))})
		if err != nil {
			return err
		}
		_, err = client.SendMessage(ctx, telegram.SendMessageRequest{ChatID: rec.AllowedChatID, Text: telegram.FormatAlert(telegram.AlertSummary{Device: telegram.EffectiveDeviceLabel(rec), Loop: "away mode", Event: "away", Summary: text, At: time.Now().UTC()})})
		return err
	}}
}

func awayChannels(loops []awayLoopRef, scopes []string) []awayChannel {
	probe := away.Record{Scope: scopes}
	seen := map[string]bool{}
	var out []awayChannel
	for _, l := range loops {
		if l.cfg == nil || l.cfg.Loop.Report == nil || !probe.InScope(l.project, l.entry.Loop) {
			continue
		}
		rc := *l.cfg.Loop.Report
		rc.Events = []string{"all"}
		key := awayReportKey(rc)
		if seen[key] {
			continue
		}
		seen[key] = true
		loopName, stateDir := l.entry.Loop, l.entry.StateDir
		out = append(out, awayChannel{Name: studioReportPresetName(rc.Format, rc.Scheme) + " (" + loopName + ")", Send: func(ctx context.Context, text string) error {
			w, err := report.NewRecorded(rc, stateDir)
			if err != nil {
				return err
			}
			return w.Report(ctx, report.Event{Type: "away", Loop: loopName, Text: text, At: time.Now().UTC(), Data: map[string]any{"away": true}})
		}})
	}
	if tg := awayTelegramChannel(); tg != nil {
		out = append(out, *tg)
	}
	return out
}

func awayReportKey(r config.Report) string {
	b, _ := json.Marshal(r)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func awayNotify(e env, channels []awayChannel, text string) []awayNoticed {
	out := make([]awayNoticed, 0, len(channels))
	for _, c := range channels {
		ctx, cancel := context.WithTimeout(e.ctx, 20*time.Second)
		err := c.Send(ctx, text)
		cancel()
		outcome := "accepted by the channel; receipt unverified"
		if err != nil {
			outcome = "not accepted: " + err.Error()
		}
		out = append(out, awayNoticed{Channel: c.Name, Outcome: outcome})
	}
	return out
}

func awayNoticeText(r away.Record, extended bool) string {
	verb := "Away mode on"
	if extended {
		verb = "Away mode changed"
	}
	return fmt.Sprintf("%s · %s · until %s · %s · %s", verb, r.Level, awayEndText(r), strings.Join(r.Scope, ", "), r.ID)
}

func awayDigest(id string) string {
	sum := sha256.Sum256([]byte("away-start:" + id))
	return hex.EncodeToString(sum[:])
}

func awayBuildSummary(r away.Record, directory string, now time.Time) away.Summary {
	refs, err := awayLoops(directory)
	loops := []away.Loop{}
	journals := map[string]bool{}
	for _, l := range awayInScope(r, refs) {
		loops = append(loops, awayReadLoop(l, r.Since, journals))
	}
	s := away.Build(r, loops, awayApprovals(refs, r), now)
	if err != nil {
		s.Unread = append(s.Unread, "the loop registry")
		s.AllClear = false
	}
	return s
}

func awayApprovals(refs []awayLoopRef, r away.Record) int {
	n := 0
	for _, l := range awayInScope(r, refs) {
		n += len(pendingEnrollRequests(l.entry.StateDir))
	}
	return n
}

func awayReadLoop(l awayLoopRef, since time.Time, journals map[string]bool) away.Loop {
	out := away.Loop{Key: dockKey(l.entry.ID), Name: l.entry.Loop, Project: l.project}
	if ctl, err := control.Load(l.entry.StateDir); err == nil {
		out.Hold, out.HoldSince = away.HoldOf(ctl)
	}
	out.Events, out.EventsRead = awayReadEvents(l.entry.StateDir, since)
	if used, err := state.LoadSends(l.entry.StateDir); err == nil {
		out.SendsUsed, out.SendsRead = used, true
		if l.cfg != nil {
			out.SendsCap = l.cfg.Loop.Limits.MaxSends
		}
	}
	if f, _, err := nativelane.Load(l.entry.StateDir); err == nil {
		for _, ln := range f.Lanes {
			row := away.Lane{ID: ln.ID, State: ln.State, Outcome: ln.Outcome, Error: ln.ErrorClass, Finished: ln.Finished(), SpawnedAt: ln.SpawnedAt,
				Failed: ln.State == nativelane.Errored || ln.State == nativelane.NoHandoff || ln.State == nativelane.Unknown}
			if ln.SettledAt != nil {
				row.SettledAt = *ln.SettledAt
			}
			out.Lanes = append(out.Lanes, row)
		}
	}
	if ref, err := control.LoadMemoryDir(l.entry.StateDir); err == nil && ref != nil && ref.Path != "" && !journals[ref.Path] && l.cfg != nil && observeMemoryDir(ref.Path, memoryDirForbiddenRoots(l.cfg)).State == control.MemoryDirPresent {
		journals[ref.Path] = true
		out.Decisions = awayReadDecisions(ref.Path, since)
	}
	return out
}

func awayTail(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", filepath.Base(path))
	}
	start := max(int64(0), info.Size()-awayTailBytes)
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, awayTailBytes))
	if err != nil {
		return nil, err
	}
	if start > 0 {
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			data = data[i+1:]
		}
	}
	return data, nil
}

func awayReadEvents(stateDir string, since time.Time) ([]away.Event, bool) {
	data, err := awayTail(filepath.Join(stateDir, state.LogName))
	if os.IsNotExist(err) {
		return nil, true
	}
	if err != nil {
		return nil, false
	}
	var out []away.Event
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		var ev state.Event
		if json.Unmarshal(sc.Bytes(), &ev) != nil || ev.At.Before(since) {
			continue
		}
		dry, _ := ev.Extra["dryRun"].(bool)
		if dry {
			continue
		}
		out = append(out, away.Event{At: ev.At, Event: ev.Event, Action: ev.Action, Reason: awayReasonCode(ev.Reason), Outcome: ev.Outcome, Failed: ev.Event == "tick" && (ev.Error != "" || ev.Outcome == "failed")})
	}
	return out, sc.Err() == nil
}

func awayReasonCode(s string) string {
	if len(s) > 64 || strings.ContainsAny(s, " /\\:\n") {
		return ""
	}
	return s
}

func awayReadDecisions(memoryDir string, since time.Time) []away.Decision {
	data, err := awayTail(filepath.Join(memoryDir, cortexjournal.Path))
	if err != nil {
		return nil
	}
	entries, _ := cortexjournal.Parse(data)
	var out []away.Decision
	for _, en := range entries {
		if en.Op == cortexjournal.OpDecision && !en.Time.Before(since) {
			out = append(out, away.Decision{File: en.File, At: en.Time, By: en.By.Kind})
		}
	}
	return out
}

func awaySummaryText(s away.Summary) string {
	var b strings.Builder
	head := "All clear"
	if !s.AllClear {
		head = fmt.Sprintf("%d need you", s.Counts.NeedsYou)
	}
	end := "now (still away)"
	if !s.Ongoing {
		end = s.EndedAt.Local().Format("2006-01-02 15:04")
	}
	fmt.Fprintf(&b, "%s · %s at %s · %s · %s → %s\n", head, s.ID, s.Level, strings.Join(s.Scope, ", "), s.Since.Local().Format("2006-01-02 15:04"), end)
	sends := fmt.Sprintf("%d sent", s.Counts.Sends)
	if s.Counts.SendsCap > 0 {
		sends = fmt.Sprintf("%d sent (caps %d)", s.Counts.Sends, s.Counts.SendsCap)
	}
	fmt.Fprintf(&b, "%d loops · %d checks · %s · %d decided · %d lanes · %d failed\n", s.Loops, s.Counts.Checks, sends, s.Counts.Decided, s.Counts.Lanes, s.Counts.Failed)
	if len(s.NeedsYou) > 0 || s.Approvals > 0 {
		b.WriteString("\nNeeds you\n")
		for _, n := range s.NeedsYou {
			fmt.Fprintf(&b, "  %s: %s\n", n.Loop, awayHoldText(n.Kind))
		}
		if s.Approvals > 0 {
			fmt.Fprintf(&b, "  %d approvals waiting in Studio\n", s.Approvals)
		}
	}
	if len(s.Decisions) > 0 {
		b.WriteString("\nDecided while you were away\n")
		for _, d := range s.Decisions {
			fmt.Fprintf(&b, "  %s  %s  %s (%s)\n", d.At.Local().Format("15:04"), d.Loop, d.File, d.By)
		}
	}
	if len(s.Failures) > 0 {
		b.WriteString("\nFailed\n")
		for _, f := range s.Failures {
			what := "check failed"
			if f.Kind == away.FailLane {
				what = "lane failed"
			}
			if f.Detail != "" {
				what += ": " + awayCodeText(f.Detail)
			}
			fmt.Fprintf(&b, "  %s  %s  %s\n", f.At.Local().Format("15:04"), f.Loop, what)
		}
	}
	if len(s.Lanes) > 0 {
		b.WriteString("\nLanes\n")
		for _, l := range s.Lanes {
			what := awayCodeText(l.State)
			if l.Outcome != "" {
				what += ", " + awayCodeText(l.Outcome)
			}
			fmt.Fprintf(&b, "  %s  %s  %s\n", l.Loop, l.ID, what)
		}
	}
	if len(s.Controls) > 0 {
		b.WriteString("\nHolds and controls\n")
		for _, c := range s.Controls {
			fmt.Fprintf(&b, "  %s  %s  %s\n", c.At.Local().Format("15:04"), c.Loop, awayCodeText(c.Action))
		}
	}
	if len(s.Unread) > 0 {
		fmt.Fprintf(&b, "\nCould not read: %s\n", strings.Join(s.Unread, "; "))
	}
	if s.Truncated {
		b.WriteString("Longer lists were cut to their newest 50 rows.\n")
	}
	b.WriteString("Built from records only; no transcript was read.\n")
	return b.String()
}

var awayCodeWords = map[string]string{
	"running":    "running",
	"settled":    "finished",
	"no_handoff": "ended without a handoff",
	"error":      "stopped with an error",
	"unknown":    "outcome unknown",
	"complete":   "complete",
	"waiting":    "waiting for you",
	"unfinished": "unfinished",
	"superseded": "superseded",
	"await_user": "waiting for you",
	"pause":      "paused",
	"resume":     "resumed",
	"stop":       "stopped",
	"start":      "started",
}

func awayCodeText(code string) string {
	if code == "" {
		return ""
	}
	words, ok := awayCodeWords[code]
	if !ok {
		words = strings.ReplaceAll(code, "_", " ")
	}
	return words + " (" + code + ")"
}

func awayHoldText(kind string) string {
	switch kind {
	case away.HoldStop:
		return "stopped"
	case away.HoldPaused:
		return "paused"
	case away.HoldQuestion:
		return "a question waits for you"
	case away.HoldAwaitUser:
		return "waiting for you"
	case away.HoldEpisode:
		return "held after repeated turns"
	case away.HoldBrief:
		return "a brief waits for review"
	}
	return kind
}
