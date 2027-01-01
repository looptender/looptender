package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/reply"
	"github.com/looptender/looptender/internal/state"
)

const replyUsage = "usage: looptender reply (-c FILE | --loop NAME) [--resume]   (the reply is read from standard input)\n" +
	"       looptender reply (-c FILE | --loop NAME) --list [--show] [--json]\n" +
	"       looptender reply (-c FILE | --loop NAME) --withdraw ID"

const replyNotPerson = "a reply is a person's: it is accepted only from an ordinary terminal outside BB, with no BB thread identity and no loop supervisor marker in this process or any process that started it (a variable that is present counts, even empty); nothing stored"

var replyStdin io.Reader = os.Stdin

var replyStdinIsTerminal = stdinIsTerminal

var replyGOOS = runtime.GOOS

func replyFinishKeys(goos string) string {
	if goos == "windows" {
		return "press Enter, then Control-Z, then Enter"
	}
	return "press Enter, then Control-D"
}

func replyTypingHint(loop, goos string) string {
	return fmt.Sprintf("Type the reply to loop %s. To finish, %s. Control-C cancels and stores nothing.", loop, replyFinishKeys(goos))
}

func replyTypedAdvice(err error, goos string) string {
	switch {
	case errors.Is(err, reply.ErrControl):
		return fmt.Sprintf(". An arrow key, Escape or another editing key typed here puts a control character in the text: run the command again, type only the reply, and to finish, %s.", replyFinishKeys(goos))
	case errors.Is(err, reply.ErrEmpty):
		return fmt.Sprintf(". Nothing was typed before the end of input: run the command again, type the reply, and to finish, %s.", replyFinishKeys(goos))
	}
	return ""
}

var replyChain peerProcess = systemPeerProcess{}

var replyNow = time.Now

func replyByPerson() bool {
	return enrollByPerson() && !peerChainAgent(replyChain, os.Getpid(), os.Getuid())
}

type replyListItem struct {
	ID        string    `json:"id"`
	Status    string    `json:"status"`
	Bytes     int       `json:"bytes"`
	Digest    string    `json:"digest"`
	Surface   string    `json:"surface"`
	Target    string    `json:"target"`
	CreatedAt time.Time `json:"createdAt"`
	SettledAt time.Time `json:"settledAt,omitzero"`
	Text      string    `json:"text,omitempty"`
}

type replyList struct {
	SchemaVersion int             `json:"schemaVersion"`
	Loop          string          `json:"loop"`
	Pending       int             `json:"pending"`
	Replies       []replyListItem `json:"replies"`
}

func replyCommand(e env, args []string) int {
	fs := flag.NewFlagSet("reply", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	cfgPath := fs.String("c", "", configFlagHelp("loop configuration path"))
	loopName := fs.String("loop", "", "a registered loop, by name; it must resolve to exactly one current loop")
	directory := fs.String("directory", "", "private registry directory for --loop (default: the registry in the user configuration directory)")
	resume := fs.Bool("resume", false, "also resume the loop's await-user hold, with every check resume applies; if resume is refused the reply is not stored")
	list := fs.Bool("list", false, "list pending and recent replies (metadata only)")
	show := fs.Bool("show", false, "list: include the text of replies that still keep it")
	asJSON := fs.Bool("json", false, "list: print versioned JSON")
	withdraw := fs.String("withdraw", "", "withdraw a pending reply by its id")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		e.errf("%s", replyUsage)
		return exitUsage
	}
	modes := 0
	for _, on := range []bool{*resume, *list, *withdraw != ""} {
		if on {
			modes++
		}
	}
	if fs.NArg() != 0 || modes > 1 || (*cfgPath != "" && *loopName != "") || ((*show || *asJSON) && !*list) || (*directory != "" && *loopName == "") {
		e.errf("%s", replyUsage)
		return exitUsage
	}
	if !replyByPerson() {
		e.errf("reply refused: %s", replyNotPerson)
		return exitFailed
	}
	cfg, code := replyConfig(e, fs, *cfgPath, *loopName, *directory)
	if cfg == nil {
		return code
	}
	switch {
	case *list:
		return replyListCmd(e, cfg, *show, *asJSON)
	case *withdraw != "":
		return replyWithdrawCmd(e, cfg, *withdraw)
	}
	return replySendCmd(e, cfg, *resume)
}

