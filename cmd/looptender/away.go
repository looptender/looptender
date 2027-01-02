package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/telegram"
	"github.com/looptender/looptender/internal/userdir"
)

const afkUsage = "usage: looptender afk [--for DURATION | --24h | --until TIME] [--scope project:NAME | --scope loop:NAME ... | --scope all | --scope phone] [--level quiet|routine|extended] [--extra NAME ...] [--digest 1h|2h|4h|8h|off] [--directory DIR] [--json]"

const backUsage = "usage: looptender back [--directory DIR] [--json]"

const awayUsage = "usage: looptender away status [--json]\n" +
	"       looptender away line [--from person|agent|looptender] [-c looptender.yaml]\n" +
	"       looptender away hook print claude-code\n" +
	"       looptender away ask --question-file FILE [--urgent] [-c looptender.yaml] [--json]\n" +
	"       looptender away lower (--level quiet|routine | --drop-extra NAME) [--json]\n" +
	"       looptender away summary [--id ID] [--directory DIR] [--json]\n" +
	"       looptender away history [--json]\n" +
	"       looptender away phone-scope [--scope project:NAME | --scope loop:NAME ... | --scope all | --clear] [--json]"

const awayNotPerson = "going away is a person's step: it is accepted only from an ordinary terminal outside BB, with no BB thread identity and no loop supervisor marker in this process or any process that started it; nothing changed. Ending or lowering away mode works from anywhere (`looptender back`)"

var (
	awayNow      = time.Now
	awayByPerson = replyByPerson
	awayDevice   = claimDevice
	awayDir      = func() (string, error) { return userdir.State(away.DirName) }
	awayWorkDir  = os.Getwd
	awayPresence = func() presenceChecker { return localPresence }
)

type awayScopeFlag []string

func (s *awayScopeFlag) String() string { return strings.Join(*s, ",") }

func (s *awayScopeFlag) Set(v string) error {
	if strings.TrimSpace(v) != "" {
		*s = append(*s, v)
	}
	return nil
}

type awayLoopRef struct {
	entry   registry.Entry
	cfg     *config.Config
	project string
	repo    string
	key     string
	unsure  bool
}

