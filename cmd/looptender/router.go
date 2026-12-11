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
	"github.com/looptender/looptender/internal/router/pointer"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	routerStateFileName  = "router.json"
	pointerStateFileName = "pointer-state.json"
	routerPlanTermsLine  = "Using several subscriptions through one router, and moving one conversation between them, may be governed by your plan's terms. Check them for each subscription you add. A provider may treat requests whose login changes mid-conversation as unusual and restrict an account."
)

type routerStateFile struct {
	Enabled  bool     `json:"enabled"`
	Accounts []string `json:"accounts"`
}

type pointerEntry struct {
	ClientID     string         `json:"clientId"`
	Path         string         `json:"path"`
	OriginalMode os.FileMode    `json:"originalMode"`
	Record       pointer.Record `json:"record"`
	Changed      bool           `json:"changed,omitempty"`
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
	BBCodexFolders   []string                `json:"bbCodexFolders,omitempty"`
	BBCodexFailing   bool                    `json:"bbCodexFailing,omitempty"`
	ChangedPointers  []string                `json:"changedPointers,omitempty"`
	LeftoverPointers []string                `json:"leftoverPointers,omitempty"`
	HasFrontCert     bool                    `json:"hasFrontCert"`
	Subscriptions    []routerSubscriptionOut `json:"subscriptions,omitempty"`
	Decisions        int64                   `json:"decisions,omitempty"`
	Routed           int64                   `json:"routed,omitempty"`
	LoginUnavailable int64                   `json:"loginUnavailable,omitempty"`
	Serving          string                  `json:"serving,omitempty"`
	ServingAt        *time.Time              `json:"servingAt,omitempty"`
	Next             string                  `json:"next,omitempty"`
	NextState        string                  `json:"nextState,omitempty"`
}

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
	if fs.Parse(args) != nil || fs.NArg() != 0 {
		e.errf("usage: router retry [--account LABEL] [--dir DIR]")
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
	ctx, cancel := context.WithTimeout(e.ctx, 2*time.Second)
	defer cancel()
	c := channel.NewClient(dir)
	id := ""
	if *account != "" {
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

	out := readRouterStatus(dir)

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
	for _, s := range out.Subscriptions {
		fmt.Fprintf(e.stdout, "  %s: %s\n", s.Label, s.Text)
	}
	for _, line := range routerBBCodexLines(out) {
		fmt.Fprintf(e.stdout, "  %s\n", line)
	}
	if out.Answering && len(out.Subscriptions) > 0 {
		fmt.Fprintf(e.stdout, "  decisions %d, routed %d, login not usable %d\n", out.Decisions, out.Routed, out.LoginUnavailable)
	}
	return exitOK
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
			out.PointedCount = len(ps.Entries)
			for _, entry := range ps.Entries {
				switch {
				case entry.Record.Unpointed:
					out.LeftoverPointers = append(out.LeftoverPointers, entry.Path)
				case entry.Changed:
					out.ChangedPointers = append(out.ChangedPointers, entry.Path)
				}
				if entry.Record.Kind == pointer.KindCodexConfig && !entry.Record.Unpointed {
					out.BBCodexFolders = append(out.BBCodexFolders, filepath.Dir(entry.Path))
				}
			}
			sort.Strings(out.BBCodexFolders)
			sort.Strings(out.ChangedPointers)
			sort.Strings(out.LeftoverPointers)
			if len(out.BBCodexFolders) > 0 {
				out.BBCodexFailing = !routerFrontAnswersForDir(dir)
			}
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
		svc = routerServiceRegistrationSummary(ctx, dir, offline, localRouterServiceHost())
	}
	return routerSummary{
		Directory:    st.Directory,
		Answering:    st.Answering,
		Enabled:      st.Enabled,
		PointedCount: st.PointedCount,
		Service:      svc,
		BBCodex:      len(st.BBCodexFolders),
		Failing:      st.BBCodexFailing,
		Notes:        routerBBCodexLines(st),
	}, true
}

func supervisedCaller() bool {
	return os.Getenv("BB_THREAD_ID") != "" || os.Getenv(control.SupervisedLoopVar) != ""
}

