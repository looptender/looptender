package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/userdir"
)

type accountRun func(context.Context, string, []string, []string, string) ([]byte, error)

func accountsDirectory(path string) (string, error) {
	if path == "" {
		var err error
		path, err = userdir.Config("accounts")
		if err != nil {
			return "", accounts.ErrInvalid
		}
	}
	return registryDirectory(path) // same resolved ancestry/checkout/privacy guards
}
func accountsCommand(e env, args []string, run accountRun) int {
	if len(args) == 0 {
		e.errf("usage: accounts list|add|update|remove|check|usage|use|usage-polling|connect|disconnect|order [flags]")
		return exitUsage
	}
	op := args[0]
	if op == "usage-worker" {
		return accountsUsageWorkerCommand(e, args[1:], os.Stdin)
	}
	fs := flag.NewFlagSet("accounts "+op, flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	dir := fs.String("directory", "", "private catalog directory")
	regDir := fs.String("registry", "", "use: private registry directory")
	id := fs.String("id", "", "selected connection ID")
	label := fs.String("label", "", "owner-selected account label")
	provider := fs.String("provider", "", "claude-code, codex, antigravity, cursor, bb or other")
	mode := fs.String("selection", "inherited", "inherited, explicit_directory or externally_managed")
	cli := fs.String("cli", "", "selected provider executable")
	accountDir := fs.String("account-dir", "", "existing selected account directory; never copied")
	workdir := fs.String("workdir", "", "selected working directory")
	expect := fs.String("expect", "", "required current revision for update")
	expectRevision := fs.String("revision", "", "expected current revision for remove")
	asJSON := fs.Bool("json", false, "print minimized structured result")
	enablePolling := fs.Bool("enable", false, "usage-polling: authorize bounded automatic model-free usage reads")
	disablePolling := fs.Bool("disable", false, "usage-polling: revoke automatic usage reads")
	defaultPolling := fs.String("default", "", "usage-polling: on or off, usage updates by default for this device's connected accounts")
	like := fs.String("like", "", "connect: take the executable and working directory from this entry")
	force := fs.Bool("force", false, "disconnect: even when a loop names the account")
	orderSet := fs.String("set", "", "order: catalog IDs or handles, comma-separated, in the order to show them")
	orderMove := fs.String("move", "", "order: move --id up, down, first or last")
	orderReset := fs.Bool("reset", false, "order: forget the saved order")
	if err := fs.Parse(args[1:]); err != nil {
		return exitUsage
	}
	if fs.NArg() != 0 {
		return exitUsage
	}
	supplied := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { supplied[f.Name] = true })
	for k := range supplied {
		allowed := k == "directory" || k == "json" || ((op == "check" || op == "update" || op == "usage" || op == "usage-polling" || op == "remove") && k == "id") ||
			(op == "use" && k == "registry") ||
			((op == "add" || op == "update") && (k == "label" || k == "provider" || k == "selection" || k == "cli" || k == "account-dir" || k == "workdir" || (op == "update" && k == "expect"))) ||
			(op == "remove" && k == "revision") ||
			(op == "usage-polling" && (k == "enable" || k == "disable" || k == "default")) ||
			(op == "connect" && (k == "label" || k == "provider" || k == "cli" || k == "workdir" || k == "like")) ||
			(op == "disconnect" && (k == "label" || k == "id" || k == "force")) ||
			(op == "order" && (k == "id" || k == "set" || k == "move" || k == "reset"))
		if !allowed {
			e.errf("accounts: flag not allowed for this operation")
			return exitUsage
		}
	}
	if op != "list" && op != "add" && op != "update" && op != "remove" && op != "check" && op != "usage" && op != "use" && op != "usage-polling" && op != "connect" && op != "disconnect" && op != "order" {
		return exitUsage
	}
	path, err := accountsDirectory(*dir)
	if err != nil {
		e.errf("accounts: private catalog directory unavailable")
		return exitFailed
	}
	if op == "use" {
		return accountsUseCommand(e, path, *regDir, *asJSON, time.Now().UTC())
	}
	if op == "order" {
		return accountsOrder(e, path, *orderSet, *id, *orderMove, *orderReset, *asJSON)
	}
	if op == "usage-polling" {
		if *id == "" {
			return accountUsageDeviceCommand(e, path, *defaultPolling, *enablePolling || *disablePolling, *asJSON)
		}
		if *defaultPolling != "" {
			e.errf("accounts usage-polling: --default is the device's setting and takes no --id")
			return exitUsage
		}
		return accountUsagePollingCommand(e, path, *id, *enablePolling, *disablePolling, *asJSON)
	}
	if op == "usage" {
		return accountsUsage(e, path, *id, *asJSON)
	}
	if op == "connect" {
		return accountsConnect(e, path, accountConnectOptions{provider: *provider, label: *label, like: *like, cli: *cli, workdir: *workdir, asJSON: *asJSON}, accountConnectDefaults())
	}
	if op == "disconnect" {
		return accountsDisconnect(e, path, *id, *label, *force, *asJSON, accountUses)
	}
	if op == "remove" {
		return accountsRemove(e, path, *id, *expectRevision, *asJSON, accountUses)
	}
	now := time.Now().UTC()
	caller := os.Getenv("BB_THREAD_ID")
	effective := os.Environ()
	if len(caller) > 160 {
		e.errf("accounts: caller identity unavailable")
		return exitFailed
	}
	var resultID, revision, checkedWith string
	switch op {
	case "list":
	case "add", "update":
		if msg := accountSelectionProblem(*provider, *label, mode, supplied["selection"]); msg != "" {
			e.errf("accounts: %s", msg)
			return exitUsage
		}
		selected := accounts.Entry{Label: *label, Provider: *provider, Mode: *mode}
		if *provider == "claude-code" || *provider == "codex" || *provider == "antigravity" {
			if *provider == "antigravity" && *mode == "explicit_directory" {
				e.errf("accounts: explicit_directory is not supported for antigravity")
				return exitUsage
			}
			name := *cli
			if name == "" {
				switch *provider {
				case "codex":
					name = "codex"
				case "antigravity":
					name = "agy"
				default:
					name = "claude"
				}
			}
			resolved, lookup := exec.LookPath(name)
			if lookup != nil {
				e.errf("accounts: selected executable unavailable")
				return exitFailed
			}
			selected.CLI, err = filepath.Abs(resolved)
			if err == nil {
				selected.CLI, err = filepath.EvalSymlinks(selected.CLI)
			}
			if err != nil {
				e.errf("accounts: selected executable unavailable")
				return exitFailed
			}
			wd := *workdir
			if wd == "" {
				wd, err = os.Getwd()
			}
			if err == nil {
				selected.Workdir, err = existingDirectory(wd)
			}
			if err != nil {
				e.errf("accounts: selected working directory unavailable")
				return exitFailed
			}
			if *mode == "explicit_directory" {
				selected.Directory, err = existingDirectory(*accountDir)
				if err != nil {
					e.errf("accounts: selected account directory unavailable")
					return exitFailed
				}
			}
			if *mode != "explicit_directory" && *accountDir != "" {
				return exitUsage
			}
		} else {
			for _, f := range []struct {
				name, value string
			}{
				{"--cli", *cli},
				{"--workdir", *workdir},
				{"--account-dir", *accountDir},
			} {
				if f.value != "" {
					e.errf("accounts: %s cannot be used with %s: externally_managed entries take no executable or directory", f.name, *provider)
					return exitUsage
				}
			}
		}
		err = accounts.Update(path, func(f *accounts.File) error {
			if op == "update" {
				old := accounts.Find(f, *id)
				if old == nil || *expect == "" || old.Revision != *expect {
					return accounts.ErrChanged
				}
				selected = accounts.Revise(*f, *old, selected, caller, now, effective)
				*old = selected
			} else {
				if len(f.Entries) >= accounts.MaxEntries {
					return errAccountCatalogFull
				}
				selected = accounts.NewEntry(*f, selected, caller, now, effective)
				f.Entries = append(f.Entries, selected)
			}
			resultID, revision = selected.ID, selected.Revision
			return nil
		})
		if home, herr := os.UserHomeDir(); err == nil && herr == nil && accountExplicitIsDefault(selected, home) {
			e.errf("warning: %s. %s", accountDefaultDirWarning, accountDefaultDirFix)
		}
	case "check":
		checkedWith, err = accountCheckRun(e.ctx, path, *id, caller, run, os.Environ, now)
	}
	if err != nil {
		if errors.Is(err, lock.ErrHeld) {
			e.errf("accounts: operation already running")
			return exitSkipped
		}
		if errors.Is(err, accounts.ErrChanged) {
			e.errf("accounts: selection or context changed; review again")
		} else if errors.Is(err, errAccountCatalogFull) {
			e.errf("accounts: the catalog already holds %d accounts; remove one first", accounts.MaxEntries)
		} else if op == "add" || op == "update" {
			e.errf("accounts: the private catalog could not be read or would not accept this entry; nothing changed. Check that the catalog directory is private to you and run looptender accounts list")
		} else {
			e.errf("accounts: catalog or selected operation unavailable")
		}
		return exitFailed
	}
	view := accounts.ReadView(path, time.Now().UTC())
	if !view.Complete {
		e.errf("accounts: catalog unavailable")
		return exitFailed
	}
	revisions := map[string]string{}
	catalog, loadErr := accounts.Load(path)
	if loadErr != nil {
		e.errf("accounts: catalog unavailable")
		return exitFailed
	}
	for _, selected := range catalog.Entries {
		revisions[selected.ID] = selected.Revision
	}
	if *asJSON {
		out := struct {
			Revisions     map[string]string `json:"revisions"`
			SchemaVersion int               `json:"schemaVersion"`
			ID            string            `json:"id,omitempty"`
			Revision      string            `json:"revision,omitempty"`
			Executable    string            `json:"executable,omitempty"`
			Accounts      accounts.View     `json:"accounts"`
		}{revisions, 1, resultID, revision, checkedWith, view}
		if json.NewEncoder(e.stdout).Encode(out) != nil {
			return exitFailed
		}
	} else {
		if resultID != "" {
			fmt.Fprintf(e.stdout, "Selected account %s; revision %s.\n", resultID, revision)
		}
		for _, c := range view.Cards {
			fmt.Fprintf(e.stdout, "%s  %s  %s  %s  revision %s\n", c.ID, c.Label, c.Provider, c.Auth.State, revisions[c.ID])
			if line := strings.TrimSpace(c.Status.Text + " " + c.Status.ActionText); line != "" {
				fmt.Fprintf(e.stdout, "    %s\n", line)
			}
		}
		if checkedWith != "" {
			fmt.Fprintf(e.stdout, "Checked with %s, found on PATH.\n", checkedWith)
		}
		fmt.Fprintln(e.stdout, "Selection and login reports do not verify identity, quota or model access. No route or loop was changed.")
	}
	return exitOK
}
func accountCheck(ctx context.Context, dir, id, caller string, run accountRun, now time.Time) error {
	return accountCheckWithEnv(ctx, dir, id, caller, run, os.Environ, now)
}

