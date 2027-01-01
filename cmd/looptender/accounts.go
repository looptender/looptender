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
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/userdir"
	"github.com/looptender/looptender/internal/winbatch"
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
	return registryDirectory(path)
}
func accountsCommand(e env, args []string, run accountRun) int {
	if len(args) == 0 {
		e.errf("usage: accounts list|add|update|remove|check|usage|use|usage-polling|connect|disconnect|order|default-login|clear-restriction|narrow-restriction|clear-hold [flags]")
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
	billingFlag := fs.String("billing", "", "add, update: subscription (default), metered or local; metered and local need a Claude Code account directory")
	keySource := fs.String("key-source", "", "add, update: where the agent program finds a metered account's key: tool_store or keychain_helper; never the key itself")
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
	clearDefault := fs.Bool("clear", false, "default-login: stop treating the marked account as this computer's default Claude Code login")
	heldAccount := fs.String("account", "", "clear-hold, narrow-restriction: catalog ID of the account, as looptender status prints it")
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
			((op == "add" || op == "update") && (k == "label" || k == "provider" || k == "selection" || k == "cli" || k == "account-dir" || k == "workdir" || k == "billing" || k == "key-source" || (op == "update" && k == "expect"))) ||
			(op == "remove" && k == "revision") ||
			(op == "usage-polling" && (k == "enable" || k == "disable" || k == "default")) ||
			(op == "connect" && (k == "label" || k == "provider" || k == "cli" || k == "workdir" || k == "like")) ||
			(op == "disconnect" && (k == "label" || k == "id" || k == "force")) ||
			(op == "order" && (k == "id" || k == "set" || k == "move" || k == "reset")) ||
			(op == "default-login" && k == "clear") ||
			(op == "clear-restriction" && k == "provider") ||
			(op == "narrow-restriction" && (k == "provider" || k == "account")) ||
			(op == "clear-hold" && k == "account")
		if !allowed {
			e.errf("accounts: flag not allowed for this operation")
			return exitUsage
		}
	}
	if op != "list" && op != "add" && op != "update" && op != "remove" && op != "check" && op != "usage" && op != "use" && op != "usage-polling" && op != "connect" && op != "disconnect" && op != "order" && op != "default-login" && op != "clear-restriction" && op != "narrow-restriction" && op != "clear-hold" {
		return exitUsage
	}
	path, err := accountsDirectory(*dir)
	if err != nil {
		e.errf("accounts: private catalog directory unavailable")
		return exitFailed
	}
	if op == "clear-restriction" {
		return accountsClearRestrictionCommand(e, path, *provider, *asJSON)
	}
	if op == "narrow-restriction" {
		return accountsNarrowRestrictionCommand(e, path, *provider, *heldAccount, supplied["account"], *asJSON)
	}
	if op == "clear-hold" {
		return accountsClearHoldCommand(e, path, *heldAccount, *asJSON)
	}
	if op == "use" {
		return accountsUseCommand(e, path, *regDir, *asJSON, time.Now().UTC())
	}
	if op == "default-login" {
		return accountsDefaultLoginCommand(e, path, *clearDefault, *asJSON)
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
	schemaBefore := accounts.BillingSchema
	switch op {
	case "list":
	case "add", "update":
		if msg := accountSelectionProblem(*provider, *label, mode, supplied["selection"]); msg != "" {
			e.errf("accounts: %s", msg)
			return exitUsage
		}
		selected := accounts.Entry{Label: *label, Provider: *provider, Mode: *mode, Billing: billingOf(*billingFlag), KeySource: *keySource}
		if msg := accounts.BillingProblem(selected); op == "add" && msg != "" {
			e.errf("accounts: %s", msg)
			return exitUsage
		}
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
			if _, launcher := accounts.LauncherTarget(*provider, selected.CLI); err == nil && !launcher {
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
		} else if *provider == "cursor" && *mode == "explicit_directory" {
			if *cli != "" || *workdir != "" || *accountDir == "" {
				e.errf("accounts: a cursor account directory takes --account-dir naming its GROK_HOME, and no --cli or --workdir")
				return exitUsage
			}
			selected.Directory, err = existingDirectory(*accountDir)
			if err != nil {
				e.errf("accounts: selected account directory unavailable")
				return exitFailed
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
			schemaBefore = f.SchemaVersion
			if op == "update" {
				old := accounts.Find(f, *id)
				if old == nil || *expect == "" || old.Revision != *expect {
					return accounts.ErrChanged
				}
				selected = accounts.Revise(*f, *old, selected, caller, now, effective)
				if supplied["billing"] {
					selected.Billing = billingOf(*billingFlag)
					if selected.Billing == "" && !supplied["key-source"] {
						selected.KeySource = ""
					}
				}
				if supplied["key-source"] {
					selected.KeySource = *keySource
				}
				if msg := accounts.BillingProblem(selected); msg != "" {
					return errAccountBilling{msg}
				}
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
		} else if errors.Is(err, accounts.ErrDefaultLoginMarked) {
			e.errf("accounts: another Claude Code account is marked as this computer's default login, so an account for the default login (inherited, or a folder at ~/.claude) would list that subscription twice; nothing changed. To add it anyway, clear the mark first with looptender accounts default-login --clear")
		} else if b := (errAccountBilling{}); errors.As(err, &b) {
			e.errf("accounts: %s; nothing changed", b.text)
		} else if errors.Is(err, errAccountCatalogFull) {
			e.errf("accounts: the catalog already holds %d accounts; remove one first", accounts.MaxEntries)
		} else if op == "add" || op == "update" {
			e.errf("accounts: the private catalog could not be read or would not accept this entry; nothing changed. Check that the catalog directory is private to you and run looptender accounts list")
		} else {
			e.errf("accounts: catalog or selected operation unavailable")
		}
		return exitFailed
	}
	if (op == "add" || op == "update") && schemaBefore < accounts.BillingSchema && catalogSchema(path) >= accounts.BillingSchema {
		e.errf("%s", billingSchemaNotice(routerServiceProgram()))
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
			line := strings.TrimSpace(c.Status.Text + " " + c.Status.ActionText)
			if c.Status.State == accounts.StatusNeedsReview && accountHoldsForPanel(catalog, c.ID) {
				line = "Holds in the panel's environment; only this terminal's environment differs from the recorded one (an agent session sets its own CLAUDE_ and other variables). No review is needed: check it from the panel or a plain terminal."
			}
			if line != "" {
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
func accountHoldsForPanel(f accounts.File, id string) bool {
	entry := accounts.Find(&f, id)
	if entry == nil {
		return false
	}
	_, bound := accounts.Bound(f, *entry, panelServerEnvironment())
	return bound
}

func accountCheck(ctx context.Context, dir, id, caller string, run accountRun, now time.Time) error {
	return accountCheckWithEnv(ctx, dir, id, caller, run, os.Environ, now)
}

func accountCheckWithEnv(ctx context.Context, dir, id, caller string, run accountRun, getEnv func() []string, now time.Time) error {
	_, err := accountCheckRun(ctx, dir, id, caller, run, getEnv, now)
	return err
}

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
	f, err = accounts.Load(dir)
	if err != nil {
		return "", err
	}
	current := accounts.Find(&f, id)
	if current == nil || current.Revision != selected.Revision {
		return "", accounts.ErrChanged
	}
	effective := getEnv()
	program := accounts.ProgramPath(selected)
	before, _ := snapshot.Stat(program)
	fingerprint := ""
	o := accounts.Observation{Revision: selected.Revision, Context: selected.Context, At: now, Auth: "unavailable", Caller: caller}
	bound, accepted := accounts.Bound(f, selected, effective)
	if !accountContextExists(selected) || !accepted {
		o.Reason = "context_changed"
	} else if selected.Provider == "cursor" && selected.Mode == "explicit_directory" {
		o.Context = bound
		o.Reason = "not_checked"
	} else if selected.Provider == "cursor" {
		o.Context = bound
		o, executable = accountCursorCheck(ctx, o, run, accounts.ExecutionEnvironment(selected, effective))
	} else if selected.Provider != "claude-code" && selected.Provider != "codex" {
		o.Reason = "unsupported"
		o.Context = bound
	} else {
		o.Context = bound
		effective = accounts.ExecutionEnvironment(selected, effective)
		call := func(args ...string) ([]byte, error) {
			c, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			return run(c, program, args, effective, selected.Workdir)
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
			if before != nil && !accountProgramUnchanged(*e, program, before) {
				return accounts.ErrChanged
			}
		}
		if o.Context != e.Context {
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
		_ = accounts.RecordLogin(dir, id, fingerprint, now)
	}
	return executable, err
}

func accountProgramUnchanged(e accounts.Entry, program string, before os.FileInfo) bool {
	after, err := snapshot.Stat(program)
	return err == nil && accounts.ProgramPath(e) == program && os.SameFile(before, after) && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime()) && before.Mode() == after.Mode()
}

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
	winbatch.Quote(cmd)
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
	program := accounts.ProgramPath(e)
	cli, err := filepath.EvalSymlinks(program)
	if err != nil || cli != program {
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

const limitAccountCheckSpacing = time.Hour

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

var errAccountCatalogFull = errors.New("accounts: catalog full")

func accountSelectionProblem(provider, label string, mode *string, selectionGiven bool) string {
	switch provider {
	case "claude-code", "codex", "antigravity", "cursor", "bb", "other":
	case "":
		return "--provider is required: claude-code, codex, antigravity, cursor, bb or other"
	default:
		return "--provider must be claude-code, codex, antigravity, cursor, bb or other"
	}
	if !accounts.Text(label, 120) {
		return "--label is required. Use up to 120 UTF-8 bytes without control characters."
	}
	switch *mode {
	case "inherited", "explicit_directory", "externally_managed":
	default:
		return "--selection must be inherited, explicit_directory or externally_managed"
	}
	switch provider {
	case "cursor":
		if !selectionGiven {
			*mode = "externally_managed"
		}
		if *mode != "externally_managed" && *mode != "explicit_directory" {
			return "--selection must be externally_managed for cursor, or explicit_directory with --account-dir naming a GROK_HOME: Grok Build's sign-in is managed outside looptender"
		}
	case "bb", "other":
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

func billingOf(flag string) string {
	if flag == "subscription" {
		return ""
	}
	return flag
}

type errAccountBilling struct{ text string }

func (e errAccountBilling) Error() string { return e.text }

func catalogSchema(dir string) int {
	f, err := accounts.Load(dir)
	if err != nil {
		return 0
	}
	return f.SchemaVersion
}

func billingSchemaNotice(service string) string {
	text := "notice: the accounts catalog is now schema 5 because an entry is metered or local. A Looptender build before this one cannot read it: its accounts list reports the catalog unavailable, and its account router will not start on it (a router already running stops at its next restart). The router's build cannot be read from its recorded state, so nothing was refused."
	if service != "" {
		text += " The router service runs " + service + ", not this program; if that is an older build, restart the router on this build."
	}
	return text + " To go back, see \"Catalog schema 5\" in docs/accounts.md."
}