func afkCommand(e env, args []string) int {
	fs := flag.NewFlagSet("afk", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	level := fs.String("level", "", "how much is handed over: quiet (no decisions), routine (the decisions the project's rules already let a coordinator take) or extended (routine plus the extras you name; asks Touch ID or the password). Default: routine for a new absence, the current level when already away")
	forFlag := fs.Duration("for", 0, "how long you are away (at most 72h, or 24h at extended); --24h is short for --for 24h, and any length works the same way")
	untilFlag := fs.String("until", "", "when you are back: HH:MM (the next such time) or an RFC 3339 time")
	digest := fs.String("digest", "", "how often a digest of counts is pushed while away: 1h, 2h, 4h, 8h or off (default 2h; running afk again keeps the current cadence)")
	var scopes awayScopeFlag
	fs.Var(&scopes, "scope", "project:NAME or loop:NAME (repeatable; default: the project of the current directory); all: every current loop on this device, named and fixed at the start; phone: the saved phone scope")
	var extras awayScopeFlag
	fs.Var(&extras, "extra", "with --level extended: "+strings.Join(away.Extras, ", ")+" (repeatable; replaces the current set)")
	directory := fs.String("directory", "", "private registry directory (default: the registry in the user configuration directory)")
	asJSON := fs.Bool("json", false, "print the away record as JSON")
	short := awayShortLengths(fs, args)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		e.errf("%s", afkUsage)
		return exitUsage
	}
	if fs.NArg() != 0 || (*forFlag != 0 && *untilFlag != "") || len(*short) > 1 || (len(*short) == 1 && (*forFlag != 0 || *untilFlag != "")) {
		e.errf("%s", afkUsage)
		return exitUsage
	}
	if len(*short) == 1 {
		*forFlag = (*short)[0]
	}
	if !awayByPerson() {
		e.errf("afk refused: %s", awayNotPerson)
		return exitFailed
	}
	now := awayNow().UTC()
	var until time.Time
	if *untilFlag != "" {
		t, err := parseAwayUntil(*untilFlag, awayNow())
		if err != nil {
			e.errf("afk refused: %v; nothing changed", err)
			return exitUsage
		}
		until = t.UTC()
	}
	loops, regErr := awayLoops(*directory)
	if regErr != nil {
		e.errf("afk refused: the loop registry could not be read (%v); nothing changed", regErr)
		return exitFailed
	}
	dir, err := awayDir()
	if err != nil {
		e.errf("afk refused: %v; nothing changed", err)
		return exitFailed
	}
	resolved, known, scopeNote, err := awayResolveScopes(dir, *directory, scopes, true)
	if err != nil {
		e.errf("afk refused: %v; nothing changed", err)
		return exitUsage
	}
	scopes = resolved
	if len(scopes) == 0 {
		p, err := awayCurrentProject(loops)
		if err != nil {
			e.errf("afk refused: %v; nothing changed", err)
			return exitUsage
		}
		known = append(known, p)
		scopes = awayScopeFlag{away.ScopeProject + ":" + p.Name}
	}
	if scopeNote != "" && *asJSON {
		fmt.Fprintln(e.stderr, scopeNote)
	} else if scopeNote != "" {
		fmt.Fprintln(e.stdout, scopeNote)
	}
	cur, _ := away.Load(dir)
	plan, err := awayPlanStart(cur, *level, extras, *digest, scopes, known, loops, until, *forFlag, now)
	if err != nil {
		e.errf("afk refused: %v; nothing changed", err)
		return exitUsage
	}
	res, err := awayRunStart(e.ctx, plan, dir, awayPresence())
	if line := telegramNoticesLine(awayTelegramNotices()); line != "" {
		e.errf("%s", line)
	}
	var refusedPresence *awayPresenceRefused
	switch {
	case errors.As(err, &refusedPresence):
		if refusedPresence.level == away.Extended {
			e.errf("afk refused: %v. Run this at the device, or go away at routine", err)
		} else {
			e.errf("afk refused: %v. Pair Telegram with `looptender telegram setup`, or set up a report channel for a loop in scope, or run this at the device", err)
		}
		return exitFailed
	case err != nil && res.record == nil:
		e.errf("afk refused: %v; nothing changed", err)
		return exitFailed
	case err != nil:
		e.errf("afk: %v", err)
		return exitFailed
	}
	r, extended, results, accepted := res.record, res.extended, res.results, res.accepted
	for _, name := range awayUnusedReports(loops, *r) {
		to := e.stdout
		if *asJSON {
			to = e.stderr
		}
		fmt.Fprintf(to, "notice: %s; `looptender status` says what to do\n", awayUnusedLine(name))
	}
	if !res.noChannel && !accepted {
		fmt.Fprintln(e.stdout, "notice: no channel accepted the start notice, so nobody was told that away mode started")
		for _, n := range results {
			fmt.Fprintf(e.stdout, "notice: %s %s\n", n.Channel, n.Outcome)
		}
		if res.unseen {
			e.errf("afk: away mode ended at once: nobody was told it started, and the Touch ID or password check did not confirm it. Pair Telegram with `looptender telegram setup`, or set up a report channel for a loop in scope, or run this at the device")
			return exitFailed
		}
	}
	if *asJSON {
		return awayPrintJSON(e, struct {
			Away    away.Record   `json:"away"`
			Changed bool          `json:"changed"`
			Notices []awayNoticed `json:"notices"`
		}{*r, extended, results})
	}
	verb := "away"
	if extended {
		verb = "still away"
	}
	fmt.Fprintf(e.stdout, "%s: %s at %s, %s, until %s. No permission, route, control or hold changed; the return summary is built from records only.\n", verb, r.ID, awayLevelText(*r), strings.Join(r.Scope, ", "), awayEndText(*r))
	fmt.Fprintf(e.stdout, "agents in scope are told with their next wake: %s\n", away.Meaning(r.Level, r.Extras...))
	fmt.Fprintf(e.stdout, "digests: %s\n", awayDigestText(*r))
	if !extended && r.Digest != nil && r.Digest.Held > 0 {
		fmt.Fprintf(e.stdout, "held from your last absence, which ended without you: %d; the count goes into the next digest. `looptender away history` lists that absence, and `looptender away summary --id` shows what it needed\n", r.Digest.Held)
	}
	if accepted {
		for _, n := range results {
			fmt.Fprintf(e.stdout, "notice: %s %s\n", n.Channel, n.Outcome)
		}
	}
	if res.noChannel {
		fmt.Fprintln(e.stdout, "notice: no channel is set up to tell you (a Telegram pairing, or a report channel on a loop in scope); you confirmed at the device instead")
	} else {
		fmt.Fprintf(e.stdout, "channels: %s\n", awayChannelsText(awayChannelViews(plan.channels)))
	}
	fmt.Fprintln(e.stdout, "end it with `looptender back`; see it with `looptender away status`")
	return exitOK
}