func accountCheckWithEnv(ctx context.Context, dir, id, caller string, run accountRun, getEnv func() []string, now time.Time) error {
	_, err := accountCheckRun(ctx, dir, id, caller, run, getEnv, now)
	return err
}

// accountCheckRun is accountCheckWithEnv that also returns the executable it
// ran when that was found at check time rather than selected (Cursor), so the
// command can say which one it was. The path is printed, never stored.
func accountCheckRun(ctx context.Context, dir, id, caller string, run accountRun, getEnv func() []string, now time.Time) (executable string, err error) {
	defer func() {
		if err != nil {
			executable = ""
		}
	}()
	if getEnv == nil {
		getEnv = os.Environ
	}
	f, err := accounts.Load(dir)
	if err != nil {
		return "", err
	}
	found := accounts.Find(&f, id)
	if found == nil {
		return "", accounts.ErrInvalid
	}
	selected := *found
	guard, err := accounts.CheckGuard(dir, id)
	if err != nil {
		return "", err
	}
	defer guard.Release()
	// Re-read after acquiring the selection check guard.
	f, err = accounts.Load(dir)
	if err != nil {
		return "", err
	}
	current := accounts.Find(&f, id)
	if current == nil || current.Revision != selected.Revision {
		return "", accounts.ErrChanged
	}
	effective := getEnv()
	fingerprint := ""
	o := accounts.Observation{Revision: selected.Revision, Context: selected.Context, At: now, Auth: "unavailable", Caller: caller}
	bound, accepted := accounts.Bound(f, selected, effective)
	if !accountContextExists(selected) || !accepted {
		o.Reason = "context_changed"
	} else if selected.Provider == "cursor" {
		// Externally managed: nothing was selected, so the agent command is
		// found on PATH now and named in the command's output.
		o.Context = bound
		o, executable = accountCursorCheck(ctx, o, run, accounts.ExecutionEnvironment(selected, effective))
	} else if selected.Provider != "claude-code" && selected.Provider != "codex" {
		// No CLI is asked, but the accepted binding is still recorded in
		// place of an earlier definition's (accounts.Bound).
		o.Reason = "unsupported"
		o.Context = bound
	} else {
		// Recorded under the current definition; this replaces a binding
		// recorded by an earlier build (accounts.Bound).
		o.Context = bound
		effective = accounts.ExecutionEnvironment(selected, effective)
		call := func(args ...string) ([]byte, error) {
			c, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			return run(c, selected.CLI, args, effective, selected.Workdir)
		}
		raw, callErr := call("--version")
		adapter := "claude"
		if selected.Provider == "codex" {
			adapter = "codex"
		}
		v := doctorAgentVersion(adapter, raw)
		if callErr != nil || v == "" {
			o.Reason = "version_unavailable"
			if errors.Is(callErr, context.DeadlineExceeded) {
				o.Reason = "timeout"
			}
			if errors.Is(callErr, context.Canceled) {
				o.Reason = "cancelled"
			}
		} else {
			o.Version = v
			if selected.Provider == "claude-code" {
				raw, callErr = call("auth", "status", "--json")
				if callErr == nil {
					fingerprint = accounts.LoginFingerprint(f, selected.Provider, claudeLoginIdentity(raw))
				}
			} else {
				raw, callErr = call("login", "status")
			}
			o = accountLogin(selected, o, raw, callErr)
			if selected.Provider == "codex" && o.Auth == "reported_present" {
				raw, callErr = call("app-server")
				o.Plan, o.PlanReason = accountCodexPlan(raw, callErr)
				if o.Plan != "" {
					o.PlanAt = &now
				} else if (o.PlanReason == "timeout" || o.PlanReason == "cancelled" || o.PlanReason == "status_unavailable") && selected.Last != nil && selected.Last.Plan != "" {
					o.Plan, o.PlanAt = selected.Last.Plan, selected.Last.PlanAt
					if o.PlanAt == nil {
						o.PlanAt = &selected.Last.At
					}
				}
			}
		}
	}
	err = accounts.Update(dir, func(latest *accounts.File) error {
		e := accounts.Find(latest, id)
		if e == nil || e.Revision != selected.Revision || e.Context != selected.Context {
			return accounts.ErrChanged
		}
		if o.Reason != "context_changed" {
			if now, ok := accounts.Bound(*latest, *e, getEnv()); !accountContextExists(*e) || !ok || now != o.Context {
				return accounts.ErrChanged
			}
		}
		if o.Context != e.Context {
			// One-time rebinding of an earlier build's digest. The previous
			// observation belongs to the same accepted context.
			e.Context = o.Context
			if e.Last != nil {
				last := *e.Last
				last.Context = o.Context
				e.Last = &last
			}
		}
		e.Attempt = &o
		if o.Auth == "reported_present" || o.Auth == "reported_absent" {
			e.Last = &o
		}
		return nil
	})
	if err == nil && fingerprint != "" && o.Auth == "reported_present" {
		// Best effort: the check itself is recorded either way.
		_ = accounts.RecordLogin(dir, id, fingerprint, now)
	}
	return executable, err
}

