package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/state"
	"gopkg.in/yaml.v3"
)

type fallbackAddOptions struct {
	cfgPath, agent, account, group, model, probeModel, id, workdir string
	accountID, effort                                              string
	accountEntry                                                   *accounts.Entry
	thread, provider, reasoning, probeAccount                      string
	permission                                                     string
	grokTransport                                                  string
	threadTitle                                                    string
	modelListed, showIDs                                           bool
	newThread                                                      bool
	position, probeCap                                             int
	enableHandoff, nonInteractive, dryRun, asJSON                  bool
	confirmSecondAccount                                           bool
	set                                                            map[string]bool
	panelReviewed                                                  bool
	panelScheduledDisabled                                         bool
}

type fallbackAddPlan struct {
	accountEntry             *accounts.Entry
	cfg                      *config.Config
	cfgPath                  string
	fallbacksPath            string
	createFile               bool
	candidate                config.Candidate
	written                  bool
	historyFailed            bool
	order                    []config.Candidate
	position                 int
	rules                    *config.Fallbacks
	wasLive                  bool
	failoverOn               []string
	failoverWrite            bool
	failoverWas              string
	warnings                 []string
	notes                    []string
	bb                       *fallbackAddBBDetail
	fallbacksYAML            []byte
	configYAML               []byte
	configRead, fallbackRead fallbackAddPreimage
}

type fallbackAddReport struct {
	SchemaVersion  int                  `json:"schemaVersion"`
	Kind           string               `json:"kind"`
	Outcome        string               `json:"outcome"`
	CallerNotOwner bool                 `json:"callerNotOwner,omitempty"`
	Loop           string               `json:"loop"`
	Candidate      fallbackAddCandidate `json:"candidate"`
	Primary        fallbackAddTarget    `json:"primary"`
	Order          []fallbackAddTarget  `json:"order"`
	Handoff        fallbackAddHandoff   `json:"handoff"`
	Redundancy     fallbackAddRule      `json:"redundancy"`
	Files          fallbackAddFiles     `json:"files"`
	Next           fallbackAddNext      `json:"next"`
	Warnings       []string             `json:"warnings"`
	Notes          []string             `json:"notes"`
	Limitations    []string             `json:"limitations"`
}

type fallbackAddCandidate struct {
	ID             string                     `json:"id"`
	Adapter        string                     `json:"adapter"`
	Provider       string                     `json:"provider"`
	Group          string                     `json:"group"`
	Model          string                     `json:"model"`
	Account        string                     `json:"account"`
	ProbeKind      string                     `json:"probeKind"`
	ProbeModel     string                     `json:"probeModel"`
	Position       int                        `json:"position"`
	Thread         string                     `json:"thread,omitempty"`
	ThreadID       string                     `json:"threadId,omitempty"`
	Reasoning      string                     `json:"reasoning,omitempty"`
	ModelSource    string                     `json:"modelSource,omitempty"`
	ProbeAccount   string                     `json:"probeAccount,omitempty"`
	CatalogAccount *fallbackAddCatalogAccount `json:"catalogAccount,omitempty"`
}

