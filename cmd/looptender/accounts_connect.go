package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/shellline"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
)

const accountConnectAntigravity = "Looptender does not support isolated Antigravity sign-in. Use Antigravity's own sign-in interface; changing its shared login may affect existing sessions. No sign-in was started."

const accountConnectChoices = "On the provider's page, choose Google or email sign-in if offered for your account. Looptender does not choose or change the sign-in method."
const accountConnectUsageNote = "Sign-in does not establish available usage or a separate quota. Usage updates are on by default: Looptender reads this account's usage by itself where it can read that provider's usage. To pause them, run `looptender accounts usage-polling --id ACCOUNT_ID --disable`, or choose Pause polling on Studio's Accounts page."

const accountConnectIdentityNote = "Not checked: whether this is a different account from the ones already connected."

const accountConnectPerson = "Run this yourself in a terminal: it opens a sign-in on your screen, which an agent's session or a script cannot finish."

var accountConnectAgentVariables = []string{"CODEX_SANDBOX", "CODEX_TOOL_CALL_ID", "CODEX_THREAD_ID"}

func accountConnectInSession(environ []string) bool {
	for _, pair := range environ {
		k, v, _ := strings.Cut(pair, "=")
		if v == "" {
			continue
		}
		if envvar.IsSupervisorSession(k) || strings.HasPrefix(strings.ToUpper(k), "CLAUDE_CODE_") {
			return true
		}
		for _, name := range accountConnectAgentVariables {
			if strings.EqualFold(k, name) {
				return true
			}
		}
	}
	return false
}

var accountConnectPassed = []string{
	"PATH", "HOME", "USER", "LOGNAME", "SHELL", "TERM", "LANG", "LANGUAGE", "TZ", "TMPDIR", "TMP", "TEMP",
	"DISPLAY", "WAYLAND_DISPLAY", "DBUS_SESSION_BUS_ADDRESS", "BROWSER",
	"HTTPS_PROXY", "HTTP_PROXY", "ALL_PROXY", "NO_PROXY", "SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS",
}

func accountConnectEnvironment(environ []string) []string {
	var out []string
	for _, pair := range environ {
		k, _, _ := strings.Cut(pair, "=")
		keep := strings.HasPrefix(k, "LC_") || strings.HasPrefix(k, "XDG_")
		for _, name := range accountConnectPassed {
			if k == name || (strings.HasSuffix(name, "_PROXY") && k == strings.ToLower(name)) {
				keep = true
			}
		}
		if keep {
			out = append(out, pair)
		}
	}
	return out
}

type accountConnectDeps struct {
	supported func(provider string) bool
	admit     accountConnectAdmit
	stage     func(ctx context.Context, e accounts.Entry, digest string) (string, func(), error)
	verify    accountConnectVerifier
	run       accountConnectRun
	check     func(ctx context.Context, dir, id string) error
	environ   []string
	terminal  func(asJSON bool) bool
	now       func() time.Time
	router    func(id, provider string) string
}

func accountConnectDefaults() accountConnectDeps {
	return accountConnectDeps{
		supported: panelConnectSupported,
		admit:     accountConnectDigest,
		stage:     accountConnectStage,
		verify:    accountConnectVerify,
		run:       accountConnectProvider,
		check: func(ctx context.Context, dir, id string) error {
			return accountCheck(ctx, dir, id, os.Getenv("BB_THREAD_ID"), accountExec, time.Now().UTC())
		},
		environ: os.Environ(),
		terminal: func(asJSON bool) bool {
			return isTerminal(os.Stdin) && (asJSON || isTerminal(os.Stdout))
		},
		now:    func() time.Time { return time.Now().UTC() },
		router: routerJoinAfterConnect,
	}
}

type accountConnectOptions struct {
	provider, label, like, cli, workdir string
	asJSON                              bool
}

type accountConnectResult struct {
	SchemaVersion int      `json:"schemaVersion"`
	State         string   `json:"state"`
	Reason        string   `json:"reason,omitempty"`
	ID            string   `json:"id,omitempty"`
	Label         string   `json:"label,omitempty"`
	Provider      string   `json:"provider,omitempty"`
	SameAccount   string   `json:"sameAccount,omitempty"`
	SameAs        []string `json:"sameAs,omitempty"`
	DirectoryKept bool     `json:"directoryKept,omitempty"`
}