func awayShortLengths(fs *flag.FlagSet, args []string) *[]time.Duration {
	lengths := &[]time.Duration{}
	for _, arg := range args {
		name, dashed := strings.CutPrefix(arg, "--")
		if !dashed || name == "" || name[0] < '0' || name[0] > '9' || fs.Lookup(name) != nil {
			continue
		}
		length, err := time.ParseDuration(name)
		if err != nil || length <= 0 {
			continue
		}
		fs.BoolFunc(name, "short for --for "+name, func(v string) error {
			if v != "true" {
				return errors.New("a length takes no value")
			}
			*lengths = append(*lengths, length)
			return nil
		})
	}
	return lengths
}

func backCommand(e env, args []string) int {
	fs := flag.NewFlagSet("back", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	directory := fs.String("directory", "", "private registry directory (default: the registry in the user configuration directory)")
	asJSON := fs.Bool("json", false, "print the ended record and its summary as JSON")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		e.errf("%s", backUsage)
		return exitUsage
	}
	if fs.NArg() != 0 {
		e.errf("%s", backUsage)
		return exitUsage
	}
	dir, err := awayDir()
	if err != nil {
		e.errf("back: %v", err)
		return exitFailed
	}
	endedBy := away.EndAgent
	if awayByPerson() {
		endedBy = away.EndPerson
	}
	now := awayNow().UTC()
	r, ended, err := awayEndNow(dir, endedBy, now)
	if errors.Is(err, away.ErrUnreadable) {
		fmt.Fprintln(e.stdout, "away state unknown: the away record could not be read, so it hands over nothing and there is nothing to end")
		return exitOK
	}
	if errors.Is(err, errAwayNotAway) {
		fmt.Fprintln(e.stdout, "not away: there is no away state to end")
		return exitOK
	}
	if err != nil {
		e.errf("back: %v", err)
		return exitFailed
	}
	s, built := awayBuildSummaryWithin(e.ctx, *r, *directory, now)
	s = awayShowQuestions(dir, r.ID, s, awayQuestionGuard())
	if ended && r.EndedBy == away.EndPerson && built {
		awayTellReturn(e.ctx, *r, s, *directory)
	}
	settle := func() int {
		if !built || endedBy != away.EndPerson || r.EndedBy == away.EndPerson {
			return exitOK
		}
		if err := awaySettleHeld(dir, *r, now); err != nil {
			e.errf("warning: the held notices could not be marked as seen, so one more push may count them: %v", err)
		}
		return exitOK
	}
	s.Device = awayDevice()
	if *asJSON {
		var sum *away.Summary
		if built {
			sum = &s
		}
		if code := awayPrintJSON(e, struct {
			Away    away.Record   `json:"away"`
			Ended   bool          `json:"ended"`
			Summary *away.Summary `json:"summary"`
		}{*r, ended, sum}); code != exitOK {
			return code
		}
		return settle()
	}
	if !ended {
		fmt.Fprintf(e.stdout, "not away: %s had already ended (%s); its summary follows\n", r.ID, awayEndedText(r.EndedBy))
	} else {
		fmt.Fprintf(e.stdout, "back: %s ended\n", r.ID)
	}
	if r.Digest != nil && r.Digest.Held > 0 {
		fmt.Fprintf(e.stdout, "notices held and not yet in an accepted digest: %d; what still needs you is listed below\n", r.Digest.Held)
	}
	if !built {
		fmt.Fprintf(e.stdout, "the summary could not be read within %s; the away state has ended. Try `looptender away summary --id %s`\n", awaySummaryLimit, r.ID)
		return exitOK
	}
	printDevice(e.stdout, "device: %s\n", s.Device)
	fmt.Fprint(e.stdout, awaySummaryText(s))
	return settle()
}

