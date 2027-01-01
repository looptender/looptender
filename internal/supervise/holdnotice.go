package supervise

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/telegram"
	"github.com/looptender/looptender/internal/userdir"
)

const maxHoldNoticeLoops = 12

type standingHold struct {
	id       string
	provider string
	account  string
}

type holdNotice struct {
	hold     standingHold
	standing []string
	channel  string
	self     string
	registry string
	named    []string
	expected []string
	more     int
}

func refusalHoldReason(reason string) bool {
	return reason == decide.RestrictedReason || reason == decide.ProviderRestrictedReason || reason == decide.AccountHeldReason
}

func holdID(scope, name, account string, at time.Time, several bool, ev *evidence.Detail) string {
	raw, _ := json.Marshal([]any{scope, name, account, at.UTC(), several, ev})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func standingHolds(dir string) ([]standingHold, bool) {
	restrictions, err := accounts.LoadProviderRestrictions(dir)
	if err != nil {
		return nil, false
	}
	held, err := accounts.LoadAccountHolds(dir)
	if err != nil {
		return nil, false
	}
	var out []standingHold
	for provider, r := range restrictions.Restrictions {
		out = append(out, standingHold{id: holdID("provider", provider, r.Account, r.RecordedAt, r.Several, r.Evidence), provider: provider})
	}
	for account, h := range held.Holds {
		out = append(out, standingHold{id: holdID("account", h.Provider, account, h.RecordedAt, false, h.Evidence), account: account})
	}
	return out, true
}

func (h standingHold) covers(a config.Agent) bool {
	if h.account != "" {
		return a.Account == h.account
	}
	return routeProvider(a) == h.provider
}

func fileVersion(path string) (string, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return "", false
	}
	return fmt.Sprint(info.ModTime().UnixNano(), info.Size()), true
}

