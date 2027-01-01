package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/state"
)

const (
	studioActionAccountUseLauncher = "use_current_program"
	studioActionAccountKeepUpdated = "keep_usage_updated"
	studioActionAccountCheck       = "check_sign_in"
)

type dockLauncher struct {
	version     string
	supported   bool
	unsigned    bool
	unchecked   bool
	unversioned bool
}

func studioLauncherName(provider string) (product, command string) {
	switch provider {
	case "claude-code":
		return "Claude Code", "claude"
	case "codex":
		return "Codex", "codex"
	}
	return "", ""
}

func studioLauncherVersion(provider, target string) string {
	if provider == "codex" {
		return accounts.CodexReleaseVersion(target)
	}
	return accounts.ClaudeProgramVersion(target)
}

type studioProgramKey struct {
	path   string
	id     state.FileIdentity
	ctimed int64
}

var studioLauncherSignatures = struct {
	sync.Mutex
	signed map[studioProgramKey]bool
}{signed: map[studioProgramKey]bool{}}

func studioProgramAt(target string) (studioProgramKey, bool) {
	info, err := os.Stat(target)
	if err != nil || !info.Mode().IsRegular() {
		return studioProgramKey{}, false
	}
	id, ok := state.IdentityOf(info)
	return studioProgramKey{path: target, id: id, ctimed: studioFileChangeTime(info)}, ok
}

func studioShownPath(env []string, path string) string {
	if home := envValue(env, "HOME"); filepath.IsAbs(home) {
		if rel, err := filepath.Rel(home, path); err == nil && filepath.IsLocal(rel) {
			return filepath.Join("~", rel)
		}
	}
	return path
}

func studioLauncherSigned(ctx context.Context, target string) (bool, bool) {
	info, err := os.Stat(target)
	if err != nil || !info.Mode().IsRegular() {
		return false, false
	}
	id, identified := state.IdentityOf(info)
	if !identified {
		err := accountClaudeSignature(ctx, target)
		if err != nil && ctx.Err() != nil {
			return false, false
		}
		return err == nil, true
	}
	key := studioProgramKey{path: target, id: id, ctimed: studioFileChangeTime(info)}
	studioLauncherSignatures.Lock()
	signed, known := studioLauncherSignatures.signed[key]
	studioLauncherSignatures.Unlock()
	if known {
		return signed, true
	}
	err = accountClaudeSignature(ctx, target)
	if err != nil && ctx.Err() != nil {
		return false, false
	}
	signed = err == nil
	studioLauncherSignatures.Lock()
	for k := range studioLauncherSignatures.signed {
		if k.path == target {
			delete(studioLauncherSignatures.signed, k)
		}
	}
	studioLauncherSignatures.signed[key] = signed
	studioLauncherSignatures.Unlock()
	return signed, true
}

type studioLauncherReview struct {
	provider string
	revision string
	launcher string
	version  string
	program  studioProgramKey
}

func (r studioLauncherReview) unchanged(env []string) bool {
	launcher, target, ok := studioLauncher(r.provider, env)
	if !ok || launcher != r.launcher {
		return false
	}
	program, ok := studioProgramAt(target)
	return ok && program == r.program
}

func envValue(env []string, key string) string {
	value := ""
	for _, pair := range env {
		if k, v, ok := strings.Cut(pair, "="); ok && k == key {
			value = v
		}
	}
	return value
}

func studioLauncher(provider string, env []string) (launcher, target string, ok bool) {
	_, command := studioLauncherName(provider)
	if command == "" {
		return "", "", false
	}
	var candidates []string
	for _, dir := range filepath.SplitList(envValue(env, "PATH")) {
		if filepath.IsAbs(dir) {
			candidates = append(candidates, filepath.Join(dir, command))
		}
	}
	if home := envValue(env, "HOME"); filepath.IsAbs(home) {
		candidates = append(candidates, filepath.Join(home, ".local", "bin", command))
	}
	if provider == "codex" {
		for _, prefix := range accounts.HomebrewPrefixes {
			candidates = append(candidates, filepath.Join(prefix, "bin", command))
		}
	}
	for _, path := range candidates {
		target, isLauncher := accounts.LauncherTarget(provider, path)
		if !isLauncher {
			continue
		}
		info, err := os.Stat(target)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		return path, target, true
	}
	return "", "", false
}

