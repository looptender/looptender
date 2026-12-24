//go:build unix

package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/router/channel"
	"github.com/looptender/looptender/internal/router/core"
	"github.com/looptender/looptender/internal/router/front"
	"github.com/looptender/looptender/internal/router/login"
	"github.com/looptender/looptender/internal/router/pointer"
	"github.com/looptender/looptender/internal/router/route"
	"github.com/looptender/looptender/internal/shellline"
)

var routerLoginStore = login.Config{}

type routerHandler struct {
	*core.Router
	reader  *login.Reader
	home    string
	dir     string
	pointer *pointerStateCache
	saveMu  sync.Mutex
	unsaved map[string]bool

	mu      sync.Mutex
	entries []accounts.Entry

	refreshMu sync.Mutex
	refresh   func()
}

func (h *routerHandler) fresh() {
	if h.restrictionsUnsaved() {
		h.keepRestrictions()
	}
	if h.refresh == nil {
		return
	}
	h.refreshMu.Lock()
	defer h.refreshMu.Unlock()
	h.refresh()
}

func (h *routerHandler) Decide(ctx context.Context, ask front.Ask) (front.Decision, error) {
	h.fresh()
	return h.Router.Decide(ctx, ask)
}

func (h *routerHandler) Report(o front.Outcome) {
	h.Router.Report(o)
	if o.Status == http.StatusForbidden && o.ErrorType != "" {
		h.keepRestrictions()
	}
}

func (h *routerHandler) keepRestrictions() {
	if h.dir == "" {
		return
	}
	h.saveMu.Lock()
	defer h.saveMu.Unlock()
	st, err := readRouterState(h.dir)
	if err != nil {
		h.unsaved = routerRestrictionIDs(h.Router.Restrictions())
		return
	}
	for id, at := range st.Restricted {
		h.Router.Restrict(id, at)
	}
	held := h.Router.Restrictions()
	if routerSameRestrictions(st.Restricted, held) {
		h.unsaved = nil
		return
	}
	saved := st.Restricted
	st.Restricted = held
	if err := writePrivateJSON(filepath.Join(h.dir, routerStateFileName), st); err != nil {
		h.unsaved = map[string]bool{}
		for id, at := range held {
			if was, ok := saved[id]; !ok || !was.Equal(at) {
				h.unsaved[id] = true
			}
		}
		return
	}
	h.unsaved = nil
}

func (h *routerHandler) restrictionsUnsaved() bool {
	h.saveMu.Lock()
	defer h.saveMu.Unlock()
	return len(h.unsaved) > 0
}

func (h *routerHandler) restrictionUnsaved(id string) bool {
	h.saveMu.Lock()
	defer h.saveMu.Unlock()
	return h.unsaved[id]
}

func routerRestrictionIDs(held map[string]time.Time) map[string]bool {
	if len(held) == 0 {
		return nil
	}
	out := make(map[string]bool, len(held))
	for id := range held {
		out[id] = true
	}
	return out
}

func (h *routerHandler) LiftRestriction(subscription string) (bool, error) {
	h.saveMu.Lock()
	defer h.saveMu.Unlock()
	inFile := false
	if h.dir != "" {
		st, err := readRouterState(h.dir)
		if err != nil {
			return false, err
		}
		if _, inFile = st.Restricted[subscription]; inFile {
			delete(st.Restricted, subscription)
			if len(st.Restricted) == 0 {
				st.Restricted = nil
			}
			if err := writePrivateJSON(filepath.Join(h.dir, routerStateFileName), st); err != nil {
				return false, err
			}
		}
	}
	delete(h.unsaved, subscription)
	return h.Router.Lift(subscription) || inFile, nil
}

func routerSameRestrictions(a, b map[string]time.Time) bool {
	if len(a) != len(b) {
		return false
	}
	for id, at := range a {
		if bt, ok := b[id]; !ok || !bt.Equal(at) {
			return false
		}
	}
	return true
}

