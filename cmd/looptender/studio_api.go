package main

// The Studio API, version 2 (docs/studio-api.md, docs/studio-api.schema.json).
// It is served by the panel process under the session path, behind the same
// guard and session as the panel page, and adds no new authority: its changes
// go through the panel's existing review, confirm and person-only rules.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/accountuse"
)

const (
	studioAPIPrefix     = "api/v2/"
	studioSnapshotPath  = "api/v2/snapshot"
	studioEventsPath    = "api/v2/events"
	studioLoopsPrefix   = "api/v2/loops/"
	studioPagePrefix    = "studio/"
	studioOpenKey       = "studio" // the opening key that lands on Studio
	studioSchemaVersion = 1
	studioMaxStreams    = 8
	studioKeepAlive     = 25 * time.Second
	studioCacheFor      = 2 * time.Second
	studioMaxLanes      = 20
	studioMaxAccounts   = 32
	studioMaxWindows    = 8
)

// studioAction is a change the Studio API offers in schema 1.
var studioAction = map[string]bool{"pause": true, "stop": true, "resume": true}

type studioSummary struct {
	Loops    int `json:"loops"`
	Working  int `json:"working"`
	NeedsYou int `json:"needsYou"`
	AtLimit  int `json:"atLimit"`
	Lanes    int `json:"lanes"`
	Inactive int `json:"inactive"`
	Archived int `json:"archived"`
}

type studioNeed struct {
	Key     string     `json:"key"`
	Loop    string     `json:"loop"`
	Kind    string     `json:"kind"`
	Waiting string     `json:"waiting,omitempty"`
	By      string     `json:"by,omitempty"`
	Reason  string     `json:"reason"`
	Since   *time.Time `json:"since,omitempty"`
	Actions []string   `json:"actions"`
}

type studioLane struct {
	Number int    `json:"number"`
	State  string `json:"state"`
	Phrase string `json:"phrase"`
	Title  string `json:"title,omitempty"`
}

type studioLanes struct {
	Availability string       `json:"availability"`
	Usage        string       `json:"usage"`
	Items        []studioLane `json:"items"`
	Omitted      int          `json:"omitted"`
}

type studioSends struct {
	Used int64 `json:"used"`
	Max  int64 `json:"max"`
}

type studioLoop struct {
	Key        string       `json:"key"`
	Name       string       `json:"name"`
	State      string       `json:"state"`
	Phrase     string       `json:"phrase"`
	Reason     string       `json:"reason"`
	NeedsYou   bool         `json:"needsYou"`
	Provider   string       `json:"provider,omitempty"`
	Model      string       `json:"model,omitempty"`
	Account    string       `json:"account,omitempty"`
	CheckedAt  *time.Time   `json:"checkedAt,omitempty"`
	Supervisor string       `json:"supervisor"`
	Can        []string     `json:"can"`
	Sends      *studioSends `json:"sends,omitempty"`
	UsageBurn  string       `json:"usageBurn,omitempty"`
	Lanes      studioLanes  `json:"lanes"`
	Inactive   bool         `json:"inactive"`
	Archived   bool         `json:"archived"`
}

type studioBurn struct {
	State          string     `json:"state"`
	Text           string     `json:"text,omitempty"`
	PercentPerHour *float64   `json:"percentPerHour,omitempty"`
	ExhaustsAt     *time.Time `json:"exhaustsAt,omitempty"`
	BeforeReset    bool       `json:"beforeReset,omitempty"`
}

type studioWindow struct {
	Name             string     `json:"name"`
	Kind             string     `json:"kind,omitempty"`
	UsedPercent      *float64   `json:"usedPercent,omitempty"`
	RemainingPercent *float64   `json:"remainingPercent,omitempty"`
	ResetsAt         *time.Time `json:"resetsAt,omitempty"`
	Ended            bool       `json:"ended,omitempty"`
	Burn             studioBurn `json:"burn"`
}

type studioAccount struct {
	ID         string         `json:"id,omitempty"`
	Label      string         `json:"label"`
	Provider   string         `json:"provider"`
	State      string         `json:"state"`
	Text       string         `json:"text,omitempty"`
	Freshness  string         `json:"freshness,omitempty"`
	ObservedAt *time.Time     `json:"observedAt,omitempty"`
	Loops      []string       `json:"loops"`
	Warning    string         `json:"warning,omitempty"`
	Windows    []studioWindow `json:"windows"`
}

type studioAccounts struct {
	State    string          `json:"state"`
	Complete bool            `json:"complete"`
	Items    []studioAccount `json:"items"`
	Omitted  int             `json:"omitted,omitempty"`
}

