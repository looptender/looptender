package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/looptender/looptender/internal/claim"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/sessionopen"
)

const claimUsage = "usage: looptender claim session (-c FILE | --loop NAME) [--for DURATION]\n" +
	"       looptender claim session (-c FILE | --loop NAME) --release\n" +
	"       looptender claim list (-c FILE | --loop NAME) [--json]"

const claimNotPerson = "claiming a session is a person's step: it is accepted only from an ordinary terminal outside BB, with no BB thread identity and no loop supervisor marker in this process or any process that started it (a variable that is present counts, even empty); nothing changed"

var claimNow = time.Now

var claimByPerson = replyByPerson

var claimDevice = func() string {
	h, err := os.Hostname()
	if err != nil {
		return ""
	}
	return h
}

func claimCommand(e env, args []string) int {
	if len(args) == 0 {
		e.errf("%s", claimUsage)
		return exitUsage
	}
	switch args[0] {
	case "session":
		return claimSessionCommand(e, args[1:])
	case "list":
		return claimListCommand(e, args[1:])
	}
	e.errf("%s", claimUsage)
	return exitUsage
}

func claimSessionCommand(e env, args []string) int {
	fs := flag.NewFlagSet("claim session", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	cfgPath := fs.String("c", "", configFlagHelp("loop configuration path"))
	loopName := fs.String("loop", "", "a registered loop, by name; it must resolve to exactly one current loop")
	directory := fs.String("directory", "", "private registry directory for --loop (default: the registry in the user configuration directory)")
	forFlag := fs.Duration("for", 0, "how long wakes stay withheld (default 2h, at most 12h); claiming again extends it")
	release := fs.Bool("release", false, "release the claim: the next check wakes the loop as usual")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		e.errf("%s", claimUsage)
		return exitUsage
	}
	forSet := false
	fs.Visit(func(f *flag.Flag) { forSet = forSet || f.Name == "for" })
	if fs.NArg() != 0 || (*cfgPath != "" && *loopName != "") || (*directory != "" && *loopName == "") || (*release && forSet) {
		e.errf("%s", claimUsage)
		return exitUsage
	}
	person := claimByPerson()
	if !*release && !person {
		e.errf("claim refused: %s", claimNotPerson)
		return exitFailed
	}
	cfg, code := claimConfig(e, fs, *cfgPath, *loopName, *directory)
	if cfg == nil {
		return code
	}
	now := claimNow().UTC()
	if *release {
		by := claim.By{Kind: claim.BySession}
		if person {
			by = claim.By{Kind: claim.ByPerson, Device: claimDevice()}
		}
		return claimRelease(e, cfg, by, now)
	}
	d := *forFlag
	if !forSet {
		d = claim.DefaultFor
	}
	if d < claim.MinFor || d > claim.MaxFor {
		e.errf("claim refused: --for must be between %s and %s; nothing changed", claim.MinFor, claim.MaxFor)
		return exitUsage
	}
	return claimSet(e, cfg, d, now)
}

func claimConfig(e env, fs *flag.FlagSet, path, name, directory string) (*config.Config, int) {
	if name != "" {
		p, err := registeredConfigPath(name, directory)
		if err != nil {
			e.errf("claim refused: %v; nothing changed", err)
			return nil, exitFailed
		}
		path = p
	} else if !configDefault(e, "claim", fs, &path) {
		return nil, exitUsage
	}
	cfg, err := config.Load(path)
	if err != nil {
		e.errf("claim refused: config: %v; nothing changed", err)
		return nil, exitFailed
	}
	return cfg, exitOK
}

func claimSet(e env, cfg *config.Config, d time.Duration, now time.Time) int {
	if a, err := control.LoadArchive(cfg.Loop.StateDir); err != nil || a != nil {
		e.errf("claim refused: the loop is archived or its archive record cannot be read; nothing changed")
		return exitFailed
	}
	extended := false
	r, err := claim.Update(claim.Dir(cfg.Loop.StateDir), claim.KindSession, func(cur *claim.Record, _ bool) (claim.Change, error) {
		next := claim.Record{Loop: cfg.Loop.Name, Since: now, At: now, Until: now.Add(d), By: claim.By{Kind: claim.ByPerson, Device: claimDevice()}}
		if cur != nil && cur.State(now) == claim.Active {
			next.Since, extended = cur.Since, true
		}
		return claim.Change{Next: &next}, nil
	})
	if err != nil {
		e.errf("claim refused: %s; nothing changed", claimError(err))
		return exitFailed
	}
	verb := "claimed"
	if extended {
		verb = "extended"
	}
	fmt.Fprintf(e.stdout, "%s: a person is in this session until %s; wakes, nudges and replies to it are withheld until then or until `looptender claim session --release`. Stop and pause still apply.\n", verb, r.Until.Local().Format("2006-01-02 15:04 MST"))
	claimAfterSet(e, cfg)
	return exitOK
}