func awayTelegramPoller() telegramPollerView {
	if _, paired := awayTelegramChannel(); !paired {
		return telegramPollerView{}
	}
	dir, err := awayTelegramDir()
	if err != nil {
		return telegramPollerView{State: pollerUnknown}
	}
	return telegramPollerStatus(dir)
}

func awayTellReturn(ctx context.Context, r away.Record, s away.Summary, directory string) []awayNoticed {
	loops, err := awayLoops(directory)
	if err != nil {
		return nil
	}
	held := 0
	if r.Digest != nil {
		held = r.Digest.Held
	}
	var outside []awayChannel
	for _, c := range awayChannels(loops, r) {
		if c.Name != "BB push" {
			outside = append(outside, c)
		}
	}
	n := awayDigestNotice{Level: r.Level, NeedsYou: s.Counts.NeedsYou, Decided: s.Counts.Decided, Failed: s.Counts.Failed, Held: held, Unread: s.UnreadLoops, Unknown: s.UnreadLoops < 0, Ended: away.EndPerson}
	n.Notes, n.Loops = r.NotesSent()
	results, _ := awayNotify(ctx, outside, n)
	return results
}

func awaySettleHeld(dir string, r away.Record, now time.Time) error {
	if r.Digest == nil || r.Digest.Held == 0 {
		return nil
	}
	_, err := away.Update(dir, func(cur *away.Record, unreadable bool) (away.Change, error) {
		if unreadable || cur == nil || cur.ID != r.ID || cur.Active() || cur.Digest == nil {
			return away.Change{}, nil
		}
		next := away.NoteAccepted(*cur, r.Digest.Held, now)
		return away.Change{Next: &next}, nil
	})
	return err
}

func awayCommand(e env, args []string) int {
	if len(args) == 0 {
		e.errf("%s", awayUsage)
		return exitUsage
	}
	switch args[0] {
	case "status":
		return awayStatusCommand(e, args[1:])
	case "line":
		return awayLineCommand(e, args[1:])
	case "hook":
		return awayHookCommand(e, args[1:])
	case "ask":
		return awayAskCommand(e, args[1:])
	case "lower":
		return awayLowerCommand(e, args[1:])
	case "summary":
		return awaySummaryCommand(e, args[1:])
	case "history":
		return awayHistoryCommand(e, args[1:])
	case "phone-scope":
		return awayPhoneScopeCommand(e, args[1:])
	}
	e.errf("%s", awayUsage)
	return exitUsage
}