// claudeLoginIdentity is the account identity in claude auth status
// --json, for a fingerprint only: it is never stored, printed or compared
// outside accounts.LoginFingerprint. "" when it is not logged in or names
// no account.
func claudeLoginIdentity(raw []byte) string {
	var s struct {
		LoggedIn *bool `json:"loggedIn"`
		Email    any   `json:"email"`
		OrgID    any   `json:"orgId"`
		OrgUUID  any   `json:"orgUuid"`
	}
	if json.Unmarshal(raw, &s) != nil || s.LoggedIn == nil || !*s.LoggedIn {
		return ""
	}
	email, _ := s.Email.(string)
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return ""
	}
	org, _ := s.OrgID.(string)
	if org == "" {
		org, _ = s.OrgUUID.(string)
	}
	return email + "\n" + strings.TrimSpace(org)
}
func accountLogin(e accounts.Entry, o accounts.Observation, raw []byte, err error) accounts.Observation {
	if errors.Is(err, context.DeadlineExceeded) {
		o.Reason = "timeout"
		return o
	}
	if errors.Is(err, context.Canceled) {
		o.Reason = "cancelled"
		return o
	}
	r := doctorReport{}
	if e.Provider == "claude-code" {
		doctorClaudeLogin(&r, "login", raw, err)
	} else {
		doctorCodexLogin(&r, "login", err)
	}
	if len(r.Checks) != 1 {
		o.Reason = "status_unavailable"
		return o
	}
	switch r.Checks[0].Status {
	case "ok":
		o.Auth = "reported_present"
	case "warning":
		o.Auth = "reported_absent"
	default:
		o.Reason = "status_unavailable"
		return o
	}
	// Only the reviewed broad subscription tokens are retained. Unknown strings,
	// account identities and every other provider field are discarded.
	if e.Provider == "claude-code" && o.Auth == "reported_present" {
		var x struct {
			SubscriptionType string `json:"subscriptionType"`
		}
		if json.Unmarshal(raw, &x) == nil {
			switch x.SubscriptionType {
			case "max", "pro", "team", "enterprise", "free":
				o.Plan = x.SubscriptionType
			}
		}
	}
	return o
}
func accountExec(ctx context.Context, cli string, args []string, env []string, workdir string) ([]byte, error) {
	if len(args) == 1 && args[0] == "app-server" {
		return accountCodexRead(ctx, cli, env, workdir)
	}
	cmd := exec.CommandContext(ctx, cli, args...)
	cmd.Env = env
	cmd.Dir = workdir
	cmd.WaitDelay = time.Second
	b := &doctorBuffer{remaining: 64 * 1024}
	cmd.Stdout = b
	cmd.Stderr = io.Discard
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if b.exceeded {
		return nil, errors.New("output_limit")
	}
	return bytes.Clone(b.Bytes()), err
}