func accountConnectTemplate(f accounts.File, o accountConnectOptions) (accounts.Entry, error) {
	if o.like != "" {
		e := accounts.Find(&f, o.like)
		if e == nil || e.Provider != o.provider || e.CLI == "" {
			return accounts.Entry{}, errors.New("the entry named by --like is not a " + o.provider + " entry with an executable")
		}
		return *e, nil
	}
	if o.cli == "" && o.workdir == "" {
		for _, e := range f.Entries {
			if e.Provider == o.provider && e.CLI != "" && e.Workdir != "" {
				return e, nil
			}
		}
	}
	name := o.cli
	if name == "" {
		name = "claude"
		if o.provider == "codex" {
			name = "codex"
		}
	}
	resolved, err := exec.LookPath(name)
	if err == nil {
		resolved, err = filepath.Abs(resolved)
	}
	if _, launcher := accounts.ClaudeLauncherTarget(resolved); err == nil && !(launcher && o.provider == "claude-code") {
		resolved, err = filepath.EvalSymlinks(resolved)
	}
	if err != nil {
		return accounts.Entry{}, errors.New("the provider's executable was not found; name it with --cli")
	}
	wd := o.workdir
	if wd == "" {
		wd, err = os.Getwd()
	}
	if err == nil {
		wd, err = existingDirectory(wd)
	}
	if err != nil {
		return accounts.Entry{}, errors.New("the working directory is unavailable; name one with --workdir")
	}
	return accounts.Entry{Provider: o.provider, CLI: resolved, Workdir: wd}, nil
}