func (h *routerHandler) Status() channel.Status {
	h.fresh()
	c := h.Router.Counts()
	st := channel.Status{Decisions: c.Decisions, Routed: c.Routed, NoRoom: c.NoRoom, LoginUnavailable: c.LoginUnavailable}
	st.Serving, st.ServingAt = h.Router.Serving()
	states := map[string]login.State{}
	if h.reader != nil {
		states = h.reader.States()
	}
	h.mu.Lock()
	byID := make(map[string]accounts.Entry, len(h.entries))
	for _, e := range h.entries {
		byID[e.ID] = e
	}
	h.mu.Unlock()
	standing := map[string]core.Standing{}
	for _, sd := range h.Router.Standings() {
		standing[sd.ID] = sd
	}
	readings := h.Router.Readings()
	rooms := map[string]core.SubscriptionRoom{}
	for _, r := range h.Router.Rooms() {
		rooms[r.ID] = r
	}
	var exclude []string
	if st.Serving != "" {
		exclude = []string{st.Serving}
	}
	var usable func(string) (bool, bool)
	if h.reader != nil {
		usable = h.reader.Usable
	}
	switch d, known := h.Router.NextUsable(login.ProviderClaude, exclude, usable); {
	case !known:
		st.NextState = "unknown"
	case d.Subscription != "":
		st.Next, st.NextState = d.Subscription, "account"
	default:
		st.NextState = "none"
	}
	for _, id := range h.Router.Order() {
		s, ok := states[id]
		if !ok {
			s = login.State{State: "not_read"}
		}
		e := byID[id]
		dir := login.ClaudeSelectedDirectory(e.Mode, e.Directory)
		room := rooms[id]
		sub := channel.SubscriptionStatus{ID: id, Label: e.Label, Dir: dir, Login: s.State, At: s.At, Until: s.Until, Person: s.Person, Room: routerRoomName[room.Room], Model: room.ModelDependent}
		if h.reader != nil {
			if ok, known := h.reader.Usable(id); known && !ok {
				sub.Held = true
			}
		}
		sd := standing[id]
		sub.Provider, sub.Off, sub.OffUntil, sub.Served, sub.LastServed, sub.Restricted = e.Provider, sd.Off, sd.Until, sd.Served.Count, sd.Served.Last, sd.Restricted
		sub.RestrictionUnsaved = !sd.Restricted.IsZero() && h.restrictionUnsaved(id)
		if sd.Refused != nil {
			sub.Refused = &channel.Refusal{Status: sd.Refused.Status, ErrorType: sd.Refused.ErrorType, At: sd.Refused.At}
		}
		if e.DefaultLogin {
			sub.DefaultLogin = routerDefaultLoginStatus(h.Router.DefaultLogin())
			sub.DefaultLogin.HeldUnsaved = sub.DefaultLogin.Held != nil && h.restrictionUnsaved(core.DefaultLoginKey)
			sub.DefaultLogin.Disagrees = h.Router.DefaultLoginDisagrees(id)
		}
		if r, ok := readings[id]; ok {
			sub.ReadAt, sub.ServedAt = r.ReadAt, r.ServedAt
			for _, w := range r.Windows {
				if w.Model == "" {
					sub.Windows = append(sub.Windows, channel.Window{Name: w.Name, UsedPercent: w.UsedPercent, ResetsAt: w.ResetsAt, At: w.At})
				}
			}
		}
		st.Subscriptions = append(st.Subscriptions, sub)
	}
	if dl := h.Router.DefaultLogin(); dl.Held != nil && !routerAnyMarked(byID) {
		st.DefaultLoginHeld = &channel.Refusal{Status: dl.Held.Status, ErrorType: dl.Held.ErrorType, At: dl.Held.At}
		st.DefaultLoginHeldUnsaved = h.restrictionUnsaved(core.DefaultLoginKey)
	}
	if h.pointer != nil {
		if ps, ok := h.pointer.load(); ok {
			st.Clients = len(ps.Entries)
		}
	}
	return st
}

func routerAnyMarked(byID map[string]accounts.Entry) bool {
	for _, e := range byID {
		if e.DefaultLogin {
			return true
		}
	}
	return false
}

func routerUnmarkedHoldText(r channel.Refusal, unsaved bool) string {
	text := "The provider refused the default login (~/.claude) " + r.At.Local().Format("Jan 2 15:04") + " while an account was marked as it. No account is marked now; the hold stays recorded and applies again if one is marked, until a person lifts it with `looptender router retry --default-login --lift-restriction`"
	if unsaved {
		text += ". Not saved yet: a restart would forget it"
	}
	return text
}

func routerDefaultLoginStatus(dl core.DefaultLogin) *channel.DefaultLoginStatus {
	out := &channel.DefaultLoginStatus{Stated: true, ReadAt: dl.ReadAt, LimitedUntil: dl.LimitedUntil}
	for _, w := range dl.Windows {
		if w.Model == "" {
			out.Windows = append(out.Windows, channel.Window{Name: w.Name, UsedPercent: w.UsedPercent, ResetsAt: w.ResetsAt, At: w.At})
		}
	}
	if dl.Held != nil {
		out.Held = &channel.Refusal{Status: dl.Held.Status, ErrorType: dl.Held.ErrorType, At: dl.Held.At}
	}
	return out
}

var routerRoomName = map[route.Room]string{
	route.RoomOpen:    "open",
	route.RoomAvoided: "avoided",
	route.RoomFull:    "full",
	route.RoomPaused:  "paused",
	route.RoomUnread:  "unread",
}

func (h *routerHandler) RetryLogin(subscription string) int {
	n := h.Router.Clear(subscription)
	if h.reader == nil {
		return n
	}
	return n + h.reader.Retry(subscription)
}

func routerInSet(set []string, id string) bool {
	for _, s := range set {
		if s == id {
			return true
		}
	}
	return false
}