func studioLauncherOffers(ctx context.Context, env []string) map[string]dockLauncher {
	return map[string]dockLauncher{"claude-code": studioClaudeLauncherOffer(ctx, env), "codex": studioCodexLauncherOffer(env)}
}

func studioCodexLauncherOffer(env []string) dockLauncher {
	_, target, ok := studioLauncher("codex", env)
	if !ok {
		return dockLauncher{}
	}
	return dockLauncher{version: studioLauncherVersion("codex", target), supported: true}
}

func studioNoLauncher(provider string) string {
	if provider == "codex" {
		return "No standalone or Homebrew Codex launcher was found. Select the current program with looptender accounts update --cli."
	}
	return "No Claude Code launcher was found on PATH or at ~/.local/bin/claude. Install or update Claude Code, then try again."
}

func studioClaudeLauncherOffer(ctx context.Context, env []string) dockLauncher {
	_, target, ok := studioLauncher("claude-code", env)
	if !ok {
		return dockLauncher{}
	}
	l := dockLauncher{version: studioLauncherVersion("claude-code", target)}
	if l.version == "" {
		l.unversioned = true
		return l
	}
	if !accountClaudeVersionSupported(l.version) {
		return l
	}
	signed, known := studioLauncherSigned(ctx, target)
	l.supported = signed && known
	l.unsigned = known && !signed
	l.unchecked = !known
	return l
}

func studioProgramName(e accounts.Entry) string {
	if version := accounts.ClaudeProgramVersion(e.CLI); e.Provider == "claude-code" && version != "" {
		return "Claude Code " + version
	}
	if version := accounts.CodexReleaseVersion(e.CLI); e.Provider == "codex" && version != "" {
		return "Codex " + version
	}
	if target, ok := accounts.LauncherTarget(e.Provider, e.CLI); ok {
		product, _ := studioLauncherName(e.Provider)
		version := studioLauncherVersion(e.Provider, target)
		if version == "" {
			version = "a version that could not be read"
		}
		return "the " + product + " launcher (now " + version + ")"
	}
	return filepath.Base(e.CLI)
}

const studioClaudeUnversioned = "Looptender could not read which version of Claude Code is installed, so it cannot tell whether the usage reader supports it. Select the program with looptender accounts update --cli."

func studioLauncherRefusal(ctx context.Context, provider, target string) string {
	if provider != "claude-code" {
		return ""
	}
	version := studioLauncherVersion(provider, target)
	if version == "" {
		return studioClaudeUnversioned + " Nothing was changed."
	}
	if !accountClaudeVersionSupported(version) {
		return "The installed Claude Code (" + version + ") is older than the usage reader supports (" + accountClaudeQuotaMinimumVersion + " or later), so it is not offered. Update Claude Code, then try again. Nothing was changed."
	}
	if err := accountClaudeSignature(ctx, target); err != nil {
		return "The installed Claude Code (" + version + ") does not carry Anthropic's code signature, so the usage reader would not run it and it is not offered. Reinstall Claude Code, then try again. Nothing was changed."
	}
	return ""
}