func accountsConnect(e env, dir string, o accountConnectOptions, d accountConnectDeps) int {
	out := accountConnectResult{SchemaVersion: 1, State: "refused", Provider: o.provider, Label: o.label}
	finish := func(code int, text string) int {
		if o.asJSON {
			if json.NewEncoder(e.stdout).Encode(out) != nil {
				return exitFailed
			}
			return code
		}
		if code == exitOK {
			fmt.Fprintln(e.stdout, text)
		} else {
			e.errf("accounts connect: %s", text)
		}
		return code
	}
	refuse := func(reason, text string) int {
		out.Reason = reason
		return finish(exitFailed, text+" No sign-in was started.")
	}
	switch o.provider {
	case "claude-code", "codex":
	case "antigravity":
		out.Reason = "one_login_per_computer"
		return finish(exitFailed, accountConnectAntigravity)
	default:
		return refuse("unsupported_provider", "Choose --provider claude-code or --provider codex.")
	}
	if accountConnectInSession(d.environ) || d.terminal == nil || !d.terminal(o.asJSON) {
		out.Reason = "not_a_person"
		return finish(exitFailed, accountConnectPerson)
	}
	if !d.supported(o.provider) {
		return refuse("unsupported_platform", "Connecting "+o.provider+" is not supported on this system yet.")
	}
	if !accountConnectEnvironmentAllowed(d.environ) {
		return refuse("environment", "This shell sets an authentication variable for a provider, so a new login could not be kept apart from it. Run this from a plain terminal.")
	}
	catalog, err := accounts.Load(dir)
	if err != nil {
		return refuse("catalog", "The account catalog could not be read.")
	}
	switch {
	case !accounts.Text(o.label, 120) || strings.TrimSpace(o.label) != o.label:
		return refuse("label_invalid", "Use plain text of at most 120 UTF-8 bytes for --label, with no space at either end.")
	case len(catalog.Entries) >= accounts.MaxEntries:
		return refuse("catalog_full", "The account catalog is full.")
	case !accountConnectLabelAvailable(catalog, o.label):
		return refuse("label_taken", fmt.Sprintf("Another account is already labelled %q. Choose another --label.", o.label))
	}
	entry, err := accountConnectTemplate(catalog, o)
	if err != nil {
		return refuse("executable", strings.ToUpper(err.Error()[:1])+err.Error()[1:]+".")
	}
	original := entry.CLI
	entry = accounts.Entry{Label: o.label, Provider: o.provider, Mode: "explicit_directory", CLI: original, Workdir: entry.Workdir}

	admission, cancel := context.WithTimeout(e.ctx, 5*time.Second)
	digest, err := d.admit(admission, entry)
	cancel()
	if err != nil {
		text := "The provider's executable is not one looptender can run a sign-in with: it must be the provider's own standalone program."
		manual := "codex login"
		if o.provider == "claude-code" {
			text = "looptender runs the sign-in only with Anthropic's signed Claude Code " + accountClaudeQuotaMinimumVersion + " or later, on macOS, and this is not one."
			manual = "claude auth login"
		}
		return refuse("unverified_cli", text+" You can still sign in yourself in a directory of its own ("+manual+", with "+accountDirectoryVariable(o.provider)+" set to it) and add it with `looptender accounts add --selection explicit_directory --account-dir`.")
	}
	contextDir, identity, err := accountConnectDirectory(dir)
	if err != nil {
		return refuse("directory", "A private directory for the new login could not be made.")
	}
	entry.Directory = contextDir
	staging, cancel := context.WithTimeout(e.ctx, 5*time.Second)
	image, cleanup, err := d.stage(staging, entry, digest)
	cancel()
	if err != nil {
		os.Remove(contextDir)
		return refuse("unverified_cli", "The provider's executable changed while it was being checked.")
	}
	defer cleanup()

	running := entry
	running.CLI = image
	runEnv := accountQuotaExecutionEnvironment(running, accountConnectEnvironment(d.environ))
	verifying, cancel := context.WithTimeout(e.ctx, 15*time.Second)
	err = d.verify(verifying, entry, image, runEnv)
	cancel()
	if err != nil {
		accountConnectRemoveOwn(contextDir, o.provider)
		os.Remove(contextDir)
		return refuse("unverified_cli", "The provider's executable did not pass the check of its signature and version, so no sign-in was started. looptender runs the sign-in only with Anthropic's signed Claude Code "+accountClaudeQuotaMinimumVersion+" or later, on macOS.")
	}
	ctx, cancel := context.WithTimeout(e.ctx, accountConnectLifetime)
	defer cancel()
	if !o.asJSON {
		fmt.Fprintf(e.stdout, "Starting the provider's own sign-in for %q. Finish it in your browser; looptender does not see or copy the login.\n", o.label)
		fmt.Fprintln(e.stdout, accountConnectChoices)
		if o.provider == "claude-code" {
			fmt.Fprintln(e.stdout, "If no browser opens within a minute, press Ctrl-C: the directory is kept and the two commands to finish by hand are shown.")
		}
	}
	err = d.run(ctx, running, runEnv, func(address string) {
		if !o.asJSON {
			fmt.Fprintf(e.stdout, "If no browser opened, open this address to sign in:\n%s\n", address)
		}
	})
	kept := " The private directory made for it was kept: " + contextDir
	out.DirectoryKept = true
	if err != nil || ctx.Err() != nil {
		cancelled := ctx.Err() != nil && !errors.Is(ctx.Err(), context.DeadlineExceeded)
		switch {
		case o.provider == "claude-code" && cancelled:
			kept += fmt.Sprintf("\nTo finish by hand, sign in in that directory and add it:\n  %s\n  looptender accounts add --provider claude-code --selection explicit_directory --account-dir %s --label %s",
				envCommand("claude auth login", shellline.Var{Name: accountDirectoryVariable(o.provider), Value: contextDir}), printedArgument(contextDir), printedArgument(o.label))
		default:
			accountConnectRemoveOwn(contextDir, o.provider)
			if os.Remove(contextDir) == nil {
				kept, out.DirectoryKept = "", false
			}
		}
		out.State, out.Reason = "failed", "sign_in_unavailable"
		text := "The sign-in did not complete, so nothing was added."
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			out.State, out.Reason = "expired", "timeout"
			text = "The sign-in was not finished in " + accountConnectLifetime.String() + ", so nothing was added."
		case ctx.Err() != nil:
			out.State, out.Reason = "cancelled", "cancelled"
			text = "The sign-in was cancelled, so nothing was added."
		}
		return finish(exitFailed, text+kept)
	}

	err = accounts.Update(dir, func(f *accounts.File) error {
		st, e1 := snapshot.Lstat(contextDir)
		real, e2 := filepath.EvalSymlinks(contextDir)
		if e1 != nil || e2 != nil || real != contextDir || !os.SameFile(identity, st) || !st.IsDir() || !config.OwnedByUser(st) || st.Mode().Perm()&0077 != 0 {
			return accounts.ErrChanged
		}
		if !accountConnectLabelAvailable(*f, o.label) {
			return accounts.ErrChanged
		}
		entry = accounts.NewEntry(*f, entry, "", d.now(), d.environ)
		f.Entries = append(f.Entries, entry)
		return nil
	})
	if err != nil {
		out.State, out.Reason = "failed", "catalog_changed"
		return finish(exitFailed, "You are signed in, but the catalog or the label changed meanwhile, so the account was not added."+kept)
	}
	out.State, out.Reason, out.ID, out.DirectoryKept = "connected", "", entry.ID, false
	same, unchecked, compared := accountConnectCompare(e.ctx, dir, entry, d)
	note := accountConnectIdentityNote
	switch {
	case len(same) > 0:
		removeErr := accounts.Update(dir, func(f *accounts.File) error {
			for i, x := range f.Entries {
				if x.ID == entry.ID {
					f.Entries = append(f.Entries[:i:i], f.Entries[i+1:]...)
					return nil
				}
			}
			return nil
		})
		out.State, out.Reason, out.SameAccount, out.SameAs, out.DirectoryKept = "same_account", "same_account", "same", same, true
		kept += "\nIt is still signed in. To sign it out: " + accountSignOutCommand(entry)
		if removeErr != nil {
			return finish(exitFailed, fmt.Sprintf("This is the same account as %s, so it adds no second quota, but its entry %s could not be taken out again; remove it with `looptender accounts disconnect --id %s`.%s", quotedList(same), entry.ID, entry.ID, kept))
		}
		out.ID = ""
		return finish(exitFailed, fmt.Sprintf("This is the same account as %s, so it adds no second quota. It was not added.%s", quotedList(same), kept))
	case compared && unchecked == 0:
		out.SameAccount = "different"
		note = "A different account from the other " + o.provider + " logins connected."
	case compared:
		out.SameAccount = "different"
		note = fmt.Sprintf("A different account from the %s logins that could be checked; %d could not be.", o.provider, unchecked)
	default:
		out.SameAccount = "not_checked"
	}
	if d.router != nil {
		if join := d.router(entry.ID, o.provider); join != "" {
			note += "\n" + join
		}
	}
	return finish(exitOK, fmt.Sprintf("Connected %q (%s) as account %s.\n%s\n%s\nTo check the selected login, run:\n  looptender accounts check --directory %s --id %s\nTo request its usage, run separately:\n  looptender accounts usage --directory %s --id %s\nNo route or loop was changed.", o.label, o.provider, entry.ID, note, accountConnectUsageNote, shellQuote(dir), entry.ID, shellQuote(dir), entry.ID))
}