type studioSnapshot struct {
	SchemaVersion int            `json:"schemaVersion"`
	ReadAt        time.Time      `json:"readAt"`
	Complete      bool           `json:"complete"`
	Build         string         `json:"build,omitempty"`
	Summary       studioSummary  `json:"summary"`
	NeedsYou      []studioNeed   `json:"needsYou"`
	Loops         []studioLoop   `json:"loops"`
	Accounts      studioAccounts `json:"accounts"`
}

type studioInfo struct {
	SchemaVersion int    `json:"schemaVersion"`
	Build         string `json:"build,omitempty"`
	Changes       string `json:"changes"`
	Person        bool   `json:"person"`
	Presence      bool   `json:"presence"`
	Form          string `json:"form,omitempty"`
}

// studioLoopName is the loop's one display name, the same on every surface.
func studioLoopName(l dockLoop) string {
	if l.Naming != nil && strings.TrimSpace(l.Naming.DisplayName) != "" {
		return l.Naming.DisplayName
	}
	return l.Name
}

// studioSendsOf reads the send bound from the loop's limits: absent when the
// loop has none or its use is unknown, never a zero.
func studioSendsOf(l dockLoop) *studioSends {
	for _, lim := range l.Limits {
		if lim.Label == "Messages sent" && lim.Used != nil && lim.Max != nil && !lim.Unknown {
			return &studioSends{Used: *lim.Used, Max: *lim.Max}
		}
	}
	return nil
}

func studioCan(can []string) []string {
	out := []string{}
	for _, a := range can {
		if studioAction[a] {
			out = append(out, a)
		}
	}
	return out
}

// buildStudioSnapshot projects one dock report into the Studio snapshot. It
// is pure: every word and number comes from the report.
func buildStudioSnapshot(r dockReport, build string) studioSnapshot {
	out := studioSnapshot{SchemaVersion: studioSchemaVersion, ReadAt: r.ReadAt, Complete: r.Complete, Build: build,
		NeedsYou: []studioNeed{}, Loops: []studioLoop{}}
	accountOf := map[string]string{}
	for _, a := range r.AccountUse {
		for _, lu := range a.Loops {
			if lu.Basis != "unknown" && accountOf[lu.Loop] == "" {
				accountOf[lu.Loop] = a.Label
			}
		}
	}
	can := map[string][]string{}
	needs := map[string]bool{}
	for _, n := range r.NeedsYou {
		needs[n.Key] = true
	}
	for _, l := range r.Loops {
		row := studioLoop{Key: l.Key, Name: studioLoopName(l), State: l.State, Phrase: l.Phrase, Reason: l.Detail, NeedsYou: needs[l.Key],
			Provider: l.Provider, Model: l.Model, Account: accountOf[l.Name], CheckedAt: l.LastCheck.At, Supervisor: l.Supervisor,
			Can: studioCan(l.Can), Sends: studioSendsOf(l), Inactive: l.Inactive, Archived: l.Archived != nil}
		if w := l.Waiting; w != nil && w.Reason != "" {
			row.Reason = w.Reason
		}
		if u := l.UsageBurn; u != nil {
			row.UsageBurn = u.Words
		}
		row.Lanes = studioLanes{Availability: l.Lanes.Availability, Usage: "not_reported", Items: []studioLane{}, Omitted: l.Lanes.Omitted}
		if row.Lanes.Availability == "" {
			row.Lanes.Availability = "none"
		}
		for i, ln := range l.Lanes.Lanes {
			if i >= studioMaxLanes {
				row.Lanes.Omitted += len(l.Lanes.Lanes) - i
				break
			}
			row.Lanes.Items = append(row.Lanes.Items, studioLane{Number: ln.Number, State: ln.State, Phrase: ln.Phrase, Title: ln.Title})
		}
		can[l.Key] = row.Can
		switch {
		case row.Archived:
			out.Summary.Archived++
		case row.Inactive:
			out.Summary.Inactive++
		default:
			out.Summary.Loops++
			out.Summary.Lanes += len(row.Lanes.Items)
			switch l.State {
			case "supervising":
				out.Summary.Working++
			case "waiting_on_limit":
				out.Summary.AtLimit++
			}
		}
		out.Loops = append(out.Loops, row)
	}
	for _, n := range r.NeedsYou {
		actions := can[n.Key]
		if actions == nil {
			actions = []string{}
		}
		out.NeedsYou = append(out.NeedsYou, studioNeed{Key: n.Key, Loop: n.Loop, Kind: n.Kind, Waiting: n.Waiting, By: n.By, Reason: n.Reason, Since: n.Since, Actions: actions})
	}
	out.Summary.NeedsYou = len(out.NeedsYou)
	out.Accounts = studioAccountsOf(r.AccountUse)
	return out
}

