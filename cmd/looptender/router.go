//go:build unix

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/router/channel"
	"github.com/looptender/looptender/internal/router/core"
	"github.com/looptender/looptender/internal/router/pointer"
	"github.com/looptender/looptender/internal/shellline"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	routerStateFileName  = "router.json"
	pointerStateFileName = "pointer-state.json"
	routerSpreadLine     = "While it is on, a new conversation may start on another of your subscriptions of the same provider when the first is near its limit or its usage reading is old."
)

type routerStateFile struct {
	Enabled    bool                 `json:"enabled"`
	Accounts   []string             `json:"accounts"`
	Restricted map[string]time.Time `json:"restricted,omitempty"`
}

type pointerEntry struct {
	ClientID     string         `json:"clientId"`
	Path         string         `json:"path"`
	OriginalMode os.FileMode    `json:"originalMode"`
	Record       pointer.Record `json:"record"`
	DirectAt     *time.Time     `json:"directAt,omitempty"`
	DirectReason string         `json:"directReason,omitempty"`
}

type pointerStateFile struct {
	Clients pointer.Clients         `json:"clients"`
	Entries map[string]pointerEntry `json:"entries"`
}

type routerStatusOut struct {
	Enabled          bool                    `json:"enabled"`
	Directory        string                  `json:"directory"`
	Answering        bool                    `json:"answering"`
	PointedCount     int                     `json:"pointedCount"`
	HasFrontCert     bool                    `json:"hasFrontCert"`
	Subscriptions    []routerSubscriptionOut `json:"subscriptions,omitempty"`
	Decisions        int64                   `json:"decisions,omitempty"`
	Routed           int64                   `json:"routed,omitempty"`
	LoginUnavailable int64                   `json:"loginUnavailable,omitempty"`
	Serving          string                  `json:"serving,omitempty"`
	ServingAt        *time.Time              `json:"servingAt,omitempty"`
	Next             string                  `json:"next,omitempty"`
	NextState        string                  `json:"nextState,omitempty"`
	DefaultLoginHeld string                  `json:"defaultLoginHeld,omitempty"`
	Service          string                  `json:"service,omitempty"`
	DirectCount      int                     `json:"directCount,omitempty"`
	FrontProblems    []string                `json:"frontProblems,omitempty"`
	direct           []pointerEntry
}

var routerStatusHost = localRouterServiceHost

type stringListFlag []string

func (s *stringListFlag) String() string { return strings.Join(*s, ",") }
func (s *stringListFlag) Set(v string) error {
	if strings.TrimSpace(v) != "" {
		*s = append(*s, v)
	}
	return nil
}

func routerCommand(e env, args []string) int {
	if len(args) == 0 {
		e.errf("usage: router status|on|off|retry|account|run|front|service [flags]")
		return exitUsage
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "status":
		return routerStatusCommand(e, rest)
	case "on":
		return routerOnCommand(e, rest)
	case "off":
		return routerOffCommand(e, rest)
	case "retry":
		return routerRetryCommand(e, rest)
	case "account":
		return routerAccountCommand(e, rest)
	case "run":
		return routerRunCommand(e, rest)
	case "front":
		return routerFrontCommand(e, rest)
	case "service":
		return routerServiceCommand(e, rest, localRouterServiceHost())
	default:
		e.errf("usage: router status|on|off|retry|account|run|front|service [flags]")
		return exitUsage
	}
}

