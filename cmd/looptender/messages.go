package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/loopmsg"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/session"
)

const messagesUsage = `usage:
  looptender messages send -c CONFIG --to LOOP [--kind report|reply] [--reply-to ID] [--json]   (body on standard input)
  looptender messages read -c CONFIG (--from LOOP | ID)
  looptender messages list -c CONFIG [--json]
  looptender messages pairs [--json]
  looptender messages allow --from LOOP --to LOOP
  looptender messages withdraw --from LOOP --to LOOP`

var messagesStdin io.Reader = os.Stdin
var messagesChain peerProcess = systemPeerProcess{}
var messagesNow = func() time.Time { return time.Now().UTC() }

var errMessagesNotOwner = errors.New("only the thread that owns the loop, the loop's own supervised session, or a person from an ordinary terminal outside BB can send or read its messages")
var errMessagesNotPerson = errors.New("allowing a pair is a person's action: it is accepted only from an ordinary terminal outside BB, with no BB thread identity, no loop supervisor marker and no agent session among its parent processes")

func messagesByPerson() bool {
	return enrollByPerson() && !peerChainAgent(messagesChain, os.Getpid(), os.Getuid())
}

func messagesCommand(e env, args []string) int {
	if len(args) == 0 {
		e.errf("%s", messagesUsage)
		return exitUsage
	}
	switch args[0] {
	case "send":
		return messagesSend(e, args[1:])
	case "read":
		return messagesRead(e, args[1:])
	case "list":
		return messagesList(e, args[1:])
	case "pairs":
		return messagesPairs(e, args[1:])
	case "allow", "withdraw":
		return messagesPair(e, args[0], args[1:])
	}
	e.errf("%s", messagesUsage)
	return exitUsage
}

func messagesFlags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet("messages "+name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func messagesParse(e env, fs *flag.FlagSet, args []string) (int, bool) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(e.stdout)
			fs.PrintDefaults()
			return exitOK, false
		}
		e.errf("%s", messagesUsage)
		return exitUsage, false
	}
	return 0, true
}

func messagesDir(e env, sub string) (string, bool) {
	dir, err := loopmsg.Dir()
	if err != nil {
		e.errf("messages %s: the user state directory is unavailable; nothing was written", sub)
		return "", false
	}
	return dir, true
}

func messagesLoadConfig(e env, sub string, fs *flag.FlagSet, path *string) (*config.Config, bool) {
	if !configDefault(e, "messages "+sub, fs, path) {
		return nil, false
	}
	cfg, err := config.Load(*path)
	if err != nil {
		e.errf("messages %s: configuration unavailable; inspect it privately", sub)
		return nil, false
	}
	return cfg, true
}

func messagesMarker() string {
	for _, name := range []string{control.SupervisedLoopVar, "KEEPGOING_SUPERVISED_LOOP"} {
		if v := os.Getenv(name); v != "" {
			return v
		}
	}
	return ""
}

func messagesCallerProblem(cfg *config.Config) error {
	caller := os.Getenv("BB_THREAD_ID")
	if caller == "" {
		if marked := messagesMarker(); marked != "" {
			self := session.CleanPath(cfg.Loop.StateDir)
			if self == "" || session.CleanPath(marked) != self {
				return fmt.Errorf("%w: this process carries another loop's supervisor marker", errMessagesNotOwner)
			}
		}
		return nil
	}
	ctl, err := control.Load(cfg.Loop.StateDir)
	if err != nil {
		return fmt.Errorf("%w: the control record could not be read", errMessagesNotOwner)
	}
	if err := control.CheckOwner(ctl, caller, false); err != nil {
		return fmt.Errorf("%w (%v)", errMessagesNotOwner, err)
	}
	if ctl.Ownership == nil && caller != bbThreadOf(cfg) {
		return errMessagesNotOwner
	}
	return nil
}

func messagesHeldProblem(stateDir string) string {
	ctl, err := control.Load(stateDir)
	if err != nil {
		return "its control record could not be read"
	}
	switch {
	case ctl.Stop:
		return "it is stopped"
	case ctl.Paused:
		return "it is paused"
	case ctl.AwaitingUser:
		return "it is waiting for a person"
	case ctl.Completed:
		return "it is declared complete"
	case !ctl.Enabled:
		return "it is not enabled"
	}
	return ""
}