func replyConfig(e env, fs *flag.FlagSet, path, name, directory string) (*config.Config, int) {
	if name != "" {
		p, err := registeredConfigPath(name, directory)
		if err != nil {
			e.errf("reply refused: %v; nothing stored", err)
			return nil, exitFailed
		}
		path = p
	} else if !configDefault(e, "reply", fs, &path) {
		return nil, exitUsage
	}
	cfg, err := config.Load(path)
	if err != nil {
		e.errf("reply refused: config: %v; nothing stored", err)
		return nil, exitFailed
	}
	return cfg, exitOK
}

func registeredConfigPath(name, directory string) (string, error) {
	dir, err := registryDirectory(directory)
	if err != nil {
		return "", err
	}
	f, err := registry.Load(dir)
	if err != nil {
		return "", err
	}
	nodes := currentNodes(f.Entries)
	ans := resolveCurrent(nodes, currentStarts(nodes, "", name))
	if ans.Outcome != currentFound || len(ans.Current) != 1 || len(ans.Problems) > 0 {
		return "", fmt.Errorf("--loop %s does not resolve to exactly one current loop (%s); run `looptender registry current --loop %s` to see why", name, ans.Outcome, name)
	}
	cur := ans.Current[0]
	for _, entry := range f.Entries {
		if entry.ID == cur.ID && entry.Loop == cur.Loop {
			return entry.ConfigPath, nil
		}
	}
	return "", fmt.Errorf("--loop %s resolved to loop %s, whose registration could not be found", name, cur.Loop)
}