func awayStatusCommand(e env, args []string) int {
	fs := flag.NewFlagSet("away status", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	asJSON := fs.Bool("json", false, "print the away record as JSON")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		e.errf("%s", awayUsage)
		return exitUsage
	}
	r, unreadable, err := awayCurrent()
	if err != nil {
		e.errf("away status: %v", err)
		return exitFailed
	}
	active := r != nil && r.Active()
	meaning := ""
	if active {
		meaning = away.Meaning(r.Level, r.Extras...)
	}
	var channels []awayChannelView
	var unused []string
	var progress *away.ProgressBar
	var prompts []away.PermissionRow
	if active {
		prompts = awayPermissionRows(*r, awayNow().UTC())
		if loops, err := awayLoops(""); err == nil {
			channels = awayChannelViews(awayChannels(loops, *r))
			unused = awayUnusedReports(loops, *r)
		}
		progress = awayLoadProgressBar(*r)
	}
	var phone *away.PhoneScope
	phoneErr := error(nil)
	if dir, err := awayDir(); err == nil {
		phone, phoneErr = away.LoadPhoneScope(dir)
	}
	poller := awayTelegramPoller()
	notices := awayTelegramNotices()
	if *asJSON {
		return awayPrintJSON(e, struct {
			Active     bool              `json:"active"`
			Unreadable bool              `json:"unreadable,omitempty"`
			Meaning    string            `json:"meaning,omitempty"`
			Away       *away.Record      `json:"away,omitempty"`
			Channels   []awayChannelView `json:"channels,omitempty"`
			PhoneScope *away.PhoneScope  `json:"phoneScope,omitempty"`
			PhoneBad   bool              `json:"phoneScopeUnreadable,omitempty"`
			Poller     string            `json:"telegramPoller,omitempty"`
			Restart    string            `json:"telegramPollerRestart,omitempty"`
			Progress   *away.ProgressBar `json:"progress,omitempty"`

			PermissionNotices []away.PermissionRow  `json:"permissionNotices,omitempty"`
			TelegramNotices   *telegram.NoticeState `json:"telegramNotices,omitempty"`
			UnusedReports     []string              `json:"unusedReports,omitempty"`
		}{active, unreadable, meaning, r, channels, phone, phoneErr != nil, poller.State, poller.Restart, progress, prompts, telegramNoticesProblem(notices), unused})
	}
	defer func() {
		if line := telegramNoticesLine(notices); line != "" {
			fmt.Fprintln(e.stdout, line)
		}
		switch {
		case active:
		case poller.State == pollerCurrent:
			fmt.Fprintln(e.stdout, "telegram poller: running on the installed build, so /afk and /back from Telegram are answered")
		case poller.State == pollerOlder:
			fmt.Fprintln(e.stdout, "telegram poller: "+telegramPollerOlderText(poller)+"; until then /afk and /back from Telegram may get no answer")
		case poller.State == pollerStopped:
			fmt.Fprintln(e.stdout, "telegram poller: not running, so /afk and /back from Telegram get no answer; start it with `"+telegramInstallCommand()+"` or `looptender telegram poll`")
		case poller.State == pollerUnknown:
			fmt.Fprintln(e.stdout, "telegram poller: could not be checked, so /afk and /back from Telegram may get no answer")
		}
		if phoneErr != nil {
			fmt.Fprintf(e.stdout, "phone scope: %v, so /afk from Telegram is refused\n", phoneErr)
			return
		}
		fmt.Fprintln(e.stdout, awayPhoneScopeText(phone))
	}()
	switch {
	case unreadable:
		fmt.Fprintln(e.stdout, "away state unknown: the away record could not be read, so it hands over nothing")
	case !active && r != nil:
		fmt.Fprintf(e.stdout, "not away: %s ended %s (%s)\n", r.ID, r.EndedAt.Local().Format("2006-01-02 15:04"), awayEndedText(r.EndedBy))
	case !active:
		fmt.Fprintln(e.stdout, "not away")
	default:
		fmt.Fprintf(e.stdout, "away: %s at %s, %s, since %s, until %s\n", r.ID, awayLevelText(*r), strings.Join(r.Scope, ", "), r.Since.Local().Format("2006-01-02 15:04"), awayEndText(*r))
		if r.By.Check == away.CheckTelegram {
			fmt.Fprintln(e.stdout, "started from Telegram: it ends at most 12 hours after it started, or 24 with a length such as /afk --24h, unless you extend it at the device")
		}
		if !r.TelegramAt.IsZero() {
			fmt.Fprintf(e.stdout, "last started, extended or lowered from Telegram: %s\n", r.TelegramAt.Local().Format("2006-01-02 15:04"))
		}
		if len(r.Changes) > 0 {
			fmt.Fprintf(e.stdout, "level: %s\n", awayLevelHistory(*r))
		}
		fmt.Fprintln(e.stdout, meaning)
		fmt.Fprintf(e.stdout, "digests: %s\n", awayDigestText(*r))
		if r.Digest != nil && r.DigestEvery() != away.DigestOff {
			fmt.Fprintf(e.stdout, "digests sent: %d of %d; notices held since the last: %d\n", r.Digest.Sent, away.MaxDigests, r.Digest.Held)
		}
		fmt.Fprintf(e.stdout, "channels: %s\n", awayChannelsText(channels))
		for _, name := range unused {
			fmt.Fprintf(e.stdout, "not used: %s\n", awayUnusedLine(name))
		}
		if n, at := r.ForwardsFailed(); n > 0 {
			fmt.Fprintln(e.stdout, awayForwardsFailedText(n, at))
		}
		if n := r.ForwardsFolded(); n > 0 {
			fmt.Fprintln(e.stdout, awayForwardsFoldedText(n))
		}
		for _, v := range prompts {
			fmt.Fprintln(e.stdout, awayPermissionText(v))
		}
		if notes, loops := r.NotesSent(); notes > 0 {
			fmt.Fprintln(e.stdout, awayNotesText(notes, loops))
		}
		if progress != nil {
			fmt.Fprintf(e.stdout, "progress: %s\n", awayOneLine(progress.AltText))
		}
		if dir, err := awayDir(); err == nil {
			if n, at := away.Unrecorded(dir, r.ID); n > 0 {
				fmt.Fprintln(e.stdout, awayUnrecordedText(n, at))
			}
		}
	}
	return exitOK
}

