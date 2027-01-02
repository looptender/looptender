package main

import (
	"encoding/json"
	"errors"
	"flag"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
	"io"
	"os"
	"path/filepath"
	"time"
)

const (
	notifySettingsFile = "notify-settings.json"
	notifyMenuFile     = "menu-notifying.json"
	notifyMenuFresh    = 6 * time.Minute
	notifyMenuLock     = "menu-notifying"
)

type notifySettings struct {
	Version   int             `json:"version"`
	Kinds     map[string]bool `json:"kinds,omitempty"`
	Browser   bool            `json:"browser,omitempty"`
	UpdatedAt time.Time       `json:"updatedAt,omitempty"`
}

type notifyMenuBeat struct {
	Version   int       `json:"version"`
	At        time.Time `json:"at"`
	Notifying bool      `json:"notifying"`
	PID       int       `json:"pid,omitempty"`
}

type notifyState struct {
	Kinds   map[string]bool `json:"kinds"`
	Browser bool            `json:"browser"`
	Menu    notifyMenuState `json:"menu"`
}

type notifyMenuState struct {
	Notifying     bool       `json:"notifying"`
	LastRunningAt *time.Time `json:"lastRunningAt,omitempty"`
}

func notifyKindKnown(kind string) bool {
	for _, k := range noticeKinds {
		if k == kind {
			return true
		}
	}
	return false
}

func notifyRead(dir, name string, into any) bool {
	if dir == "" {
		return false
	}
	b, err := snapshot.ReadRegular(filepath.Join(dir, name), 64<<10)
	return err == nil && json.Unmarshal(b, into) == nil
}

func notifyWrite(dir, name string, v any) error {
	if dir == "" {
		return errors.New("no panel directory")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, name+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmp.Name(), 0o600)
	return os.Rename(tmp.Name(), filepath.Join(dir, name))
}

func readNotifyState(dir string, now time.Time) *notifyState {
	var s notifySettings
	notifyRead(dir, notifySettingsFile, &s)
	st := &notifyState{Kinds: map[string]bool{}, Browser: s.Browser}
	for _, k := range noticeKinds {
		on, chosen := s.Kinds[k]
		if !chosen {
			on = noticeDefaultOn[k]
		}
		st.Kinds[k] = on
	}
	var beat notifyMenuBeat
	if notifyRead(dir, notifyMenuFile, &beat) && !beat.At.IsZero() {
		at := beat.At
		st.Menu.LastRunningAt = &at
		st.Menu.Notifying = beat.Notifying && now.Sub(at) >= 0 && now.Sub(at) < notifyMenuFresh
	}
	return st
}

func setNotify(dir, kind string, browser *bool, on bool, now time.Time) error {
	var s notifySettings
	notifyRead(dir, notifySettingsFile, &s)
	s.Version, s.UpdatedAt = 1, now.UTC()
	if browser != nil {
		s.Browser = *browser
	} else {
		if !notifyKindKnown(kind) {
			return errors.New("unknown kind")
		}
		if s.Kinds == nil {
			s.Kinds = map[string]bool{}
		}
		s.Kinds[kind] = on
	}
	return notifyWrite(dir, notifySettingsFile, s)
}

func notifyBeatLock(dir string) (*lock.Lock, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	var err error
	for i := 0; i < 100; i++ {
		var l *lock.Lock
		if l, err = lock.AcquireNamed(dir, notifyMenuLock); err == nil {
			return l, nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return nil, err
}

var notifyBeatAlive = pollerProcessAlive

func notifyBeatLive(beat notifyMenuBeat, now time.Time) bool {
	age := now.Sub(beat.At)
	return age > -time.Minute && age < notifyMenuFresh && notifyBeatAlive(beat.PID)
}

func notifyBeat(dir string, notifying bool, pid int, now time.Time) error {
	l, err := notifyBeatLock(dir)
	if err != nil {
		return err
	}
	defer l.Release()
	if !notifying && pid > 0 {
		var cur notifyMenuBeat
		if notifyRead(dir, notifyMenuFile, &cur) && cur.PID != 0 && cur.PID != pid && notifyBeatLive(cur, now) {
			return nil
		}
	}
	return notifyWrite(dir, notifyMenuFile, notifyMenuBeat{Version: 1, At: now.UTC(), Notifying: notifying, PID: pid})
}

func panelNotifyCommand(e env, args []string) int {
	usage := func() int {
		e.errf("panel notify: usage: looptender panel notify set --kind KIND (--on|--off) | heartbeat [--notifying=true|false]")
		return exitUsage
	}
	if len(args) == 0 {
		return usage()
	}
	fs := flag.NewFlagSet("panel notify", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	panelDir := fs.String("panel-directory", "", "")
	dir := ""
	switch args[0] {
	case "set":
		kind := fs.String("kind", "", "")
		on, off := fs.Bool("on", false, ""), fs.Bool("off", false, "")
		if fs.Parse(args[1:]) != nil || fs.NArg() != 0 || *on == *off || !notifyKindKnown(*kind) {
			return usage()
		}
		dir = panelClientsDir(*panelDir)
		if setNotify(dir, *kind, nil, *on, time.Now()) != nil {
			e.errf("panel notify: could not save")
			return exitFailed
		}
	case "heartbeat":
		notifying := fs.Bool("notifying", true, "")
		pid := fs.Int("pid", 0, "")
		if fs.Parse(args[1:]) != nil || fs.NArg() != 0 {
			return usage()
		}
		dir = panelClientsDir(*panelDir)
		if *pid < 0 || notifyBeat(dir, *notifying, *pid, time.Now()) != nil {
			e.errf("panel notify: could not save")
			return exitFailed
		}
		if *notifying {
			checkRouterPointers(e.ctx, "")
		}
	default:
		return usage()
	}
	return exitOK
}