var claimCheckWait = 4 * time.Minute

var claimPoll = time.Second

func claimAfterSet(e env, cfg *config.Config) {
	deadline := time.Now().Add(claimCheckWait)
	told := false
	for {
		l, err := lock.AcquireNamed(cfg.Loop.StateDir, lock.Tick)
		if err == nil {
			l.Release()
			break
		}
		if !errors.Is(err, lock.ErrHeld) {
			fmt.Fprintln(e.stdout, "whether a check of this loop is running could not be read; a check re-reads the claim before it sends anything")
			break
		}
		if !told {
			fmt.Fprintf(e.stdout, "a check of this loop is running; waiting up to %s for it to end. It re-reads the claim before it sends anything, so it sends nothing unless it had already sent before the claim.\n", claimCheckWait)
			told = true
		}
		if !time.Now().Before(deadline) {
			fmt.Fprintf(e.stdout, "the check is still running after %s; it re-reads the claim before any send, but a send it already made is not taken back\n", claimCheckWait)
			break
		}
		select {
		case <-e.ctx.Done():
			return
		case <-time.After(claimPoll):
		}
	}
	fmt.Fprintln(e.stdout, claimTurnText(cfg))
}

func claimTurnText(cfg *config.Config) string {
	r, err := buildOpenReport(cfg)
	switch {
	case err != nil:
		return "whether a turn is running in this session could not be read; the claim does not stop a turn that is already running"
	case r.Adapter == "bb":
		return "a BB thread shows in BB whether a turn is running; the claim does not stop a turn that is already running, so wait for it to end before you type"
	case r.Turn == string(sessionopen.TurnRunning):
		return "a turn the loop started is still running in this session, and the claim does not stop it: wait for it to end before you type, or both run on one conversation"
	case r.Turn == string(sessionopen.TurnUnknown):
		return "whether a turn is running in this session could not be read; the claim does not stop a turn that is already running"
	}
	return "no turn is running in this session now"
}

func claimRelease(e env, cfg *config.Config, by claim.By, now time.Time) int {
	released := false
	_, err := claim.Update(claim.Dir(cfg.Loop.StateDir), claim.KindSession, func(cur *claim.Record, unreadable bool) (claim.Change, error) {
		switch {
		case unreadable:
			released = true
			return claim.Change{Remove: true}, nil
		case cur == nil || cur.State(now) == claim.Released:
			return claim.Change{}, nil
		}
		next := *cur
		next.ReleasedAt, next.ReleasedBy, released = now, &by, true
		return claim.Change{Next: &next}, nil
	})
	if err != nil {
		e.errf("claim release failed: %s; nothing changed", claimError(err))
		return exitFailed
	}
	if !released {
		fmt.Fprintln(e.stdout, "no claim on this session; nothing changed")
		return exitOK
	}
	fmt.Fprintln(e.stdout, "released: the next check wakes the loop as usual; nothing withheld is sent again")
	return exitOK
}

func claimError(err error) string {
	switch {
	case errors.Is(err, claim.ErrBusy):
		return "another command is changing this claim; try again"
	case errors.Is(err, claim.ErrUnsafe):
		return "the claims directory is not a private directory of yours (it must be a real directory, mode 0700)"
	}
	return err.Error()
}

func releaseArchivedClaims(stateDir string, now time.Time) error {
	_, err := claim.Update(claim.Dir(stateDir), claim.KindSession, func(cur *claim.Record, unreadable bool) (claim.Change, error) {
		switch {
		case unreadable:
			return claim.Change{Remove: true}, nil
		case cur == nil || cur.State(now) == claim.Released:
			return claim.Change{}, nil
		}
		next := *cur
		next.ReleasedAt, next.ReleasedBy = now, &claim.By{Kind: claim.ByArchive}
		return claim.Change{Next: &next}, nil
	})
	return err
}