func accountContextExists(e accounts.Entry) bool {
	if e.Provider != "claude-code" && e.Provider != "codex" && e.Provider != "antigravity" {
		return true
	}
	cli, err := filepath.EvalSymlinks(e.CLI)
	if err != nil || cli != e.CLI {
		return false
	}
	work, err := existingDirectory(e.Workdir)
	if err != nil || work != e.Workdir {
		return false
	}
	if e.Mode == "explicit_directory" {
		dir, err := existingDirectory(e.Directory)
		return err == nil && dir == e.Directory
	}
	return true
}

// limitAccountCheckSpacing is how long a login fingerprint stays current
// for the check at a usage limit.
const limitAccountCheckSpacing = time.Hour

// tickAccountCheck is a check's login check of the account its route
// states, at a usage limit: the same check as accounts check, at most once
// an hour per account. Its result is only the catalog's own record.
func tickAccountCheck(ctx context.Context, id string) {
	dir, err := accountsDirectory(limitAccountsDir)
	if err != nil {
		return
	}
	f, err := accounts.Load(dir)
	if err != nil {
		return
	}
	e := accounts.Find(&f, id)
	if e == nil || e.Provider != "claude-code" || (e.Attempt != nil && time.Since(e.Attempt.At) < limitAccountCheckSpacing) {
		return
	}
	_ = accountCheck(ctx, dir, id, "", limitAccountRun, time.Now().UTC())
}

