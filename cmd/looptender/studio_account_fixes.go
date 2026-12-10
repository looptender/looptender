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

type dockClaudeLauncher struct {
	version   string
	supported bool
	unsigned  bool
	unchecked bool
}

type studioSignatureKey struct {
	path   string
	id     state.FileIdentity
	ctimed int64
}

var studioLauncherSignatures = struct {
	sync.Mutex
	signed map[studioSignatureKey]bool
}{signed: map[studioSignatureKey]bool{}}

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
	key := studioSignatureKey{path: target, id: id, ctimed: studioFileChangeTime(info)}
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
	revision string
	launcher string
	version  string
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

func studioClaudeLauncher(env []string) (launcher, target string, ok bool) {
	var candidates []string
	for _, dir := range filepath.SplitList(envValue(env, "PATH")) {
		if filepath.IsAbs(dir) {
			candidates = append(candidates, filepath.Join(dir, "claude"))
		}
	}
	if home := envValue(env, "HOME"); filepath.IsAbs(home) {
		candidates = append(candidates, filepath.Join(home, ".local", "bin", "claude"))
	}
	for _, path := range candidates {
		target, isLauncher := accounts.ClaudeLauncherTarget(path)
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

func studioClaudeLauncherOffer(ctx context.Context, env []string) dockClaudeLauncher {
	_, target, ok := studioClaudeLauncher(env)
	if !ok {
		return dockClaudeLauncher{}
	}
	l := dockClaudeLauncher{version: filepath.Base(target)}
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
	name := filepath.Base(e.CLI)
	if e.Provider == "claude-code" && accountClaudeVersionPattern.MatchString(name) {
		return "Claude Code " + name
	}
	if e.Provider == "claude-code" {
		if target, ok := accounts.ClaudeLauncherTarget(e.CLI); ok {
			return "the Claude Code launcher (now " + filepath.Base(target) + ")"
		}
	}
	return name
}

func studioClaudeLauncherRefusal(ctx context.Context, target string) string {
	version := filepath.Base(target)
	if !accountClaudeVersionSupported(version) {
		return "The installed Claude Code (" + version + ") is older than the usage reader supports (" + accountClaudeQuotaMinimumVersion + " or later), so it is not offered. Update Claude Code, then try again. Nothing was changed."
	}
	if err := accountClaudeSignature(ctx, target); err != nil {
		return "The installed Claude Code (" + version + ") does not carry Anthropic's code signature, so the usage reader would not run it and it is not offered. Reinstall Claude Code, then try again. Nothing was changed."
	}
	return ""
}

func (c *panelChanges) prepareStudioLauncher(session, accountID, handle string, entry accounts.Entry) panelChangeReply {
	if entry.Provider != "claude-code" || entry.Mode == "externally_managed" {
		return studioAccountRefused("Only a Claude Code selection can follow the Claude Code launcher. Nothing was changed.")
	}
	launcher, target, found := studioClaudeLauncher(c.quotaEnv)
	if !found {
		return studioAccountRefused("No Claude Code launcher was found on this Studio's PATH or at ~/.local/bin/claude. Install or update Claude Code, then try again. Nothing was changed.")
	}
	if refusal := studioClaudeLauncherRefusal(c.ctx, target); refusal != "" {
		return studioAccountRefused(refusal)
	}
	version := filepath.Base(target)
	if entry.CLI == launcher {
		return panelChangeReply{Result: &panelResult{Outcome: "unchanged", Text: entry.Label + " already follows the Claude Code launcher. Nothing was changed."}}
	}
	for _, dir := range []string{entry.Workdir, entry.Directory} {
		if dir == "" && entry.Mode != "explicit_directory" {
			continue
		}
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			return studioAccountRefused("The selection's working directory or account directory no longer exists, so only the program cannot be changed. Update the selection with looptender accounts update. Nothing was changed.")
		}
	}
	value, err := panelRandom(32)
	if err != nil {
		return studioAccountRefused("A review could not be created. Nothing was changed.")
	}
	old := studioProgramName(entry)
	if accounts.ProgramMissing(entry) {
		old += ", no longer installed"
	}
	expires := c.now().UTC().Add(panelHoldFormTTL)
	review := &panelStudioAccountReview{action: studioActionAccountUseLauncher, who: c.studioAccountWho(session), accountID: accountID, accountLabel: entry.Label,
		launcher: &studioLauncherReview{revision: entry.Revision, launcher: launcher, version: version}}
	c.keep(value, panelForm{session: session, key: "studio-accounts", action: studioActionAccountUseLauncher, expires: expires, studioAccounts: review})
	return panelChangeReply{Preview: &panelPreview{Action: studioActionAccountUseLauncher, Key: handle,
		Title:   "Use current Claude Code for " + entry.Label + "?",
		Summary: "Point " + entry.Label + " at the Claude Code launcher, now " + version + ", and check its sign-in once.",
		Lines:   []dockText{txt("Program: " + old + " → the Claude Code launcher, now " + version + ".")},
		Details: []dockText{
			txt("Claude Code " + version + " carries Anthropic's code signature and is a version the usage reader supports. Each read checks the signature again before it runs."),
			txt("Provider, label, mode, account directory and working directory stay as they are. Later Claude Code updates are followed on their own while the reader supports them."),
			txt("Creates a new selection revision bound to this Studio's environment, the same change as looptender accounts update --cli. Then runs the sign-in check once (claude auth status) so usage updates can start."),
			txt("No login, credential read or model request. Quota is not refreshed here."),
		},
		Confirm: "Use current Claude Code", Form: value, ExpiresAt: expires}}
}

func (c *panelChanges) confirmStudioLauncher(review *panelStudioAccountReview) panelChangeReply {
	r := review.launcher
	if r == nil {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This review expired or was already used. Review again; nothing was changed.", Retry: true}}
	}
	launcher, target, ok := studioClaudeLauncher(c.quotaEnv)
	if !ok || launcher != r.launcher || filepath.Base(target) != r.version {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "Claude Code changed since this review. Review again; nothing was changed.", Retry: true}}
	}
	if refusal := studioClaudeLauncherRefusal(c.ctx, target); refusal != "" {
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
		if old == nil || old.Revision != r.revision || old.Provider != "claude-code" {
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
	text := review.accountLabel + " now follows the Claude Code launcher (" + r.version + ")."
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
	inner.Preview.Summary = "Keep usage updated for " + entry.Label + ": free reads at least five minutes apart."
	inner.Preview.Details = inner.Preview.Lines
	inner.Preview.Lines = []dockText{txt("Turns automatic usage reads on again for " + entry.Label + " (" + studioProviderName(entry.Provider) + "), also after they stopped after failed reads.")}
	return inner
}

func (c *panelChanges) confirmStudioKeepUpdated(session, value string, f panelForm) panelChangeReply {
	f.key, f.action = f.studioAccounts.accountID, panelAccountUsageEnable
	c.keep(value, f)
	return c.confirmAccountUsageUpdates(session, f.studioAccounts.accountID, panelAccountUsageEnable, value)
}