func routerAllEntries(cat accounts.File) []accounts.Entry {
	var out []accounts.Entry
	for _, entry := range cat.Entries {
		if entry.Provider == login.ProviderClaude && entry.Subscription() {
			out = append(out, entry)
		}
	}
	return out
}

func routerAllIDs(cat accounts.File) []string {
	ids := []string{}
	for _, e := range routerAllEntries(cat) {
		ids = append(ids, e.ID)
	}
	return ids
}

func routerSetEntries(cat accounts.File) []accounts.Entry {
	var out []accounts.Entry
	for _, entry := range cat.Entries {
		if routerProvider(entry.Provider) && entry.Subscription() {
			out = append(out, entry)
		}
	}
	return out
}

func routerProvider(provider string) bool {
	return provider == login.ProviderClaude || provider == login.ProviderCodex
}

func routerEntryDir(e accounts.Entry, home string) string {
	switch e.Mode {
	case "explicit_directory":
		return e.Directory
	case "inherited":
		if home == "" {
			return ""
		}
		if e.Provider == login.ProviderCodex {
			return filepath.Join(home, ".codex")
		}
		return filepath.Join(home, ".claude")
	}
	return ""
}

func routerSubscriptions(cat accounts.File, set []string, home string, providers ...string) (order []string, subs []login.Subscription, entries []accounts.Entry) {
	for _, entry := range cat.Entries {
		if !slices.Contains(providers, entry.Provider) || !routerInSet(set, entry.ID) || !entry.Subscription() {
			continue
		}
		dir := login.ClaudeSelectedDirectory(entry.Mode, entry.Directory)
		if entry.Provider == login.ProviderCodex {
			if dir = routerEntryDir(entry, home); dir == "" {
				continue
			}
		}
		order = append(order, entry.ID)
		entries = append(entries, entry)
		subs = append(subs, login.Subscription{ID: entry.ID, Provider: entry.Provider, Dir: dir})
	}
	return order, subs, entries
}

func buildRouterHandler(routerDir string, cat *accounts.File, set []string, home string) *routerHandler {
	h := &routerHandler{pointer: &pointerStateCache{dir: routerDir}, home: home, dir: routerDir}
	var cfg core.Config
	if st, err := readRouterState(routerDir); err == nil {
		cfg.Restricted = st.Restricted
	}
	if cat != nil {
		order, subs, entries := routerSubscriptions(*cat, set, home, login.ProviderClaude, login.ProviderCodex)
		lc := routerLoginStore
		lc.Subscriptions = subs
		lc.Home = home
		lc.ReadAccount = true
		h.reader = login.New(lc)
		h.entries = entries
		cfg.Logins = h.reader
		cfg.Order = order
		cfg.HomeFor = h.homeFor
		cfg.Stated = h.statedFor
		cfg.Provider = h.providerOf
	}
	h.Router = core.New(cfg)
	return h
}

func (h *routerHandler) update(cat accounts.File, set []string) {
	if h.reader == nil {
		return
	}
	order, subs, entries := routerSubscriptions(cat, set, h.home, login.ProviderClaude, login.ProviderCodex)
	h.mu.Lock()
	h.entries = entries
	h.mu.Unlock()
	h.reader.SetSubscriptions(subs)
	h.Router.SetOrder(order)
}

func (h *routerHandler) providerOf(subscription string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, e := range h.entries {
		if e.ID == subscription {
			return e.Provider
		}
	}
	return ""
}

func (h *routerHandler) statedFor(client string) bool {
	ps, ok := h.pointer.load()
	if !ok {
		return false
	}
	for _, pe := range ps.Entries {
		if pe.ClientID == client {
			h.mu.Lock()
			entries := h.entries
			h.mu.Unlock()
			_, _, stated := routerHomeOf(entries, filepath.Dir(pe.Path), h.home, routerPointerProvider(pe.Path))
			return stated
		}
	}
	return false
}

func (h *routerHandler) homeFor(client string) (string, bool) {
	ps, ok := h.pointer.load()
	if !ok {
		return "", false
	}
	for _, pe := range ps.Entries {
		if pe.ClientID == client {
			h.mu.Lock()
			entries := h.entries
			h.mu.Unlock()
			return routerHomeSubscription(entries, filepath.Dir(pe.Path), h.home, routerPointerProvider(pe.Path))
		}
	}
	return "", false
}

type catalogWatch struct {
	files []string
	seen  string
}

func (w *catalogWatch) changed() bool {
	sig := ""
	for _, path := range w.files {
		if st, err := os.Stat(path); err == nil {
			sig += st.ModTime().String() + "/" + strconv.FormatInt(st.Size(), 10) + ";"
		} else {
			sig += "-;"
		}
	}
	if sig == w.seen {
		return false
	}
	w.seen = sig
	return true
}