func studioAccountsOf(uses []accountuse.AccountUse) studioAccounts {
	out := studioAccounts{State: "unavailable", Items: []studioAccount{}}
	if uses == nil {
		return out
	}
	out.State, out.Complete = "available", true
	for i, a := range uses {
		if i >= studioMaxAccounts {
			out.Omitted = len(uses) - i
			out.Complete = false
			break
		}
		row := studioAccount{ID: a.Handle, Label: a.Label, Provider: a.Provider, State: a.QuotaState, Text: a.QuotaText, Freshness: a.Freshness, ObservedAt: a.ReadAt, Loops: []string{}, Windows: []studioWindow{}}
		for _, lu := range a.Loops {
			if lu.Basis != "unknown" {
				row.Loops = append(row.Loops, lu.Loop)
			}
		}
		if a.Warning != nil {
			row.Warning = a.Warning.Text
		}
		for j, w := range a.Windows {
			if j >= studioMaxWindows {
				break
			}
			sw := studioWindow{Name: w.Name, Kind: w.Kind, ResetsAt: w.ResetsAt, Ended: w.Ended,
				Burn: studioBurn{State: w.Projection.State, Text: w.Projection.Text, PercentPerHour: w.Projection.PercentPerHour, ExhaustsAt: w.Projection.ExhaustsAt, BeforeReset: w.Projection.BeforeReset}}
			// A reported reading carries its percentages; any other state
			// leaves them absent rather than zero.
			if a.QuotaState == "reported" {
				used, remaining := w.UsedPercent, w.RemainingPercent
				sw.UsedPercent, sw.RemainingPercent = &used, &remaining
			}
			if sw.Burn.State == "" {
				sw.Burn.State = "unavailable"
			}
			row.Windows = append(row.Windows, sw)
		}
		out.Items = append(out.Items, row)
	}
	return out
}

// studioAPI serves version 2 for one panel process.
type studioAPI struct {
	reader  *dockReader
	refresh time.Duration
	// dir is a directory of static Studio files served at studio/ until the
	// Studio module is mounted; "" serves nothing there. root holds it open.
	dir  string
	root *os.Root
	// page, when set, is the mounted Studio handler; it wins over dir.
	page http.Handler

	mu      sync.Mutex
	at      time.Time
	body    []byte
	streams int
}

func newStudioAPI(reader *dockReader, refresh time.Duration, dir string) (*studioAPI, error) {
	s := &studioAPI{reader: reader, refresh: refresh, dir: dir}
	if dir != "" {
		root, err := os.OpenRoot(dir)
		if err != nil {
			return nil, err
		}
		s.root = root
	}
	return s, nil
}

func (s *studioAPI) close() {
	if s != nil && s.root != nil {
		_ = s.root.Close()
	}
}

// snapshot returns the encoded snapshot from a read of the last two seconds,
// or from a new read.
func (s *studioAPI) snapshot(ctx context.Context) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.body != nil && time.Since(s.at) < studioCacheFor {
		return s.body, nil
	}
	rctx, cancel := context.WithTimeout(ctx, dockReadTimeout)
	defer cancel()
	report := s.reader.read(rctx, false)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(buildStudioSnapshot(report, dockBuildLabel(version))); err != nil {
		return nil, err
	}
	if buf.Len() > dockMaxResponse {
		return nil, errors.New("studio snapshot exceeds its bound")
	}
	s.at, s.body = time.Now(), buf.Bytes()
	return s.body, nil
}

// studioSameApartFromReadAt reports whether two encoded snapshots differ only
// in when they were read.
func studioSameApartFromReadAt(a, b []byte) bool {
	strip := func(body []byte) []byte {
		var m map[string]json.RawMessage
		if json.Unmarshal(body, &m) != nil {
			return body
		}
		delete(m, "readAt")
		out, _ := json.Marshal(m)
		return out
	}
	return a != nil && b != nil && bytes.Equal(strip(a), strip(b))
}

func studioInfoFor(h *panelHandler, session string) studioInfo {
	info := studioInfo{SchemaVersion: studioSchemaVersion, Build: dockBuildLabel(version), Changes: "off"}
	if c := h.changes; c != nil {
		info.Changes = "all"
		if c.controlsOnly {
			info.Changes = "controls"
		}
		info.Person = c.personOpened(session)
		info.Presence = info.Person && localPresence.Available() == nil
		info.Form = c.prepareValue(session)
	}
	return info
}