type claimView struct {
	Kind       string    `json:"kind"`
	Loop       string    `json:"loop"`
	State      string    `json:"state"`
	Since      time.Time `json:"since,omitzero"`
	Until      time.Time `json:"until,omitzero"`
	By         claim.By  `json:"by,omitzero"`
	ReleasedAt time.Time `json:"releasedAt,omitzero"`
	ReleasedBy *claim.By `json:"releasedBy,omitempty"`
	At         time.Time `json:"at,omitzero"`
	Generation int64     `json:"generation,omitempty"`
	Text       string    `json:"text"`
}

func describeClaims(stateDir string, now time.Time) []claimView {
	r, err := claim.Load(claim.Dir(stateDir), claim.KindSession)
	switch {
	case errors.Is(err, claim.ErrUnsafe):
		return []claimView{{Kind: claim.KindSession, State: "unsafe", Text: decide.PersonClaimUnsafeReason}}
	case err != nil:
		return []claimView{{Kind: claim.KindSession, State: "unreadable", Text: decide.PersonClaimUnreadableReason}}
	case r == nil:
		return nil
	}
	v := claimView{Kind: r.Kind, Loop: r.Loop, State: r.State(now), Since: r.Since, At: r.At, Until: r.Until, By: r.By, ReleasedAt: r.ReleasedAt, ReleasedBy: r.ReleasedBy, Generation: r.Generation}
	switch v.State {
	case claim.Active:
		v.Text = fmt.Sprintf("a person is in this session since %s until %s; wakes, nudges and replies are withheld", r.Since.Local().Format("15:04"), r.Until.Local().Format("2006-01-02 15:04 MST"))
	case claim.NotInForce:
		v.Text = decide.PersonClaimNotInForceReason
	case claim.Expired:
		v.Text = fmt.Sprintf("a person's claim on this session expired at %s; wakes go as usual", r.Until.Local().Format("2006-01-02 15:04 MST"))
	default:
		v.Text = fmt.Sprintf("released at %s by %s; wakes go as usual", r.ReleasedAt.Local().Format("2006-01-02 15:04 MST"), r.ReleasedBy.Kind)
	}
	return []claimView{v}
}

func statusClaims(stateDir string, now time.Time) []claimView {
	var out []claimView
	for _, v := range describeClaims(stateDir, now) {
		if v.State == claim.Expired || v.State == claim.Released {
			continue
		}
		v.By.Device = ""
		if v.ReleasedBy != nil {
			b := *v.ReleasedBy
			b.Device = ""
			v.ReleasedBy = &b
		}
		out = append(out, v)
	}
	return out
}

func printClaims(w io.Writer, claims []claimView) {
	for _, c := range claims {
		fmt.Fprintf(w, "claim:     %s\n", c.Text)
	}
}

type claimList struct {
	SchemaVersion int         `json:"schemaVersion"`
	Loop          string      `json:"loop"`
	Claims        []claimView `json:"claims"`
}

func claimListCommand(e env, args []string) int {
	fs := flag.NewFlagSet("claim list", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	cfgPath := fs.String("c", "", configFlagHelp("loop configuration path"))
	loopName := fs.String("loop", "", "a registered loop, by name; it must resolve to exactly one current loop")
	directory := fs.String("directory", "", "private registry directory for --loop (default: the registry in the user configuration directory)")
	asJSON := fs.Bool("json", false, "print versioned JSON")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		e.errf("%s", claimUsage)
		return exitUsage
	}
	if fs.NArg() != 0 || (*cfgPath != "" && *loopName != "") || (*directory != "" && *loopName == "") {
		e.errf("%s", claimUsage)
		return exitUsage
	}
	cfg, code := claimConfig(e, fs, *cfgPath, *loopName, *directory)
	if cfg == nil {
		return code
	}
	out := claimList{SchemaVersion: 1, Loop: cfg.Loop.Name, Claims: describeClaims(cfg.Loop.StateDir, claimNow().UTC())}
	if out.Claims == nil {
		out.Claims = []claimView{}
	}
	if *asJSON {
		b, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			return exitFailed
		}
		fmt.Fprintf(e.stdout, "%s\n", b)
		return exitOK
	}
	if len(out.Claims) == 0 {
		fmt.Fprintf(e.stdout, "no claims on %s\n", cfg.Loop.Name)
		return exitOK
	}
	for _, c := range out.Claims {
		fmt.Fprintf(e.stdout, "%s  %s  %s\n", c.Kind, c.State, c.Text)
	}
	return exitOK
}