func routerRetryCommand(e env, args []string) int {
	fs := flag.NewFlagSet("router retry", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	dirFlag := fs.String("dir", "", "the router's private directory")
	account := fs.String("account", "", "label or id of the subscription whose login to read again (default: all)")
	defaultLogin := fs.Bool("default-login", false, "with --lift-restriction: lift the refusal hold on the default login (~/.claude) instead of a subscription's restriction")
	lift := fs.Bool("lift-restriction", false, "lift the provider restriction recorded for --account, after you have checked the account with the provider")
	if fs.Parse(args) != nil || fs.NArg() != 0 || (*lift && (*account == "") == !*defaultLogin) || (*defaultLogin && (!*lift || *account != "")) {
		e.errf("usage: router retry [--account LABEL [--lift-restriction] | --default-login --lift-restriction] [--dir DIR]")
		return exitUsage
	}
	if supervisedCaller() {
		e.errf("router: refused inside a supervised session or BB thread; a person runs `looptender router retry` from an ordinary terminal")
		return exitFailed
	}
	dir, err := resolveRouterDir(*dirFlag)
	if err != nil {
		e.errf("router: cannot resolve state directory")
		return exitFailed
	}
	checkRouterPointers(e.ctx, dir)
	ctx, cancel := context.WithTimeout(e.ctx, 2*time.Second)
	defer cancel()
	c := channel.NewClient(dir)
	id := ""
	if *defaultLogin {
		id = core.DefaultLoginKey
		*account = "the default login"
	} else if *account != "" {
		st, err := c.Status(ctx)
		if err != nil {
			e.errf("router: the router is not answering, so there is nothing held to retry")
			return exitFailed
		}
		for _, s := range st.Subscriptions {
			if s.ID == *account || s.Label == *account {
				id = s.ID
			}
		}
		if id == "" {
			e.errf("router: no subscription named %q is in the router's order", *account)
			return exitFailed
		}
	}
	if *lift {
		lifted, err := c.LiftRestriction(ctx, id)
		if err != nil {
			e.errf("router: the restriction could not be lifted; it stays recorded and the subscription stays out of use")
			return exitFailed
		}
		if !lifted {
			fmt.Fprintf(e.stdout, "router: %s has no restriction recorded; nothing was changed\n", *account)
			return exitOK
		}
		fmt.Fprintf(e.stdout, "router: the restriction on %s is lifted; it is offered again when next needed\n", *account)
		return exitOK
	}
	n, err := c.RetryLogin(ctx, id)
	if err != nil {
		e.errf("router: the router is not answering, so there is nothing held to retry")
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "router: %d held subscription(s) or login(s) cleared; each is offered again or read again when next needed\n", n)
	return exitOK
}

func resolveRouterDir(flagDir string) (string, error) {
	if strings.TrimSpace(flagDir) != "" {
		return flagDir, nil
	}
	return userdir.State("router")
}

func routerStatusCommand(e env, args []string) int {
	fs := flag.NewFlagSet("router status", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	dirFlag := fs.String("dir", "", "the router's private directory")
	asJSON := fs.Bool("json", false, "print structured status")
	if fs.Parse(args) != nil || fs.NArg() != 0 {
		e.errf("usage: router status [--dir DIR] [--json]")
		return exitUsage
	}
	dir, err := resolveRouterDir(*dirFlag)
	if err != nil {
		e.errf("router: cannot resolve state directory")
		return exitFailed
	}

	found := observeRouterPointers(e.ctx, dir)
	out := readRouterStatus(dir)
	out.FrontProblems = append(found.Silent, found.Problems...)
	direct := len(out.FrontProblems) > 0 || (len(found.Foreign) > 0 && out.PointedCount > 0)
	for _, f := range found.Foreign {
		out.FrontProblems = append(out.FrontProblems, f.text())
	}
	problem, command := "", ""
	if out.Directory == "private" {
		out.Service = routerServiceRegistrationSummary(e.ctx, dir, false, routerStatusHost())
		problem, command = routerServiceAdvice(dir, out.Service)
	}

	if *asJSON {
		enc := json.NewEncoder(e.stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(out)
		return exitOK
	}
	stateWord := "off"
	if out.Enabled {
		stateWord = "on"
	}
	fmt.Fprintf(e.stdout, "router: %s (directory %s, answering %v, pointed %d)\n", stateWord, out.Directory, out.Answering, out.PointedCount)
	if problem != "" {
		fmt.Fprintf(e.stdout, "  service: %s. Run this yourself, in Terminal: %s\n", problem, command)
	}
	for _, p := range out.FrontProblems {
		fmt.Fprintf(e.stdout, "  front: %s\n", p)
	}
	if direct {
		fmt.Fprintf(e.stdout, "  %s\n", routerDirectNow)
	}
	for _, d := range out.direct {
		fmt.Fprintf(e.stdout, "  direct: %s\n", routerDirectLine(d))
	}
	if out.DefaultLoginHeld != "" {
		fmt.Fprintf(e.stdout, "  default login: %s\n", out.DefaultLoginHeld)
	}
	for _, s := range out.Subscriptions {
		fmt.Fprintf(e.stdout, "  %s: %s\n", s.Label, s.Text)
	}
	if out.Answering && len(out.Subscriptions) > 0 {
		fmt.Fprintf(e.stdout, "  decisions %d, routed %d, login not usable %d\n", out.Decisions, out.Routed, out.LoginUnavailable)
	}
	return exitOK
}

func routerDirectLine(d pointerEntry) string {
	why := "the front was not answering"
	if d.DirectReason == frontOther {
		why = "the front's port was held by another program, or its certificate was not trusted"
	}
	next := "When the router answers again, run this yourself, in Terminal: "
	if d.DirectReason == frontNoTLS {
		why = "it was pointed at the router's front without TLS"
		next = "Once the router service is installed with its certificate, run this yourself, in Terminal: "
	}
	if d.DirectReason == frontNoKey {
		why = "the front's certificate could not be checked"
		next = "Install the router service again with `looptender router service install`, then run this yourself, in Terminal: "
	}
	when := ""
	if d.DirectAt != nil {
		when = " since " + d.DirectAt.Local().Format("Jan 2 15:04")
	}
	again := "looptender router on"
	if d.Record.Kind == pointer.KindCodex {
		again += " --codex-home " + shellQuote(filepath.Dir(d.Path))
	} else if home, err := os.UserHomeDir(); err != nil || filepath.Dir(d.Path) != filepath.Join(home, ".claude") {
		again += " --claude-dir " + shellQuote(filepath.Dir(d.Path))
	}
	return d.Path + " goes to the provider" + when + ", because " + why + ". Its sessions are not switched. " + next + again
}

func readRouterStatus(dir string) routerStatusOut {
	out := routerStatusOut{Directory: "untrusted"}
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		out.Directory = "missing"
		return out
	}
	if _, err := channel.CheckDirectory(dir); err == nil {
		out.Directory = "private"
		if st, err := readRouterState(dir); err == nil {
			out.Enabled = st.Enabled
		}
		if ps, err := readPointerState(dir); err == nil {
			for _, pe := range ps.Entries {
				if pe.Record.Unpointed {
					out.direct = append(out.direct, pe)
				} else {
					out.PointedCount++
				}
			}
			sort.Slice(out.direct, func(i, j int) bool { return out.direct[i].Path < out.direct[j].Path })
			out.DirectCount = len(out.direct)
		}
		if _, err := os.Lstat(filepath.Join(dir, routerFrontCertName)); err == nil {
			out.HasFrontCert = true
		}
		if c, err := net.DialTimeout("unix", filepath.Join(dir, channel.SocketName), 200*time.Millisecond); err == nil {
			_ = c.Close()
			out.Answering = true
		}
		if out.Answering {
			if st, ok := routerStatusFromChannel(context.Background(), dir); ok {
				out.Decisions, out.Routed, out.LoginUnavailable = st.Decisions, st.Routed, st.LoginUnavailable
				out.Subscriptions = routerSubscriptionsOut(st.Subscriptions)
				out.Next, out.NextState = st.Next, st.NextState
				if st.DefaultLoginHeld != nil {
					out.DefaultLoginHeld = routerUnmarkedHoldText(*st.DefaultLoginHeld, st.DefaultLoginHeldUnsaved)
				}
				if st.Serving != "" && !st.ServingAt.IsZero() {
					at := st.ServingAt
					out.Serving, out.ServingAt = st.Serving, &at
				}
			}
		}
	}
	return out
}

func readRouterSummary(ctx context.Context, flagDir string, offline bool) (routerSummary, bool) {
	dir, err := resolveRouterDir(flagDir)
	if err != nil {
		return routerSummary{}, false
	}
	st := readRouterStatus(dir)
	if st.Directory == "missing" {
		return routerSummary{}, false
	}
	svc := "unavailable"
	if st.Directory == "private" {
		svc = routerServiceRegistrationSummary(ctx, dir, offline, routerStatusHost())
	}
	var directAt time.Time
	for _, d := range st.direct {
		if d.DirectAt != nil && d.DirectAt.After(directAt) {
			directAt = *d.DirectAt
		}
	}
	return routerSummary{
		DirectCount:  st.DirectCount,
		directAt:     directAt,
		Directory:    st.Directory,
		Answering:    st.Answering,
		Enabled:      st.Enabled,
		PointedCount: st.PointedCount,
		Service:      svc,
		path:         dir,
	}, true
}

func supervisedCaller() bool {
	return os.Getenv("BB_THREAD_ID") != "" || os.Getenv(control.SupervisedLoopVar) != "" || menuOriginMarked()
}

func routerOnCommand(e env, args []string) int {
	if supervisedCaller() {
		e.errf("router: refused inside a supervised session or BB thread; run from an ordinary terminal")
		return exitFailed
	}
	fs := flag.NewFlagSet("router on", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	dirFlag := fs.String("dir", "", "the router's private directory")
	frontURL := fs.String("front-url", "", "loopback URL of the running front (for example https://127.0.0.1:PORT)")
	useTLS := fs.Bool("tls", false, "accepted for earlier scripts: pointed settings always name front-cert.pem from the router directory")
	allowUnstarted := fs.Bool("allow-unstarted", false, "enable even when the router socket is not currently answering")
	accountsFlag := fs.String("accounts", "", "accounts catalog whose Claude Code subscriptions form the router's set when none is chosen yet (default: the service's, else the default catalog)")
	claudeDir := fs.String("claude-dir", "", "Claude Code directory whose sessions are switched (default ~/.claude; BB's Claude threads are covered when BB's CLAUDE_CONFIG_DIR is unset or is that folder)")
	codexHome := fs.String("codex-home", "", "Codex home whose sessions started with the looptender profile are switched")
	var settingsFiles stringListFlag
	fs.Var(&settingsFiles, "settings", "settings file to point at the front (repeatable)")
	if fs.Parse(args) != nil || fs.NArg() != 0 {
		e.errf("usage: router on [--claude-dir DIR | --codex-home DIR] | [--dir DIR] [--front-url URL] [--tls] [--settings FILE]... [--allow-unstarted]")
		return exitUsage
	}
	if *claudeDir != "" && (len(settingsFiles) > 0 || *frontURL != "") {
		e.errf("router: --claude-dir cannot be combined with --settings or --front-url")
		return exitUsage
	}
	if *codexHome != "" && (*claudeDir != "" || len(settingsFiles) > 0 || *frontURL != "" || *useTLS) {
		e.errf("router: --codex-home cannot be combined with --claude-dir, --settings, --front-url or --tls")
		return exitUsage
	}

	if *codexHome == "" {
		if refusal := routerManagedRefusal(); refusal != "" {
			e.errf("router: not turned on, nothing changed: %s.", refusal)
			return exitFailed
		}
	}

	dir, err := resolveRouterDir(*dirFlag)
	if err != nil {
		e.errf("router: cannot resolve state directory")
		return exitFailed
	}
	if err := ensurePrivateDir(dir); err != nil {
		e.errf("router: %v", err)
		return exitFailed
	}

	var plan *routerOnPlan
	var codexPlan *routerCodexPlan
	if *codexHome != "" {
		home, err := filepath.Abs(*codexHome)
		if err != nil {
			e.errf("router: invalid Codex home")
			return exitUsage
		}
		rec, recorded, err := readRouterServiceRecord(dir)
		if err != nil {
			e.errf("router: not turned on: the router service record cannot be read: %v", err)
			return exitFailed
		}
		accDir := rec.AccountsDir
		if accDir == "" {
			accDir, _ = accountsDirectory("")
		}
		var cat *accounts.File
		if f, err := loadRouterCatalog(accDir); err == nil {
			cat = &f
		}
		userHome, _ := os.UserHomeDir()
		cur, _ := readRouterState(dir)
		p, refusal := planCodexRouterOn(routerOnInputs{Record: rec, Recorded: recorded, Catalog: cat, Set: cur.Accounts, UserHome: userHome}, home)
		if refusal != "" {
			e.errf("router: not turned on, nothing changed: %s.", refusal)
			return exitFailed
		}
		if !*allowUnstarted {
			if refusal := ownFrontRefusal(e.ctx, dir, strings.TrimSuffix(p.FrontURL, routerCodexPrefix)); refusal != "" {
				e.errf("router: not turned on, nothing changed: %s.", refusal)
				return exitFailed
			}
		}
		*frontURL = p.FrontURL
		settingsFiles = stringListFlag{p.Profile}
		codexPlan = &p
	} else if len(settingsFiles) == 0 && *frontURL == "" {
		rec, recorded, err := readRouterServiceRecord(dir)
		if err != nil {
			e.errf("router: not turned on: the router service record cannot be read: %v", err)
			return exitFailed
		}
		accDir := rec.AccountsDir
		if accDir == "" {
			accDir, _ = accountsDirectory("")
		}
		var cat *accounts.File
		if f, err := loadRouterCatalog(accDir); err == nil {
			cat = &f
		}
		userHome, _ := os.UserHomeDir()
		cur, _ := readRouterState(dir)
		p, refusal := planRouterOn(routerOnInputs{Record: rec, Recorded: recorded, Catalog: cat, Set: cur.Accounts, ClaudeDir: *claudeDir, UserHome: userHome})
		if refusal != "" {
			e.errf("router: not turned on, nothing changed: %s.", refusal)
			return exitFailed
		}
		if !*allowUnstarted {
			if refusal := ownFrontRefusal(e.ctx, dir, p.FrontURL); refusal != "" {
				e.errf("router: not turned on, nothing changed: %s.", refusal)
				return exitFailed
			}
		}
		*frontURL = p.FrontURL
		settingsFiles = stringListFlag{p.Settings}
		plan = &p
	}

	if !*allowUnstarted {
		c, err := net.DialTimeout("unix", filepath.Join(dir, channel.SocketName), 200*time.Millisecond)
		if err != nil {
			if plan != nil || codexPlan != nil {
				e.errf("router: not turned on, nothing changed: the router service is installed but the router does not answer. Check it with `looptender router service status`.")
				return exitFailed
			}
			e.errf("router: router process is not answering in %s; start `looptender router run --dir %s` first", dir, dir)
			return exitFailed
		}
		_ = c.Close()
	}

	*frontURL = strings.TrimSuffix(strings.TrimSpace(*frontURL), "/")
	if len(settingsFiles) > 0 && codexPlan == nil {
		if err := validateLoopbackURL(*frontURL); err != nil {
			e.errf("router: %v", err)
			return exitUsage
		}
		if u, err := url.Parse(*frontURL); err != nil || u.Hostname() == "::1" {
			e.errf("router: the front listens on 127.0.0.1, and its certificate covers 127.0.0.1 and localhost only; name one of those in --front-url")
			return exitUsage
		}
	}
	trustFile := ""
	if len(settingsFiles) > 0 {
		if !strings.HasPrefix(*frontURL, "https://") {
			e.errf("router: sessions are pointed only at an https front, which has the certificate in the router directory; start it with `looptender router front --tls`")
			return exitUsage
		}
		trustFile = filepath.Join(dir, routerFrontCertName)
		if st, err := os.Lstat(trustFile); err != nil || !st.Mode().IsRegular() {
			e.errf("router: front certificate %s not found", trustFile)
			return exitFailed
		}
	}

	held, err := acquirePointerLock(dir)
	if err != nil {
		e.errf("router: not turned on, nothing changed: another looptender process is changing the pointer, or the router's directory cannot be locked; try again")
		return exitFailed
	}
	defer held.Release()
	psPath := filepath.Join(dir, pointerStateFileName)
	prevPointerBytes, prevPointerErr := os.ReadFile(psPath)
	ps, err := readPointerState(dir)
	if err != nil {
		e.errf("router: cannot read pointer state: %v", err)
		return exitFailed
	}

	for _, file := range settingsFiles {
		absPath, err := filepath.Abs(file)
		if err != nil {
			e.errf("router: invalid settings path")
			return exitFailed
		}
		if was, ok := ps.Entries[absPath]; ok && !was.Record.Unpointed && (was.Record.BaseURL != *frontURL || was.Record.TrustFile != trustFile) {
			e.errf("router: not turned on, nothing changed: %s is still pointed at %s, not at %s with its certificate. Run `looptender router off` first, then this again", absPath, was.Record.BaseURL, *frontURL)
			return exitFailed
		}
	}

	for path, entry := range ps.Entries {
		entry.Record = pointer.WithoutCopyFile(entry.Path, entry.Record)
		ps.Entries[path] = entry
	}

	var applied []pointerEntry
	var repointed []*pointer.Written
	rollback := func() {
		for i := len(applied) - 1; i >= 0; i-- {
			a := applied[i]
			_ = pointer.RemoveFile(a.Path, a.Record, a.OriginalMode)
		}
		for _, w := range repointed {
			_ = w.Undo()
		}
		if os.IsNotExist(prevPointerErr) {
			_ = os.Remove(psPath)
		} else if prevPointerErr == nil {
			_ = writePrivateBytes(psPath, prevPointerBytes)
		}
	}

	for _, file := range settingsFiles {
		absPath, err := filepath.Abs(file)
		if err != nil {
			rollback()
			e.errf("router: invalid settings path")
			return exitFailed
		}
		was, already := ps.Entries[absPath]
		if already && !was.Record.Unpointed {
			continue
		}
		origMode := os.FileMode(0o600)
		if st, err := os.Lstat(absPath); err == nil {
			origMode = st.Mode().Perm()
		}
		clientID := clientIDForPath(absPath)
		secret, err := ps.Clients.Issue(clientID)
		if err != nil {
			rollback()
			e.errf("router: could not issue client secret")
			return exitFailed
		}
		target := pointer.Pointer{
			BaseURL:   *frontURL,
			Secret:    secret,
			TrustFile: trustFile,
			Codex:     codexPlan != nil,
		}
		if already {
			rec, written, err := pointer.RepointFile(absPath, was.Record, target)
			if err != nil {
				rollback()
				e.errf("router: could not point %s: %v", absPath, err)
				return exitFailed
			}
			ps.Entries[absPath] = pointerEntry{ClientID: clientID, Path: absPath, OriginalMode: was.OriginalMode, Record: rec}
			repointed = append(repointed, written)
			continue
		}
		rec, err := pointer.PointFile(absPath, target)
		if err != nil {
			rollback()
			e.errf("router: could not point %s: %v", absPath, err)
			return exitFailed
		}
		entry := pointerEntry{ClientID: clientID, Path: absPath, OriginalMode: origMode, Record: rec}
		ps.Entries[absPath] = entry
		applied = append(applied, entry)
	}

	if err := writePrivateJSON(filepath.Join(dir, pointerStateFileName), ps); err != nil {
		rollback()
		e.errf("router: could not save pointer state: %v", err)
		return exitFailed
	}
	nextState, _ := readRouterState(dir)
	nextState.Enabled = true
	var setNote string
	if nextState.Accounts == nil && codexPlan == nil {
		if plan != nil {
			nextState.Accounts = plan.IDs
		} else {
			nextState.Accounts, setNote = routerSetFromCatalog(dir, *accountsFlag)
		}
	}
	if err := writePrivateJSON(filepath.Join(dir, routerStateFileName), nextState); err != nil {
		rollback()
		e.errf("router: could not save router state: %v", err)
		return exitFailed
	}

	fmt.Fprintln(e.stdout, routerSpreadLine)
	fmt.Fprintln(e.stdout, routerPlanTermsLine)
	fmt.Fprintf(e.stdout, "router: on (%d pointed)\n", len(ps.Entries))
	if setNote != "" {
		fmt.Fprintln(e.stdout, setNote)
	}
	if codexPlan == nil && len(settingsFiles) > 0 {
		if note := routerTrustReplaced("in this shell", strings.Join(settingsFiles, ", ")); note != "" {
			fmt.Fprintln(e.stdout, note)
		}
	}
	if codexPlan != nil {
		fmt.Fprintf(e.stdout, "Subscription switching is on for Codex sessions that use %s and start with its looptender profile and the router's certificate:\n", codexPlan.CodexHome)
		fmt.Fprintf(e.stdout, "  %s\n", envCommand("codex -p "+pointer.CodexProfile, shellline.Var{Name: "CODEX_HOME", Value: codexPlan.CodexHome}, shellline.Var{Name: pointer.CodexTrustEnv, Value: trustFile}))
		fmt.Fprintf(e.stdout, "A headless Codex loop uses it with extra_args [\"-p\", %q] and env %s: %s.\n", pointer.CodexProfile, pointer.CodexTrustEnv, trustFile)
		fmt.Fprintln(e.stdout, "Sessions started without the profile, BB's Codex threads among them, are not switched and are unchanged.")
		fmt.Fprintf(e.stdout, "A launch with -p %s goes only through the router's front: while the front is not running it fails and does not fall back to its own login. After `looptender router off`, remove -p %s and %s from those launches.\n", pointer.CodexProfile, pointer.CodexProfile, pointer.CodexTrustEnv)
		fmt.Fprintf(e.stdout, "Order: %s. Turn it off with `looptender router off`.\n", strings.Join(codexPlan.Order, ", "))
	}
	if plan != nil {
		fmt.Fprintf(e.stdout, "Subscription switching is on for Claude Code sessions that use %s, BB's Claude threads among them when BB's CLAUDE_CONFIG_DIR is unset or is that folder. New sessions are covered; sessions already running are covered after they restart.\n", plan.ClaudeDir)
		fmt.Fprintf(e.stdout, "Order: %s. Turn it off with `looptender router off`.\n", strings.Join(plan.Order, ", "))
	}
	return exitOK
}

func routerOffCommand(e env, args []string) int {
	if supervisedCaller() {
		e.errf("router: refused inside a supervised session or BB thread; run from an ordinary terminal")
		return exitFailed
	}
	fs := flag.NewFlagSet("router off", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	dirFlag := fs.String("dir", "", "the router's private directory")
	if fs.Parse(args) != nil || fs.NArg() != 0 {
		e.errf("usage: router off [--dir DIR]")
		return exitUsage
	}

	dir, err := resolveRouterDir(*dirFlag)
	if err != nil {
		e.errf("router: cannot resolve state directory")
		return exitFailed
	}
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		fmt.Fprintln(e.stdout, "router: already off")
		return exitOK
	}
	if _, err := channel.CheckDirectory(dir); err != nil {
		e.errf("router: %v", err)
		return exitFailed
	}

	held, err := acquirePointerLock(dir)
	if err != nil {
		e.errf("router: not turned off, nothing changed: another looptender process is changing the pointer, or the router's directory cannot be locked; try again")
		return exitFailed
	}
	defer held.Release()
	ps, err := readPointerState(dir)
	if err != nil {
		e.errf("router: cannot read pointer state: %v", err)
		return exitFailed
	}

	var failed int
	var left []string
	codexProfiles := 0
	for path, entry := range ps.Entries {
		if entry.Record.Kind == pointer.KindCodex {
			codexProfiles++
		}
		nextRec, err := pointer.UnpointFile(entry.Path, entry.Record, &ps.Clients, entry.ClientID)
		if err != nil {
			if errors.Is(err, pointer.ErrChanged) {
				_ = ps.Clients.Rotate(entry.ClientID)
				delete(ps.Entries, path)
				if _, statErr := os.Lstat(entry.Path); statErr == nil {
					left = append(left, entry.Path)
					if entry.Record.Kind == pointer.KindCodex {
						codexProfiles--
					}
				}
				continue
			}
			failed++
			entry.Record = pointer.WithoutCopyFile(entry.Path, entry.Record)
			ps.Entries[path] = entry
			e.errf("router: could not unpoint %s: %v", path, err)
			continue
		}
		if rerr := pointer.RemoveFile(entry.Path, nextRec, entry.OriginalMode); rerr != nil {
			failed++
			e.errf("router: could not remove pointer from %s: %v", path, rerr)
			entry.Record = pointer.WithoutCopyFile(entry.Path, nextRec)
			ps.Entries[path] = entry
			continue
		}
		delete(ps.Entries, path)
	}

	if err := writePrivateJSON(filepath.Join(dir, pointerStateFileName), ps); err != nil {
		e.errf("router: could not save pointer state: %v", err)
		return exitFailed
	}
	offState, _ := readRouterState(dir)
	offState.Enabled = false
	if err := writePrivateJSON(filepath.Join(dir, routerStateFileName), offState); err != nil {
		e.errf("router: could not save router state: %v", err)
		return exitFailed
	}
	if failed > 0 {
		return exitFailed
	}
	fmt.Fprintln(e.stdout, "router: off")
	sort.Strings(left)
	for _, path := range left {
		fmt.Fprintf(e.stdout, "Changed since the router wrote it, so left as it is: %s\nCheck that file yourself: it may still name the router's address.\n", path)
	}
	if codexProfiles > 0 {
		fmt.Fprintf(e.stdout, "Codex launches that still pass -p %s no longer find its profile. Remove -p %s and %s from them, headless loops' extra_args and env included.\n", pointer.CodexProfile, pointer.CodexProfile, pointer.CodexTrustEnv)
	}
	return exitOK
}

func ensurePrivateDir(dir string) error {
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	_, err := channel.CheckDirectory(dir)
	return err
}

func validateLoopbackURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("front-url must be an http or https loopback URL")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return errors.New("front-url must not include userinfo, path, query, or fragment")
	}
	host := u.Hostname()
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return errors.New("front-url must target loopback")
	}
	return nil
}

func clientIDForPath(absPath string) string {
	sum := sha256.Sum256([]byte(absPath))
	return "c" + hex.EncodeToString(sum[:8])
}

func readRouterState(dir string) (routerStateFile, error) {
	var out routerStateFile
	b, err := os.ReadFile(filepath.Join(dir, routerStateFileName))
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return out, err
	}
	err = json.Unmarshal(b, &out)
	return out, err
}

func readPointerState(dir string) (*pointerStateFile, error) {
	out := &pointerStateFile{Entries: map[string]pointerEntry{}}
	b, err := os.ReadFile(filepath.Join(dir, pointerStateFileName))
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return out, err
	}
	if err := json.Unmarshal(b, out); err != nil {
		return out, err
	}
	if out.Entries == nil {
		out.Entries = map[string]pointerEntry{}
	}
	return out, nil
}

func writePrivateJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return writePrivateBytes(path, b)
}

func writePrivateBytes(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".looptender-router-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, err = tmp.Write(b)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(name, 0o600)
	}
	if err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		_ = os.Remove(name)
	}
	return err
}