func sharedChannel(r *config.Report) string {
	if !r.ReportsEvent("await_user") || r.Delivery != "" || r.BBPush != nil || r.URLEnv == "" || r.SecretEnv == "" {
		return ""
	}
	var place []string
	switch r.Format {
	case "standard", "text":
		if r.SecretFile == "" {
			return ""
		}
	case "telegram":
		dir, err := userdir.State()
		if err != nil {
			return ""
		}
		rec, _, err := telegram.LoadPairing(dir)
		if err != nil {
			return ""
		}
		token, _ := fileVersion(filepath.Join(dir, telegram.TokenFile))
		place = append(place, dir, token, fmt.Sprint(rec.BotID, rec.AllowedChatID), rec.PairedAt.UTC().Format(time.RFC3339Nano))
	default:
		return ""
	}
	for _, name := range []string{r.URLEnv, r.SecretEnv, r.UserEnv, telegram.ChatIDEnv, telegram.TokenEnv, telegram.APIURLEnv, envvar.WebhookURL.Name(), envvar.WebhookSecret.Name()} {
		old, _ := envvar.LegacyOf(name)
		if name != "" && os.Getenv(name) != "" || old != "" && os.Getenv(old) != "" {
			return ""
		}
	}
	if r.SecretFile != "" {
		version, ok := fileVersion(r.SecretFile)
		if !ok {
			return ""
		}
		place = append(place, version)
	}
	raw, _ := json.Marshal(append([]string{r.Format, r.Scheme, r.URLEnv, r.SecretEnv, r.UserEnv, r.SecretFile}, place...))
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (t *tick) holdNoticeFor(reason string) *holdNotice {
	dir := t.opts.ProviderRestrictionsDir
	if t.opts.DryRun || dir == "" || !refusalHoldReason(reason) || t.opts.Away != nil && t.opts.Away() {
		return nil
	}
	channel := sharedChannel(t.loop.Report)
	if channel == "" {
		return nil
	}
	n := &holdNotice{channel: channel}
	holds, ok := standingHolds(dir)
	if !ok {
		return nil
	}
	for _, h := range holds {
		n.standing = append(n.standing, h.id)
		if h.covers(t.observedAgent) && (n.hold.id == "" || h.provider != "") {
			n.hold = h
		}
	}
	reg, err := resolveRegistryDir(t.opts.RegistryDir)
	if err != nil || n.hold.id == "" {
		return nil
	}
	f, err := registry.Load(reg)
	if err != nil {
		return nil
	}
	for _, e := range f.Entries {
		if samePeerPath(e.StateDir, t.loop.StateDir) {
			n.self, n.registry = e.ID, reg
		}
	}
	if n.self == "" {
		return nil
	}
	return n
}

func (t *tick) alreadyTold(n *holdNotice) bool {
	if n == nil {
		return false
	}
	journal, err := incident.Load(t.loop.StateDir)
	if err != nil {
		t.warn("when a person last resumed this loop could not be read, so it reports this hold even if another loop did: %v", err)
		return false
	}
	told, err := accounts.TakeHoldNotice(t.opts.ProviderRestrictionsDir, n.hold.id, n.channel, n.self, t.now, journal.LastPersonResume())
	if err != nil {
		t.warn("whether another loop already reported this hold could not be read or saved, so this loop reports it too: %v", err)
	}
	return told
}

func (t *tick) findWaiting(n *holdNotice) {
	f, err := registry.Load(n.registry)
	if err != nil {
		return
	}
	for _, e := range f.Entries {
		if e.ID == n.self {
			continue
		}
		if t.ctx.Err() != nil || t.left() < 2*minReportTime {
			return
		}
		waits, holding := t.loopWaitsOn(e, n.hold, n.channel)
		switch {
		case !waits:
			continue
		case len(n.named) == maxHoldNoticeLoops:
			n.more++
			continue
		case !holding:
			n.expected = append(n.expected, e.ID)
		}
		n.named = append(n.named, e.Loop)
	}
	slices.Sort(n.named)
}

func (t *tick) loopWaitsOn(e registry.Entry, h standingHold, channel string) (waits, holding bool) {
	cfg, ok := loadPeerConfig(e)
	if !ok || sharedChannel(cfg.Loop.Report) != channel {
		return false, false
	}
	arch, err := control.LoadArchive(e.StateDir)
	if err != nil {
		return false, false
	}
	ctl, err := control.Load(e.StateDir)
	if err != nil || control.Archived(arch, ctl) {
		return false, false
	}
	if t.opts.PeerSavedHold != nil && t.opts.PeerSavedHold(e.ConfigPath, cfg, &ctl) != nil {
		return false, false
	}
	gate := ctl.Gate()
	if !gate.Enabled || gate.Paused || gate.Stop || gate.Completed || gate.AwaitingUser && !refusalHoldReason(ctl.Note) {
		return false, false
	}
	st, err := state.Load(e.StateDir)
	if err != nil {
		return false, false
	}
	agent := cfg.Loop.Agent
	if target := st.Target(); target != state.Primary {
		fb, _ := EffectiveRoutes(cfg, st)
		if fb == nil {
			return false, false
		}
		c, ok := fb.Find(target)
		if !ok {
			return false, false
		}
		agent = c.Agent
	}
	return h.covers(agent), gate.AwaitingUser
}

func (n *holdNotice) describe(text string, data map[string]any) string {
	if n == nil || len(n.named) == 0 {
		return text
	}
	data["waitingLoops"] = n.named
	list := strings.Join(n.named, ", ")
	if n.more > 0 {
		data["moreWaitingLoops"] = n.more
		list += fmt.Sprintf(" and %d more", n.more)
	}
	return text + ". The same hold covers: " + list + "."
}

func (t *tick) noteHoldNotice(n *holdNotice) {
	if n == nil {
		return
	}
	if err := accounts.RecordHoldNotice(t.opts.ProviderRestrictionsDir, accounts.HoldNotice{Hold: n.hold.id, Channel: n.channel, SentAt: t.now.UTC(), Expected: n.expected}, n.self, n.standing); err != nil {
		t.warn("that this hold was reported could not be saved, so the other loops it holds report it too: %v", err)
	}
}