func (c *panelChanges) prepareStudioLauncher(session, accountID, handle string, entry accounts.Entry) panelChangeReply {
	product, _ := studioLauncherName(entry.Provider)
	if product == "" || entry.Mode == "externally_managed" {
		return studioAccountRefused("Only a Claude Code or Codex selection can follow its launcher. Nothing was changed.")
	}
	launcher, target, found := studioLauncher(entry.Provider, c.quotaEnv)
	if !found {
		return studioAccountRefused(studioNoLauncher(entry.Provider) + " Nothing was changed.")
	}
	if refusal := studioLauncherRefusal(c.ctx, entry.Provider, target); refusal != "" {
		return studioAccountRefused(refusal)
	}
	version := studioLauncherVersion(entry.Provider, target)
	if entry.CLI == launcher {
		return panelChangeReply{Result: &panelResult{Outcome: "unchanged", Text: entry.Label + " already follows the " + product + " launcher. Nothing was changed."}}
	}
	for _, dir := range []string{entry.Workdir, entry.Directory} {
		if dir == "" && entry.Mode != "explicit_directory" {
			continue
		}
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			return studioAccountRefused("The selection's working directory or account directory no longer exists, so only the program cannot be changed. Update the selection with looptender accounts update. Nothing was changed.")
		}
	}
	program, ok := studioProgramAt(target)
	if !ok {
		return studioAccountRefused("The current " + product + " program could not be read. Nothing was changed.")
	}
	value, err := panelRandom(32)
	if err != nil {
		return studioAccountRefused("A review could not be created. Nothing was changed.")
	}
	old := studioProgramName(entry)
	if _, err := os.Lstat(entry.CLI); err == nil && accounts.ProgramMissing(entry) {
		old += ", which now goes somewhere else"
	} else if accounts.ProgramMissing(entry) {
		old += ", no longer installed"
	}
	expires := c.now().UTC().Add(panelHoldFormTTL)
	review := &panelStudioAccountReview{action: studioActionAccountUseLauncher, who: c.studioAccountWho(session), accountID: accountID, accountLabel: entry.Label,
		launcher: &studioLauncherReview{provider: entry.Provider, revision: entry.Revision, launcher: launcher, version: version, program: program}}
	c.keep(value, panelForm{session: session, key: "studio-accounts", action: studioActionAccountUseLauncher, expires: expires, studioAccounts: review})
	build, check := "Claude Code "+version+" carries Anthropic's code signature and is a version the usage reader supports. Each read checks the signature again before it runs.", "claude auth status"
	now := "the " + product + " launcher, now " + version
	follows := "Later Claude Code updates are followed on their own while the reader supports them."
	if entry.Provider == "codex" {
		build, check = "Reads and the sign-in check run this program as installed; Looptender does not check its signature.", "codex login status"
		now = "Codex " + version + " at " + studioShownPath(c.quotaEnv, target) + ", through the launcher " + studioShownPath(c.quotaEnv, launcher)
		follows = "Later updates of this Codex are followed on their own."
	}
	return panelChangeReply{Preview: &panelPreview{Action: studioActionAccountUseLauncher, Key: handle,
		Title:   "Use current " + product + " for " + entry.Label + "?",
		Summary: "Point " + entry.Label + " at the " + product + " launcher, now " + version + ", and check its sign-in once.",
		Lines:   []dockText{txt("Program: " + old + " → " + now + ".")},
		Details: []dockText{
			txt(build),
			txt("Provider, label, mode, account directory and working directory stay as they are. " + follows),
			txt("Creates a new selection revision bound to this Studio's environment, the same change as looptender accounts update --cli. Then runs the sign-in check once (" + check + ") so usage updates can start."),
			txt("No login, credential read or model request. Quota is not refreshed here."),
		},
		Confirm: "Use current " + product, Form: value, ExpiresAt: expires}}
}

func (c *panelChanges) confirmStudioLauncher(review *panelStudioAccountReview) panelChangeReply {
	r := review.launcher
	if r == nil {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This review expired or was already used. Review again; nothing was changed.", Retry: true}}
	}
	product, _ := studioLauncherName(r.provider)
	if !r.unchanged(c.quotaEnv) {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: product + " changed since this review. Review again; nothing was changed.", Retry: true}}
	}
	if refusal := studioLauncherRefusal(c.ctx, r.provider, r.program.path); refusal != "" {
		return studioAccountRefused(refusal)
	}
	dir, err := accountsDirectory(c.reader.accountsDir)
	if err != nil {
		return studioAccountRefused("The accounts catalog could not be opened. Nothing was changed.")
	}
	guard, err := accounts.CheckGuard(dir, review.accountID)
	if err != nil {
		if errors.Is(err, lock.ErrHeld) {
			return studioAccountRefused("A check or quota refresh is running for this selection. Wait, then try again. Nothing was changed.")
		}
		return studioAccountRefused("The selection could not be locked. Nothing was changed.")
	}
	err = accounts.Update(dir, func(f *accounts.File) error {
		if c.ctx.Err() != nil {
			return c.ctx.Err()
		}
		old := accounts.Find(f, review.accountID)
		if old == nil || old.Revision != r.revision || old.Provider != r.provider || !r.unchanged(c.quotaEnv) {
			return accounts.ErrChanged
		}
		selected := accounts.Entry{Label: old.Label, Provider: old.Provider, Mode: old.Mode, CLI: r.launcher, Workdir: old.Workdir, Directory: old.Directory}
		*old = accounts.Revise(*f, *old, selected, c.caller, c.now().UTC(), c.quotaEnv)
		return nil
	})
	guard.Release()
	if err != nil {
		if errors.Is(err, accounts.ErrChanged) {
			return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "The selection changed since this review. Review again; nothing was changed.", Retry: true}}
		}
		return studioAccountRefused("The selection could not be updated. Nothing was changed.")
	}
	c.reader.forget()
	text := review.accountLabel + " now follows the " + product + " launcher (" + r.version + ")."
	if !r.unchanged(c.quotaEnv) {
		return panelChangeReply{Result: &panelResult{Outcome: "done", Text: text + " " + product + " changed since the review, so its sign-in was not checked; use Check sign-in on its row."}}
	}
	check := c.runAccountCheck(review.accountID)
	if check.Result != nil && check.Result.Outcome == "done" {
		text += " Sign-in checked; usage updates start on their own while the menu or a panel is running."
	} else {
		text += " The sign-in check did not finish; use Check sign-in on its row."
	}
	return panelChangeReply{Result: &panelResult{Outcome: "done", Text: text}}
}