func loadRouterCatalog(dir string) (accounts.File, error) {
	f, err := accounts.Load(dir)
	if err != nil {
		return f, err
	}
	saved, _ := accounts.LoadOrder(dir)
	f.Entries = routerOrderedEntries(f, saved)
	return f, nil
}

func routerOrderedEntries(f accounts.File, saved []string) []accounts.Entry {
	byID := make(map[string]accounts.Entry, len(f.Entries))
	for _, e := range f.Entries {
		byID[e.ID] = e
	}
	out := make([]accounts.Entry, 0, len(f.Entries))
	for _, id := range accounts.Ordered(f, saved) {
		out = append(out, byID[id])
	}
	return out
}

func routerPointerProvider(path string) string {
	if filepath.Base(path) == pointer.CodexProfileFile {
		return login.ProviderCodex
	}
	return login.ProviderClaude
}

func routerHomeSubscription(entries []accounts.Entry, settingsDir, home, provider string) (string, bool) {
	id, ok, _ := routerHomeOf(entries, settingsDir, home, provider)
	return id, ok
}

func routerHomeOf(entries []accounts.Entry, settingsDir, home, provider string) (string, bool, bool) {
	want := canonicalDir(settingsDir)
	var matches []string
	for _, e := range entries {
		if e.Provider != provider {
			continue
		}
		if dir := routerEntryDir(e, home); dir != "" && canonicalDir(dir) == want {
			matches = append(matches, e.ID)
		}
	}
	if len(matches) == 0 {
		id, ok := routerMarkedHome(entries, want, home, provider)
		return id, ok, ok
	}
	sort.Strings(matches)
	return matches[0], true, false
}

func routerMarkedHome(entries []accounts.Entry, settingsDir, home, provider string) (string, bool) {
	if provider != login.ProviderClaude || home == "" || settingsDir != canonicalDir(filepath.Join(home, ".claude")) {
		return "", false
	}
	for _, e := range entries {
		if e.Provider == provider && e.DefaultLogin && e.Mode == "explicit_directory" {
			return e.ID, true
		}
	}
	return "", false
}

func canonicalDir(dir string) string {
	dir = filepath.Clean(dir)
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return real
	}
	return dir
}

type pointerStateCache struct {
	dir   string
	mu    sync.Mutex
	mod   time.Time
	size  int64
	state *pointerStateFile
}

func (c *pointerStateCache) load() (*pointerStateFile, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := channel.CheckDirectory(c.dir); err != nil {
		c.state = nil
		return nil, false
	}
	st, err := os.Stat(filepath.Join(c.dir, pointerStateFileName))
	if err != nil {
		c.state = nil
		return nil, false
	}
	if c.state != nil && st.ModTime().Equal(c.mod) && st.Size() == c.size {
		return c.state, true
	}
	ps, err := readPointerState(c.dir)
	if err != nil {
		return nil, false
	}
	c.state, c.mod, c.size = ps, st.ModTime(), st.Size()
	return ps, true
}

func (c *pointerStateCache) lookup(secret string) (string, bool) {
	ps, ok := c.load()
	if !ok {
		return "", false
	}
	return ps.Clients.Lookup(secret)
}

func routerStatusFromChannel(ctx context.Context, dir string) (channel.Status, bool) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	st, err := channel.NewClient(dir).Status(ctx)
	return st, err == nil
}

type routerSubscriptionOut struct {
	ID           string                      `json:"id"`
	Label        string                      `json:"label"`
	Login        string                      `json:"login"`
	At           time.Time                   `json:"at,omitempty"`
	Until        time.Time                   `json:"until,omitempty"`
	Person       bool                        `json:"person,omitempty"`
	Off          string                      `json:"off,omitempty"`
	OffUntil     time.Time                   `json:"offUntil,omitempty"`
	Served       int64                       `json:"served,omitempty"`
	LastServed   time.Time                   `json:"lastServed,omitempty"`
	Refused      *channel.Refusal            `json:"refused,omitempty"`
	Room         string                      `json:"room,omitempty"`
	Model        bool                        `json:"modelDependent,omitempty"`
	Held         bool                        `json:"loginHeld,omitempty"`
	Restricted   *time.Time                  `json:"restrictedAt,omitempty"`
	Unsaved      bool                        `json:"restrictionUnsaved,omitempty"`
	DefaultLogin *channel.DefaultLoginStatus `json:"defaultLogin,omitempty"`
	Text         string                      `json:"text"`
}

