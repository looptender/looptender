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

type daemonWritePlace struct {
	role string
	dir  string
}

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

type errNotWritable struct {
	place daemonWritePlace
	dir   string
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

func checkDaemonWritable(cfg *config.Config) error {
	for _, p := range daemonWritePlaces(cfg) {
		if dir, err := probeWritable(p.dir); err != nil {
			return &errNotWritable{place: p, dir: dir, cause: err}
		}
	}
	return nil
}

func probeWritable(dir string) (string, error) {
	p := filepath.Clean(dir)
	for {
		info, err := os.Stat(p)
		if err == nil {
			if !info.IsDir() {
				return p, errors.New(errNotADirectory)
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

func bareCause(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}