func awaySummaryCommand(e env, args []string) int {
	fs := flag.NewFlagSet("away summary", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	id := fs.String("id", "", "an earlier absence, by id (default: the current or the latest)")
	directory := fs.String("directory", "", "private registry directory (default: the registry in the user configuration directory)")
	asJSON := fs.Bool("json", false, "print the summary as JSON")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		e.errf("%s", awayUsage)
		return exitUsage
	}
	if *id != "" && !away.ValidID(*id) {
		e.errf("away summary: %q is not an away id", *id)
		return exitUsage
	}
	dir, err := awayDir()
	if err != nil {
		e.errf("away summary: %v", err)
		return exitFailed
	}
	if _, _, err := awayCurrent(); err != nil {
		e.errf("away summary: %v", err)
		return exitFailed
	}
	var r *away.Record
	if *id != "" {
		r, err = away.Find(dir, *id)
	} else if h, herr := away.History(dir, 1); herr == nil && len(h) > 0 {
		r = &h[0]
	} else {
		err = herr
	}
	if err != nil {
		e.errf("away summary: %v", err)
		return exitFailed
	}
	if r == nil {
		e.errf("away summary: no absence is recorded")
		return exitFailed
	}
	s, built := awayBuildSummaryWithin(e.ctx, *r, *directory, awayNow().UTC())
	if !built {
		e.errf("away summary: the summary could not be read within %s", awaySummaryLimit)
		return exitFailed
	}
	s = awayShowQuestions(dir, r.ID, s, awayQuestionGuard())
	s.Device = awayDevice()
	if *asJSON {
		return awayPrintJSON(e, s)
	}
	printDevice(e.stdout, "device: %s\n", s.Device)
	fmt.Fprint(e.stdout, awaySummaryText(s))
	return exitOK
}

func awayHistoryCommand(e env, args []string) int {
	fs := flag.NewFlagSet("away history", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	asJSON := fs.Bool("json", false, "print the history as JSON")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		e.errf("%s", awayUsage)
		return exitUsage
	}
	dir, err := awayDir()
	if err != nil {
		e.errf("away history: %v", err)
		return exitFailed
	}
	if _, _, err := awayCurrent(); err != nil {
		e.errf("away history: %v", err)
		return exitFailed
	}
	h, err := away.History(dir, 20)
	if err != nil {
		e.errf("away history: %v", err)
		return exitFailed
	}
	if *asJSON {
		if h == nil {
			h = []away.Record{}
		}
		return awayPrintJSON(e, struct {
			History []away.Record `json:"history"`
		}{h})
	}
	if len(h) == 0 {
		fmt.Fprintln(e.stdout, "no absence is recorded")
	}
	for _, r := range h {
		end := "ongoing"
		if !r.Active() {
			end = r.EndedAt.Local().Format("2006-01-02 15:04") + " (" + awayEndedText(r.EndedBy) + ")"
		}
		fmt.Fprintf(e.stdout, "%s  %s  %s  %s → %s\n", r.ID, awayLevelHistory(r), strings.Join(r.Scope, ", "), r.Since.Local().Format("2006-01-02 15:04"), end)
	}
	return exitOK
}

func awayCurrent() (*away.Record, bool, error) {
	dir, err := awayDir()
	if err != nil {
		return nil, false, err
	}
	r, err := away.Current(dir, awayNow().UTC())
	if errors.Is(err, away.ErrUnreadable) {
		return nil, true, nil
	}
	return r, false, err
}

func awayPrintJSON(e env, v any) int {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		e.errf("%v", err)
		return exitFailed
	}
	fmt.Fprintln(e.stdout, string(b))
	return exitOK
}

func parseAwayUntil(s string, now time.Time) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	hm, err := time.ParseInLocation("15:04", s, now.Location())
	if err != nil {
		return time.Time{}, fmt.Errorf("--until takes HH:MM or an RFC 3339 time, not %q", s)
	}
	t := time.Date(now.Year(), now.Month(), now.Day(), hm.Hour(), hm.Minute(), 0, 0, now.Location())
	if !t.After(now) {
		t = t.AddDate(0, 0, 1)
	}
	return t, nil
}