func routerDefaultLoginText(d channel.DefaultLoginStatus) string {
	text := "the default login (~/.claude) is this account as stated by a person, not checked"
	for _, w := range d.Windows {
		text += fmt.Sprintf(", %s %.0f%%", w.Name, w.UsedPercent)
	}
	if d.Disagrees {
		text += "; readings disagree, check the default login mark"
	}
	switch {
	case d.Held != nil:
		text += "; the provider refused the default login"
		if d.Held.ErrorType != "" {
			text += fmt.Sprintf(" (%d %s)", d.Held.Status, d.Held.ErrorType)
		}
		text += " " + d.Held.At.Local().Format("Jan 2 15:04") + ", so its sessions stay on their own login and are never moved until a person lifts it with `looptender router retry --default-login --lift-restriction`"
		if d.HeldUnsaved {
			text += ". Not saved yet: a restart would forget it"
		}
	case d.LimitedUntil.After(time.Now()):
		text += "; the default login is at its own limit until " + d.LimitedUntil.Local().Format("15:04") + ", so its sessions go to another subscription, never this one"
	}
	return text + ". Its readings are never counted toward this account and never move other sessions"
}

func routerSubscriptionsOut(subs []channel.SubscriptionStatus) []routerSubscriptionOut {
	out := make([]routerSubscriptionOut, 0, len(subs))
	for _, s := range subs {
		label := s.Label
		if label == "" {
			label = s.ID
		}
		text := routerLoginText(s.Login, s.Dir, s.Provider)
		switch {
		case s.Person:
			text += ". Not read again until you run `looptender router retry --account " + shellQuote(label) + "`"
		case !s.Until.IsZero():
			text += ". Read again after " + s.Until.Local().Format("15:04") + ", or now with `looptender router retry --account " + shellQuote(label) + "`"
		}
		switch {
		case !s.Restricted.IsZero():
			text = strings.TrimSuffix(text, ", can take requests") + "; " + routerRestrictedText(s.Restricted, s.RestrictionUnsaved, label)
		case s.Off != "":
			text = strings.TrimSuffix(text, ", can take requests") + "; " + routerOffText(s.Off, s.OffUntil, label)
		}
		if s.Served > 0 {
			text += fmt.Sprintf("; served %d routed requests, last at %s", s.Served, s.LastServed.Local().Format("15:04"))
		}
		if s.Refused != nil {
			text += fmt.Sprintf("; last borrowed request refused with %d", s.Refused.Status)
			if s.Refused.ErrorType != "" {
				text += " " + s.Refused.ErrorType
			}
			text += " at " + s.Refused.At.Local().Format("15:04")
		}
		if s.DefaultLogin != nil {
			text += "; " + routerDefaultLoginText(*s.DefaultLogin)
		}
		var restricted *time.Time
		if !s.Restricted.IsZero() {
			at := s.Restricted
			restricted = &at
		}
		out = append(out, routerSubscriptionOut{ID: s.ID, Label: label, Login: s.Login, At: s.At, Until: s.Until, Person: s.Person, Off: s.Off, OffUntil: s.OffUntil, Served: s.Served, LastServed: s.LastServed, Refused: s.Refused, Room: s.Room, Model: s.Model, Held: s.Held, Restricted: restricted, Unsaved: s.RestrictionUnsaved, DefaultLogin: s.DefaultLogin, Text: text})
	}
	return out
}

func routerRestrictedText(at time.Time, unsaved bool, label string) string {
	if unsaved {
		return "restricted by the provider, seen " + at.Local().Format("Jan 2 15:04") + " (not saved: ends at restart; the router tries to save it again on every request and status). Not lent to other sessions, and its own sessions stay on their own login and are never moved"
	}
	return "restricted by the provider, seen " + at.Local().Format("Jan 2 15:04") + ". Not lent to other sessions, and its own sessions stay on their own login and are never moved. It stays recorded across restarts until you check the account with the provider and run `looptender router retry --account " + shellQuote(label) + " --lift-restriction`"
}

func routerOffText(off string, until time.Time, label string) string {
	retry := "`looptender router retry --account " + shellQuote(label) + "`"
	switch off {
	case route.OffLimit:
		if until.IsZero() {
			return "not offered: at its usage limit"
		}
		return "not offered: at its usage limit until " + until.Local().Format("Jan 2 15:04")
	case route.OffAuth:
		return "not offered: the provider refused its login on a borrowed request. Offered again after " + retry
	case route.OffRestricted:
		return "not lent to other sessions: the provider restricted it; its own sessions stay on their own login and are never moved"
	case route.OffDisabled:
		return "not offered: turned off"
	default:
		return "not offered"
	}
}