func (c *panelChanges) prepareStudioCheck(session, accountID, handle string, entry accounts.Entry) panelChangeReply {
	value, err := panelRandom(32)
	if err != nil {
		return studioAccountRefused("A review could not be created. Nothing was changed.")
	}
	expires := c.now().UTC().Add(panelHoldFormTTL)
	review := &panelStudioAccountReview{action: studioActionAccountCheck, who: c.studioAccountWho(session), accountID: accountID, accountLabel: entry.Label}
	c.keep(value, panelForm{session: session, key: "studio-accounts", action: studioActionAccountCheck, expires: expires, studioAccounts: review})
	_, cmd := studioAccountCLICommand(studioActionAccountCheck, entry)
	return panelChangeReply{Preview: &panelPreview{Action: studioActionAccountCheck, Key: handle,
		Title:   "Check sign-in for " + entry.Label + "?",
		Summary: "Ask " + studioProviderName(entry.Provider) + " whether " + entry.Label + " is signed in.",
		Lines:   []dockText{txt("Runs the provider's own status command once (" + cmd + "), in this Studio's environment.")},
		Details: []dockText{txt("Records whether the provider reports a login. No login, credential read or model request; quota is not refreshed here.")},
		Confirm: "Check sign-in", Form: value, ExpiresAt: expires}}
}

func (c *panelChanges) prepareStudioKeepUpdated(session, accountID, handle string, entry accounts.Entry) panelChangeReply {
	inner := c.prepareAccountUsageUpdates(session, accountID, panelAccountUsageEnable)
	if inner.Preview == nil {
		return inner
	}
	f, ok := c.take(inner.Preview.Form)
	if !ok {
		return studioAccountRefused("A review could not be created. Nothing was changed.")
	}
	f.key, f.action = "studio-accounts", studioActionAccountKeepUpdated
	f.studioAccounts = &panelStudioAccountReview{action: studioActionAccountKeepUpdated, who: c.studioAccountWho(session), accountID: accountID, accountLabel: entry.Label}
	c.keep(inner.Preview.Form, f)
	inner.Preview.Action = studioActionAccountKeepUpdated
	inner.Preview.Key = handle
	inner.Preview.Summary = "Poll usage for " + entry.Label + ": free reads at least five minutes apart."
	inner.Preview.Details = inner.Preview.Lines
	inner.Preview.Lines = []dockText{txt("Turns automatic usage reads on again for " + entry.Label + " (" + studioProviderName(entry.Provider) + "), also after they stopped after failed reads.")}
	return inner
}

func (c *panelChanges) confirmStudioKeepUpdated(session, value string, f panelForm) panelChangeReply {
	f.key, f.action = f.studioAccounts.accountID, panelAccountUsageEnable
	c.keep(value, f)
	return c.confirmAccountUsageUpdates(session, f.studioAccounts.accountID, panelAccountUsageEnable, value)
}
