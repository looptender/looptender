package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

const sessionpipeMinVersion = "0.18.0"

const sessionpipeObservedNotice = "Observed, never woken: looptender reads this session's tier-0 sessionpipe events and never sends to, wakes, re-prompts or stops it. Pause and resume change only whether looptender checks it; nothing is ever sent. A stop ends the checks and leaves the session alone."

const resetWakeReview = "With the limits file, Looptender can send one wake after a known usage limit resets. No wake follows an unknown reset, an unknown error, a refusal or a restriction."

const sessionpipeWakeNotice = "Observed, wakes enabled: looptender reads this session's tier-0 sessionpipe events and, because this loop opted in, wakes it through sessionpipe ask when it is between turns, within the loop's send limits and holds, and a Claude Code session only while `sessionpipe wait` runs in it. It never nudges, re-prompts or stops it, and never reads the answer. Pause stops checks and wakes; resume starts them again. A stop ends the checks and leaves the session alone."

func observedNotice(wakes bool) string {
	if wakes {
		return sessionpipeWakeNotice + " If a limits file is configured, one wake can also follow a known usage limit reset."
	}
	return sessionpipeObservedNotice
}

const checkEventsSink = "Run sessionpipe sink list. If an active tier-0 sink already writes this file, wait for the session's next event. Stop if the list is unavailable or writers conflict. Only add a sink with an unused name and an unused file in a private folder. Reusing a name replaces its sink."

func doctorSessionpipe(ctx context.Context, r *doctorReport, prefix string, s *config.Sessionpipe, offline bool, timeout time.Duration, run doctorRun) {
	notice := sessionpipeObservedNotice
	if s.Send == config.SessionpipeSendWakeOnly {
		notice = sessionpipeWakeNotice
		if s.LimitsFile != "" {
			notice += " " + resetWakeReview
		}
	}
	if s.LimitsFile != "" {
		notice += " " + sessionpipeLimitsNotice
	}
	r.add(prefix+".observed", "ok", notice, "")
	start := len(r.Checks)
	sink := doctorSessionpipeTool(ctx, r, prefix, s, offline, timeout, run)
	doctorSessionpipeFileStep(r, prefix+".events_file", s.EventsFile, sink)
	doctorSessionpipeHooksRun(r, prefix+".hooks_run", s)
	doctorSessionpipeLimits(r, prefix, s.LimitsFile)
	doctorSessionpipeNext(r, prefix, start, s.Send == config.SessionpipeSendWakeOnly)
}

type sinkState int

const (
	sinkUnchecked sinkState = iota
	sinkFound
	sinkMissing
)

func doctorSessionpipeNext(r *doctorReport, prefix string, start int, wakes bool) {
	for _, want := range []string{"error", "warning"} {
		for i, c := range r.Checks[start:] {
			if c.Status != want || c.Fix == "" {
				continue
			}
			step := strings.TrimPrefix(c.ID, prefix+".")
			r.add(prefix+".next", want, fmt.Sprintf("Step %d of the sessionpipe setup (%s) needs attention: %s", i+1, step, c.Message), c.Fix)
			return
		}
	}
	delivery := "On an observed-only loop, nothing is ever sent to the session."
	if wakes {
		delivery = "This loop can send idle wakes when delivery is enabled and the loop's limits and holds allow it."
	}
	r.add(prefix+".next", "ok", "Every sessionpipe check that could run passed. "+delivery, "")
}