func routerLoginText(state, dir, provider string) string {
	signIn := "claude auth login"
	open := "claude"
	tool := "Claude Code"
	if dir != "" {
		signIn = envCommand(signIn, shellline.Var{Name: "CLAUDE_CONFIG_DIR", Value: dir})
		open = envCommand(open, shellline.Var{Name: "CLAUDE_CONFIG_DIR", Value: dir})
	}
	const pass = "; requests stay on each session's own login"
	if provider == login.ProviderCodex {
		signIn, open, tool = "codex login", "codex", "Codex"
		if dir != "" {
			signIn = envCommand(signIn, shellline.Var{Name: "CODEX_HOME", Value: dir})
			open = envCommand(open, shellline.Var{Name: "CODEX_HOME", Value: dir})
		}
		switch state {
		case login.StateNoAccount:
			return "its account id cannot be read from auth.json" + pass + ". Sign in again with `" + signIn + "`"
		case login.StateUnsupported:
			return "its login is kept in the system keyring, which the router does not read" + pass + ". Set `cli_auth_credentials_store = \"file\"` in its config.toml and sign in again with `" + signIn + "`"
		case login.StateLocked, login.StatePrompt, login.StateDenied:
			return "its login cannot be read right now" + pass
		}
	}
	switch state {
	case login.StateReadable:
		return "login readable, can take requests"
	case "not_read":
		return "not needed yet; its login is read the first time another subscription is full"
	case login.StateMissing:
		return "no login found" + pass + ". Sign in with `" + signIn + "`"
	case login.StateExpired:
		return "login expired and not refreshed" + pass + ". Open `" + open + "` once so " + tool + " refreshes it"
	case login.StateLocked:
		return "the keychain is locked" + pass + " until it is unlocked"
	case login.StatePrompt:
		return "the keychain asked for permission and nobody answered" + pass + ". Allow access when macOS asks, or check Keychain Access"
	case login.StateDenied:
		return "keychain access was refused" + pass
	case login.StateNoAccount:
		return "its account id cannot be read from .claude.json" + pass + ". Sign in again with `" + signIn + "`"
	case login.StateUntrusted:
		return "its login store is not private to this user" + pass
	case login.StateInvalid:
		return "its login could not be read" + pass + ". Sign in again with `" + signIn + "`"
	default:
		return "its login cannot be read right now" + pass
	}
}

type routerOnPlan struct {
	IDs       []string
	FrontURL  string
	TLS       bool
	Settings  string
	ClaudeDir string
	Home      string
	Order     []string
}

type routerOnInputs struct {
	Record    routerServiceRecord
	Recorded  bool
	Catalog   *accounts.File
	Set       []string
	ClaudeDir string
	UserHome  string
}

type routerOnNeed struct {
	kind string
	id   string
}

func planRouterOn(in routerOnInputs) (routerOnPlan, string) {
	p, refusal, _ := planRouterOnNeed(in)
	return p, refusal
}

func planRouterOnNeed(in routerOnInputs) (routerOnPlan, string, routerOnNeed) {
	if !in.Recorded {
		return routerOnPlan{}, "the router service is not installed. Install it once with `looptender router service install`, then run `looptender router on` again", routerOnNeed{}
	}
	if in.Record.Port <= 0 {
		return routerOnPlan{}, "the router service was installed without a fixed port. Install it again with `looptender router service install`, then run `looptender router on` again", routerOnNeed{}
	}
	if in.Catalog == nil {
		return routerOnPlan{}, "the accounts catalog cannot be read. Check it with `looptender accounts list`", routerOnNeed{}
	}
	entries := routerAllEntries(*in.Catalog)
	if in.Set != nil {
		_, _, entries = routerSubscriptions(*in.Catalog, in.Set, in.UserHome, login.ProviderClaude)
	}
	dir := in.ClaudeDir
	if dir == "" && in.UserHome != "" {
		dir = filepath.Join(in.UserHome, ".claude")
	}
	if dir != "" && len(entries)+1 >= 2 {
		if _, ok := routerHomeSubscription(entries, dir, in.UserHome, login.ProviderClaude); !ok {
			refusal, need := routerOnMissingHome(in, dir)
			return routerOnPlan{}, refusal, need
		}
	}
	if len(entries) < 2 {
		if in.Set != nil {
			return routerOnPlan{}, fmt.Sprintf("switching needs at least two Claude Code subscriptions in the router's set; %d in it. Add one with `looptender router account add --account <label>`", len(entries)), routerOnNeed{}
		}
		return routerOnPlan{}, fmt.Sprintf("switching needs at least two connected Claude Code subscriptions; %d connected. Connect another with `looptender accounts connect --provider claude-code --label <name>`", len(entries)), routerOnNeed{}
	}
	if dir == "" {
		return routerOnPlan{}, "the home directory is unknown. Name Claude Code's directory with `looptender router on --claude-dir <directory>`", routerOnNeed{}
	}
	home, ok := routerHomeSubscription(entries, dir, in.UserHome, login.ProviderClaude)
	if !ok {
		refusal, need := routerOnMissingHome(in, dir)
		return routerOnPlan{}, refusal, need
	}
	scheme := "http"
	if in.Record.TLS {
		scheme = "https"
	}
	p := routerOnPlan{
		FrontURL:  fmt.Sprintf("%s://127.0.0.1:%d", scheme, in.Record.Port),
		TLS:       in.Record.TLS,
		Settings:  filepath.Join(dir, "settings.json"),
		ClaudeDir: dir,
		Home:      home,
	}
	for _, e := range entries {
		p.Order = append(p.Order, routerEntryLabel(entries, e.ID))
		p.IDs = append(p.IDs, e.ID)
	}
	return p, "", routerOnNeed{}
}