func routerOnCommand(e env, args []string) int {
	if supervisedCaller() {
		e.errf("router: refused inside a supervised session or BB thread; run from an ordinary terminal")
		return exitFailed
	}
	fs := flag.NewFlagSet("router on", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	dirFlag := fs.String("dir", "", "the router's private directory")
	frontURL := fs.String("front-url", "", "loopback URL of the running front (for example http://127.0.0.1:PORT)")
	useTLS := fs.Bool("tls", false, "include front-cert.pem from the router directory in pointed settings")
	allowUnstarted := fs.Bool("allow-unstarted", false, "enable even when the router socket is not currently answering")
	accountsFlag := fs.String("accounts", "", "accounts catalog whose Claude Code subscriptions form the router's set when none is chosen yet (default: the service's, else the default catalog)")
	claudeDir := fs.String("claude-dir", "", "Claude Code directory whose sessions are switched (default ~/.claude, the one BB's Claude threads use)")
	codexHome := fs.String("codex-home", "", "Codex home whose sessions started with the looptender profile are switched")
	bbOnly := fs.Bool("bb-only", false, "with --codex-home: prepare a Codex folder used only by BB's threads, pointing its own config.toml at the router after you confirm")
	var settingsFiles stringListFlag
	fs.Var(&settingsFiles, "settings", "settings file to point at the front (repeatable)")
	if fs.Parse(args) != nil || fs.NArg() != 0 {
		e.errf("usage: router on [--claude-dir DIR | --codex-home DIR [--bb-only]] | [--dir DIR] [--front-url URL] [--tls] [--settings FILE]... [--allow-unstarted]")
		return exitUsage
	}
	if *bbOnly && *codexHome == "" {
		e.errf("router: --bb-only needs --codex-home")
		return exitUsage
	}
	if *bbOnly && *allowUnstarted {
		e.errf("router: --bb-only cannot be combined with --allow-unstarted: a folder used only by BB fails while the front is not running")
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
		in := routerOnInputs{Record: rec, Recorded: recorded, Catalog: cat, Set: cur.Accounts, UserHome: userHome}
		if *bbOnly {
			ps, err := readPointerState(dir)
			if err != nil {
				e.errf("router: not turned on, nothing changed: cannot read pointer state: %v", err)
				return exitFailed
			}
			in.ShellHome, in.Pointers, in.RouteUses = os.Getenv("CODEX_HOME"), ps.Entries, routerCodexRouteUses
		}
		p, refusal := planCodexRouterOn(in, home, *bbOnly)
		if refusal != "" {
			e.errf("router: not turned on, nothing changed: %s.", refusal)
			return exitFailed
		}
		if !*allowUnstarted && !routerFrontAnswers(e.ctx, strings.TrimSuffix(p.FrontURL, routerCodexPrefix), filepath.Join(dir, routerFrontCertName)) {
			e.errf("router: not turned on, nothing changed: the router service is installed but its front does not answer. Check it with `looptender router service status`.")
			return exitFailed
		}
		*frontURL, *useTLS = p.FrontURL, true
		settingsFiles = stringListFlag{p.Profile}
		codexPlan = &p
		if p.BBOnly {
			if code, ok := confirmBBCodexFolder(e, p, filepath.Join(dir, routerFrontCertName)); !ok {
				return code
			}
		}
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
		if !*allowUnstarted && !routerFrontAnswers(e.ctx, p.FrontURL, filepath.Join(dir, routerFrontCertName)) {
			e.errf("router: not turned on, nothing changed: the router service is installed but its front does not answer at %s. Check it with `looptender router service status`.", p.FrontURL)
			return exitFailed
		}
		*frontURL, *useTLS = p.FrontURL, p.TLS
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

	if len(settingsFiles) > 0 && codexPlan == nil {
		if err := validateLoopbackURL(*frontURL); err != nil {
			e.errf("router: %v", err)
			return exitUsage
		}
	}
	trustFile := ""
	if *useTLS {
		trustFile = filepath.Join(dir, routerFrontCertName)
		if st, err := os.Lstat(trustFile); err != nil || !st.Mode().IsRegular() {
			e.errf("router: front certificate %s not found", trustFile)
			return exitFailed
		}
	}

	psPath := filepath.Join(dir, pointerStateFileName)
	prevPointerBytes, prevPointerErr := os.ReadFile(psPath)
	ps, err := readPointerState(dir)
	if err != nil {
		e.errf("router: cannot read pointer state: %v", err)
		return exitFailed
	}

	var applied []pointerEntry
	rollback := func() {
		for i := len(applied) - 1; i >= 0; i-- {
			a := applied[i]
			_ = pointer.RemoveFile(a.Path, a.Record, a.OriginalMode)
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
		if _, already := ps.Entries[absPath]; already {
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
		rec, err := pointer.PointFile(absPath, pointer.Pointer{
			BaseURL:     *frontURL,
			Secret:      secret,
			TrustFile:   trustFile,
			Codex:       codexPlan != nil && !codexPlan.BBOnly,
			CodexConfig: codexPlan != nil && codexPlan.BBOnly,
		})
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

	fmt.Fprintln(e.stdout, routerPlanTermsLine)
	fmt.Fprintf(e.stdout, "router: on (%d pointed)\n", len(ps.Entries))
	if setNote != "" {
		fmt.Fprintln(e.stdout, setNote)
	}
	if codexPlan != nil && codexPlan.BBOnly {
		fmt.Fprintf(e.stdout, "Subscription switching is on for BB's Codex threads that run in %s.\n", codexPlan.CodexHome)
		fmt.Fprint(e.stdout, routerBBCodexEnvText(codexPlan.CodexHome, trustFile))
		fmt.Fprintln(e.stdout, routerBBCodexDownText(codexPlan.CodexHome)+".")
		fmt.Fprintf(e.stdout, "Order: %s. Turn it off with `looptender router off`.\n", strings.Join(codexPlan.Order, ", "))
	} else if codexPlan != nil {
		fmt.Fprintf(e.stdout, "Subscription switching is on for Codex sessions that use %s and start with its looptender profile and the router's certificate:\n", codexPlan.CodexHome)
		fmt.Fprintf(e.stdout, "  CODEX_HOME=%s %s=%s codex -p %s\n", shellQuote(codexPlan.CodexHome), pointer.CodexTrustEnv, shellQuote(trustFile), pointer.CodexProfile)
		fmt.Fprintf(e.stdout, "A headless Codex loop uses it with extra_args [\"-p\", %q] and env %s: %s.\n", pointer.CodexProfile, pointer.CodexTrustEnv, trustFile)
		fmt.Fprintln(e.stdout, "Sessions started without the profile are not switched and are unchanged. BB's Codex threads are switched only in a folder of their own: `looptender router on --codex-home DIR --bb-only`.")
		fmt.Fprintf(e.stdout, "A launch with -p %s goes only through the router's front: while the front is not running it fails and does not fall back to its own login. After `looptender router off`, remove -p %s and %s from those launches.\n", pointer.CodexProfile, pointer.CodexProfile, pointer.CodexTrustEnv)
		fmt.Fprintf(e.stdout, "Order: %s. Turn it off with `looptender router off`.\n", strings.Join(codexPlan.Order, ", "))
	}
	if plan != nil {
		fmt.Fprintf(e.stdout, "Subscription switching is on for Claude Code sessions that use %s, including BB's Claude threads. New sessions are covered; sessions already running are covered after they restart.\n", plan.ClaudeDir)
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

	ps, err := readPointerState(dir)
	if err != nil {
		e.errf("router: cannot read pointer state: %v", err)
		return exitFailed
	}

	var failed int
	codexProfiles := 0
	var bbFolders, changed, stillPointed []string
	for path, entry := range ps.Entries {
		if entry.Record.Kind == pointer.KindCodex {
			codexProfiles++
		}
		nextRec, err := pointer.UnpointFile(entry.Path, entry.Record, &ps.Clients, entry.ClientID)
		if err != nil {
			if errors.Is(err, pointer.ErrChanged) {
				if pointer.IsCodex(entry.Record.Kind) && routerCodexPointerRemains(entry.Path) {
					entry.Changed = true
					ps.Entries[path] = entry
					stillPointed = append(stillPointed, entry.Path)
					continue
				}
				_ = ps.Clients.Rotate(entry.ClientID)
				delete(ps.Entries, path)
				if pointer.IsCodex(entry.Record.Kind) {
					if entry.Record.Kind == pointer.KindCodexConfig {
						bbFolders = append(bbFolders, filepath.Dir(entry.Path))
					}
					continue
				}
				changed = append(changed, entry.Path)
				continue
			}
			failed++
			e.errf("router: could not unpoint %s: %v", path, err)
			continue
		}
		if rerr := pointer.RemoveFile(entry.Path, nextRec, entry.OriginalMode); rerr != nil {
			failed++
			e.errf("router: could not remove pointer from %s: %v", path, rerr)
			entry.Record = nextRec
			ps.Entries[path] = entry
			continue
		}
		delete(ps.Entries, path)
		if entry.Record.Kind == pointer.KindCodexConfig {
			bbFolders = append(bbFolders, filepath.Dir(entry.Path))
		}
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
	if len(stillPointed) > 0 {
		fmt.Fprintf(e.stdout, "router: off, but %d file(s) still point at the router\n", len(stillPointed))
	} else {
		fmt.Fprintln(e.stdout, "router: off")
	}
	sort.Strings(stillPointed)
	for _, path := range stillPointed {
		fmt.Fprintln(e.stdout, routerChangedPointerText(path, true)+".")
	}
	sort.Strings(changed)
	for _, path := range changed {
		fmt.Fprintf(e.stdout, "%s was changed since looptender wrote it and is left as it is. Remove its pointer to the router yourself.\n", path)
	}
	sort.Strings(bbFolders)
	for _, folder := range bbFolders {
		fmt.Fprintf(e.stdout, "BB's Codex threads in %s now use that folder's own login directly. To give them back their previous Codex login, unset the two variables you set for BB, with the same --project if you used one:\n", folder)
		fmt.Fprintln(e.stdout, "  bb machine env unset CODEX_HOME --project <project-id>")
		fmt.Fprintf(e.stdout, "  bb machine env unset %s --project <project-id>\n", pointer.CodexTrustEnv)
	}
	if codexProfiles > 0 {
		fmt.Fprintf(e.stdout, "Codex launches that still pass -p %s no longer find its profile. Remove -p %s and %s from them, headless loops' extra_args and env included.\n", pointer.CodexProfile, pointer.CodexProfile, pointer.CodexTrustEnv)
	}
	return exitOK
}

func routerCodexPointerRemains(path string) bool {
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return false
	}
	if err != nil || !st.Mode().IsRegular() {
		return true
	}
	b, err := os.ReadFile(path)
	return err != nil || pointer.CodexPointerPresent(b)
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
