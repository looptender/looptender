package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/session"
)

// A daemon writes in several places long after it starts: its state
// directory on every check, the shared session claim directory before acting
// on a session, and the loop registry. (The panel's directory is written by
// commands and the panel, never by the daemon, so it is not probed.) A daemon
// started from a sandboxed agent shell (macOS Seatbelt, for one) inherits the
// sandbox, starts cleanly and then fails every check that needs one of those
// places, hours later and without waking anyone. So start, in both modes, and
// the daemon itself, before anything else, create and remove a probe file in
// each of them and refuse to start when one cannot be written.

// daemonWritePlace is a directory a running daemon must be able to write.
type daemonWritePlace struct {
	role string // what the daemon keeps there, for the refusal
	dir  string
}

// daemonWritePlaces lists them for this loop. A place that cannot be
// resolved at all is left out: the command that resolves it reports that
// in its own words.
func daemonWritePlaces(cfg *config.Config) []daemonWritePlace {
	places := []daemonWritePlace{{"the loop's state", cfg.Loop.StateDir}}
	if dir, _, err := session.Lookup(); err == nil && dir != "" {
		places = append(places, daemonWritePlace{"session claims", dir})
	}
	if dir, err := registryDirectory(""); err == nil {
		places = append(places, daemonWritePlace{"the loop registry", dir})
	}
	return places
}

// errNotWritable names the directory that cannot be written and why.
type errNotWritable struct {
	place daemonWritePlace
	dir   string // the directory probed: place.dir or its nearest existing parent
	cause error
}

func (e *errNotWritable) Error() string {
	where := e.place.dir
	if e.dir != e.place.dir {
		where += " (its parent " + e.dir + " cannot be written to create it)"
	}
	return fmt.Sprintf("%s cannot be written by this process: %v. It is where the daemon keeps %s. "+
		"This command was most likely run from a sandboxed agent shell, and a daemon started from it would inherit the sandbox and fail every later check that needs this directory. "+
		"Run the command from a person's terminal, or install the service with `looptender service install`",
		where, e.cause, e.place.role)
}

// checkDaemonWritable probes every place in order and returns the first
// that cannot be written. Nothing is created but the probe file, which is
// removed again; a missing directory is judged by its nearest existing
// parent, where the daemon would have to create it.
func checkDaemonWritable(cfg *config.Config) error {
	for _, p := range daemonWritePlaces(cfg) {
		if dir, err := probeWritable(p.dir); err != nil {
			return &errNotWritable{place: p, dir: dir, cause: err}
		}
	}
	return nil
}

// probeWritable creates and removes a file in dir, or in its nearest existing
// parent when dir does not exist yet. It returns the directory it probed.
func probeWritable(dir string) (string, error) {
	p := filepath.Clean(dir)
	for {
		info, err := os.Stat(p)
		if err == nil {
			if !info.IsDir() {
				return p, errors.New("not a directory")
			}
			break
		}
		parent := filepath.Dir(p)
		if !errors.Is(err, fs.ErrNotExist) || parent == p {
			return p, bareCause(err)
		}
		p = parent
	}
	f, err := os.CreateTemp(p, ".looptender-write-probe-*")
	if err != nil {
		return p, bareCause(err)
	}
	name := f.Name()
	closeErr := f.Close()
	if err := os.Remove(name); err != nil {
		return p, bareCause(err)
	}
	return p, bareCause(closeErr)
}

// bareCause drops the path a *fs.PathError repeats: the message names the
// directory itself, and never the probe file's random name.
func bareCause(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}