// limitAccountsDir and limitAccountRun are the catalog and the command
// runner of the check at a limit; tests replace them.
var (
	limitAccountsDir string
	limitAccountRun  accountRun = accountExec
)

type accountRemoveOut struct {
	SchemaVersion      int               `json:"schemaVersion"`
	Removed            bool              `json:"removed"`
	ID                 string            `json:"id"`
	Label              string            `json:"label"`
	Provider           string            `json:"provider"`
	References         []string          `json:"references,omitempty"`
	ReferencesComplete bool              `json:"referencesComplete"`
	Revisions          map[string]string `json:"revisions"`
	Accounts           accounts.View     `json:"accounts"`
}

// accountsRemove deletes only the selected entry from accounts.json, leaving
// provider credentials, logins, and directories on disk untouched, and reports
// any registered loop references so callers can update or verify routes.
func accountsRemove(e env, dir, id, expectedRevision string, asJSON bool, uses func(catalogDir, id string) ([]string, bool)) int {
	if strings.TrimSpace(id) == "" {
		e.errf("accounts remove: name the account with --id")
		return exitUsage
	}
	catalog, err := accounts.Load(dir)
	if err != nil || accounts.Find(&catalog, id) == nil {
		e.errf("accounts remove: account not found; nothing was changed")
		return exitFailed
	}
	guard, err := accounts.CheckGuard(dir, id)
	if err != nil {
		if errors.Is(err, lock.ErrHeld) {
			e.errf("accounts remove: operation already running")
			return exitSkipped
		}
		e.errf("accounts remove: catalog unavailable")
		return exitFailed
	}
	defer guard.Release()

	removed, err := accounts.Remove(dir, id, expectedRevision)
	if err != nil {
		if errors.Is(err, lock.ErrHeld) {
			e.errf("accounts remove: operation already running")
			return exitSkipped
		}
		if errors.Is(err, accounts.ErrChanged) {
			e.errf("accounts remove: selection or revision changed; review again")
		} else {
			e.errf("accounts remove: catalog unavailable; nothing was changed")
		}
		return exitFailed
	}

	var refs []string
	refsComplete := false
	if uses != nil {
		refs, refsComplete = uses(dir, removed.ID)
	}
	view := accounts.ReadView(dir, time.Now().UTC())
	if !view.Complete {
		e.errf("accounts: catalog unavailable")
		return exitFailed
	}
	revisions := map[string]string{}
	if after, loadErr := accounts.Load(dir); loadErr == nil {
		for _, selected := range after.Entries {
			revisions[selected.ID] = selected.Revision
		}
	}
	if asJSON {
		out := accountRemoveOut{
			SchemaVersion:      1,
			Removed:            true,
			ID:                 removed.ID,
			Label:              removed.Label,
			Provider:           removed.Provider,
			References:         refs,
			ReferencesComplete: refsComplete,
			Revisions:          revisions,
			Accounts:           view,
		}
		if json.NewEncoder(e.stdout).Encode(out) != nil {
			return exitFailed
		}
		return exitOK
	}
	fmt.Fprintf(e.stdout, "Removed %q (%s, %s) from the account catalog.\n", removed.Label, removed.Provider, removed.ID)
	fmt.Fprintln(e.stdout, "Provider credentials, logins, and directories on disk were not touched.")
	if len(refs) > 0 {
		fmt.Fprintf(e.stdout, "Warning: registered loop routes still reference this account: %s. Edit those routes or run `looptender doctor`.\n", strings.Join(refs, "; "))
	} else if !refsComplete {
		fmt.Fprintln(e.stdout, "Warning: could not inspect every registered loop for remaining route references; run `looptender doctor`.")
	}
	return exitOK
}