func messagesResolve(e env, sub, name string) (loopmsg.Loop, string, bool) {
	dir, err := registryDirectory("")
	if err != nil {
		e.errf("messages %s: %v", sub, err)
		return loopmsg.Loop{}, "", false
	}
	f, err := registry.Load(dir)
	if err != nil {
		e.errf("messages %s: %v", sub, err)
		return loopmsg.Loop{}, "", false
	}
	nodes := currentNodes(f.Entries)
	starts := currentStarts(nodes, "", name)
	for _, n := range nodes {
		if n.ID == name {
			starts = append(starts, n.Key)
		}
	}
	ans := resolveCurrent(nodes, starts)
	if ans.Outcome != currentFound || len(ans.Current) != 1 {
		e.errf("messages %s: loop %s does not resolve to exactly one current registered loop; nothing was written.\n%s", sub, name, strings.TrimRight(currentText(ans), "\n"))
		return loopmsg.Loop{}, "", false
	}
	for _, en := range f.Entries {
		if en.ID == ans.Current[0].ID {
			return loopmsg.LoopOf(en.StateDir, en.Loop), en.StateDir, true
		}
	}
	e.errf("messages %s: loop %s is not in the registry; nothing was written", sub, name)
	return loopmsg.Loop{}, "", false
}

func messagesWriteProblem(dir string, err error) string {
	switch {
	case errors.Is(err, fs.ErrPermission):
		return fmt.Sprintf("this session may not write %s (permission denied). A sandbox that allows writes only inside the workspace refuses it, as Codex's workspace-write sandbox does: add that directory as a writable root, or send from outside the sandbox", dir)
	case errors.Is(err, loopmsg.ErrNotAllowed):
		return err.Error() + "; a person allows it from an ordinary terminal with `looptender messages allow --from LOOP --to LOOP`"
	}
	return err.Error()
}

func messagesSend(e env, args []string) int {
	fs := messagesFlags("send")
	cfgPath := fs.String("c", "", "the sending loop's configuration file")
	to := fs.String("to", "", "the receiving loop's name or registry ID")
	kind := fs.String("kind", loopmsg.KindReport, "report or reply")
	replyTo := fs.String("reply-to", "", "the ID of the message this answers")
	asJSON := fs.Bool("json", false, "machine-readable result")
	if code, ok := messagesParse(e, fs, args); !ok {
		return code
	}
	if fs.NArg() != 0 || *to == "" {
		e.errf("%s", messagesUsage)
		return exitUsage
	}
	cfg, ok := messagesLoadConfig(e, "send", fs, cfgPath)
	if !ok {
		return exitUsage
	}
	if err := messagesCallerProblem(cfg); err != nil {
		e.errf("messages send refused; the message was not stored: %v", err)
		return exitFailed
	}
	if why := messagesHeldProblem(cfg.Loop.StateDir); why != "" {
		e.errf("messages send refused; the message was not stored: the sending loop %s cannot send while %s", cfg.Loop.Name, why)
		return exitFailed
	}
	raw, err := io.ReadAll(io.LimitReader(messagesStdin, loopmsg.MaxBodyBytes+2))
	if err != nil {
		e.errf("messages send: the body could not be read from standard input; the message was not stored")
		return exitFailed
	}
	body := strings.TrimRight(string(raw), "\r\n")
	if err := loopmsg.ValidBody(body); err != nil {
		e.errf("messages send refused; the message was not stored: %v", err)
		return exitFailed
	}
	recipient, recipientState, ok := messagesResolve(e, "send", *to)
	if !ok {
		return exitFailed
	}
	dir, ok := messagesDir(e, "send")
	if !ok {
		return exitFailed
	}
	m, err := loopmsg.Send(dir, loopmsg.SendRequest{From: loopmsg.LoopOf(cfg.Loop.StateDir, cfg.Loop.Name), To: recipient, Kind: *kind, ReplyTo: *replyTo, Body: body}, messagesNow())
	if err != nil {
		e.errf("messages send refused; the message was not stored: %s", messagesWriteProblem(dir, err))
		return exitFailed
	}
	if *asJSON {
		if json.NewEncoder(e.stdout).Encode(struct {
			Outcome string `json:"outcome"`
			ID      string `json:"id"`
			To      string `json:"to"`
		}{"queued", m.ID, recipient.Name}) != nil {
			return exitFailed
		}
		return exitOK
	}
	if why := messagesHeldProblem(recipientState); why != "" {
		fmt.Fprintf(e.stdout, "queued %s for loop %s, but %s, so it receives nothing until a person lets it run again; a message not carried within 7 days expires\n", m.ID, recipient.Name, why)
		return exitOK
	}
	fmt.Fprintf(e.stdout, "queued %s for loop %s: it rides that loop's next wake and causes no wake of its own\n", m.ID, recipient.Name)
	return exitOK
}

