package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/cortexjournal"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/telegram"
)

const awayTailBytes = 2 << 20

type awayPush interface {
	Text() string
	Data() map[string]any
}

type awayChannel struct {
	Name string
	Send func(ctx context.Context, n awayPush) error
}

type awayNotice struct {
	Changed bool
	Level   string
	Until   time.Time
	Open    bool
	Loops   int
	Now     time.Time
}

func (n awayNotice) untilText() string {
	end, now := n.Until.Local(), n.Now.Local()
	if end.Year() == now.Year() && end.YearDay() == now.YearDay() {
		return end.Format("15:04")
	}
	return end.Format("Mon 2 Jan 15:04")
}

func (n awayNotice) Text() string {
	verb := "started"
	if n.Changed {
		verb = "changed"
	}
	level := n.Level
	if level != "" {
		level = strings.ToUpper(level[:1]) + level[1:]
	}
	loops := "loops"
	if n.Loops == 1 {
		loops = "loop"
	}
	end := "until " + n.untilText()
	if n.Open {
		end = "until you're back, at most until " + n.untilText()
	}
	return fmt.Sprintf("Away mode %s (%s), %s · %d %s", verb, level, end, n.Loops, loops)
}

func (n awayNotice) Data() map[string]any {
	return map[string]any{"changed": n.Changed, "level": n.Level, "until": n.untilText(), "open": n.Open, "loops": n.Loops}
}

type awayNoticed struct {
	Channel string `json:"channel"`
	Outcome string `json:"outcome"`
	Reached bool   `json:"-"`
}

var awayTelegramDir = func() (string, error) { return resolveTelegramDir("") }

var awayChannelNames = map[string]string{"bb-push": "BB push", "telegram": "Telegram", "slack": "Slack", "discord": "Discord", "ntfy": "ntfy", "pushover": "Pushover"}

func awayTelegramChannel() (awayChannel, bool) {
	dir, err := awayTelegramDir()
	if err != nil {
		return awayChannel{}, false
	}
	rec, ok, err := telegram.LoadPairing(dir)
	if err != nil || !ok || rec.AllowedChatID == 0 {
		return awayChannel{}, false
	}
	return awayChannel{Name: "Telegram", Send: func(ctx context.Context, n awayPush) error {
		token, err := telegram.LoadToken(dir)
		if err != nil {
			return err
		}
		client, err := telegram.NewNoticeClient(dir, rec.AllowedChatID, telegram.ClientConfig{Token: token, BaseURL: strings.TrimSpace(os.Getenv(telegram.APIURLEnv))})
		if err != nil {
			return err
		}
		text := telegram.FormatAlert(telegram.AlertSummary{Device: telegram.EffectiveDeviceLabel(rec), Loop: "away mode", Event: "away", Summary: report.AwayText(n.Data()), At: awayNow().UTC()})
		_, err = client.SendMessage(ctx, telegram.SendMessageRequest{ChatID: rec.AllowedChatID, Text: text, LinkPreviewOptions: &telegram.LinkPreviewOptions{IsDisabled: true}})
		return err
	}}, true
}

func awayUnusedReports(loops []awayLoopRef, r away.Record) []string {
	var names []string
	for _, l := range loops {
		if l.cfg == nil || l.cfg.Loop.Report == nil || awayChannelNames[l.cfg.Loop.Report.Format] == "" || !awayReports(r, l) {
			continue
		}
		if _, changed := configChanged(l.cfg); changed {
			names = append(names, l.entry.Loop)
		}
	}
	return names
}

func awayUnusedLine(name string) string {
	return "the report channel of loop " + name + " was not used: its configuration changed or its record cannot be read"
}

const awayUnusedShown = 5

func awayUnusedNote(names []string) string {
	switch n := len(names); {
	case n == 0:
		return ""
	case n == 1:
		return "The report channel of loop " + names[0] + " was not used: its configuration changed or its record cannot be read."
	case n > awayUnusedShown:
		names = append(slices.Clone(names[:awayUnusedShown]), fmt.Sprintf("%d more", n-awayUnusedShown))
	}
	return "The report channels of loops " + panelJoin(names) + " were not used: their configuration changed or their record cannot be read."
}