// serveGet answers a GET or HEAD under the session path that is the Studio
// API's or Studio's. False when rest is neither.
func (s *studioAPI) serveGet(w http.ResponseWriter, r *http.Request, h *panelHandler, rest, session string) bool {
	switch {
	case rest == studioAPIPrefix:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(studioInfoFor(h, session))
	case rest == studioSnapshotPath:
		body, err := s.snapshot(r.Context())
		if err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return true
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	case rest == studioEventsPath:
		s.serveEvents(w, r, h.state.touch)
	case rest == "studio":
		http.Redirect(w, r, "studio/", http.StatusFound)
	case strings.HasPrefix(rest, studioPagePrefix):
		s.servePage(w, r, strings.TrimPrefix(rest, studioPagePrefix))
	default:
		return false
	}
	return true
}

// serveEvents streams the snapshot: once at once, then whenever it changes.
func (s *studioAPI) serveEvents(w http.ResponseWriter, r *http.Request, touch func()) {
	if r.Method != http.MethodGet {
		http.Error(w, "refused", http.StatusMethodNotAllowed)
		return
	}
	s.mu.Lock()
	if s.streams >= studioMaxStreams {
		s.mu.Unlock()
		http.Error(w, "too many open streams", http.StatusServiceUnavailable)
		return
	}
	s.streams++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.streams--
		s.mu.Unlock()
	}()
	rc := http.NewResponseController(w)
	// The server's write timeout is for ordinary answers; a stream lives as
	// long as the page keeps it open.
	_ = rc.SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	if _, err := io.WriteString(w, "retry: 5000\n\n"); err != nil {
		return
	}
	ctx := r.Context()
	var last []byte
	send := func() bool {
		body, err := s.snapshot(ctx)
		if err != nil {
			return ctx.Err() == nil
		}
		if studioSameApartFromReadAt(last, body) {
			return true
		}
		last = body
		if _, err := fmt.Fprintf(w, "event: snapshot\ndata: %s\n\n", bytes.TrimRight(body, "\n")); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !send() {
		return
	}
	read := time.NewTicker(s.refresh)
	defer read.Stop()
	alive := time.NewTicker(studioKeepAlive)
	defer alive.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-read.C:
			touch()
			if !send() {
				return
			}
		case <-alive.C:
			if _, err := io.WriteString(w, ": keep-alive\n\n"); err != nil || rc.Flush() != nil {
				return
			}
		}
	}
}

// servePage serves Studio: the mounted handler, else the configured
// directory's files, read through an os.Root so no path leaves it.
func (s *studioAPI) servePage(w http.ResponseWriter, r *http.Request, name string) {
	if s.page != nil {
		http.StripPrefix(strings.TrimSuffix(r.URL.Path, name), s.page).ServeHTTP(w, r)
		return
	}
	if s.root == nil {
		http.Error(w, "Looptender Studio is not installed in this panel. Start the panel with --studio-dir.", http.StatusNotFound)
		return
	}
	clean := path.Clean("/" + name)[1:]
	if clean == "" {
		clean = "index.html"
	}
	for _, part := range strings.Split(clean, "/") {
		if strings.HasPrefix(part, ".") {
			http.NotFound(w, r)
			return
		}
	}
	f, err := s.root.Open(clean)
	if err == nil {
		if st, serr := f.Stat(); serr == nil && st.IsDir() {
			_ = f.Close()
			clean = path.Join(clean, "index.html")
			f, err = s.root.Open(clean)
		}
	}
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			http.NotFound(w, r)
		} else {
			http.Error(w, "unavailable", http.StatusForbidden)
		}
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	ctype := mime.TypeByExtension(path.Ext(clean))
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ctype)
	http.ServeContent(w, r, "", st.ModTime(), f)
}

// studioChangePath maps a version 2 change path to the panel's version 1
// path, after checking the body names an action schema 1 offers. The body is
// put back for the change handler to read.
func studioChangePath(r *http.Request, rest string) (string, bool) {
	tail := strings.TrimPrefix(rest, studioLoopsPrefix)
	key, step, ok := strings.Cut(tail, "/")
	if !ok || !panelKeyPattern.MatchString(key) || (step != "prepare" && step != "confirm") {
		return "", false
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, panelMaxBody+1))
	if err != nil || len(body) > panelMaxBody {
		return "", false
	}
	var req struct {
		Action string `json:"action"`
	}
	if json.Unmarshal(body, &req) != nil || !studioAction[req.Action] {
		return "", false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	return panelChangesPrefix + key + "/" + step, true
}