const accountConnectCodexConfig = "cli_auth_credentials_store = \"file\"\n"

func accountConnectRemoveOwn(dir, provider string) {
	if provider != "codex" {
		return
	}
	path := filepath.Join(dir, "config.toml")
	if b, err := os.ReadFile(path); err == nil && string(b) == accountConnectCodexConfig {
		os.Remove(path)
	}
}

func accountConnectCompare(ctx context.Context, dir string, added accounts.Entry, d accountConnectDeps) (same []string, unchecked int, compared bool) {
	if d.check == nil || added.Provider != "claude-code" {
		return nil, 0, false
	}
	_ = d.check(ctx, dir, added.ID)
	f, err := accounts.Load(dir)
	if err != nil {
		return nil, 0, false
	}
	logins, _ := accounts.LoadLogins(dir)
	mine := logins[added.ID].Last.Fingerprint
	if mine == "" {
		return nil, 0, false
	}
	for _, other := range f.Entries {
		if other.ID == added.ID || other.Provider != added.Provider {
			continue
		}
		if logins[other.ID].Last.Fingerprint == "" {
			_ = d.check(ctx, dir, other.ID)
			if again, err := accounts.LoadLogins(dir); err == nil {
				logins = again
			}
		}
		switch logins[other.ID].Last.Fingerprint {
		case "":
			unchecked++
		case mine:
			same = append(same, other.Label)
		}
	}
	return same, unchecked, true
}

func quotedList(labels []string) string {
	q := make([]string, len(labels))
	for i, l := range labels {
		q[i] = fmt.Sprintf("%q", l)
	}
	if len(q) < 2 {
		return strings.Join(q, "")
	}
	return strings.Join(q[:len(q)-1], ", ") + " and " + q[len(q)-1]
}

func accountUses(catalogDir, id string) (uses []string, complete bool) {
	dir, err := registryDirectory("")
	if err != nil {
		return nil, false
	}
	return accountUsesIn(dir, catalogDir, id)
}