type fallbackAddCatalogAccount struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type fallbackAddTarget struct {
	Position int    `json:"position"`
	ID       string `json:"id"`
	Provider string `json:"provider"`
	Group    string `json:"group"`
	Model    string `json:"model,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
	New      bool   `json:"new,omitempty"`
}

type fallbackAddHandoff struct {
	Automatic         bool     `json:"automatic"`
	WasAutomatic      bool     `json:"wasAutomatic"`
	Changed           bool     `json:"changed"`
	FailoverOn        []string `json:"failoverOn"`
	FailoverOnWritten bool     `json:"failoverOnWritten"`
}

type fallbackAddRule struct {
	MinHealthy int    `json:"minHealthy"`
	Span       string `json:"span"`
	Reachable  bool   `json:"reachable"`
}

type fallbackAddFiles struct {
	FallbacksPath    string `json:"fallbacksPath"`
	FallbacksCreated bool   `json:"fallbacksCreated"`
	ConfigPath       string `json:"configPath"`
	ConfigChanged    bool   `json:"configChanged"`
}

type fallbackAddNext struct {
	PreviewProbe []string `json:"previewProbe"`
	ExactProbe   []string `json:"exactProbe"`
	List         []string `json:"list"`
}

var fallbackAddLimitations = []string{
	"Nothing was run: no agent, model call, probe, login, account creation or credential copy.",
	"The account's identity, login, model access and quota independence have not been verified.",
	"The exact probe is a real model request that uses the account's quota and may cost money.",
	"A running daemon uses the new order after it reloads its configuration.",
}

const fallbackAddFreeCheck = "The Grok Build check starts the CLI and sends nothing to a model. It cannot see whether the login works; the first turn finds that out."

func fallbackAddLimitationsOf(c config.Candidate) []string {
	out := append([]string{}, fallbackAddLimitations...)
	if c.Probe.Kind == "grok" {
		out[2] = fallbackAddFreeCheck
	}
	return out
}

const fallbackAddUsage = `Add a fallback to an existing loop: another provider, account or model.

Usage:
  looptender fallbacks add -c looptender.yaml                 guided questions, preview, then confirm
  looptender fallbacks add -c looptender.yaml --non-interactive --agent codex [flags]
  looptender fallbacks add --loop NAME                         the same, naming a registered loop

The command looks up installed agent CLIs without running them, previews the
fallback and the handoff order, and writes only after confirmation (or with
--non-interactive and no --dry-run). It never logs in, creates accounts, copies
credentials, calls a model, or sends a message to a thread.

A fallback can be a headless claude or codex session, Grok Build through ACP
(--agent cursor), or an existing BB thread
(--agent bb --thread ID --provider claude-code|codex), including this loop's
own conversation on another model. For a BB thread the guided questions can,
after you agree, run two read-only listings (bb thread list, bb provider
models) to offer pick lists; flags never run bb.

` + fallbacksLoopFlagHelp + `
Flags:
`

func fallbacksAddCommand(e env, args []string) int {
	return fallbacksAdd(e, args, os.Stdin, exec.LookPath, runBBLookup)
}

func fallbacksAdd(e env, args []string, input io.Reader, lookPath func(string) (string, error), bb bbLookup) int {
	o := fallbackAddOptions{set: map[string]bool{}}
	fs := flag.NewFlagSet("fallbacks add", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	fs.Usage = func() {
		fmt.Fprint(e.stderr, fallbackAddUsage)
		fs.PrintDefaults()
	}
	fs.StringVar(&o.cfgPath, "c", "", configFlagHelp("path to the loop's config file"))
	fs.StringVar(&o.agent, "agent", "", "claude, codex or cursor (headless; cursor is Grok Build, through ACP), or bb (an existing BB thread)")
	fs.StringVar(&o.grokTransport, "grok-transport", "", "cursor (Grok Build): acp, the only way a fallback can run its turns")
	fs.StringVar(&o.thread, "thread", "", "bb: existing thread ID; may be the primary's thread with another model")
	fs.BoolVar(&o.newThread, "new-thread", false, "bb: instead of --thread, let a handoff start a new BB thread on this provider and model")
	fs.StringVar(&o.permission, "permission-mode", "", "bb --new-thread: the new thread's permission mode: accept-edits (default), auto or full")
	fs.StringVar(&o.provider, "provider", "", "bb: the thread's provider, claude-code or codex")
	fs.StringVar(&o.reasoning, "reasoning", "", "bb: reasoning level set at handoff: low, medium, high, xhigh or max (default: unchanged)")
	fs.StringVar(&o.probeAccount, "probe-account-dir", "", "bb: account directory the local probe CLI uses (default: its current login)")
	fs.BoolVar(&o.showIDs, "show-ids", false, "bb: print thread IDs in listings, the preview and JSON")
	fs.StringVar(&o.account, "account-dir", "", "existing account configuration directory (default: the CLI's current login)")
	fs.StringVar(&o.accountID, "account", "", "accounts catalog ID of the account you name for this fallback (looptender accounts list); fills --account-dir from it and writes account: ID")
	fs.StringVar(&o.group, "group", "", "quota group label; accounts sharing limits must share it (default: account directory name, else provider)")
	fs.StringVar(&o.model, "model", "", "model for this fallback's turns (default: CLI configuration)")
	fs.StringVar(&o.probeModel, "probe-model", "", "cheaper model for scheduled health probes (default: the target model)")
	fs.StringVar(&o.id, "id", "", "candidate id: lowercase letters, digits, hyphens (default: derived from agent and group)")
	fs.StringVar(&o.workdir, "workdir", "", "project directory the fallback works in (default: the primary's)")
	fs.IntVar(&o.position, "position", 0, "1-based place in the handoff order (default: last)")
	fs.IntVar(&o.probeCap, "probe-daily-cap", 2, "scheduled probes per fallback per UTC day; only when this creates the fallbacks file")
	fs.BoolVar(&o.enableHandoff, "enable-handoff", false, "let this loop hand off automatically (default: handoff stays off)")
	fs.BoolVar(&o.confirmSecondAccount, "confirm-second-account", false, "confirm adding a second subscription account of the same provider (may conflict with provider terms)")
	fs.BoolVar(&o.nonInteractive, "non-interactive", false, "take every answer from flags; write without asking unless --dry-run")
	fs.BoolVar(&o.dryRun, "dry-run", false, "preview only; write nothing")
	fs.BoolVar(&o.asJSON, "json", false, "print a versioned result; requires --non-interactive")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	fail := func(code int, format string, a ...any) int {
		e.errf("fallbacks add: "+format, a...)
		return code
	}
	refuse := func(err error) int {
		e.errf("fallbacks add: refused, nothing written.\n  %v", err)
		return exitUsage
	}
	if fs.NArg() != 0 {
		return fail(exitUsage, "unexpected positional arguments")
	}
	if o.asJSON && !o.nonInteractive {
		return fail(exitUsage, "--json requires --non-interactive")
	}
	if o.nonInteractive && o.agent == "" {
		return fail(exitUsage, "--non-interactive requires --agent")
	}
	fs.Visit(func(f *flag.Flag) { o.set[f.Name] = true })
	if !configDefault(e, "fallbacks add", fs, &o.cfgPath) {
		return exitUsage
	}
	if info, err := os.Lstat(o.cfgPath); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return refuse(errors.New("The config path is a symbolic link. Pass the real configuration file instead."))
	}
	cfg, err := config.Load(o.cfgPath)
	if err != nil {
		e.errf("config: %v", err)
		return exitUsage
	}
	if refuseChangedConfig(e, cfg, "fallbacks add") {
		return exitFailed
	}
	if cfg.Loop.Adapter == "cursor" && (cfg.Loop.Cursor == nil || !cfg.Loop.Cursor.ACP()) {
		return refuse(errors.New("A Grok Build (formerly Cursor) primary takes fallbacks only with cursor.transport: acp; print mode reports no failure classes."))
	}
	if cfg.Loop.Adapter == "antigravity" && (cfg.Loop.Antigravity == nil || cfg.Loop.Antigravity.Model == "") {
		return refuse(errors.New("An Antigravity primary needs antigravity.model before it has fallbacks: the model's quota family decides when it is spent."))
	}
	if cfg.Loop.FollowsStandard() {
		return refuse(errors.New(followsStandardRefusal("add")))
	}
	if cfg.Loop.Fallbacks != "" {
		if info, err := os.Lstat(cfg.Loop.Fallbacks); err != nil || !info.Mode().IsRegular() {
			return refuse(errors.New("The loop's fallbacks file is a symbolic link or not a regular file.\n  Point loop.fallbacks at the real file instead."))
		}
	}
	if ref := ownListAuthority(cfg.Loop.StateDir, os.Getenv("BB_THREAD_ID")); ref != nil {
		e.errf("fallbacks add: refused, nothing written.\n  %s", ref.Text)
		return exitUsage
	}
	notOwner := false
	if code, err := fallbackAddAllowed(cfg); err != nil {
		if !o.dryRun || !onlyNotOwner(cfg) {
			e.errf("fallbacks add: refused, nothing written.\n  %v", err)
			return code
		}
		notOwner = true
	}
	w := &fallbackAddWizard{e: e, cfg: cfg, o: &o, lookPath: lookPath, bb: bb}
	if !o.nonInteractive {
		w.r = bufio.NewReader(input)
		if done, code := w.offerStandardList(); done {
			return code
		}
		if err := w.collect(); err != nil {
			e.errf("\nfallbacks add: stopped, nothing written.\n  %v", err)
			return exitUsage
		}
	}
	plan, err := planFallbackAdd(cfg, o, lookPath)
	if err != nil {
		return refuse(err)
	}
	secondFinding, isSecondAccount := fallbackAddSecondSubscriptionAccount(cfg, plan)
	if isSecondAccount {
		plan.warnings = append(plan.warnings, secondAccountWarningText([]secondAccountFinding{secondFinding}))
		if o.nonInteractive && !o.dryRun && !o.confirmSecondAccount {
			return refuse(errors.New(secondAccountRefusalText([]secondAccountFinding{secondFinding})))
		}
	}
	if o.asJSON {
		if !o.dryRun {
			if code, err := writeFallbackAdd(plan); err != nil {
				return fail(code, "%v", err)
			}
		}
		report := fallbackAddReportOf(plan, o.dryRun)
		report.CallerNotOwner = notOwner
		if err := json.NewEncoder(e.stdout).Encode(report); err != nil {
			return fail(exitFailed, "could not write JSON result; files may already be changed")
		}
		return exitOK
	}
	printFallbackAddPreview(e.stdout, plan)
	if o.dryRun {
		if notOwner {
			fmt.Fprintln(e.stdout, "\n"+notOwnerNote)
		}
		fmt.Fprintln(e.stdout, "\nDry run: nothing written.")
		return exitOK
	}
	if !o.nonInteractive {
		if isSecondAccount && !o.confirmSecondAccount {
			fmt.Fprintln(e.stdout)
			fmt.Fprintln(e.stdout, secondAccountWarningText([]secondAccountFinding{secondFinding}))
			confirmed, err := w.askYesNo(secondAccountPromptLabel, "no")
			if err != nil {
				return fail(exitUsage, "%v", err)
			}
			if !confirmed {
				fmt.Fprintln(e.stdout, "\nCancelled: nothing written.")
				return exitOK
			}
		}
		fmt.Fprintln(e.stdout)
		yes, err := w.askYesNo("Write this fallback? (yes/no)", "no")
		if err != nil {
			return fail(exitUsage, "%v", err)
		}
		if !yes {
			fmt.Fprintln(e.stdout, "\nCancelled: nothing written.")
			return exitOK
		}
	}
	if err := e.ctx.Err(); err != nil {
		return fail(exitFailed, "%v", err)
	}
	if code, err := writeFallbackAdd(plan); err != nil {
		return fail(code, "%v", err)
	}
	printFallbackAddNext(e.stdout, plan)
	if plan.historyFailed {
		fmt.Fprintln(e.stdout, "Note: the fallback was added, but could not be recorded in the loop's history (looptender timeline).")
	}
	return exitOK
}

func fallbackAddAllowed(cfg *config.Config) (int, error) {
	if err := checkOwnership(cfg.Loop.StateDir, nil); err != nil {
		code := exitFailed
		if errors.Is(err, lock.ErrHeld) {
			code = exitSkipped
		}
		return code, errors.New("Ownership: " + strings.Replace(err.Error(), "; ", ";\n  ", 1))
	}
	if err := checkTransferSources(cfg, false); err != nil {
		return exitSkipped, fmt.Errorf("%w; reload and retry", err)
	}
	return exitOK, nil
}

type fallbackAddLogin struct {
	owner, kind, dir, model string
}

func fallbackAddAccountKey(kind string) string {
	if kind == "cursor" {
		return "GROK_HOME"
	}
	if spec, ok := runner.SpecFor(kind); ok {
		return spec.AccountEnv
	}
	return ""
}

func fallbackAddLogins(cfg *config.Config) []fallbackAddLogin {
	var out []fallbackAddLogin
	add := func(owner string, a config.Agent) {
		var env map[string]string
		if a.Cursor != nil {
			env = a.Cursor.Env
		} else {
			if _, builtin := runner.SpecFor(a.Adapter); !builtin {
				return
			}
			_, set, ok := runner.Resolve(a)
			if !ok {
				return
			}
			env = set.Env
		}
		dir := env[fallbackAddAccountKey(a.Adapter)]
		if dir != "" {
			if real, err := filepath.EvalSymlinks(dir); err == nil {
				dir = real
			}
			dir = filepath.Clean(dir)
		}
		out = append(out, fallbackAddLogin{owner, a.Adapter, dir, a.Model()})
	}
	add("the primary", cfg.Loop.Agent)
	if cfg.FallbackSet != nil {
		for _, c := range cfg.FallbackSet.Candidates {
			add(fmt.Sprintf("fallback %q", c.ID), c.Agent)
		}
	}
	return out
}

func fallbackAddSameLogin(cfg *config.Config, kind, dir, model string) (warning string, err error) {
	for _, l := range fallbackAddLogins(cfg) {
		if l.kind != kind || l.dir != dir {
			continue
		}
		if model == "" || model == l.model {
			return "", fmt.Errorf("This is the same login as %s with the same model, so it\n  shares that limit and cannot take over. Use another account directory,\n  or a different model that has its own limit.", l.owner)
		}
		return fmt.Sprintf("Same login as %s. This helps only if model %s has its own limit; an account-wide limit stops both.", l.owner, model), nil
	}
	if cfg.Loop.Adapter == "bb" && dir == "" {
		return "The primary BB thread may use this same login; keepgoing cannot tell.", nil
	}
	return "", nil
}

func fallbackAddAccount(account string) (string, error) {
	account = strings.TrimSpace(account)
	if account == "" {
		return "", nil
	}
	if account == "~" || strings.HasPrefix(account, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", errors.New("Account directory: the home directory is unknown; give a full path.")
		}
		account = filepath.Join(home, strings.TrimPrefix(account, "~"))
	}
	dir, err := existingDirectory(account)
	if err != nil {
		return "", errors.New("Account directory: not an existing directory. Sign in to it first, or leave it blank.")
	}
	return dir, nil
}

const fallbackAddOwnGroup = "Use another account with a\n  group of its own. A second model on the same login works too when that model\n  has a limit of its own: name it with --model and give it a new --group."

func fallbackAddGroup(cfg *config.Config, group string) error {
	if group == "" || strings.Trim(group, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_.") != "" {
		return errors.New("Quota group labels may contain only letters, digits, hyphens,\n  underscores and dots.")
	}
	if group == cfg.Loop.Group {
		return fmt.Errorf("Quota group %q is the primary's. A fallback on the same\n  limit cannot take over. %s", group, fallbackAddOwnGroup)
	}
	if cfg.FallbackSet != nil {
		for _, c := range cfg.FallbackSet.Candidates {
			if c.Group == group {
				return fmt.Errorf("Quota group %q is already used by fallback %q.\n  Candidates sharing a limit cannot back each other up. %s", group, c.ID, fallbackAddOwnGroup)
			}
		}
	}
	return nil
}

func fallbackAddModelName(what, v string) error {
	if strings.HasPrefix(v, "-") || strings.ContainsFunc(v, func(r rune) bool { return unicode.IsSpace(r) || bbUnprintable(r) }) || !utf8.ValidString(v) {
		return fmt.Errorf("The %s must be a single name without spaces or a leading hyphen.", what)
	}
	return nil
}

func fallbackAddPosition(cfg *config.Config, s string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if max := fallbackAddExisting(cfg) + 1; err != nil || n < 1 || n > max {
		return 0, fmt.Errorf("The position must be a number between 1 and %d.", max)
	}
	return n, nil
}

type fallbackAddWizard struct {
	e        env
	cfg      *config.Config
	o        *fallbackAddOptions
	r        *bufio.Reader
	lookPath func(string) (string, error)
	bb       bbLookup
}

func (w *fallbackAddWizard) ask(label, def string) (string, error) {
	if err := w.e.ctx.Err(); err != nil {
		return "", err
	}
	if def == "" {
		fmt.Fprintf(w.e.stdout, "  %s: ", label)
	} else {
		fmt.Fprintf(w.e.stdout, "  %s [%s]: ", label, def)
	}
	s, err := readInitLine(w.e.ctx, w.r)
	if err != nil && (s == "" || !errors.Is(err, io.EOF)) {
		fmt.Fprintln(w.e.stdout)
		return "", fmt.Errorf("input ended (use --non-interactive for scripts): %w", err)
	}
	if s = strings.TrimSpace(s); s == "" {
		s = def
	}
	return s, nil
}

func (w *fallbackAddWizard) askValid(flagName, label, def string, value *string, check func(string) error) error {
	if w.o.set[flagName] {
		return check(*value)
	}
	for {
		s, err := w.ask(label, def)
		if err != nil {
			return err
		}
		if err := check(s); err != nil {
			fmt.Fprintf(w.e.stdout, "  ! %v\n", err)
			continue
		}
		*value = s
		return nil
	}
}

func (w *fallbackAddWizard) askYesNo(label, def string) (bool, error) {
	for {
		s, err := w.ask(label, def)
		if err != nil {
			return false, err
		}
		switch strings.ToLower(s) {
		case "yes", "y":
			return true, nil
		case "no", "n":
			return false, nil
		}
		fmt.Fprintln(w.e.stdout, "  ! Please answer yes or no.")
	}
}

func (w *fallbackAddWizard) collect() error {
	out, cfg, o := w.e.stdout, w.cfg, w.o
	fmt.Fprintf(out, "Add a fallback to loop %q\n\n", cfg.Loop.Name)
	printFallbackAddCurrent(out, cfg)

	fmt.Fprintln(out, "\nAgent CLIs found on PATH (looked up only; nothing was run):")
	var usable []string
	tw := tabwriter.NewWriter(out, 2, 4, 2, ' ', 0)
	for _, a := range []struct{ kind, note string }{
		{"claude", "can be a fallback"},
		{"codex", "can be a fallback"},
		{"bb", "an existing thread can be one"},
		{"cursor", "can be a fallback through ACP"},
		{"antigravity", "can be a fallback, written by hand"},
	} {
		p, err := w.lookPath(fallbackAddCLIName(a.kind))
		if err != nil {
			if _, other := w.lookPath(initCLIName(a.kind)); a.kind == "cursor" && other == nil {
				fmt.Fprintf(tw, "  %s\tgrok not found\tagent was found, but print mode cannot be a fallback\n", a.kind)
				continue
			}
			fmt.Fprintf(tw, "  %s\tnot found\t\n", a.kind)
			continue
		}
		fmt.Fprintf(tw, "  %s\t%s\t%s\n", a.kind, p, a.note)
		if a.kind != "antigravity" {
			usable = append(usable, a.kind)
		}
	}
	tw.Flush()
	if len(usable) == 0 {
		return errors.New("No claude, codex, grok or bb CLI was found on PATH. Install and sign in to one first.")
	}

	def := usable[0]
	for _, a := range usable {
		if a != cfg.Loop.Adapter && a != "bb" {
			def = a
			break
		}
	}
	fmt.Fprintln(out, "\nStep 1 of 4: Provider")
	err := w.askValid("agent", "Which agent takes over? ("+strings.Join(usable, "/")+")", def, &o.agent, func(s string) error {
		if err := fallbackAddAgentSupported(s); err != nil {
			return err
		}
		if _, err := w.lookPath(fallbackAddCLIName(s)); err != nil {
			return fmt.Errorf("The %s CLI was not found on PATH.", fallbackAddCLIName(s))
		}
		return nil
	})
	if err != nil {
		return err
	}

	if o.agent == "bb" {
		if err := w.collectBB(); err != nil {
			return err
		}
		return w.collectHandoff()
	}

	if o.agent == "cursor" {
		if initFound(initCLIName("cursor"), w.lookPath) && !o.set["grok-transport"] {
			fmt.Fprintln(out, grokTransportQuestion)
			if err := w.askValid("grok-transport", grokTransportPrompt, config.CursorTransportACP, &o.grokTransport, fallbackGrokTransportAnswer); err != nil {
				return err
			}
		}
		fmt.Fprintln(out, initGrokACPNotice)
	}

	fmt.Fprintln(out, "\nStep 2 of 4: Account")
	if err := w.collectAccount(); err != nil {
		return err
	}
	dir, _ := fallbackAddAccount(setupAccountDir(o.accountEntry, o.account))
	sameLogin := false
	for _, l := range fallbackAddLogins(cfg) {
		if l.kind == o.agent && l.dir == dir {
			sameLogin = true
			fmt.Fprintf(out, "  Note: this is the same login as %s. It can only help with a\n  different model that has its own limit; you will choose the model next.\n", l.owner)
			break
		}
	}
	fmt.Fprintln(out, "  A quota group names one usage limit. Accounts that share a limit must share")
	fmt.Fprintf(out, "  a group; a fallback must not use the primary's group (%s).\n", cfg.Loop.Group)
	base := fallbackAddDefaultGroup(o.agent, dir)
	if o.accountEntry != nil {
		if g := setupGroupFromLabel(o.accountEntry.Label); g != "" {
			base = g
		}
	}
	groupDef := fallbackAddFreeGroup(cfg, base)
	if err := w.askValid("group", "Quota group", groupDef, &o.group, func(s string) error { return fallbackAddGroup(cfg, s) }); err != nil {
		return err
	}

	fmt.Fprintln(out, "\nStep 3 of 4: Model")
	if sameLogin {
		fmt.Fprintln(out, "  Name a model that differs from the one already used on this login.")
	} else {
		fmt.Fprintln(out, "  Leave blank to use the CLI's configured model. Names are not checked here.")
	}
	err = w.askValid("model", "Model", "", &o.model, func(s string) error {
		if err := fallbackAddModelName("model", s); err != nil {
			return err
		}
		_, err := fallbackAddSameLogin(cfg, o.agent, dir, s)
		return err
	})
	if err != nil {
		return err
	}
	if o.agent == "cursor" {
		return w.collectHandoff()
	}
	fmt.Fprintln(out, "  Scheduled health probes can use a cheaper model; blank uses the same one.")
	if err := w.askValid("probe-model", "Probe model", "", &o.probeModel, func(s string) error { return fallbackAddModelName("probe model", s) }); err != nil {
		return err
	}

	return w.collectHandoff()
}

func (w *fallbackAddWizard) collectAccount() error {
	out, o := w.e.stdout, w.o
	checkDir := func(s string) error {
		_, err := fallbackAddAccount(s)
		return err
	}
	if o.set["account"] {
		entry, err := setupAccountEntry(o.accountID)
		if err != nil {
			return err
		}
		o.accountEntry = entry
		fmt.Fprintf(out, "  Named account: %s\n", setupLabel(*entry))
		return checkDir(setupAccountDir(entry, o.account))
	}
	var choices []accounts.Entry
	if !o.set["account-dir"] {
		f := setupCatalog()
		choices = setupAccountChoices(f, o.agent, "")
		switch {
		case f == nil:
			fmt.Fprintln(out, "  (Your accounts catalog could not be read, so no named accounts are offered.)")
		case len(choices) == 0:
			fmt.Fprintln(out, "  Name your accounts with looptender accounts add to pick them here.")
		}
	}
	if len(choices) == 0 {
		fmt.Fprintln(out, "  Give a directory you have already signed in to, or leave blank to use")
		fmt.Fprintln(out, "  the CLI's current login. Nothing is created or copied.")
		return w.askValid("account-dir", "Account directory", "", &o.account, checkDir)
	}
	printSetupAccountChoices(out, choices)
	fmt.Fprintln(out, "  Type a number to use one of them, a directory you have already signed in")
	fmt.Fprintln(out, "  to, or leave blank to use the CLI's current login. Nothing is created or copied.")
	for {
		s, err := w.ask("Account (number, directory or blank)", "")
		if err != nil {
			return err
		}
		entry, isNumber, err := setupPickNumber(s, choices)
		if err == nil && !isNumber {
			err = checkDir(s)
		}
		if err != nil {
			fmt.Fprintf(out, "  ! %v\n", err)
			continue
		}
		if entry != nil {
			o.accountEntry, o.account = entry, setupAccountDir(entry, "")
			fmt.Fprintf(out, "  Named account: %s\n", setupLabel(*entry))
		} else {
			o.account = s
		}
		return nil
	}
}

func (w *fallbackAddWizard) collectHandoff() error {
	out, cfg, o := w.e.stdout, w.cfg, w.o
	var err error
	fmt.Fprintln(out, "\nStep 4 of 4: Handoff")
	if n := fallbackAddExisting(cfg); n > 0 && !o.set["position"] {
		var answer string
		err := w.askValid("position", fmt.Sprintf("Place in the handoff order (1 = tried first, %d = last)", n+1), strconv.Itoa(n+1), &answer, func(s string) error {
			_, err := fallbackAddPosition(cfg, s)
			return err
		})
		if err != nil {
			return err
		}
		o.position, _ = fallbackAddPosition(cfg, answer)
	}
	on := cfg.Loop.Errors.FailoverOn
	switch {
	case cfg.FallbackSet != nil && len(on) > 0:
		fmt.Fprintf(out, "  Automatic handoff is already on for: %s.\n", strings.Join(on, ", "))
	case o.set["enable-handoff"]:
		fmt.Fprintln(out, "  Automatic handoff will be turned on (--enable-handoff).")
	default:
		fmt.Fprintln(out, "  Automatic handoff is off for this loop. Turning it on lets keepgoing move")
		fmt.Fprintln(out, "  the loop to a fallback when the active agent reports a rate limit.")
		if len(on) > 0 {
			fmt.Fprintf(out, "  This loop's errors.failover_on is %s, so answering no writes an\n  explicit empty setting to keep handoff off.\n", strings.Join(on, ", "))
		}
		if o.enableHandoff, err = w.askYesNo("Turn on automatic handoff for rate limits? (yes/no)", "no"); err != nil {
			return err
		}
	}
	fmt.Fprintln(out)
	return nil
}

func fallbackAddExisting(cfg *config.Config) int {
	if cfg.FallbackSet == nil {
		return 0
	}
	return len(cfg.FallbackSet.Candidates)
}

func fallbackAddDefaultGroup(agent, account string) string {
	if account != "" {
		if g := fallbackAddSlug(filepath.Base(filepath.Clean(account))); g != "" {
			return g
		}
	}
	if spec, ok := runner.SpecFor(agent); ok {
		return spec.Provider
	}
	return agent
}

func fallbackAddFreeGroup(cfg *config.Config, base string) string {
	g := base
	for n := 2; fallbackAddGroup(cfg, g) != nil && n < 100; n++ {
		g = fmt.Sprintf("%s-%d", base, n)
	}
	return g
}

func fallbackAddCLIName(agent string) string {
	if agent == "cursor" {
		return grokProgram
	}
	return initCLIName(agent)
}

func fallbackAddAgentSupported(agent string) error {
	switch agent {
	case "claude", "codex", "cursor", "bb":
		return nil
	case "antigravity":
		return errors.New("Guided add does not write Antigravity candidates yet; write one by hand with adapter: antigravity and antigravity.model (see docs/fallbacks.md#candidates).")
	case "process":
		return errors.New("Guided add supports claude, codex, cursor and bb only.\n  A process candidate still needs a hand-written entry; see docs/fallbacks.md.")
	case "":
		return errors.New("Choose an agent: claude, codex, cursor or bb.")
	}
	return fmt.Errorf("Unknown agent %q. Choose claude, codex, cursor or bb.", agent)
}

func fallbackAddSlug(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if b.Len() > 0 && !strings.HasSuffix(b.String(), "-") {
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-")
}

type fallbackAddPreimage struct {
	Path    string
	Present bool
	Size    int
	Sum     [sha256.Size]byte
}

func fallbackAddBefore(path string, raw []byte) fallbackAddPreimage {
	return fallbackAddPreimage{Path: path, Present: raw != nil, Size: len(raw), Sum: sha256.Sum256(raw)}
}

var fallbackAddReadFile = os.ReadFile

func planFallbackAdd(cfg *config.Config, o fallbackAddOptions, lookPath func(string) (string, error)) (*fallbackAddPlan, error) {
	if err := fallbackAddAgentSupported(o.agent); err != nil {
		return nil, err
	}
	if err := fallbackAddModelName("model", o.model); err != nil {
		return nil, err
	}
	if err := fallbackAddModelName("probe model", o.probeModel); err != nil {
		return nil, err
	}
	if o.accountEntry == nil && strings.TrimSpace(o.accountID) != "" {
		entry, err := setupAccountEntry(o.accountID)
		if err != nil {
			return nil, err
		}
		o.accountEntry = entry
	}
	if o.agent != "cursor" && o.grokTransport != "" {
		return nil, errors.New("--grok-transport applies only to --agent cursor (Grok Build).")
	}
	if o.agent == "cursor" {
		if o.grokTransport != "" {
			if err := fallbackGrokTransportAnswer(o.grokTransport); err != nil {
				return nil, err
			}
		}
		if o.probeModel != "" {
			return nil, errors.New("--probe-model does not apply to Grok Build: its check sends nothing to a model.")
		}
	}
	agent, probe, warnings, err := fallbackAddTargetOf(cfg, o, lookPath)
	if err != nil {
		return nil, err
	}
	if o.effort != "" {
		if err := routeEffortRefusal(agent.Provider, o.effort); err != nil {
			return nil, err
		}
		stated, ok := agent.WithEffort(o.effort)
		if !ok {
			return nil, errors.New("The effort could not be written to the route.")
		}
		agent = stated
	}
	cfgPath, err := filepath.Abs(o.cfgPath)
	if err != nil {
		return nil, err
	}
	current := cfg.Loop.Errors.FailoverOn
	p := &fallbackAddPlan{cfg: cfg, cfgPath: cfgPath, fallbacksPath: cfg.Loop.Fallbacks, failoverOn: append([]string{}, current...)}
	p.warnings, p.bb, p.accountEntry = warnings, fallbackAddBBDetailOf(cfg, o, agent), o.accountEntry
	var existing []config.Candidate
	if cfg.FallbackSet != nil {
		existing = cfg.FallbackSet.Candidates
		if o.set["probe-daily-cap"] {
			return nil, errors.New("--probe-daily-cap applies only when this command creates the fallbacks\n  file. Edit probe.daily_cap in the existing file instead.")
		}
	} else {
		p.createFile = true
		p.fallbacksPath = filepath.Join(filepath.Dir(p.cfgPath), "fallbacks.yaml")
		if _, err := os.Lstat(p.fallbacksPath); !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%s already exists but the loop does not use it.\n  Set loop.fallbacks or move the file.", p.fallbacksPath)
		}
		if o.probeCap < 1 {
			return nil, errors.New("--probe-daily-cap must be positive.")
		}
	}
	ids := map[string]bool{"primary": true}
	for _, c := range existing {
		ids[c.ID] = true
	}
	id := o.id
	if id == "" {
		base := fallbackAddSlug(o.agent + "-" + agent.Group)
		if o.agent != "bb" && (agent.Group == agent.Provider || strings.HasPrefix(fallbackAddSlug(agent.Group), o.agent)) {
			base = fallbackAddSlug(agent.Group)
		}
		if len(base) > 60 {
			base = strings.Trim(base[:60], "-")
		}
		id = base
		for n := 2; ids[id]; n++ {
			id = fmt.Sprintf("%s-%d", base, n)
		}
	} else if len(id) > 64 || fallbackAddSlug(id) != id {
		return nil, errors.New("--id must be 1-64 lowercase letters, digits or hyphens, starting and\n  ending with a letter or digit.")
	} else if ids[id] {
		return nil, fmt.Errorf("The id %q is already in use.", id)
	}
	p.candidate = config.Candidate{ID: id, Agent: agent, Probe: probe}
	if pol := cfg.Loop.ModelPolicy; pol != nil {
		if err := modelPolicyRefusal(pol, config.Outside(pol.CandidateRoutes(p.candidate))); err != nil {
			return nil, err
		}
	}
	p.position = o.position
	if p.position == 0 {
		p.position = len(existing) + 1
	}
	if p.position < 1 || p.position > len(existing)+1 {
		return nil, fmt.Errorf("The position must be a number between 1 and %d.", len(existing)+1)
	}
	p.order = append(append(append([]config.Candidate{}, existing[:p.position-1]...), p.candidate), existing[p.position-1:]...)

	rawCfg, err := fallbackAddReadFile(p.cfgPath)
	if err != nil {
		return nil, errors.New("The configuration is unreadable.")
	}
	p.configRead = fallbackAddBefore(p.cfgPath, rawCfg)
	var rawFallback []byte
	keySet := yamlMapValue(yamlMapValue(yamlMapValue(yamlDocRoot(rawCfg), "loop"), "errors"), "failover_on") != nil
	p.wasLive = !p.createFile && len(current) > 0
	p.failoverWas = "default " + strings.Join(current, ", ")
	if keySet {
		p.failoverWas = strings.Join(current, ", ")
	}
	switch {
	case p.wasLive:
		if o.enableHandoff {
			p.notes = append(p.notes, "--enable-handoff had no effect: automatic handoff was already on.")
		}
	case o.enableHandoff:
		if len(current) == 0 {
			p.failoverOn = []string{"rate_limit"}
		}
		p.failoverWrite = !keySet || len(current) == 0
	case len(current) > 0:
		p.failoverOn, p.failoverWrite = []string{}, true
	}

	if p.createFile {
		fb := config.Fallbacks{Version: 1, Redundancy: config.Redundancy{MinHealthy: 1, Span: "group"},
			Probe:      config.ProbePolicy{Every: config.Duration{Duration: 12 * time.Hour}, TTL: config.Duration{Duration: 24 * time.Hour}, DailyCap: o.probeCap, Disabled: o.panelScheduledDisabled},
			Candidates: []config.Candidate{p.candidate}}
		if p.fallbacksYAML, err = yaml.Marshal(fb); err != nil {
			return nil, err
		}
	} else {
		raw, err := fallbackAddReadFile(p.fallbacksPath)
		if err != nil {
			return nil, errors.New("The fallbacks file is unreadable.")
		}
		rawFallback = raw
		if p.fallbacksYAML, err = insertCandidateYAML(raw, p.candidate, p.position-1); err != nil {
			return nil, err
		}
	}
	p.fallbackRead = fallbackAddBefore(p.fallbacksPath, rawFallback)
	parsed, err := config.ParseFallbacks(p.fallbacksYAML)
	if err != nil {
		return nil, fmt.Errorf("The resulting fallbacks file would be invalid: %w", err)
	}
	if len(parsed.Candidates) != len(p.order) || parsed.Candidates[p.position-1].ID != id {
		return nil, errors.New("Could not place the candidate in the existing fallbacks file; edit it by hand.")
	}
	if r, ok := config.CheckAccountBilling(parsed.Candidates[p.position-1].Agent); ok && r.Refused() {
		return nil, fmt.Errorf("The fallback's billing does not match its account directory (%s): %s. Only names and the base URL's host were read.", config.BillingMismatch, r.Check.Problem)
	}
	p.rules = parsed
	if p.createFile || p.failoverWrite {
		var set *[]string
		if p.failoverWrite {
			set = &p.failoverOn
		}
		if p.configYAML, err = editLoopYAML(rawCfg, p.createFile, set); err != nil {
			return nil, err
		}
		next, err := config.Parse(p.configYAML)
		if err != nil {
			return nil, fmt.Errorf("The resulting configuration would be invalid: %w", err)
		}
		if p.createFile && next.Loop.Fallbacks != "fallbacks.yaml" || strings.Join(next.Loop.Errors.FailoverOn, ",") != strings.Join(p.failoverOn, ",") {
			return nil, errors.New("Could not update the configuration file safely; edit it by hand.")
		}
	}
	if o.panelReviewed {
		if err := cfg.CheckSourceBytes(rawCfg, rawFallback); err != nil {
			return nil, err
		}
		if err := cfg.CheckSources(); err != nil {
			return nil, err
		}
	}
	return p, nil
}

func fallbackAddTargetOf(cfg *config.Config, o fallbackAddOptions, lookPath func(string) (string, error)) (config.Agent, config.Probe, []string, error) {
	fail := func(err error) (config.Agent, config.Probe, []string, error) {
		return config.Agent{}, config.Probe{}, nil, err
	}
	if o.agent == "bb" {
		agent, probe, warnings, err := fallbackAddBBTarget(cfg, o, lookPath)
		if err == nil {
			err = setupCheckAccount(&agent, o.accountEntry)
		}
		return agent, probe, warnings, err
	}
	for _, name := range []string{"thread", "new-thread", "permission-mode", "provider", "reasoning", "probe-account-dir", "show-ids"} {
		if o.set[name] {
			return fail(fmt.Errorf("--%s applies only to --agent bb.", name))
		}
	}
	account, err := fallbackAddAccount(setupAccountDir(o.accountEntry, o.account))
	if err != nil {
		return fail(err)
	}
	group := strings.TrimSpace(o.group)
	if group == "" && o.accountEntry != nil {
		group = setupGroupFromLabel(o.accountEntry.Label)
	}
	if group == "" {
		group = fallbackAddDefaultGroup(o.agent, account)
	}
	if err := fallbackAddGroup(cfg, group); err != nil {
		return fail(err)
	}
	warning, err := fallbackAddSameLogin(cfg, o.agent, account, o.model)
	if err != nil {
		return fail(err)
	}
	workdir := o.workdir
	if workdir == "" {
		switch {
		case cfg.Loop.Claude != nil:
			workdir = cfg.Loop.Claude.Workdir
		case cfg.Loop.Codex != nil:
			workdir = cfg.Loop.Codex.Workdir
		case cfg.Loop.Cursor != nil:
			workdir = cfg.Loop.Cursor.Workdir
		case len(cfg.Loop.Progress.Repositories) > 0:
			workdir = cfg.Loop.Progress.Repositories[0]
		default:
			return fail(errors.New("The loop names no project directory; pass --workdir."))
		}
	}
	if workdir, err = existingDirectory(workdir); err != nil {
		return fail(errors.New("Project directory: not an existing directory; pass --workdir."))
	}
	probe := config.Probe{Kind: o.agent, Model: o.probeModel}
	var agent config.Agent
	if o.agent == "cursor" {
		probe.Kind = "grok"
		agent, err = initGrokACPAgent(initOptions{account: account, group: group, model: o.model, project: workdir}, lookPath)
	} else {
		agent, err = initAgent(o.agent, account, group, o.model, workdir, lookPath)
	}
	if err != nil {
		return fail(err)
	}
	if err := setupCheckAccount(&agent, o.accountEntry); err != nil {
		return fail(err)
	}
	var warnings []string
	if warning != "" {
		warnings = append(warnings, warning)
	}
	if warning := fallbackPermissionWarning(cfg.Loop.Agent, agent); warning != "" {
		warnings = append(warnings, warning)
	}
	return agent, probe, warnings, nil
}

func yamlDocRoot(raw []byte) *yaml.Node {
	var doc yaml.Node
	if yaml.Unmarshal(raw, &doc) != nil {
		return nil
	}
	return yamlRoot(&doc)
}

func insertCandidateYAML(raw []byte, c config.Candidate, at int) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, errors.New("The fallbacks file is not valid YAML.")
	}
	list := yamlMapValue(yamlRoot(&doc), "candidates")
	if list == nil || list.Kind != yaml.SequenceNode || at > len(list.Content) {
		return nil, errors.New("The fallbacks file has no editable candidates list; edit it by hand.")
	}
	var n yaml.Node
	if err := n.Encode(c); err != nil {
		return nil, err
	}
	list.Style = 0
	list.Content = append(list.Content[:at], append([]*yaml.Node{&n}, list.Content[at:]...)...)
	return yaml.Marshal(&doc)
}

func editLoopYAML(raw []byte, setFallbacks bool, failoverOn *[]string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, errors.New("The configuration is not valid YAML.")
	}
	loop := yamlMapValue(yamlRoot(&doc), "loop")
	if loop == nil || loop.Kind != yaml.MappingNode {
		return nil, errors.New("The configuration has no editable loop section; edit it by hand.")
	}
	if setFallbacks {
		yamlMapSet(loop, "fallbacks", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "fallbacks.yaml"})
	}
	if failoverOn != nil {
		errs := yamlMapValue(loop, "errors")
		if errs == nil {
			errs = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			yamlMapSet(loop, "errors", errs)
		}
		if errs.Kind != yaml.MappingNode {
			return nil, errors.New("loop.errors is not editable; edit it by hand.")
		}
		seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
		for _, class := range *failoverOn {
			seq.Content = append(seq.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: class})
		}
		if old := yamlMapValue(errs, "failover_on"); old != nil {
			seq.HeadComment, seq.LineComment, seq.FootComment = old.HeadComment, old.LineComment, old.FootComment
		}
		yamlMapSet(errs, "failover_on", seq)
	}
	return yaml.Marshal(&doc)
}

func yamlRoot(doc *yaml.Node) *yaml.Node {
	if doc.Kind == yaml.DocumentNode && len(doc.Content) == 1 {
		return doc.Content[0]
	}
	return nil
}

func yamlMapValue(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func yamlMapSet(m *yaml.Node, key string, value *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = value
			return
		}
	}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, value)
}

var fallbackAddReplace = replaceFile

func writeFallbackAdd(p *fallbackAddPlan) (int, error) {
	l, err := lock.Acquire(p.cfg.Loop.StateDir)
	if errors.Is(err, lock.ErrHeld) {
		return exitSkipped, errors.New("a check is running; nothing written. Try again in a moment")
	}
	if err != nil {
		return exitFailed, fmt.Errorf("lock: %w", err)
	}
	defer l.Release()
	caller := os.Getenv("BB_THREAD_ID")
	if ref := ownListAuthority(p.cfg.Loop.StateDir, caller); ref != nil {
		return exitUsage, fmt.Errorf("%s Nothing written", ref.Text)
	}
	if code, err := fallbackAddAllowed(p.cfg); err != nil {
		return code, fmt.Errorf("%w; nothing written", err)
	}
	_, err = commitFallbackAddLocked(p, caller)
	if err != nil {
		return exitFailed, err
	}
	return exitOK, nil
}

type fallbackAddWriteResult struct {
	Outcome string
	Stage   string
}
type fallbackAddFile interface {
	Write([]byte) (int, error)
	Sync() error
	Close() error
	Stat() (os.FileInfo, error)
}

var fallbackAddCreate = func(path string) (fallbackAddFile, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
}
var fallbackAddRemove = os.Remove
var fallbackAddHistory = recordRouteChange

func commitFallbackAddLocked(p *fallbackAddPlan, caller string) (result fallbackAddWriteResult, err error) {
	defer func() {
		if p.written {
			p.historyFailed = fallbackAddHistory(p.cfg.Loop.StateDir, "add", p.candidate.ID, caller) != nil
		}
	}()
	if p.createFile {
		f, err := fallbackAddCreate(p.fallbacksPath)
		if err != nil {
			return fallbackAddWriteResult{"failed", "not_published"}, errors.New("could not create the fallbacks file; nothing written")
		}
		owned, statErr := f.Stat()
		if statErr == nil {
			n, writeErr := f.Write(p.fallbacksYAML)
			err = writeErr
			if err == nil && n != len(p.fallbacksYAML) {
				err = io.ErrShortWrite
			}
			if err == nil {
				err = f.Sync()
			}
		} else {
			err = statErr
		}
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err == nil {
			err = fallbackAddReplace(p.cfgPath, p.configYAML)
		}
		if err != nil {
			current, inspectErr := os.Lstat(p.fallbacksPath)
			cleaned := errors.Is(inspectErr, os.ErrNotExist)
			if inspectErr == nil && owned != nil && current.Mode().IsRegular() && os.SameFile(owned, current) {
				cleaned = fallbackAddRemove(p.fallbacksPath) == nil
			}
			if !cleaned {
				return fallbackAddWriteResult{"partial", "fallback_file_retained"}, errors.New("could not update the configuration; a fallback file may remain; inspect before reviewing again")
			}
			return fallbackAddWriteResult{"failed", "not_retained"}, errors.New("could not update the configuration file; nothing written")
		}
		p.written = true
		return fallbackAddWriteResult{"changed", "published"}, nil
	}
	if err := fallbackAddReplace(p.fallbacksPath, p.fallbacksYAML); err != nil {
		return fallbackAddWriteResult{"failed", "not_published"}, errors.New("could not update the fallbacks file; nothing written")
	}
	p.written = true
	if p.configYAML != nil {
		if err := fallbackAddReplace(p.cfgPath, p.configYAML); err != nil {
			return fallbackAddWriteResult{"partial", "fallback_saved_config_unchanged"}, errors.New("the fallback was added, but errors.failover_on could not be updated in the configuration file; automatic handoff is unchanged")
		}
	}
	return fallbackAddWriteResult{"changed", "published"}, nil
}

type fallbackAddReview struct {
	options                            fallbackAddOptions
	configPath, stateDir, name, expect string
}

func planReviewedFallbackAdd(cfg *config.Config, o fallbackAddOptions, lookPath func(string) (string, error)) (*fallbackAddPlan, string, error) {
	if !o.panelReviewed || o.id == "" || cfg.Path() == "" || cfg.Loop.FollowsStandard() {
		return nil, "", errors.New("unsupported reviewed add")
	}
	if err := cfg.CheckSources(); err != nil {
		return nil, "", err
	}
	for _, path := range []string{cfg.Path(), cfg.Loop.Fallbacks} {
		if path == "" {
			continue
		}
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			return nil, "", errors.New("reviewed source is not a regular file")
		}
	}

	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil {
		return nil, "", err
	}
	p, err := planFallbackAdd(cfg, o, lookPath)
	if err != nil {
		return nil, "", err
	}
	cli := ""
	if p.candidate.Claude != nil {
		cli = p.candidate.Claude.CLI
	} else if p.candidate.Codex != nil {
		cli = p.candidate.Codex.CLI
	} else if p.candidate.Cursor != nil {
		cli = p.candidate.Cursor.CLI
	} else if p.candidate.BB != nil {
		cli = p.candidate.BB.CLI
	}
	resolvedCLI, err := canonicalFuturePath(cli)
	if err != nil || cli == "" {
		return nil, "", errors.New("reviewed executable unavailable")
	}
	payload := struct {
		Domain, Sources, Active, ID, Agent, Model, Effort, Group, Account, ConfigPath, Destination, ResolvedCLI string
		Position, ProbeCap                                                                                      int
		Create, FailoverWrite, ScheduledDisabled                                                                bool
		ConfigRead, FallbackRead                                                                                fallbackAddPreimage
		Candidate                                                                                               config.Candidate
		Order                                                                                                   []config.Candidate
		Rules                                                                                                   *config.Fallbacks
		ConfigYAML, FallbackYAML                                                                                []byte
	}{
		Domain: "reviewed_fallback_add/1", Sources: cfg.SourcesDigest(), Active: st.Target(),
		ID: o.id, Agent: o.agent, Model: o.model, Effort: o.effort, Group: o.group, Account: o.accountID,
		ConfigPath: p.cfgPath, Destination: p.fallbacksPath, ResolvedCLI: resolvedCLI,
		Position: p.position, ProbeCap: o.probeCap, Create: p.createFile,
		FailoverWrite: p.failoverWrite, ScheduledDisabled: o.panelScheduledDisabled,
		ConfigRead: p.configRead, FallbackRead: p.fallbackRead, Candidate: p.candidate,
		Order: p.order, Rules: p.rules, ConfigYAML: p.configYAML, FallbackYAML: p.fallbacksYAML,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(raw)
	return p, fmt.Sprintf("%x", sum), nil
}

var fallbackAddTickLock = lock.Acquire

func writeReviewedFallbackAdd(review fallbackAddReview, caller string, lookPath func(string) (string, error), contextCurrent func(*fallbackAddPlan) bool) (*fallbackAddPlan, fallbackAddWriteResult) {
	again := fallbackAddWriteResult{"review_again", "not_published"}
	if review.options.position < 1 {
		return nil, again
	}
	held, err := fallbackAddTickLock(review.stateDir)
	if err != nil {
		return nil, fallbackAddWriteResult{"refused", "busy"}
	}
	defer held.Release()
	cfg, err := config.Load(review.configPath)
	if err != nil {
		return nil, again
	}
	dir, err := canonicalFuturePath(cfg.Loop.StateDir)
	if err != nil || dir != review.stateDir || cfg.Loop.Name != review.name {
		return nil, again
	}
	if ownListAuthority(cfg.Loop.StateDir, caller) != nil {
		return nil, fallbackAddWriteResult{"refused", "authority"}
	}
	if _, err := fallbackAddAllowed(cfg); err != nil {
		return nil, fallbackAddWriteResult{"refused", "authority_or_sources"}
	}
	p, digest, err := planReviewedFallbackAdd(cfg, review.options, lookPath)
	if err != nil || digest != review.expect {
		return nil, again
	}
	if err := cfg.CheckSources(); err != nil {
		return nil, again
	}
	if contextCurrent == nil || !contextCurrent(p) {
		return nil, again
	}
	result, _ := commitFallbackAddLocked(p, caller)
	return p, result
}

func replaceFile(path string, data []byte) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("not a regular file")
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".fallbacks-add-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err = f.Write(data); err == nil {
		err = f.Chmod(info.Mode().Perm())
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(name, path)
}

func fallbackAddReachable(p *fallbackAddPlan) bool {
	distinct := map[string]bool{}
	for _, c := range p.order {
		if c.Disabled || c.Group == p.cfg.Loop.Group {
			continue
		}
		switch p.rules.Redundancy.Span {
		case "provider":
			distinct[c.Provider] = true
		case "group":
			distinct[c.Group] = true
		default:
			distinct[c.ID] = true
		}
	}
	return len(distinct) >= p.rules.Redundancy.MinHealthy
}

func fallbackAddArgv(p *fallbackAddPlan, rest ...string) []string {
	return append([]string{keepgoingExecutable(), "fallbacks"}, append(rest, "-c", p.cfgPath)...)
}

func fallbackAddReportOf(p *fallbackAddPlan, preview bool) fallbackAddReport {
	c, live := p.candidate, len(p.failoverOn) > 0
	r := fallbackAddReport{SchemaVersion: 1, Kind: "fallback_add", Outcome: "added", Loop: p.cfg.Loop.Name,
		Candidate: fallbackAddCandidate{ID: c.ID, Adapter: c.Adapter, Provider: c.Provider, Group: c.Group, Model: c.Model(),
			Account: initTargetOf(c.Agent).Account, ProbeKind: c.Probe.Kind, ProbeModel: c.Probe.Model, Position: p.position},
		Primary:    fallbackAddTarget{ID: "primary", Provider: p.cfg.Loop.Provider, Group: p.cfg.Loop.Group, Model: p.cfg.Loop.Agent.Model()},
		Handoff:    fallbackAddHandoff{Automatic: live, WasAutomatic: p.wasLive, Changed: live != p.wasLive, FailoverOn: p.failoverOn, FailoverOnWritten: p.failoverWrite},
		Redundancy: fallbackAddRule{MinHealthy: p.rules.Redundancy.MinHealthy, Span: p.rules.Redundancy.Span, Reachable: fallbackAddReachable(p)},
		Files:      fallbackAddFiles{FallbacksPath: p.fallbacksPath, FallbacksCreated: p.createFile, ConfigPath: p.cfgPath, ConfigChanged: p.configYAML != nil},
		Next: fallbackAddNext{
			PreviewProbe: fallbackAddArgv(p, "check", "--id", c.ID, "--exact", "--dry-run"),
			ExactProbe:   fallbackAddArgv(p, "check", "--id", c.ID, "--exact"),
			List:         fallbackAddArgv(p, "list"),
		},
		Warnings: append([]string{}, p.warnings...), Notes: append([]string{}, p.notes...),
		Limitations: fallbackAddLimitationsOf(c),
	}
	if e := p.accountEntry; e != nil {
		r.Candidate.CatalogAccount = &fallbackAddCatalogAccount{ID: e.ID, Label: e.Label}
	}
	if d := p.bb; d != nil {
		r.Candidate.Account = "chosen_by_bb"
		r.Candidate.Thread, r.Candidate.Reasoning = d.relation, c.BB.Reasoning
		r.Candidate.ModelSource, r.Candidate.ProbeAccount = "unchecked", "inherited"
		if d.modelListed {
			r.Candidate.ModelSource = "bb_list"
		}
		if d.probeAccount != "" {
			r.Candidate.ProbeAccount = "explicit_directory"
		}
		if d.showIDs {
			r.Candidate.ThreadID = d.thread
		}
	}
	if preview {
		r.Outcome = "preview"
	}
	for i, o := range p.order {
		r.Order = append(r.Order, fallbackAddTarget{Position: i + 1, ID: o.ID, Provider: o.Provider, Group: o.Group, Model: o.Model(), Disabled: o.Disabled, New: o.ID == c.ID})
	}
	return r
}

func fallbackAddModel(m string) string {
	if m == "" {
		return "CLI default"
	}
	return m
}

func fallbackAddAgentModel(a config.Agent) string {
	if a.Model() == "" && a.BB != nil {
		return "thread's own"
	}
	return fallbackAddModel(a.Model())
}

func printFallbackAddCurrent(w io.Writer, cfg *config.Config) {
	tw := tabwriter.NewWriter(w, 2, 4, 2, ' ', 0)
	fmt.Fprintf(tw, "  Primary:\t%s, quota group %s, model %s\n", cfg.Loop.Provider, cfg.Loop.Group, fallbackAddAgentModel(cfg.Loop.Agent))
	if n := fallbackAddExisting(cfg); n == 0 {
		fmt.Fprintf(tw, "  Fallbacks:\tnone yet\n")
	} else {
		var ids []string
		for _, c := range cfg.FallbackSet.Candidates {
			ids = append(ids, c.ID)
		}
		fmt.Fprintf(tw, "  Fallbacks:\t%s\n", strings.Join(ids, ", "))
	}
	if on := cfg.Loop.Errors.FailoverOn; len(on) > 0 && cfg.FallbackSet != nil {
		fmt.Fprintf(tw, "  Handoff:\tautomatic on %s\n", strings.Join(on, ", "))
	} else {
		fmt.Fprintf(tw, "  Handoff:\toff\n")
	}
	tw.Flush()
}

func printFallbackAddPreview(w io.Writer, p *fallbackAddPlan) {
	c := p.candidate
	fmt.Fprintf(w, "Preview for loop %q (nothing written yet)\n\nNew fallback\n", p.cfg.Loop.Name)
	if p.bb != nil {
		printBBCandidate(w, p)
	} else {
		printHeadlessCandidate(w, c)
	}
	if e := p.accountEntry; e != nil {
		fmt.Fprintf(w, "  Named account: %s, stated by you (written as account: %s)\n", setupLabel(*e), e.ID)
	}
	if len(p.warnings) > 0 {
		fmt.Fprintln(w)
	}
	for _, warning := range p.warnings {
		fallbackAddWrap(w, "  WARNING: ", "  ", warning)
	}
	if plan, ok := successorPlanOf(c); ok {
		fmt.Fprintln(w)
		fallbackAddWrap(w, "  Successor lanes (on by default): ", "  ", plan.Text())
	}

	fmt.Fprintln(w, "\nHandoff order")
	active := ""
	if st, err := state.Load(p.cfg.Loop.StateDir); err == nil {
		active = st.Target()
	}
	printHandoffOrder(w, p.cfg, p.order, active, map[string]string{c.ID: "<- new"})

	fmt.Fprintln(w, "\nRules")
	on := strings.Join(p.failoverOn, ", ")
	switch {
	case p.wasLive:
		fmt.Fprintf(w, "  Handoff:     automatic on %s (already on; unchanged)\n", on)
	case len(p.failoverOn) > 0:
		fmt.Fprintf(w, "  Handoff:     turned ON by this change, for: %s\n", on)
	case p.failoverWrite:
		fmt.Fprintln(w, "  Handoff:     OFF. The fallback is saved but never used automatically.")
		fmt.Fprintf(w, "               The loop's setting (%s) would start handoff with\n", p.failoverWas)
		fmt.Fprintln(w, "               the first fallback, so an explicit empty setting is written.")
	default:
		fmt.Fprintln(w, "  Handoff:     OFF. The fallback is saved but never used automatically.")
	}
	need := "at least 1 fallback that has passed its check"
	if n := p.rules.Redundancy.MinHealthy; n != 1 {
		need = fmt.Sprintf("at least %d fallbacks that have passed their checks", n) + map[string]string{"provider": ",\n               from different providers", "group": ",\n               on different quota groups"}[p.rules.Redundancy.Span]
	}
	fmt.Fprintf(w, "  Needs:       %s\n", need)
	if !fallbackAddReachable(p) {
		fmt.Fprintln(w, "               WARNING: these fallbacks cannot meet that; handoffs stay refused.")
	}
	policy := p.rules.Probe
	if policy.Disabled {
		fmt.Fprintln(w, "  Checks:      once before each handoff; no scheduled checks.")
		fmt.Fprintln(w, "               Each is a real model request.")
	} else {
		fmt.Fprintf(w, "  Checks:      every %s (at most %d a day per fallback) while the loop runs,\n", fallbackAddDuration(policy.Every.Duration), policy.DailyCap)
		fmt.Fprintln(w, "               and once before each handoff. Each is a real model request.")
	}
	if c.Probe.Kind == "grok" {
		fallbackAddWrap(w, "               Except for this fallback: ", "               ", fallbackAddFreeCheck)
	}

	fmt.Fprintln(w, "\nFiles")
	if p.createFile {
		fmt.Fprintf(w, "  create  %s\n", p.fallbacksPath)
	} else {
		fmt.Fprintf(w, "  update  %s\n", p.fallbacksPath)
	}
	if p.configYAML != nil {
		var keys []string
		if p.createFile {
			keys = append(keys, "loop.fallbacks")
		}
		if p.failoverWrite {
			keys = append(keys, "loop.errors.failover_on")
		}
		fmt.Fprintf(w, "  update  %s\n          (%s)\n", p.cfgPath, strings.Join(keys, ", "))
	}
	if len(p.notes) > 0 {
		fmt.Fprintln(w)
		for _, note := range p.notes {
			fallbackAddWrap(w, "Note: ", "", note)
		}
	}
	fmt.Fprintln(w, "\nThis command runs no agent and no model. It does not log in, create an")
	fmt.Fprintln(w, "account or copy credentials.")
}

func fallbackAddWrap(w io.Writer, first, indent, text string) {
	line := first
	for _, word := range strings.Fields(text) {
		if len(line)+len(word) > 78 && strings.TrimSpace(line) != "" {
			fmt.Fprintln(w, strings.TrimRight(line, " "))
			line = indent
		}
		line += word + " "
	}
	fmt.Fprintln(w, strings.TrimRight(line, " "))
}

func printHeadlessCandidate(w io.Writer, c config.Candidate) {
	tw := tabwriter.NewWriter(w, 2, 4, 2, ' ', 0)
	fmt.Fprintf(tw, "  ID:\t%s\n", c.ID)
	fmt.Fprintf(tw, "  Agent:\t%s (provider %s)\n", c.Adapter, c.Provider)
	account := "the CLI's current login"
	for _, dir := range c.ProbeEnv() {
		account = dir
	}
	fmt.Fprintf(tw, "  Account:\t%s\n", account)
	fmt.Fprintf(tw, "  Login:\tnot checked; sign in to it yourself first\n")
	fmt.Fprintf(tw, "  Quota group:\t%s\n", c.Group)
	fmt.Fprintf(tw, "  Model:\t%s\n", fallbackAddModel(c.Model()))
	probeModel := "same as the model"
	if c.Probe.Model != "" {
		probeModel = c.Probe.Model
	}
	if c.Probe.Kind != "grok" {
		fmt.Fprintf(tw, "  Probe model:\t%s\n", probeModel)
	}
	fmt.Fprintf(tw, "  Works in:\t%s\n", c.ProbeWorkdir())
	tw.Flush()
}

func fallbackAddDuration(d time.Duration) string {
	if d%time.Hour == 0 {
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}
	return d.String()
}

func printFallbackAddNext(w io.Writer, p *fallbackAddPlan) {
	id, cfgPath, prefix := p.candidate.ID, commandQuote(p.cfgPath), initCommandPrefix()
	fmt.Fprintf(w, "\nAdded fallback %s at position %d of %d.\n\nNext steps\n", id, p.position, len(p.order))
	cont := lineContinuation()
	command := func(lines ...string) {
		fmt.Fprintf(w, "       %s fallbacks %s\n", prefix, strings.Join(append(lines, "-c "+cfgPath), " "+cont+"\n         "))
	}
	fmt.Fprintln(w, "  1. Preview the check. Free: no model call.")
	command("check", "--id "+id+" --exact --dry-run")
	if p.candidate.Probe.Kind == "grok" {
		fallbackAddWrap(w, "  2. Run the check. ", "     ", fallbackAddFreeCheck)
	} else if p.bb != nil {
		fmt.Fprintf(w, "  2. Check the local %s CLI's login and this model with one real\n", p.candidate.Probe.Kind)
		fmt.Fprintln(w, "     request. It uses that login's quota and may cost money. It does not")
		fmt.Fprintln(w, "     test the account BB uses for the thread.")
	} else {
		fmt.Fprintln(w, "  2. Confirm the login and model with one real request. It uses this")
		fmt.Fprintln(w, "     account's quota and may cost money.")
	}
	command("check", "--id "+id+" --exact")
	fmt.Fprintln(w, "  3. See recorded health and the handoff order.")
	command("list")
	fmt.Fprintln(w, "\nUntil a check passes, the fallback counts as not healthy and is not used.")
	if len(p.failoverOn) == 0 {
		fmt.Fprintln(w, "\nAutomatic handoff is still OFF. To turn it on:")
		fmt.Fprintf(w, "       %s fallbacks handoff on %s\n         -c %s\n", prefix, cont, cfgPath)
	}
	fmt.Fprintln(w, "\nA running daemon uses the new order after its next configuration reload.")
}

const notOwnerNote = "You are not this loop's owner, so you cannot make this change: run the same command without --dry-run from the loop's owning BB thread, or from a terminal with no BB thread identity."

func onlyNotOwner(cfg *config.Config) bool {
	return errors.Is(checkOwnership(cfg.Loop.StateDir, nil), control.ErrOwnerConflict) && checkTransferSources(cfg, false) == nil
}