func routerOnMissingHome(in routerOnInputs, dir string) (string, routerOnNeed) {
	if in.Set != nil {
		all := routerAllEntries(*in.Catalog)
		if id, found := routerHomeSubscription(all, dir, in.UserHome, login.ProviderClaude); found {
			return "the Claude Code directory " + dir + " belongs to a subscription that is not in the router's set. Add it with `looptender router account add --account " + shellQuote(routerEntryLabel(all, id)) + "`", routerOnNeed{kind: routerNeedRouterSet, id: id}
		}
	}
	add := "looptender accounts add --provider claude-code --selection explicit_directory --account-dir " + shellQuote(dir) + " --label <name>"
	need := routerOnNeed{}
	if in.UserHome != "" && canonicalDir(dir) == canonicalDir(filepath.Join(in.UserHome, ".claude")) {
		add = "looptender accounts add --provider claude-code --selection inherited --label <name>"
		need.kind = routerNeedDefaultLogin
	}
	return "the Claude Code directory " + dir + " is not a connected subscription, so its sessions have no home to come back to. Add it with `" + add + "`", need
}

type routerCodexPlan struct {
	FrontURL  string
	Profile   string
	CodexHome string
	Order     []string
}

func planCodexRouterOn(in routerOnInputs, codexHome string) (routerCodexPlan, string) {
	if !in.Recorded {
		return routerCodexPlan{}, "the router service is not installed. Install it once with `looptender router service install`, then run `looptender router on --codex-home " + shellQuote(codexHome) + "` again"
	}
	if in.Record.Port <= 0 || !in.Record.TLS {
		return routerCodexPlan{}, "Codex is switched only through the front's loopback certificate, and the router service was installed without a fixed port or without it. Install it again with `looptender router service install`"
	}
	if in.Catalog == nil {
		return routerCodexPlan{}, "the accounts catalog cannot be read. Check it with `looptender accounts list`"
	}
	_, _, entries := routerSubscriptions(*in.Catalog, in.Set, in.UserHome, login.ProviderCodex)
	if len(entries) < 2 {
		return routerCodexPlan{}, fmt.Sprintf("switching needs at least two Codex subscriptions in the router's set; %d in it. Add one with `looptender router account add --account <label>`", len(entries))
	}
	if _, ok := routerHomeSubscription(entries, codexHome, in.UserHome, login.ProviderCodex); !ok {
		return routerCodexPlan{}, "the Codex home " + codexHome + " is not a Codex subscription in the router's set, so its sessions have no home to come back to. Connect it with `looptender accounts connect --provider codex --label <name>` or add it with `looptender router account add --account <label>`"
	}
	p := routerCodexPlan{
		FrontURL:  fmt.Sprintf("https://127.0.0.1:%d%s", in.Record.Port, routerCodexPrefix),
		Profile:   filepath.Join(codexHome, pointer.CodexProfileFile),
		CodexHome: codexHome,
	}
	for _, e := range entries {
		p.Order = append(p.Order, routerEntryLabel(entries, e.ID))
	}
	return p, ""
}

func routerEntryLabel(entries []accounts.Entry, id string) string {
	for _, e := range entries {
		if e.ID == id && e.Label != "" {
			return e.Label
		}
	}
	return id
}

func routerFrontAnswers(ctx context.Context, frontURL, certFile string) bool {
	tr := &http.Transport{Proxy: nil, DisableKeepAlives: true}
	if strings.HasPrefix(frontURL, "https://") {
		pem, err := os.ReadFile(certFile)
		if err != nil {
			return false
		}
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(pem) {
			return false
		}
		tr.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, frontURL+front.HealthPath, nil)
	if err != nil {
		return false
	}
	resp, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var body struct {
		Front int `json:"front"`
	}
	return resp.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body) == nil && body.Front == front.Protocol
}

func routerJoinAfterConnect(id, provider string) string {
	dir, err := resolveRouterDir("")
	if err != nil {
		return ""
	}
	return routerJoinIn(dir, id, provider)
}

func routerJoinIn(dir, id, provider string) string {
	if provider != login.ProviderClaude {
		return ""
	}
	if _, err := channel.CheckDirectory(dir); err != nil {
		return ""
	}
	st, err := readRouterState(dir)
	if err != nil {
		return ""
	}
	if !st.Enabled {
		return "Subscription switching is off; turn it on with `looptender router on`."
	}
	if routerInSet(st.Accounts, id) {
		return "Subscription switching is on and will use it."
	}
	st.Accounts = append(st.Accounts, id)
	if writePrivateJSON(filepath.Join(dir, routerStateFileName), st) != nil {
		return "Subscription switching is on, but it could not be added to the router's set; add it with `looptender router account add --account " + id + "`."
	}
	return "Subscription switching is on and will use it. " + routerPlanTermsLine
}