func accountUsesIn(dir, catalogDir, id string) (uses []string, complete bool) {
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return nil, true
	}
	reg, err := registry.Load(dir)
	if err != nil {
		return nil, false
	}
	complete = true
	for _, loop := range reg.Entries {
		cfg, err := config.Load(loop.ConfigPath)
		if err != nil {
			complete = false
			continue
		}
		results, _ := routeAccountChecks(cfg, catalogDir)
		for _, r := range results {
			if r.Account == id {
				uses = append(uses, fmt.Sprintf("loop %s, route %s", loop.Loop, r.ID))
			}
		}
		if w, err := state.LoadUsageWatchSetting(loop.StateDir); err == nil && w != nil && w.Account == id {
			uses = append(uses, fmt.Sprintf("loop %s, usage watch", loop.Loop))
		}
	}
	return uses, complete
}

func accountsDisconnect(e env, dir, id, label string, force, asJSON bool, uses func(catalogDir, id string) ([]string, bool)) int {
	if (id == "") == (label == "") {
		e.errf("accounts disconnect: name the account with --id or with --label")
		return exitUsage
	}
	find := func(f *accounts.File) int {
		at := -1
		for i, x := range f.Entries {
			if x.ID == id || (label != "" && strings.EqualFold(x.Label, label)) {
				if at >= 0 {
					return -1
				}
				at = i
			}
		}
		return at
	}
	catalog, err := accounts.Load(dir)
	at := -1
	if err == nil {
		at = find(&catalog)
	}
	if at < 0 {
		e.errf("accounts disconnect: no single account has that id or label; nothing was changed")
		return exitFailed
	}
	target := catalog.Entries[at]
	if !force {
		used, complete := uses(dir, target.ID)
		if len(used) > 0 {
			e.errf("accounts disconnect: %q is used by loops registered on this computer: %s. Nothing was changed. Change those first, or pass --force to disconnect it anyway.", target.Label, strings.Join(used, "; "))
			return exitFailed
		}
		if !complete {
			e.errf("accounts disconnect: could not read every loop registered on this computer to see whether one uses %q. Nothing was changed. Pass --force to disconnect it anyway.", target.Label)
			return exitFailed
		}
	}
	var removed accounts.Entry
	err = accounts.Update(dir, func(f *accounts.File) error {
		at := find(f)
		if at < 0 || f.Entries[at].ID != target.ID {
			return accounts.ErrChanged
		}
		removed = f.Entries[at]
		f.Entries = append(f.Entries[:at:at], f.Entries[at+1:]...)
		return nil
	})
	if err != nil {
		e.errf("accounts disconnect: the catalog changed meanwhile; nothing was changed")
		return exitFailed
	}
	if asJSON {
		out := accountConnectResult{SchemaVersion: 1, State: "disconnected", ID: removed.ID, Label: removed.Label, Provider: removed.Provider}
		if json.NewEncoder(e.stdout).Encode(out) != nil {
			return exitFailed
		}
		return exitOK
	}
	fmt.Fprintf(e.stdout, "Disconnected %q (%s). looptender no longer lists or uses it.\n", removed.Label, removed.Provider)
	switch signOut := accountSignOutCommand(removed); {
	case removed.Mode != "explicit_directory":
		fmt.Fprintln(e.stdout, "It was this computer's own login for that provider, which other sessions use. It is still signed in, and no sign-out command is shown: signing it out would sign those sessions out too.")
	case signOut != "":
		fmt.Fprintf(e.stdout, "Its login was not signed out and its directory was not removed. To sign it out yourself:\n  %s\n", signOut)
	case removed.Directory != "":
		fmt.Fprintf(e.stdout, "Its login was not signed out and its directory was not removed: it is still signed in under %s. looptender knows no sign-out command for it; use the provider's own tool.\n", envSetting(accountDirectoryVariable(removed.Provider), removed.Directory))
	}
	if force {
		fmt.Fprintln(e.stdout, "A loop that names this account still names it; `looptender doctor` reports such a route.")
	}
	return exitOK
}

func accountSignOutCommand(e accounts.Entry) string {
	variable, command := "", ""
	switch e.Provider {
	case "claude-code":
		variable, command = "CLAUDE_CONFIG_DIR", "claude auth logout"
	case "codex":
		variable, command = "CODEX_HOME", "codex logout"
	default:
		return ""
	}
	if e.Mode != "explicit_directory" || e.Directory == "" {
		return ""
	}
	return envCommand(command, shellline.Var{Name: variable, Value: e.Directory})
}

func accountDirectoryVariable(provider string) string {
	switch provider {
	case "codex":
		return "CODEX_HOME"
	case "cursor":
		return "GROK_HOME"
	}
	return "CLAUDE_CONFIG_DIR"
}
