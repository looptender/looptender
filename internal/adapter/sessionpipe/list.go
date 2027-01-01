package sessionpipe

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/snapshot"
)

const MaxListed = 50

const (
	ListedWorking = "working"
	ListedIdle    = "idle"
	ListedWaiting = "waiting on a person"
	ListedError   = "error"
	ListedEnded   = "ended"
	ListedQuiet   = "quiet"
)

type Listed struct {
	Session  string    `json:"session"`
	State    string    `json:"state"`
	LastSeen time.Time `json:"lastSeen"`
}

type Listing struct {
	Sessions []Listed `json:"sessions"`
	Partial  bool     `json:"partial"`
}

type listedSession struct {
	a *Adapter
	s readState
}

func tailLines(path string) (lines [][]byte, partial bool, err error) {
	before, err := snapshot.Stat(path)
	if err != nil {
		return nil, false, fmt.Errorf("the sessionpipe events file cannot be read: %w", pathless(err))
	}
	if !before.Mode().IsRegular() {
		return nil, false, ErrNotRegular
	}
	if refused, known := othersCanWrite(path, before); known && refused {
		return nil, false, ErrWritableByOthers
	}
	f, err := openEvents(path)
	if err != nil {
		return nil, false, fmt.Errorf("the sessionpipe events file cannot be read: %w", pathless(err))
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, false, fmt.Errorf("the sessionpipe events file cannot be read: %w", pathless(err))
	}
	if !info.Mode().IsRegular() || !os.SameFile(before, info) {
		return nil, false, errors.New("the sessionpipe events file changed while it was opened")
	}
	size, start := info.Size(), int64(0)
	partial = size > MaxReadPerCheck
	if partial {
		start = size - MaxReadPerCheck
	}
	buf := make([]byte, size-start)
	n, rerr := f.ReadAt(buf, start)
	if rerr != nil && !errors.Is(rerr, io.EOF) {
		return nil, false, fmt.Errorf("the sessionpipe events file cannot be read: %w", pathless(rerr))
	}
	buf = buf[:n]
	if partial {
		nl := bytes.IndexByte(buf, '\n')
		if nl < 0 {
			return nil, true, nil
		}
		buf = buf[nl+1:]
	}
	if last := bytes.LastIndexByte(buf, '\n'); last < 0 {
		buf = nil
	} else {
		buf = buf[:last+1]
	}
	return bytes.Split(buf, []byte{'\n'}), partial, nil
}

func List(path string, now time.Time) (Listing, error) {
	lines, partial, err := tailLines(path)
	if err != nil {
		return Listing{}, err
	}
	seen := map[string]*listedSession{}
	var order []string
	for _, line := range lines {
		if len(line) > MaxLine || len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var e event
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		if e.Tier == nil || *e.Tier != 0 || e.Protocol == nil || *e.Protocol != 1 {
			return Listing{}, ErrNotTierZero
		}
		ref := e.Harness.Name + ":" + e.Session.ID
		if harness, id, ok := config.SplitSessionpipeRef(ref); !ok || harness != e.Harness.Name || id != e.Session.ID {
			continue
		}
		l := seen[ref]
		if l == nil {
			a := New(config.Sessionpipe{Session: ref}, "")
			a.CheckAt(now)
			l = &listedSession{a: a}
			seen[ref] = l
			order = append(order, ref)
		}
		if err := l.a.apply(line, &l.s); err != nil {
			return Listing{}, err
		}
	}
	out := Listing{Partial: partial}
	for _, ref := range order {
		l := seen[ref]
		if !l.s.Seen {
			continue
		}
		out.Sessions = append(out.Sessions, Listed{Session: ref, State: listedState(l.a.observation(l.s, true)), LastSeen: l.s.LastAt.UTC()})
	}
	sort.SliceStable(out.Sessions, func(i, j int) bool { return out.Sessions[i].LastSeen.After(out.Sessions[j].LastSeen) })
	if len(out.Sessions) > MaxListed {
		out.Sessions, out.Partial = out.Sessions[:MaxListed], true
	}
	return out, nil
}

func listedState(o decide.Observation) string {
	switch {
	case o.Gone:
		return ListedEnded
	case o.AwaitingInput:
		return ListedWaiting
	case o.State == decide.Active:
		return ListedWorking
	case o.State == decide.Idle:
		return ListedIdle
	case o.State == decide.Error:
		return ListedError
	}
	return ListedQuiet
}