func doctorSessionpipeTool(ctx context.Context, r *doctorReport, prefix string, s *config.Sessionpipe, offline bool, timeout time.Duration, run doctorRun) sinkState {
	harness, _, _ := config.SplitSessionpipeRef(s.Session)
	resolved, err := exec.LookPath(s.CLI)
	if err == nil {
		resolved, err = filepath.Abs(resolved)
	}
	if err != nil {
		r.add(prefix+".cli", "warning", "The sessionpipe command was not found, so its version and sink were not checked. Checks do not run it; they read the events file only.", "Install sessionpipe (npx sessionpipe install) or set sessionpipe.cli, then run doctor again.")
		return sinkUnchecked
	}
	r.add(prefix+".cli", "ok", "The sessionpipe command resolves. Doctor runs only its --version and status --json.", "")
	if offline || run == nil {
		r.add(prefix+".version", "unavailable", "sessionpipe version query skipped in offline mode.", "")
		r.add(prefix+".sink", "unavailable", "sessionpipe sink query skipped in offline mode.", "")
		return sinkUnchecked
	}
	call := func(args ...string) ([]byte, error) {
		cmdCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		return run(cmdCtx, resolved, args, nil, "")
	}
	out, err := call("--version")
	switch v := doctorVersion(out); {
	case err != nil:
		r.add(prefix+".version", "unavailable", "sessionpipe --version failed, timed out, or exceeded its output limit.", "Check the installed sessionpipe; raw output is withheld.")
	case v == "":
		r.add(prefix+".version", "unavailable", "sessionpipe returned an unrecognized version format; raw output is withheld.", "Check the installed sessionpipe version manually.")
	case versionBefore(v, sessionpipeMinVersion):
		r.add(prefix+".version", "error", "sessionpipe "+v+" is older than "+sessionpipeMinVersion+", the oldest version this target reads.", "Update sessionpipe (sessionpipe update), then run doctor again.")
	default:
		r.add(prefix+".version", "ok", "sessionpipe "+v+" (this target needs "+sessionpipeMinVersion+" or later).", "")
	}
	if s.Send == config.SessionpipeSendWakeOnly {
		out, err := call("ask", "status")
		doctorSessionpipeAsk(r, prefix+".send", out, err)
	}
	out, err = call("status", "--json")
	if err != nil {
		r.add(prefix+".sink", "unavailable", "sessionpipe status --json failed, timed out, or exceeded its output limit.", "Run sessionpipe doctor; raw output is withheld.")
		return sinkUnchecked
	}
	sink := doctorSessionpipeStatus(r, prefix, out, harness, s.EventsFile, s.LimitsFile)
	if harness == "claude-code" {
		poolOut, poolErr := call("pool", "--json")
		doctorSessionpipePool(r, prefix+".pool", poolOut, poolErr, time.Now())
	}
	return sink
}

func doctorSessionpipeFileStep(r *doctorReport, id, path string, sink sinkState) {
	if _, err := os.Stat(path); os.IsNotExist(err) && sink == sinkFound {
		r.add(id, "warning", "The file sink is set up, but sessionpipe has not written the events file yet: it does so with the session's next event.", "Send the session one message (or start it), then run doctor again.")
		return
	}
	doctorSessionpipeFile(r, id, path)
}

func doctorSessionpipeFile(r *doctorReport, id, path string) {
	info, err := os.Stat(path)
	switch {
	case os.IsNotExist(err):
		r.add(id, "error", "The sessionpipe events file does not exist yet. sessionpipe creates it with the first event after the sink is added.", checkEventsSink)
		return
	case err != nil:
		r.add(id, "error", "The sessionpipe events file is inaccessible.", "Check its access permissions.")
		return
	case !info.Mode().IsRegular():
		r.add(id, "error", "The sessionpipe events file is not a regular file.", "Point sessionpipe.events_file at the file sink's file.")
		return
	}
	if runtime.GOOS == "windows" {
		doctorACL(r, id+".acl", path, false, doctorACLMetadata)
		r.add(id, "unavailable", "The events file exists; Windows mode bits do not establish who can write it. See the separate DACL metadata check.", "Keep it in a folder only your account can write.")
		return
	}
	switch perm := info.Mode().Perm(); {
	case perm&0o022 != 0:
		r.add(id, "error", "Other users can write the sessionpipe events file, and so could make the session look waiting, ended or idle.", "Remove group and other write access (chmod go-w), and keep it in a folder only you can write. Doctor never changes permissions.")
	case perm&0o044 != 0 && sessionpipe.FolderIsPrivate(path):
		r.add(id, "ok", "The sessionpipe events file exists. The folder mode excludes other accounts. Check access lists and other links to the file.", "")
	case perm&0o044 != 0:
		r.add(id, "warning", "Other users can read the sessionpipe events file. It holds tier-0 events: session state, folder, branch and title.", "Keep it private (chmod 600) or in a folder only you can read. Doctor never changes permissions.")
	default:
		r.add(id, "ok", "The sessionpipe events file exists. The file mode excludes group and other read or write access. Check access lists.", "")
	}
}

type sessionpipeSink struct {
	URL     string          `json:"url"`
	Tier    json.Number     `json:"tier"`
	MaxTier *json.Number    `json:"max_tier"`
	Paused  json.RawMessage `json:"paused"`
}

func (s sessionpipeSink) writes(path string) bool {
	return strings.HasPrefix(s.URL, "file:") && sameSessionpipePath(strings.TrimPrefix(s.URL, "file:"), path)
}

