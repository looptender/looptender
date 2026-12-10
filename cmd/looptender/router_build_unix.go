//go:build unix

package main

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/router/channel"
	"github.com/looptender/looptender/internal/router/core"
	"github.com/looptender/looptender/internal/router/login"
)

var routerLoginStore = login.Config{}

type routerHandler struct {
	*core.Router
	reader  *login.Reader
	order   []string
	entries map[string]accounts.Entry
	pointer *pointerStateCache
}

func (h *routerHandler) Status() channel.Status {
	c := h.Router.Counts()
	st := channel.Status{Decisions: c.Decisions, Routed: c.Routed, NoRoom: c.NoRoom, LoginUnavailable: c.LoginUnavailable}
	states := map[string]login.State{}
	if h.reader != nil {
		states = h.reader.States()
	}
	for _, id := range h.order {
		s, ok := states[id]
		if !ok {
			s = login.State{State: "not_read"}
		}
		e := h.entries[id]
		dir := ""
		if e.Mode == "explicit_directory" {
			dir = e.Directory
		}
		st.Subscriptions = append(st.Subscriptions, channel.SubscriptionStatus{ID: id, Label: e.Label, Dir: dir, Login: s.State, At: s.At, Until: s.Until, Person: s.Person})
	}
	if h.pointer != nil {
		if ps, ok := h.pointer.load(); ok {
			st.Clients = len(ps.Entries)
		}
	}
	return st
}

func (h *routerHandler) RetryLogin(subscription string) int {
	if h.reader == nil {
		return 0
	}
	return h.reader.Retry(subscription)
}

func buildRouterHandler(routerDir string, cat *accounts.File, home string) *routerHandler {
	h := &routerHandler{pointer: &pointerStateCache{dir: routerDir}, entries: map[string]accounts.Entry{}}
	var cfg core.Config
	if cat != nil {
		var subs []login.Subscription
		for _, entry := range cat.Entries {
			if entry.Provider != login.ProviderClaude {
				continue
			}
			dir := entry.Directory
			if entry.Mode != "explicit_directory" {
				dir = ""
			}
			cfg.Order = append(cfg.Order, entry.ID)
			h.entries[entry.ID] = entry
			subs = append(subs, login.Subscription{ID: entry.ID, Provider: entry.Provider, Dir: dir})
		}
		lc := routerLoginStore
		lc.Subscriptions = subs
		lc.Home = home
		lc.ReadAccount = true
		h.reader = login.New(lc)
		cfg.Logins = h.reader
		h.order = cfg.Order
		entries := append([]accounts.Entry(nil), cat.Entries...)
		cfg.HomeFor = func(client string) (string, bool) {
			ps, ok := h.pointer.load()
			if !ok {
				return "", false
			}
			for _, pe := range ps.Entries {
				if pe.ClientID == client {
					return routerHomeSubscription(entries, filepath.Dir(pe.Path), home)
				}
			}
			return "", false
		}
	}
	h.Router = core.New(cfg)
	return h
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

func routerHomeSubscription(entries []accounts.Entry, settingsDir, home string) (string, bool) {
	want := canonicalDir(settingsDir)
	var matches []string
	for _, e := range entries {
		if e.Provider != login.ProviderClaude {
			continue
		}
		var dir string
		switch e.Mode {
		case "explicit_directory":
			dir = e.Directory
		case "inherited":
			if home == "" {
				continue
			}
			dir = filepath.Join(home, ".claude")
		default:
			continue
		}
		if dir != "" && canonicalDir(dir) == want {
			matches = append(matches, e.ID)
		}
	}
	if len(matches) == 0 {
		return "", false
	}
	sort.Strings(matches)
	return matches[0], true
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
	ID     string    `json:"id"`
	Label  string    `json:"label"`
	Login  string    `json:"login"`
	At     time.Time `json:"at,omitempty"`
	Until  time.Time `json:"until,omitempty"`
	Person bool      `json:"person,omitempty"`
	Text   string    `json:"text"`
}

func routerSubscriptionsOut(subs []channel.SubscriptionStatus) []routerSubscriptionOut {
	out := make([]routerSubscriptionOut, 0, len(subs))
	for _, s := range subs {
		label := s.Label
		if label == "" {
			label = s.ID
		}
		text := routerLoginText(s.Login, s.Dir)
		switch {
		case s.Person:
			text += ". Not read again until you run `looptender router retry --account " + shellQuote(label) + "`"
		case !s.Until.IsZero():
			text += ". Read again after " + s.Until.Local().Format("15:04") + ", or now with `looptender router retry --account " + shellQuote(label) + "`"
		}
		out = append(out, routerSubscriptionOut{ID: s.ID, Label: label, Login: s.Login, At: s.At, Until: s.Until, Person: s.Person, Text: text})
	}
	return out
}

func routerLoginText(state, dir string) string {
	signIn := "claude auth login"
	open := "claude"
	if dir != "" {
		signIn = "CLAUDE_CONFIG_DIR=" + shellQuote(dir) + " claude auth login"
		open = "CLAUDE_CONFIG_DIR=" + shellQuote(dir) + " claude"
	}
	const pass = "; requests stay on each session's own login"
	switch state {
	case login.StateReadable:
		return "login readable, can take requests"
	case "not_read":
		return "not needed yet; its login is read the first time another subscription is full"
	case login.StateMissing:
		return "no login found" + pass + ". Sign in with `" + signIn + "`"
	case login.StateExpired:
		return "login expired and not refreshed" + pass + ". Open `" + open + "` once so Claude Code refreshes it"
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