func awayLevelText(r away.Record) string {
	if len(r.Extras) == 0 {
		return r.Level
	}
	return r.Level + " (" + strings.Join(r.Extras, ", ") + ")"
}

func awayEndText(r away.Record) string {
	if r.Until.IsZero() {
		return "you are back (at most " + r.Ceiling.Local().Format("2006-01-02 15:04") + ")"
	}
	return r.Until.Local().Format("2006-01-02 15:04")
}

func awayLevelHistory(r away.Record) string {
	changes := r.Changes
	if len(changes) == 0 {
		return awayLevelText(r)
	}
	day := r.Since.Local().Format(time.DateOnly)
	parts := []string{awayLevelText(away.Record{Level: changes[0].From, Extras: changes[0].FromExtras})}
	for _, c := range changes {
		verb, who := "raised", "a person"
		switch {
		case c.To == c.From:
			verb = "changed"
		case slices.Index(away.Levels, c.To) < slices.Index(away.Levels, c.From):
			verb = "lowered"
		}
		if c.By == away.ByAgent {
			who = "an agent"
		}
		at := c.At.Local()
		clock := at.Format("15:04")
		if at.Format(time.DateOnly) != day {
			clock = at.Format("2006-01-02 15:04")
		}
		parts = append(parts, fmt.Sprintf("%s to %s at %s by %s", verb, awayLevelText(away.Record{Level: c.To, Extras: c.ToExtras}), clock, who))
	}
	return strings.Join(parts, ", ")
}

func awayEndedText(by string) string {
	switch by {
	case away.EndPerson:
		return "you came back"
	case away.EndTime:
		return "its end time passed"
	case away.EndCeiling:
		return "its ceiling passed"
	case away.EndStop:
		return "a stop"
	case away.EndAgent:
		return "lowered from an agent session"
	case away.EndUnreadable:
		return "its record could not be trusted"
	case away.EndUnseen:
		return "nobody was told it started"
	}
	return by
}

func awayLoops(directory string) ([]awayLoopRef, error) {
	dir, err := registryDirectory(directory)
	if err != nil {
		return nil, err
	}
	f, err := registry.Load(dir)
	if err != nil {
		return nil, err
	}
	out := make([]awayLoopRef, 0, len(f.Entries))
	for _, entry := range f.Entries {
		if a, err := control.LoadArchive(entry.StateDir); err == nil && a != nil {
			if ctl, cerr := control.Load(entry.StateDir); cerr == nil && control.Archived(a, ctl) {
				continue
			}
		}
		cfg, err := config.Load(entry.ConfigPath)
		if err != nil {
			out = append(out, awayLoopRef{entry: entry, unsure: true})
			continue
		}
		ref := awayLoopRef{entry: entry, cfg: cfg}
		ref.project, ref.repo, ref.key = awayProjectOf(cfg.Loop)
		if record, changed := configChanged(cfg); changed {
			ref.unsure = record.edited
		}
		out = append(out, ref)
	}
	return out, nil
}

func awayProjectOf(l config.Loop) (name, repo, key string) {
	if len(l.Progress.Repositories) == 0 {
		return "", "", ""
	}
	canon, ok := canonicalizeRepoForCortexMatch(l.Progress.Repositories[0])
	if !ok {
		return "", "", ""
	}
	p := filepath.Base(canon)
	if p == "." || p == string(filepath.Separator) {
		return "", "", ""
	}
	return state.CleanLaneTitle(p), canon, awayRepoKey(canon)
}

func awayRepoKey(canon string) string {
	sum := sha256.Sum256([]byte("away-project:" + canon))
	return hex.EncodeToString(sum[:8])
}

func awayProjects(loops []awayLoopRef) []string {
	var out []string
	for _, l := range loops {
		if l.project != "" && !slices.Contains(out, l.project) {
			out = append(out, l.project)
		}
	}
	sort.Strings(out)
	return out
}

func awayKnownProjectsText(loops []awayLoopRef) string {
	known := awayProjects(loops)
	if len(known) == 0 {
		return "no registered loop names a repository, so there is no project to name"
	}
	return "the projects with a registered loop are " + strings.Join(known, ", ") + " (a project is named after its repository's folder)"
}