func (s sessionpipeSink) tier() int {
	tier, err := s.Tier.Float64()
	if err != nil {
		tier = 0
	}
	if s.MaxTier != nil {
		if m, err := s.MaxTier.Float64(); err == nil && m < tier {
			tier = m
		}
	}
	return int(tier)
}

func (s sessionpipeSink) paused() bool {
	return len(s.Paused) > 0 && string(s.Paused) != "null" && string(s.Paused) != "false"
}

func doctorSessionpipeStatus(r *doctorReport, prefix string, raw []byte, harness, eventsFile, limitsFile string) sinkState {
	var st struct {
		Harnesses map[string][]struct {
			State string `json:"state"`
		} `json:"harnesses"`
		Sinks []sessionpipeSink `json:"sinks"`
	}
	if len(raw) > 1<<20 || json.Unmarshal(raw, &st) != nil || st.Harnesses == nil {
		r.add(prefix+".sink", "unavailable", "sessionpipe status --json returned an unrecognized shape; raw output is withheld.", "Run sessionpipe doctor.")
		return sinkUnchecked
	}
	hooks, ok := st.Harnesses[harness]
	switch {
	case !ok || len(hooks) == 0:
		r.add(prefix+".hooks", "error", "sessionpipe has no hooks for "+harness+" on this computer, so the session reports nothing.", "Run sessionpipe install, or sessionpipe doctor to see why.")
	default:
		current := true
		for _, h := range hooks {
			current = current && h.State == "current"
		}
		if current {
			r.add(prefix+".hooks", "ok", "sessionpipe's hooks for "+harness+" are current.", "")
		} else {
			r.add(prefix+".hooks", "warning", "sessionpipe's hooks for "+harness+" are missing or not current, so some events may not be written.", "Run sessionpipe doctor and the command it gives.")
		}
	}
	found := false
	for _, s := range st.Sinks {
		if !s.writes(eventsFile) {
			continue
		}
		found = true
		switch tier := s.tier(); {
		case tier != 0:
			r.add(prefix+".sink", "error", "The file sink writing the events file sends tier "+strconv.Itoa(tier)+", which carries words and paths. This target reads only tier 0 from the events file and refuses it.", checkEventsSink)
		case s.paused():
			r.add(prefix+".sink", "warning", "The file sink writing the events file is paused, so the session will read as unknown.", "Resume the sink in sessionpipe; doctor changes nothing there.")
		default:
			r.add(prefix+".sink", "ok", "A tier-0 sessionpipe file sink writes the events file.", "")
		}
	}
	if limitsFile != "" {
		doctorSessionpipeLimitsSink(r, prefix+".limits_sink", st.Sinks, limitsFile)
	}
	if !found {
		r.add(prefix+".sink", "error", "No sessionpipe file sink writes the events file, so the session will read as unknown.", checkEventsSink)
		return sinkMissing
	}
	return sinkFound
}