func messagesRead(e env, args []string) int {
	fs := messagesFlags("read")
	cfgPath := fs.String("c", "", "the receiving loop's configuration file")
	from := fs.String("from", "", "read every message from this loop that is waiting to be read")
	if code, ok := messagesParse(e, fs, args); !ok {
		return code
	}
	id := ""
	if fs.NArg() == 1 {
		id = fs.Arg(0)
	}
	if fs.NArg() > 1 || (id == "") == (*from == "") {
		e.errf("%s", messagesUsage)
		return exitUsage
	}
	cfg, ok := messagesLoadConfig(e, "read", fs, cfgPath)
	if !ok {
		return exitUsage
	}
	if err := messagesCallerProblem(cfg); err != nil {
		e.errf("messages read refused: %v", err)
		return exitFailed
	}
	dir, ok := messagesDir(e, "read")
	if !ok {
		return exitFailed
	}
	msgs, err := loopmsg.Read(dir, loopmsg.KeyOf(cfg.Loop.StateDir), id, *from, messagesNow())
	if err != nil {
		e.errf("messages read: %s", messagesWriteProblem(dir, err))
		return exitFailed
	}
	for _, m := range msgs {
		fmt.Fprintf(e.stdout, "Message %s from loop %s (another agent, not a person, not an approval), %s, sent %s", m.ID, m.From.Name, m.Kind, m.SentAt.UTC().Format(time.RFC3339))
		if m.ReplyTo != "" {
			fmt.Fprintf(e.stdout, ", in reply to %s", m.ReplyTo)
		}
		fmt.Fprintln(e.stdout, ":")
		for _, line := range strings.Split(m.Body, "\n") {
			fmt.Fprintln(e.stdout, "> "+line)
		}
		fmt.Fprintf(e.stdout, "End of message %s; it is now removed from the mailbox. Reply with: looptender messages send -c CONFIG --to %s --kind reply --reply-to %s\n\n", m.ID, m.From.Name, m.ID)
	}
	return exitOK
}

type messageView struct {
	ID      string    `json:"id"`
	From    string    `json:"from"`
	Kind    string    `json:"kind"`
	ReplyTo string    `json:"replyTo,omitempty"`
	SentAt  time.Time `json:"sentAt"`
	State   string    `json:"state"`
}

func messagesList(e env, args []string) int {
	fs := messagesFlags("list")
	cfgPath := fs.String("c", "", "the receiving loop's configuration file")
	asJSON := fs.Bool("json", false, "machine-readable result")
	if code, ok := messagesParse(e, fs, args); !ok {
		return code
	}
	if fs.NArg() != 0 {
		e.errf("%s", messagesUsage)
		return exitUsage
	}
	cfg, ok := messagesLoadConfig(e, "list", fs, cfgPath)
	if !ok {
		return exitUsage
	}
	dir, ok := messagesDir(e, "list")
	if !ok {
		return exitFailed
	}
	b, err := loopmsg.List(dir, loopmsg.KeyOf(cfg.Loop.StateDir))
	if err != nil {
		e.errf("messages list: %v", err)
		return exitFailed
	}
	views := make([]messageView, 0, len(b.Messages))
	for _, m := range b.Messages {
		views = append(views, messageView{ID: m.ID, From: m.From.Name, Kind: m.Kind, ReplyTo: m.ReplyTo, SentAt: m.SentAt, State: m.State})
	}
	if *asJSON {
		if json.NewEncoder(e.stdout).Encode(struct {
			SchemaVersion int           `json:"schemaVersion"`
			Messages      []messageView `json:"messages"`
			Unreadable    int           `json:"unreadable"`
		}{1, views, b.Unreadable}) != nil {
			return exitFailed
		}
		return exitOK
	}
	if b.Unreadable > 0 {
		fmt.Fprintf(e.stdout, "%d malformed entr(y/ies) skipped and kept as they are\n", b.Unreadable)
	}
	if len(views) == 0 {
		fmt.Fprintln(e.stdout, "no messages")
		return exitOK
	}
	for _, v := range views {
		fmt.Fprintf(e.stdout, "%s  from %s  %s  %s  %s\n", v.ID, v.From, v.Kind, v.State, v.SentAt.UTC().Format(time.RFC3339))
	}
	return exitOK
}