func routerAccountCommand(e env, args []string) int {
	if len(args) == 0 || (args[0] != "add" && args[0] != "remove" && args[0] != "list") {
		e.errf("usage: router account add|remove|list [--account LABEL] [--dir DIR] [--accounts DIR]")
		return exitUsage
	}
	op := args[0]
	fs := flag.NewFlagSet("router account "+op, flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	dirFlag := fs.String("dir", "", "the router's private directory")
	accountsFlag := fs.String("accounts", "", "accounts catalog directory (default: the one the router service uses)")
	account := fs.String("account", "", "label or id of a connected Claude Code or Codex subscription")
	if fs.Parse(args[1:]) != nil || fs.NArg() != 0 || (op != "list" && *account == "") {
		e.errf("usage: router account add|remove|list [--account LABEL] [--dir DIR] [--accounts DIR]")
		return exitUsage
	}
	if op != "list" && supervisedCaller() {
		e.errf("router: refused inside a supervised session or BB thread; run from an ordinary terminal")
		return exitFailed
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
	checkRouterPointers(e.ctx, dir)
	accDir := *accountsFlag
	if accDir == "" {
		if rec, ok, err := readRouterServiceRecord(dir); err == nil && ok {
			accDir = rec.AccountsDir
		}
	}
	if accDir == "" {
		accDir, _ = accountsDirectory("")
	}
	cat, err := loadRouterCatalog(accDir)
	if err != nil {
		e.errf("router: the accounts catalog cannot be read")
		return exitFailed
	}
	all := routerSetEntries(cat)
	st, err := readRouterState(dir)
	if err != nil {
		e.errf("router: the router state cannot be read")
		return exitFailed
	}
	if op == "list" {
		if len(st.Accounts) == 0 {
			fmt.Fprintln(e.stdout, "router set: empty; no subscription is switched to until `looptender router on` or `looptender router account add --account <label>` adds one")
		}
		for _, en := range all {
			mark := "out"
			if routerInSet(st.Accounts, en.ID) {
				mark = "in"
			}
			fmt.Fprintf(e.stdout, "  %s: %s\n", routerEntryLabel(all, en.ID), mark)
		}
		return exitOK
	}
	id := ""
	for _, en := range all {
		if en.ID == *account || en.Label == *account {
			id = en.ID
		}
	}
	if id == "" {
		e.errf("router: no connected Claude Code or Codex subscription is named %q", *account)
		return exitFailed
	}
	set := append([]string{}, st.Accounts...)
	label := routerEntryLabel(all, id)
	if op == "add" {
		if !routerInSet(set, id) {
			set = append(set, id)
		}
		st.Accounts = set
		if err := writePrivateJSON(filepath.Join(dir, routerStateFileName), st); err != nil {
			e.errf("router: the router state could not be saved")
			return exitFailed
		}
		fmt.Fprintln(e.stdout, routerPlanTermsLine)
		fmt.Fprintf(e.stdout, "router: %s is in the router's set\n", label)
		return exitOK
	}
	if ps, err := readPointerState(dir); err == nil {
		userHome, _ := os.UserHomeDir()
		for _, pe := range ps.Entries {
			if h, ok := routerHomeSubscription(all, filepath.Dir(pe.Path), userHome, routerPointerProvider(pe.Path)); ok && h == id {
				e.errf("router: %s is the own subscription of %s, which switching is on for; turn switching off with `looptender router off` first", label, filepath.Dir(pe.Path))
				return exitFailed
			}
		}
	}
	next := []string{}
	for _, s := range set {
		if s != id {
			next = append(next, s)
		}
	}
	st.Accounts = next
	if err := writePrivateJSON(filepath.Join(dir, routerStateFileName), st); err != nil {
		e.errf("router: the router state could not be saved")
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "router: %s is out of the router's set\n", label)
	return exitOK
}

func routerSetFromCatalog(routerDir, accountsDir string) ([]string, string) {
	if accountsDir == "" {
		if rec, ok, err := readRouterServiceRecord(routerDir); err == nil && ok {
			accountsDir = rec.AccountsDir
		}
	}
	if accountsDir == "" {
		accountsDir, _ = accountsDirectory("")
	}
	cat, err := loadRouterCatalog(accountsDir)
	if err != nil {
		return []string{}, "Router set: empty, because the accounts catalog cannot be read. Add subscriptions with `looptender router account add --account <label>`."
	}
	all := routerAllEntries(cat)
	if len(all) == 0 {
		return []string{}, "Router set: empty. Add subscriptions with `looptender router account add --account <label>`."
	}
	ids, labels := []string{}, []string{}
	for _, e := range all {
		ids = append(ids, e.ID)
		labels = append(labels, routerEntryLabel(all, e.ID))
	}
	return ids, "Router set: " + strings.Join(labels, ", ") + ". Change it with `looptender router account add|remove`."
}