func sameSessionpipePath(sink, configured string) bool {
	if sink == "~" || strings.HasPrefix(sink, "~/") || strings.HasPrefix(sink, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return false
		}
		sink = filepath.Join(home, sink[1:])
	}
	if !filepath.IsAbs(sink) {
		return false
	}
	a, b := filepath.Clean(sink), filepath.Clean(configured)
	if ea, err := filepath.EvalSymlinks(a); err == nil {
		a = ea
	}
	if eb, err := filepath.EvalSymlinks(b); err == nil {
		b = eb
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

var semverCore = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)`)

func versionBefore(v, min string) bool {
	parse := func(s string) [3]int {
		var out [3]int
		m := semverCore.FindStringSubmatch(s)
		if m == nil {
			return out
		}
		for i := range out {
			out[i], _ = strconv.Atoi(m[i+1])
		}
		return out
	}
	a, b := parse(v), parse(min)
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

func doctorSessionpipeAsk(r *doctorReport, id string, out []byte, err error) {
	if err != nil {
		r.add(id, "unavailable", "sessionpipe ask status failed, timed out, or exceeded its output limit, so whether a wake can be delivered is unknown.", "Run sessionpipe ask status yourself.")
		return
	}
	page := readSessionpipeAskPage(out)
	on, off, running, stopped := page.ask == askPageOn, page.ask == askPageOff, page.daemon == askPageRunning, page.daemon == askPageStopped
	switch {
	case page.ask == askPageConflict || page.daemon == askPageConflict:
		r.add(id, "unavailable", "sessionpipe ask status printed an unrecognized page, so whether a wake can be delivered is unknown; raw output is withheld.", "Run sessionpipe ask status yourself.")
	case off:
		r.add(id, "error", "sessionpipe.send is wake_only, but asking is off in sessionpipe, so every wake would be refused (ask_off).", "Turn it on yourself, at this computer's terminal: sessionpipe ask on. looptender never runs it.")
	case stopped:
		r.add(id, "error", "sessionpipe.send is wake_only, but sessionpipe's background service is not running, so a wake cannot be delivered.", "Start it as sessionpipe describes (sessionpipe ask on installs it); looptender never starts it.")
	case page.daemon == askPageBlocked:
		r.add(id, "unavailable", "sessionpipe could not reach its background service from here (permission denied on its socket), so whether a wake can be delivered is unknown. A sandbox around this command is the usual reason.", "Run looptender doctor at this computer's own terminal.")
	case on && running:
		r.add(id, "ok", "Wakes are on: asking is on in sessionpipe and its background service is running. A wake still needs the session's folder on sessionpipe control folders; a refusal says so by its code.", "")
	default:
		r.add(id, "unavailable", "sessionpipe ask status printed an unrecognized page, so whether a wake can be delivered is unknown; raw output is withheld.", "Run sessionpipe ask status yourself.")
	}
}

const (
	askPageUnknown = iota
	askPageOn
	askPageOff
	askPageRunning
	askPageStopped
	askPageBlocked
	askPageConflict
)

type sessionpipeAskPage struct {
	ask, daemon int
}

var askPageEscape = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

func askPageWords(value string) []string {
	if cut := strings.IndexAny(value, "(.,;:"); cut >= 0 {
		value = value[:cut]
	}
	return strings.Fields(strings.ToLower(value))
}

func readSessionpipeAskPage(out []byte) sessionpipeAskPage {
	var page sessionpipeAskPage
	set := func(field *int, value int) {
		switch {
		case value == askPageUnknown:
			*field = askPageConflict
		case *field == askPageUnknown || *field == value:
			*field = value
		default:
			*field = askPageConflict
		}
	}
	for _, line := range strings.Split(askPageEscape.ReplaceAllString(string(out), ""), "\n") {
		line = strings.TrimLeftFunc(line, func(r rune) bool { return !unicode.IsLetter(r) })
		key, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		words := strings.Join(askPageWords(value), " ")
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "ask":
			set(&page.ask, map[string]int{"on": askPageOn, "off": askPageOff}[words])
		case "daemon":
			set(&page.daemon, map[string]int{"running": askPageRunning, "not running": askPageStopped, "not reachable from here": askPageBlocked}[words])
		}
	}
	return page
}

type sessionpipeWakeStatus struct {
	Since      time.Time  `json:"since,omitzero"`
	ForSeconds int64      `json:"forSeconds"`
	Text       string     `json:"text"`
	Held       bool       `json:"held,omitempty"`
	Outcome    string     `json:"outcome,omitempty"`
	Code       string     `json:"code,omitempty"`
	Until      *time.Time `json:"until,omitempty"`
}

func pendingSessionpipeWake(stateDir, target string, configured config.Sessionpipe, now time.Time, interval time.Duration) *sessionpipeWakeStatus {
	dir := filepath.Join(stateDir, "targets", target)
	since, pending := sessionpipe.PendingWake(dir, now)
	if !pending {
		if held, outcome, code, until := sessionpipe.WakeHold(dir, configured, now, interval); held {
			status := &sessionpipeWakeStatus{Held: true, Outcome: outcome, Code: code, Text: sessionpipeWakeHeldText(outcome, code, until)}
			if !until.IsZero() {
				status.Until = &until
			}
			return status
		}
		if code, notSent := sessionpipe.LastWakeNotSent(dir, configured, now); notSent {
			return &sessionpipeWakeStatus{Outcome: sessionpipe.WakeNotSent, Code: code, Text: sessionpipe.NotListeningText(code)}
		}
		return nil
	}
	d := now.Sub(since).Round(time.Second)
	return &sessionpipeWakeStatus{Since: since, ForSeconds: int64(d / time.Second),
		Text: sessionpipeWakeRunningText(since, d)}
}

func sessionpipeWakeRunningText(since time.Time, d time.Duration) string {
	return fmt.Sprintf("a wake has been running since %s (%s): the agent has not finished answering it, so the next wake waits. sessionpipe has no cancel; a wake still running after a day no longer holds the next one back.", since.Local().Format(time.RFC3339), d)
}

func sessionpipeWakeHeldText(outcome, code string, until time.Time) string {
	if outcome == sessionpipe.WakeAnsweredByCopy {
		return supervise.WakeCopyReason
	}
	return sessionpipeWakeHeldFact(outcome, code, until) + ". What to do: " + sessionpipeWakeStep(outcome, code)
}

func sessionpipeWakeHeldFact(outcome, code string, until time.Time) string {
	return supervise.WakeHoldReason(outcome, code, until) + "; nothing is sent until then"
}

func sessionpipeWakeStep(outcome, code string) string {
	switch outcome {
	case sessionpipe.WakeNotSent:
		return sessionpipe.ListeningStep(sessionpipe.KnownWakeCode(code))
	case sessionpipe.WakeAnsweredByCopy:
		return "use the session yourself, or run looptender resume for this loop; to keep wakes in the chat, " + sessionpipe.StartListening
	}
	if outcome != "refused" {
		return "look at the session to see whether the last wake reached it, and run looptender doctor to check sessionpipe's side"
	}
	switch sessionpipe.KnownWakeCode(code) {
	case "no_daemon":
		return "sessionpipe's background service did not answer: run sessionpipe ask status at this computer's own terminal, and sessionpipe ask on if asking is off (it also installs the service)"
	case "ask_off":
		return "asking is off in sessionpipe: run sessionpipe ask on at this computer's own terminal"
	case "folder":
		return "sessionpipe does not allow the session's folder: run sessionpipe control folders add with that folder at this computer's own terminal"
	case "harness":
		return "sessionpipe could not reach the session now: it is in use, has not had a turn yet, or is not one its background service can find"
	case "start_limit", "copy_limit", "busy":
		return "sessionpipe is at one of its own limits for now; nothing needs changing unless it goes on"
	}
	return "run looptender doctor, and sessionpipe doctor, to see why sessionpipe did not take the wake"
}

func doctorSessionpipeWake(r *doctorReport, id, stateDir string, configured config.Sessionpipe, now time.Time, interval time.Duration) {
	pw := pendingSessionpipeWake(stateDir, state.Primary, configured, now, interval)
	switch {
	case pw == nil:
		r.add(id, "ok", "No wake is outstanding.", "")
	case pw.Outcome == sessionpipe.WakeNotSent:
		r.add(id, "warning", "The last wake did not go out: "+pw.Text, "Looptender wakes a Claude Code session only while a `sessionpipe wait` runs in it, because sessionpipe answers from a copy otherwise. Every check looks again; nothing was counted as sent and nothing needs a resume.")
	case pw.Held && pw.Outcome == sessionpipe.WakeAnsweredByCopy:
		r.add(id, "warning", "The next wake is held: "+pw.Text+".", "sessionpipe answers from a copy when a live process holds the idle session and nothing in the session takes the message, for Claude Code a session open in a window with no `sessionpipe wait` parked in it. The session itself did not get the wake. Use the session yourself, which lets wakes go on after its next turn, or run looptender resume for this loop; the next wake is answered by a copy again unless that changes.")
	case pw.Held:
		r.add(id, "warning", "The next wake is held: "+sessionpipeWakeHeldFact(pw.Outcome, pw.Code, *pw.Until)+".", sessionpipeWakeStep(pw.Outcome, pw.Code)+".")
	case time.Duration(pw.ForSeconds)*time.Second >= time.Hour:
		r.add(id, "warning", "A wake has been outstanding for a long time: "+pw.Text, "Look at the session: sessionpipe delivered the wake and the agent is still answering, or the delivery is stuck in sessionpipe. Wakes resume once it ends.")
	default:
		r.add(id, "ok", "A wake is being answered: "+pw.Text, "")
	}
}

func doctorSessionpipePool(r *doctorReport, id string, out []byte, err error, now time.Time) {
	if err != nil {
		r.add(id, "unavailable", "sessionpipe pool --json could not be queried (older sessionpipe or unreadable pool output); raw output is withheld.", "")
		return
	}
	sum, parseErr := sessionpipe.ParsePoolStatus(out, now)
	if parseErr != nil {
		r.add(id, "unavailable", "sessionpipe pool --json returned an unrecognized shape; raw output is withheld.", "")
		return
	}
	switch sum.Health {
	case sessionpipe.PoolOff:
		r.add(id, "ok", "sessionpipe's Claude Code pool is off; sessions connect with their own login.", "")
	case sessionpipe.PoolDown:
		r.add(id, "error", "sessionpipe's Claude Code pool is on, but its listener is down: every session pointed at the pool gets connection refused and looptender cannot route around that.", "Start sessionpipe's control daemon or turn its pool off (`sessionpipe pool off`) yourself; looptender never changes pool state.")
	case sessionpipe.PoolEmpty:
		r.add(id, "warning", "sessionpipe's Claude Code pool is listening, but has no enabled accounts. While the pool is on, a stopped daemon causes connection refused for pointed sessions.", "Check pool accounts with `sessionpipe pool` yourself.")
	case sessionpipe.PoolExhausted:
		reset := "unknown reset time"
		if sum.EarliestReset != nil {
			reset = "earliest reset " + sum.EarliestReset.Local().Format(time.RFC3339)
		}
		r.add(id, "warning", fmt.Sprintf("sessionpipe's Claude Code pool is listening with %d of %d enabled accounts limited and none ready (%s). If sessionpipe's daemon stops while the pool is on, pointed sessions get connection refused.", sum.LimitedAccounts, sum.EnabledAccounts, reset), "Wait for the reset or inspect the pool with `sessionpipe pool` yourself.")
	case sessionpipe.PoolDegraded:
		r.add(id, "warning", fmt.Sprintf("sessionpipe's Claude Code pool is listening with %d enabled accounts in error and none ready. If sessionpipe's daemon stops while the pool is on, pointed sessions get connection refused.", sum.ErrorAccounts), "Check pool account status and secrets store with `sessionpipe pool` yourself.")
	case sessionpipe.PoolReady:
		r.add(id, "ok", fmt.Sprintf("sessionpipe's Claude Code pool is listening (%d of %d enabled accounts ready). Tier-0 events do not identify which pooled account serves a turn; if sessionpipe's daemon stops while the pool is on, pointed sessions get connection refused.", sum.ReadyAccounts, sum.EnabledAccounts), "")
	}
}

func sessionpipeReading(o decide.Observation) string {
	switch {
	case o.AwaitingInput:
		return "waiting on a person"
	case o.State == decide.Error && o.ErrorClass == decide.ErrRateLimit:
		if left := time.Until(o.ResetsAt).Round(time.Minute); left > 0 {
			return "at a usage limit that resets in " + left.String()
		}
		return "at a usage limit with no reported reset time"
	case o.State == decide.Error:
		return "its last turn ended in error"
	case o.State == decide.Active:
		return "working"
	case o.State == decide.Idle && o.Background > 0:
		return "between turns, with background work running"
	default:
		return "between turns"
	}
}

func doctorSessionpipeSession(ctx context.Context, r *doctorReport, id, stateDir string, configured config.Sessionpipe) {
	held := r.ControlState == "awaiting user"
	o, err := sessionpipe.New(configured, filepath.Join(stateDir, "targets", state.Primary)).Peek(ctx)
	resume := "A person continues the checks from Needs you in Looptender Studio, or with looptender resume from a terminal outside BB."
	switch {
	case err != nil:
		r.add(id, "unavailable", "The session's state could not be read from the events file: "+err.Error()+".", "See the events file check above.")
	case o.Gone && held:
		r.add(id, "warning", "The session has ended and has not started again, and the loop is held for a person.", "Read the hold reason in status. Reopening the same session does not clear a hold. "+resume)
	case o.Gone && r.ControlState != "enabled":
		r.add(id, "warning", "The chat is closed. Reopening it does not change the loop controls.", "Check the control state before relying on this loop.")
	case o.Gone && decide.Declined(o.ErrorClass):
		r.add(id, "warning", "The chat is closed. Its last turn shows a refusal or provider restriction.", "Check status for a hold before continuing. Reopening the chat does not clear a restriction.")
	case o.Gone:
		r.add(id, "warning", "The chat is closed. The loop is not held: checks go on and nothing is sent.", "Open the same session again in its own program and the loop carries on by itself. A new session has another id and does not count. If the work is finished, stop the loop.")
	case o.State == decide.Unknown:
		r.add(id, "unavailable", "The session's state is unknown now: the events file has no event of this session yet, its last event is older than stale_after, or a long file is still being read.", "")
	case held:
		r.add(id, "warning", "The session reads "+sessionpipeReading(o)+" now, but the loop is held for a person, and a held loop reads nothing: status keeps the reason the hold was set for. A hold an earlier build set because the session ended also stays until a person resumes.", "Read the hold's reason in status. If it was the session ending, the session is back. "+resume)
	default:
		r.add(id, "ok", "The session reads "+sessionpipeReading(o)+" now. Doctor read the session's files without moving the loop's place in them.", "")
	}
}