func awayCurrentProject(loops []awayLoopRef) (away.Project, error) {
	wd, err := awayWorkDir()
	known := awayProjects(loops)
	hint := "name one with --scope project:NAME"
	if len(known) > 0 {
		hint += " (" + strings.Join(known, ", ") + ")"
	}
	if err != nil {
		return away.Project{}, fmt.Errorf("the current directory could not be read; %s", hint)
	}
	for d := filepath.Clean(wd); ; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			canon, ok := canonicalizeRepoForCortexMatch(d)
			if ok {
				key := awayRepoKey(canon)
				for _, l := range loops {
					if l.key == key {
						return away.Project{Name: l.project, Key: key}, nil
					}
				}
			}
			return away.Project{}, fmt.Errorf("no loop works in %s; %s", state.CleanLaneTitle(filepath.Base(d)), hint)
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	return away.Project{}, fmt.Errorf("the current directory is not in a repository; %s", hint)
}

func awayLoopNamesInSeveralProjects(scopes []string, loops []awayLoopRef) []string {
	var out []string
	for _, s := range scopes {
		kind, name, err := away.ParseScope(s)
		if err != nil || kind != away.ScopeLoop {
			continue
		}
		var projects []string
		for i, l := range loops {
			if l.entry.Loop != name {
				continue
			}
			label, key := l.project, l.key
			if key == "" {
				label, key = "a loop whose repository could not be read", fmt.Sprintf("unknown-%d", i)
			}
			if !slices.ContainsFunc(loops[:i], func(o awayLoopRef) bool { return o.entry.Loop == name && o.key != "" && o.key == key }) {
				projects = append(projects, label)
			}
		}
		if len(projects) > 1 {
			out = append(out, fmt.Sprintf("%s (in %s)", name, strings.Join(projects, ", ")))
		}
	}
	return out
}

var (
	errAwayLoopNameShared = errors.New("a loop scope matches every loop with that name")
	errAwayNoLoopMatches  = errors.New("no registered loop matches")
)

func awayCheckScopes(scopes []string, loops []awayLoopRef, known []away.Project) ([]away.Project, error) {
	if dup := awayLoopNamesInSeveralProjects(scopes, loops); len(dup) > 0 {
		return nil, fmt.Errorf("%w, and these names are used in more than one project: %s; use --scope project:NAME instead", errAwayLoopNameShared, strings.Join(dup, "; "))
	}
	projects := append([]away.Project(nil), known...)
	for _, s := range scopes {
		kind, name, err := away.ParseScope(s)
		if err != nil {
			return nil, err
		}
		if kind == away.ScopeLoop {
			found := false
			for _, l := range loops {
				if l.entry.Loop == name {
					found = true
					break
				}
			}
			if !found {
				return nil, fmt.Errorf("%w %s", errAwayNoLoopMatches, s)
			}
			continue
		}
		if slices.ContainsFunc(projects, func(p away.Project) bool { return strings.EqualFold(p.Name, name) }) {
			continue
		}
		keys := map[string]string{}
		for _, l := range loops {
			if l.key != "" && strings.EqualFold(l.project, name) {
				keys[l.key] = l.project
			}
		}
		switch len(keys) {
		case 0:
			return nil, fmt.Errorf("%w %s; %s", errAwayNoLoopMatches, s, awayKnownProjectsText(loops))
		case 1:
			for key, n := range keys {
				projects = append(projects, away.Project{Name: n, Key: key})
			}
		default:
			return nil, fmt.Errorf("%d different repositories are named %s; run afk from inside the one you mean", len(keys), name)
		}
	}
	return projects, nil
}

func awayReadableLoops(loops []awayLoopRef) []away.ReadableLoop {
	var out []away.ReadableLoop
	for _, l := range loops {
		if l.cfg != nil && !l.unsure && l.key != "" {
			out = append(out, away.ReadableLoop{ID: l.entry.ID, Name: l.entry.Loop, ProjectKey: l.key})
		}
	}
	return out
}

func awayReports(r away.Record, l awayLoopRef) bool {
	if l.unsure {
		return r.ReportsUncertain(l.entry.ID, l.entry.Loop)
	}
	return r.InScope(l.key, l.entry.Loop)
}

func awayInScope(r away.Record, loops []awayLoopRef) []awayLoopRef {
	var out []awayLoopRef
	for _, l := range loops {
		if r.InScope(l.key, l.entry.Loop) {
			out = append(out, l)
		}
	}
	return out
}