func awayUnusedCount(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("The report channel of %d %s was not used: the configuration changed or its record cannot be read. `looptender away status` at the device names %s.", n, plural(n, "loop", "loops"), plural(n, "it", "them"))
}

func awayChannels(loops []awayLoopRef, r away.Record) []awayChannel {
	seen := map[string]bool{}
	var out []awayChannel
	tg, paired := awayTelegramChannel()
	if paired {
		out = append(out, tg)
	}
	for _, l := range loops {
		if l.cfg == nil || l.cfg.Loop.Report == nil || !r.InScope(l.key, l.entry.Loop) {
			continue
		}
		if _, changed := configChanged(l.cfg); changed {
			continue
		}
		format := l.cfg.Loop.Report.Format
		name, ok := awayChannelNames[format]
		if !ok || (format == "telegram" && paired) {
			continue
		}
		rc := *l.cfg.Loop.Report
		rc.Events = []string{"away"}
		rc.Source = awayDevice()
		key := awayReportKey(rc)
		if seen[key] {
			continue
		}
		seen[key] = true
		stateDir := l.entry.StateDir
		out = append(out, awayChannel{Name: name, Send: func(ctx context.Context, n awayPush) error {
			w, err := report.NewRecorded(rc, stateDir)
			if err != nil {
				return err
			}
			return w.Report(ctx, awayChannelEvent(format, n, time.Now().UTC()))
		}})
	}
	return out
}

func awayChannelEvent(format string, n awayPush, at time.Time) report.Event {
	e := report.Event{Type: "away", Loop: "away mode", Text: report.AwayText(n.Data()), At: at}
	if format == "bb-push" {
		e.Text, e.Data = n.Text(), n.Data()
	}
	return e
}

type awayChannelView struct {
	Name   string `json:"name"`
	Poller string `json:"poller,omitempty"`

	restart, version string
}

func awayChannelViews(channels []awayChannel) []awayChannelView {
	out := make([]awayChannelView, 0, len(channels))
	for _, c := range channels {
		v := awayChannelView{Name: c.Name}
		if c.Name == "Telegram" {
			v.Poller = "unknown"
			if dir, err := awayTelegramDir(); err == nil {
				p := telegramPollerStatus(dir)
				v.Poller, v.restart, v.version = p.State, p.Restart, p.Version
			}
		}
		out = append(out, v)
	}
	return out
}

func awayChannelsText(views []awayChannelView) string {
	if len(views) == 0 {
		return "none; a start needed the Touch ID or password check"
	}
	parts := make([]string, 0, len(views))
	for _, v := range views {
		switch v.Poller {
		case "not_running":
			parts = append(parts, v.Name+" (outgoing only: no poller is running, so buttons and replies get no answer)")
		case "unknown":
			parts = append(parts, v.Name+" (whether a poller runs is unknown)")
		case pollerOlder:
			parts = append(parts, v.Name+" (outgoing; "+telegramPollerOlderText(telegramPollerView{State: v.Poller, Restart: v.restart, Version: v.version})+", so its buttons and replies may get no answer)")
		default:
			parts = append(parts, v.Name)
		}
	}
	return strings.Join(parts, ", ")
}

func awayChannelList(channels []awayChannel) string {
	names := make([]string, 0, len(channels))
	for _, c := range channels {
		names = append(names, c.Name)
	}
	return awayJoinNames(names)
}

func awayAcceptedBy(results []awayNoticed) string {
	var names []string
	for _, n := range results {
		if n.Outcome != "not accepted" {
			names = append(names, n.Channel)
		}
	}
	if len(names) == 0 {
		return "No channel"
	}
	return awayJoinNames(names)
}