// errAccountCatalogFull is returned when an add would pass accounts.MaxEntries.
var errAccountCatalogFull = errors.New("accounts: catalog full")

// accountSelectionProblem checks an add or update against the catalog's rules
// before anything is written, so a refusal names the flag to change. For a
// provider whose executable looptender does not run (cursor, bb, other) the
// only valid selection is externally_managed; it is chosen when --selection
// was not given. mode is updated in place.
func accountSelectionProblem(provider, label string, mode *string, selectionGiven bool) string {
	switch provider {
	case "claude-code", "codex", "antigravity", "cursor", "bb", "other":
	case "":
		return "--provider is required: claude-code, codex, antigravity, cursor, bb or other"
	default:
		return "--provider must be claude-code, codex, antigravity, cursor, bb or other"
	}
	if !accounts.Text(label, 120) {
		return "--label is required: at most 120 characters, with no control characters"
	}
	switch *mode {
	case "inherited", "explicit_directory", "externally_managed":
	default:
		return "--selection must be inherited, explicit_directory or externally_managed"
	}
	switch provider {
	case "cursor", "bb", "other":
		if !selectionGiven {
			*mode = "externally_managed"
		}
		if *mode != "externally_managed" {
			return "--selection must be externally_managed for " + provider + ": its sign-in is managed outside looptender"
		}
	default:
		if *mode == "externally_managed" {
			return "--selection externally_managed is only for cursor, bb and other; use inherited or explicit_directory for " + provider
		}
	}
	return ""
}