func readReplyText(r io.Reader) (string, error) {
	b, err := io.ReadAll(io.LimitReader(r, reply.MaxBytes+2))
	if err != nil {
		return "", fmt.Errorf("standard input could not be read: %w", err)
	}
	if len(b) > reply.MaxBytes+1 {
		return "", reply.ErrTooLong
	}
	text := reply.Clean(strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r"))
	return text, reply.Validate(text)
}

type replyLoopFacts struct {
	ctl      control.File
	binding  reply.Binding
	archived bool
}

func loadReplyFacts(cfg *config.Config) (replyLoopFacts, error) {
	ctl, err := control.Load(cfg.Loop.StateDir)
	if err != nil {
		return replyLoopFacts{}, fmt.Errorf("the loop's control record could not be read: %w", err)
	}
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil {
		return replyLoopFacts{}, fmt.Errorf("the loop's state record could not be read: %w", err)
	}
	f := replyLoopFacts{ctl: ctl, binding: reply.Binding{Target: st.Target()}}
	if ctl.Ownership != nil {
		f.binding.Generation = ctl.Ownership.Generation
	}
	a, _ := control.LoadArchive(cfg.Loop.StateDir)
	f.archived = control.Archived(a, ctl)
	return f, nil
}

func replyRefusal(cfg *config.Config, f replyLoopFacts, resume bool) string {
	switch {
	case f.archived:
		return "the loop is archived, so a reply would never be sent"
	case f.binding.Target == state.Primary && config.ObservedOnly(cfg.Loop.Agent.Adapter):
		return "the loop only observes its session, and looptender never sends to an observed session"
	case f.ctl.Completed && !resume:
		return "the loop is completed, so a reply would never be sent"
	case !resume:
		return ""
	case f.ctl.Stop:
		return "--resume does not lift a stop; resume the loop yourself first, or reply without --resume"
	case f.ctl.Paused:
		return "--resume does not lift a pause; resume the loop yourself first, or reply without --resume"
	case f.ctl.Completed:
		return "--resume does not reopen a completed loop; resume the loop yourself first"
	case !f.ctl.AwaitingUser:
		return "the loop is not waiting on a person, so there is nothing to resume; reply without --resume"
	}
	return ""
}

func replyWhen(ctl control.File) string {
	switch {
	case ctl.Stop:
		return "The loop is stopped: the reply is not sent until a person resumes it, and expires after 7 days."
	case ctl.Paused:
		return "The loop is paused: the reply is not sent until a person resumes it, and expires after 7 days."
	case ctl.AwaitingUser:
		return "The loop is held for a person: the reply is not sent until a person resumes the loop. Replying never resumes it; use --resume for both."
	case !ctl.Enabled:
		return "The loop is turned off: the reply is not sent until it is enabled."
	}
	return "It goes on the next check, after any running turn ends, together with the standing wake. It is delivered once and never retried."
}

func replySendCmd(e env, cfg *config.Config, resume bool) int {
	typed := replyStdinIsTerminal(replyStdin)
	if typed {
		e.errf("%s", replyTypingHint(cfg.Loop.Name, replyGOOS))
	}
	text, err := readReplyText(replyStdin)
	if err != nil {
		advice := ""
		if typed {
			advice = replyTypedAdvice(err, replyGOOS)
		}
		e.errf("reply refused: %v; nothing stored%s", err, advice)
		return exitFailed
	}
	facts, err := loadReplyFacts(cfg)
	if err != nil {
		e.errf("reply refused: %v; nothing stored", err)
		return exitFailed
	}
	if why := replyRefusal(cfg, facts, resume); why != "" {
		e.errf("reply refused: %s; nothing stored", why)
		return exitFailed
	}
	now := replyNow()
	r, err := reply.New(text, reply.SurfaceTerminal, facts.binding, now)
	if err != nil {
		e.errf("reply refused: %v; nothing stored", err)
		return exitFailed
	}
	if _, err := reply.Update(cfg.Loop.StateDir, func(f *reply.File) (bool, error) {
		if replyStoreArchived(cfg.Loop.StateDir) {
			return false, errReplyArchived
		}
		settled, _ := reply.Settle(*f, reply.Facts{Binding: facts.binding, Now: now})
		if err := reply.Admit(settled, now); err != nil {
			return false, err
		}
		next, err := reply.Append(*f, r)
		if err != nil {
			return false, err
		}
		*f = next
		return true, nil
	}); err != nil {
		e.errf("reply refused: %v; nothing stored", err)
		return exitFailed
	}
	if resume {
		guarded := e
		guarded.ctx = context.WithValue(e.ctx, resumeGuardKey{}, func(f control.File) error {
			if why := replyRefusal(cfg, replyLoopFacts{ctl: f, binding: facts.binding}, true); why != "" {
				return fmt.Errorf("resume refused: the loop changed after the reply was read: %s; nothing changed", why)
			}
			return nil
		})
		if code := controlCmd(guarded, cfg, "resume", ""); code != exitOK {
			return replyResumeFailed(e, cfg, r.ID)
		}
		facts.ctl.AwaitingUser = false
	}
	fmt.Fprintf(e.stdout, "Reply %s queued for loop %s: %d bytes from this terminal.\n", r.ID, cfg.Loop.Name, r.Bytes)
	if resume {
		fmt.Fprintln(e.stdout, "The loop's await-user hold was resumed.")
	}
	fmt.Fprintln(e.stdout, replyWhen(facts.ctl))
	return exitOK
}

var errReplyArchived = errors.New("the loop was archived, or is held with an unreadable archive record, while the reply was being stored, so a reply would never be sent")

func replyStoreArchived(stateDir string) bool {
	ctl, err := control.Load(stateDir)
	if err != nil {
		return true
	}
	a, _ := control.LoadArchive(stateDir)
	return control.Archived(a, ctl)
}

type resumeGuardKey struct{}

func closeArchivedReplies(stateDir string, now time.Time) error {
	_, err := reply.Update(stateDir, func(f *reply.File) (bool, error) {
		next, changed := reply.Close(*f, now)
		*f = next
		return changed, nil
	})
	return err
}

func replyResumeFailed(e env, cfg *config.Config, id string) int {
	if ctl, err := control.Load(cfg.Loop.StateDir); err == nil && !ctl.AwaitingUser && !ctl.Stop && !ctl.Paused && !ctl.Completed {
		e.errf("reply: resume reported a problem, but the loop is no longer held for a person, so reply %s stays queued and goes with the next wake; withdraw it with --withdraw %s", id, id)
		return exitFailed
	}
	_, err := reply.Update(cfg.Loop.StateDir, func(f *reply.File) (bool, error) {
		next, err := reply.Remove(*f, id)
		*f = next
		return err == nil, err
	})
	switch {
	case err == nil, errors.Is(err, reply.ErrNotFound):
		e.errf("reply refused: resume was refused, so the reply was not kept either")
	case errors.Is(err, reply.ErrAlreadySent):
		e.errf("reply: resume was refused, but reply %s had already been taken for sending, so it could not be taken back; list it with --list", id)
	default:
		e.errf("reply: resume was refused, and reply %s could not be taken back (%v); it waits until a person resumes the loop, or withdraw it with --withdraw %s", id, err, id)
	}
	return exitFailed
}

func replyListCmd(e env, cfg *config.Config, show, asJSON bool) int {
	f, err := reply.Load(cfg.Loop.StateDir)
	if err != nil {
		e.errf("reply --list: %v", err)
		return exitFailed
	}
	facts, err := loadReplyFacts(cfg)
	if err != nil {
		e.errf("reply --list: %v", err)
		return exitFailed
	}
	now := replyNow()
	if facts.archived {
		if err := closeArchivedReplies(cfg.Loop.StateDir, now); err != nil {
			e.errf("warning: the archived loop's replies could not be marked not sent and their text removed: %v", err)
		}
	}
	f, _ = reply.Settle(f, reply.Facts{Binding: facts.binding, Ended: facts.ctl.Completed, Archived: facts.archived, Now: now})
	out := replyList{SchemaVersion: 1, Loop: cfg.Loop.Name, Pending: reply.Counts(f), Replies: []replyListItem{}}
	for _, r := range f.Replies {
		item := replyListItem{ID: r.ID, Status: r.Status, Bytes: r.Bytes, Digest: r.Digest, Surface: r.Surface, Target: r.Target, CreatedAt: r.CreatedAt, SettledAt: r.SettledAt}
		if show {
			item.Text = r.Text
		}
		out.Replies = append(out.Replies, item)
	}
	if asJSON {
		if json.NewEncoder(e.stdout).Encode(out) != nil {
			return exitFailed
		}
		return exitOK
	}
	if len(out.Replies) == 0 {
		fmt.Fprintf(e.stdout, "Loop %s has no replies.\n", out.Loop)
		return exitOK
	}
	fmt.Fprintf(e.stdout, "Loop %s: %d waiting.\n", out.Loop, out.Pending)
	for _, r := range out.Replies {
		fmt.Fprintf(e.stdout, "  %s  %s  %d bytes  %s  %s\n", r.ID, replyStatusWords(r.Status), r.Bytes, r.Surface, r.CreatedAt.UTC().Format(time.RFC3339))
		if r.Text != "" {
			for _, line := range strings.Split(r.Text, "\n") {
				fmt.Fprintln(e.stdout, "    | "+line)
			}
		}
	}
	return exitOK
}

func replyStatusWords(s string) string {
	switch s {
	case reply.Pending:
		return "waiting"
	case reply.Sent:
		return "sent"
	case reply.Unknown:
		return "may not have arrived; not sent again"
	case reply.Failed:
		return "not sent: the session refused it before sending; not sent again"
	case reply.Withdrawn:
		return "withdrawn"
	case reply.Expired:
		return "expired after 7 days unsent"
	case reply.NotSent:
		return "not sent: the loop was completed or archived"
	case reply.NotSentMoved:
		return "not sent: the loop moved to another conversation"
	}
	return s
}

func replyWithdrawCmd(e env, cfg *config.Config, id string) int {
	if !reply.ValidID(id) {
		e.errf("reply --withdraw: %v", reply.ErrBadID)
		return exitUsage
	}
	now := replyNow()
	if _, err := reply.Update(cfg.Loop.StateDir, func(f *reply.File) (bool, error) {
		next, err := reply.Withdraw(*f, id, now)
		*f = next
		return err == nil, err
	}); err != nil {
		e.errf("reply --withdraw refused: %v; nothing changed", err)
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "Reply %s withdrawn; its text is removed.\n", id)
	return exitOK
}

type replyStatus struct {
	Pending    int  `json:"pending"`
	SentToday  int  `json:"sentToday"`
	NotSent    int  `json:"notSent,omitempty"`
	Unknown    int  `json:"unknown,omitempty"`
	Unreadable bool `json:"unreadable,omitempty"`
}

func describeReplies(stateDir string, now time.Time) *replyStatus {
	f, err := reply.Load(stateDir)
	if err != nil {
		return &replyStatus{Unreadable: true}
	}
	if len(f.Replies) == 0 {
		return nil
	}
	s := &replyStatus{Pending: reply.Counts(f)}
	for _, r := range f.Replies {
		recent := now.Sub(r.SettledAt) < reply.KeepTextFor
		switch {
		case r.Status == reply.Sent && r.SettledAt.UTC().Format(time.DateOnly) == now.UTC().Format(time.DateOnly):
			s.SentToday++
		case (r.Status == reply.Unknown || r.Status == reply.Failed) && recent:
			s.Unknown++
		case (r.Status == reply.NotSent || r.Status == reply.NotSentMoved) && recent:
			s.NotSent++
		}
	}
	return s
}

func printReplies(w io.Writer, s *replyStatus) {
	switch {
	case s == nil:
		return
	case s.Unreadable:
		fmt.Fprintln(w, "replies:   the reply record replies.json could not be read; no reply is sent until it can be")
		return
	}
	line := fmt.Sprintf("replies:   %d waiting, %d sent today", s.Pending, s.SentToday)
	if s.Unknown > 0 {
		line += fmt.Sprintf(", %d may not have arrived (not sent again)", s.Unknown)
	}
	if s.NotSent > 0 {
		line += fmt.Sprintf(", %d not sent (loop moved, completed or archived)", s.NotSent)
	}
	fmt.Fprintln(w, line+"; text withheld, see reply --list")
}