func awayJoinNames(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func awayReportKey(r config.Report) string {
	b, _ := json.Marshal(r)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func awayNotify(parent context.Context, channels []awayChannel, n awayPush) ([]awayNoticed, bool) {
	out := make([]awayNoticed, 0, len(channels))
	accepted := false
	for _, c := range channels {
		ctx, cancel := context.WithTimeout(parent, 20*time.Second)
		err := c.Send(ctx, n)
		cancel()
		outcome := "accepted by the channel; receipt unverified"
		if err != nil {
			outcome = "not accepted"
		} else {
			accepted = true
		}
		out = append(out, awayNoticed{Channel: c.Name, Outcome: outcome, Reached: err == nil})
	}
	return out, accepted
}

func awayNoticeFor(r away.Record, changed bool, loops []awayLoopRef, now time.Time) awayNotice {
	return awayNotice{Changed: changed, Level: r.Level, Until: r.End(), Open: r.Until.IsZero(), Loops: len(awayInScope(r, loops)), Now: now}
}

func awayDigest(id string) string {
	sum := sha256.Sum256([]byte("away-start:" + id))
	return hex.EncodeToString(sum[:])
}

var awaySummaryLimit = 20 * time.Second

var awaySummaryBuild = awayBuildSummary

var awaySummaryGrace = 2 * time.Second

func awayBuildSummaryWithin(parent context.Context, r away.Record, directory string, now time.Time) (away.Summary, bool) {
	build, limit, grace := awaySummaryBuild, awaySummaryLimit, awaySummaryGrace
	ctx, cancel := context.WithTimeout(parent, limit)
	defer cancel()
	done := make(chan away.Summary, 1)
	go func() { done <- build(ctx, r, directory, now) }()
	select {
	case s := <-done:
		if ctx.Err() != nil {
			return away.Summary{}, false
		}
		return s, true
	case <-ctx.Done():
	}
	cancel()
	select {
	case <-done:
	case <-time.After(grace):
	}
	return away.Summary{}, false
}

func awayBuildSummary(ctx context.Context, r away.Record, directory string, now time.Time) away.Summary {
	refs, err := awayLoops(directory)
	loops := []away.Loop{}
	journals := map[string]bool{}
	for _, l := range refs {
		if !awayReports(r, l) {
			continue
		}
		if ctx.Err() != nil {
			return away.Summary{}
		}
		loops = append(loops, awayReadLoop(l, r.Since, journals))
	}
	queued, readable := awayQueued(r.ID)
	s := away.Build(r, loops, awayApprovals(refs, r), now).WithQuestions(queued, readable)
	s.Progress = awayLoadProgressBar(r)
	s.TelegramNotices, _ = telegramNoticesText(awayTelegramNotices())
	s = s.WithPermissionNotices(awayPermissionRows(r, now))
	if err != nil {
		s.Unread = append(s.Unread, "the loop registry")
		s.UnreadLoops = -1
		s.AllClear = false
	}
	return s
}

func awayApprovals(refs []awayLoopRef, r away.Record) int {
	n := 0
	for _, l := range refs {
		if awayReports(r, l) {
			n += len(pendingEnrollRequests(l.entry.StateDir))
		}
	}
	return n
}

func awayReadLoop(l awayLoopRef, since time.Time, journals map[string]bool) away.Loop {
	out := away.Loop{ID: l.entry.ID, Key: dockKey(l.entry.ID), Name: l.entry.Loop, Project: l.project, ProjectKey: l.key}
	out.ConfigUnread, out.ConfigChanged = l.cfg == nil, l.cfg != nil && l.unsure
	ctl, err := control.Load(l.entry.StateDir)
	out.ControlUnread = err != nil
	if err == nil {
		out.Hold, out.HoldSince = away.HoldOf(ctl)
	}
	st, err := state.Load(l.entry.StateDir)
	out.StateUnread = err != nil
	if err == nil && st.AwaitingReported && out.Hold == "" && !ctl.Completed {
		out.Hold = away.HoldAwaitUser
	}
	out.Events, out.EventsRead = awayReadEvents(l.entry.StateDir, since)
	if used, err := state.LoadSends(l.entry.StateDir); err == nil {
		out.SendsUsed, out.SendsRead = used, true
		if l.cfg != nil {
			out.SendsCap = l.cfg.Loop.Limits.MaxSends
		}
	}
	f, _, err := nativelane.Load(l.entry.StateDir)
	out.LanesUnread = err != nil
	if err == nil {
		for _, ln := range f.Lanes {
			row := away.Lane{ID: ln.ID, State: ln.State, Outcome: ln.Outcome, Error: ln.ErrorClass, Finished: ln.Finished(), SpawnedAt: ln.SpawnedAt,
				Failed: ln.State == nativelane.Errored || ln.State == nativelane.NoHandoff || ln.State == nativelane.Unknown}
			if ln.SettledAt != nil {
				row.SettledAt = *ln.SettledAt
			}
			out.Lanes = append(out.Lanes, row)
		}
	}
	if l.repo != "" && !l.unsure && !journals[l.key] {
		journals[l.key] = true
		var read bool
		out.Decisions, read = awayReadDecisions(l.repo, since)
		out.DecisionsUnread = !read
	}
	return out
}

var awayTailChecked = func(string) {}

func awayOpenRegular(path string) (*os.File, os.FileInfo, error) {
	before, err := snapshot.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%s is not a regular file", filepath.Base(path))
	}
	awayTailChecked(path)
	f, err := os.OpenFile(path, os.O_RDONLY|awayOpenFlags, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err == nil && (!info.Mode().IsRegular() || !os.SameFile(before, info)) {
		err = fmt.Errorf("%s changed while it was read", filepath.Base(path))
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

func awayTail(path string) ([]byte, error) {
	f, info, err := awayOpenRegular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	start := max(int64(0), info.Size()-awayTailBytes)
	data, err := io.ReadAll(io.NewSectionReader(f, start, awayTailBytes))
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

func awayCortexMemory(repo string) (string, error) {
	matched, base, _, err := lookupCortexForRepos([]string{repo})
	if err != nil {
		return "", err
	}
	if matched == nil || base == "" || !control.ValidCortexSlug(matched.Slug) {
		return "", nil
	}
	return awayPlainFolder(base, matched.Slug, "memory")
}

func awayCortexJournal(repo string) (string, error) {
	memory, err := awayCortexMemory(repo)
	if err != nil || memory == "" {
		return "", err
	}
	dir, err := awayPlainFolder(memory, cortexjournal.Dir)
	if err != nil || dir == "" {
		return "", err
	}
	return filepath.Join(dir, cortexjournal.Name), nil
}

func awayPlainFolder(dir string, parts ...string) (string, error) {
	for _, part := range parts {
		dir = filepath.Join(dir, part)
		info, err := os.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		if !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 {
			return "", fmt.Errorf("%s is not a plain directory", part)
		}
	}
	return dir, nil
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

var awayCodePattern = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)

func awayReasonCode(s string) string {
	if !awayCodePattern.MatchString(s) {
		return ""
	}
	return s
}

func awayReadDecisions(repo string, since time.Time) ([]away.Decision, bool) {
	path, err := awayCortexJournal(repo)
	if err != nil {
		return nil, false
	}
	if path == "" {
		return nil, true
	}
	data, err := awayTail(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, true
	}
	if err != nil {
		return nil, false
	}
	entries, _ := cortexjournal.Parse(data)
	var out []away.Decision
	for _, en := range entries {
		if en.Op == cortexjournal.OpDecision && !en.Time.Before(since) {
			out = append(out, away.Decision{File: en.File, At: en.Time, By: en.By.Kind, Away: en.Away})
		}
	}
	return out, true
}

func awayOneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return unicode.ReplacementChar
		}
		return r
	}, s)
}

func awaySummaryText(s away.Summary) string {
	var b strings.Builder
	head := "All clear"
	if !s.AllClear {
		head = fmt.Sprintf("%d need you", s.Counts.NeedsYou)
	}
	if s.UnreadLoops > 0 {
		head += fmt.Sprintf(" · %s could not be fully read, so more may need you", awayLoopCount(s.UnreadLoops))
	} else if len(s.Unread) > 0 {
		head += " · some records could not be read, so more may need you"
	}
	end := "now (still away)"
	if !s.Ongoing {
		end = s.EndedAt.Local().Format("2006-01-02 15:04")
	}
	fmt.Fprintf(&b, "%s · %s at %s · %s · %s → %s\n", head, s.ID, awayLevelHistory(away.Record{Level: s.Level, Extras: s.Extras, Changes: s.LevelChanges, Since: s.Since}), strings.Join(s.Scope, ", "), s.Since.Local().Format("2006-01-02 15:04"), end)
	sends := fmt.Sprintf("%d sent", s.Counts.Sends)
	if s.Counts.SendsCap > 0 {
		sends = fmt.Sprintf("%d sent (caps %d)", s.Counts.Sends, s.Counts.SendsCap)
	}
	fmt.Fprintf(&b, "%s · %s · %s · %d decided · %s · %d failed\n", awayLoopCount(s.Loops), awayCount(s.Counts.Checks, "check", "checks"), sends, s.Counts.Decided, awayCount(s.Counts.Lanes, "lane", "lanes"), s.Counts.Failed)
	if s.Progress != nil {
		fmt.Fprintf(&b, "Progress: %s\n", awayOneLine(s.Progress.AltText))
	}
	if s.ForwardsFailed > 0 {
		b.WriteString(awayForwardsFailedText(s.ForwardsFailed, s.ForwardFailedAt) + "\n")
	}
	if s.ForwardsFolded > 0 {
		b.WriteString(awayForwardsFoldedText(s.ForwardsFolded) + "\n")
	}
	if s.TelegramNotices != "" {
		b.WriteString(s.TelegramNotices + "\n")
	}
	for _, row := range s.PermissionNotices {
		b.WriteString(awayPermissionText(row) + "\n")
	}
	if n := s.PermissionNoticesOmitted; n > 0 {
		fmt.Fprintf(&b, "%d more permission prompt %s not listed\n", n, plural(n, "line is", "lines are"))
	}
	if len(s.NeedsYou) > 0 || s.Approvals > 0 || len(s.Questions) > 0 {
		b.WriteString("\nNeeds you\n")
		for _, n := range s.NeedsYou {
			fmt.Fprintf(&b, "  %s: %s\n", n.Loop, awayHoldText(n.Kind))
		}
		if s.Approvals > 0 {
			fmt.Fprintf(&b, "  %d approvals waiting in Studio\n", s.Approvals)
		}
		awayQuestionsText(&b, s.Questions)
	}
	if len(s.Decisions) > 0 {
		b.WriteString("\nDecided while you were away\n")
		for _, d := range s.Decisions {
			note := ""
			if d.Away != "" {
				note = ", under " + d.Away
			}
			if d.AfterReturn {
				note += ", after return"
			}
			fmt.Fprintf(&b, "  %s  %s  %s (%s%s)\n", d.At.Local().Format("15:04"), d.Loop, awayOneLine(d.File), awayOneLine(d.By), note)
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

func awayLoopCount(n int) string {
	return awayCount(n, "loop", "loops")
}

func awayCount(n int, one, many string) string {
	return fmt.Sprintf("%d %s", n, plural(n, one, many))
}

func awayHoldText(kind string) string {
	switch kind {
	case away.HoldStop:
		return "stopped"
	case away.HoldPaused:
		return "paused"
	case away.HoldRefused:
		return "held after a refusal"
	case away.HoldRestricted:
		return "held after an account restriction"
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

func awayForwardsFailedText(n int, at time.Time) string {
	notices := "notice"
	if n != 1 {
		notices = "notices"
	}
	return fmt.Sprintf("Telegram did not confirm %d %s while you were away (last at %s); they are not sent again", n, notices, at.Local().Format("2006-01-02 15:04"))
}

func awayForwardsFoldedText(n int) string {
	return fmt.Sprintf("%d %s over the Telegram limit (%d an absence, %d a minute) %s held back and counted with the held notices", n, plural(n, "notice", "notices"), away.MaxForwards, away.ForwardsPerMinute, plural(n, "was", "were"))
}

func awayUnrecordedText(n int, at time.Time) string {
	notices := "notice was"
	if n != 1 {
		notices = "notices were"
	}
	return fmt.Sprintf("At least %d Telegram %s sent although the away record could not be written (last at %s), so the limit on immediate notices may not have held", n, notices, at.Local().Format("2006-01-02 15:04"))
}

func awayLoadProgressBar(r away.Record) *away.ProgressBar {
	dir, err := awayDir()
	if err != nil {
		return nil
	}
	rec, err := away.LoadProgress(dir, r.ID)
	if err != nil || rec == nil {
		return nil
	}
	return away.BuildProgressFromRecord(*rec, r.Since)
}