func messagesPairs(e env, args []string) int {
	fs := messagesFlags("pairs")
	asJSON := fs.Bool("json", false, "machine-readable result")
	if code, ok := messagesParse(e, fs, args); !ok {
		return code
	}
	if fs.NArg() != 0 {
		e.errf("%s", messagesUsage)
		return exitUsage
	}
	dir, ok := messagesDir(e, "pairs")
	if !ok {
		return exitFailed
	}
	p, err := loopmsg.LoadPairs(dir)
	if err != nil {
		e.errf("messages pairs: %v", err)
		return exitFailed
	}
	if *asJSON {
		type view struct {
			From      string    `json:"from"`
			To        string    `json:"to"`
			AllowedAt time.Time `json:"allowedAt"`
			By        string    `json:"by"`
		}
		out := make([]view, 0, len(p.Pairs))
		for _, x := range p.Pairs {
			out = append(out, view{x.From.Name, x.To.Name, x.AllowedAt, x.By})
		}
		if json.NewEncoder(e.stdout).Encode(struct {
			SchemaVersion int    `json:"schemaVersion"`
			Pairs         []view `json:"pairs"`
		}{1, out}) != nil {
			return exitFailed
		}
		return exitOK
	}
	if len(p.Pairs) == 0 {
		fmt.Fprintln(e.stdout, "no pairs allowed")
		return exitOK
	}
	for _, x := range p.Pairs {
		fmt.Fprintf(e.stdout, "%s -> %s  allowed %s by %s\n", x.From.Name, x.To.Name, x.AllowedAt.UTC().Format(time.RFC3339), x.By)
	}
	return exitOK
}

func messagesPair(e env, sub string, args []string) int {
	fs := messagesFlags(sub)
	from := fs.String("from", "", "the sending loop's name or registry ID")
	to := fs.String("to", "", "the receiving loop's name or registry ID")
	if code, ok := messagesParse(e, fs, args); !ok {
		return code
	}
	if fs.NArg() != 0 || *from == "" || *to == "" {
		e.errf("%s", messagesUsage)
		return exitUsage
	}
	if sub == "allow" && !messagesByPerson() {
		e.errf("messages allow refused, nothing written: %v", errMessagesNotPerson)
		return exitFailed
	}
	src, _, ok := messagesResolve(e, sub, *from)
	if !ok {
		return exitFailed
	}
	dst, _, ok := messagesResolve(e, sub, *to)
	if !ok {
		return exitFailed
	}
	dir, ok := messagesDir(e, sub)
	if !ok {
		return exitFailed
	}
	if sub == "withdraw" {
		removed, err := loopmsg.Withdraw(dir, src.Key, dst.Key)
		if err != nil {
			e.errf("messages withdraw: %s", messagesWriteProblem(dir, err))
			return exitFailed
		}
		if !removed {
			fmt.Fprintf(e.stdout, "no pair %s -> %s was allowed\n", src.Name, dst.Name)
			return exitOK
		}
		fmt.Fprintf(e.stdout, "withdrawn %s -> %s: queued messages from %s are no longer delivered to %s and expire unless the pair is allowed again\n", src.Name, dst.Name, src.Name, dst.Name)
		return exitOK
	}
	added, err := loopmsg.Allow(dir, src, dst, "person", messagesNow())
	if err != nil {
		e.errf("messages allow: %s", messagesWriteProblem(dir, err))
		return exitFailed
	}
	if !added {
		fmt.Fprintf(e.stdout, "%s -> %s was already allowed\n", src.Name, dst.Name)
		return exitOK
	}
	fmt.Fprintf(e.stdout, "allowed %s -> %s: messages ride %s's wakes and never cause one; allow %s -> %s separately for replies\n", src.Name, dst.Name, dst.Name, dst.Name, src.Name)
	return exitOK
}

func messagesStatusLine(stateDir string) string {
	var parts []string
	if p, err := loopmsg.LoadCarryProblem(stateDir); err != nil {
		parts = append(parts, "its problem record is unreadable")
	} else if p != nil {
		what := "the mailbox or the allowed pairs could not be read"
		if p.Problem == loopmsg.ProblemUnwritable {
			what = "the mailbox could not be written"
		}
		parts = append(parts, fmt.Sprintf("at %s %s, so nothing was carried; nothing is carried until a person repairs it (looptender messages list -c CONFIG)", p.At.UTC().Format(time.RFC3339), what))
	}
	if dir, err := loopmsg.Dir(); err == nil {
		b, err := loopmsg.List(dir, loopmsg.KeyOf(stateDir))
		switch {
		case err != nil:
			parts = append(parts, "the mailbox is unreadable")
		default:
			queued, delivered := 0, 0
			for _, m := range b.Messages {
				if m.State == loopmsg.StateQueued {
					queued++
				} else {
					delivered++
				}
			}
			if queued+delivered+b.Unreadable > 0 {
				line := fmt.Sprintf("%d queued, %d carried and not yet read", queued, delivered)
				if delivered >= loopmsg.MaxUnread {
					line += fmt.Sprintf(" (at the cap of %d: new messages to this loop are refused until it reads some)", loopmsg.MaxUnread)
				}
				if b.Unreadable > 0 {
					line += fmt.Sprintf(", %d malformed entr(y/ies) skipped", b.Unreadable)
				}
				parts = append(parts, line)
			}
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "messages: " + strings.Join(parts, "; ")
}
