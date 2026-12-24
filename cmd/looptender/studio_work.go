package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/workdiff"
	"github.com/looptender/looptender/internal/worklog"
)

const (
	studioWorkPrefix  = "api/v2/work/"
	studioReportMax   = 64 << 10
	studioWorkNotRead = "unavailable"
	studioQuietAfter  = 24 * time.Hour
)

const (
	studioGroupLive      = "live"
	studioGroupPaused    = "paused"
	studioGroupHandedOff = "handed_off"
)

var studioGroupLabels = map[string]string{
	studioGroupLive:      "Live",
	studioGroupPaused:    "Paused or idle",
	studioGroupHandedOff: "Handed off",
}

var studioBBChildKey = regexp.MustCompile(`^[0-9a-f]{24}$`)

var studioLaneNeedsPerson = map[string]bool{"error": true, "unknown": true, "no_handoff": true, "failed": true}

var studioGroupOrder = map[string]int{studioGroupLive: 0, studioGroupPaused: 1, studioGroupHandedOff: 2}

var studioNativePhrases = map[string]string{
	nativelane.Running:   "Running",
	nativelane.Settled:   "Settled",
	nativelane.NoHandoff: "No handoff",
	nativelane.Errored:   "Error",
	nativelane.Unknown:   "Unknown",
}

type studioWorkLane struct {
	OrganizeKey string             `json:"organizeKey,omitempty"`
	ID          string             `json:"id"`
	Kind        string             `json:"kind"`
	Name        string             `json:"name"`
	Harness     string             `json:"harness"`
	State       string             `json:"state"`
	Phrase      string             `json:"phrase"`
	Route       string             `json:"route,omitempty"`
	Outcome     string             `json:"outcome,omitempty"`
	ErrorClass  string             `json:"errorClass,omitempty"`
	StartedAt   *time.Time         `json:"startedAt,omitempty"`
	SettledAt   *time.Time         `json:"settledAt,omitempty"`
	LastAt      *time.Time         `json:"lastAt,omitempty"`
	LastBasis   string             `json:"lastBasis,omitempty"`
	Stale       bool               `json:"stale,omitempty"`
	Quiet       bool               `json:"quiet,omitempty"`
	Reason      string             `json:"reason,omitempty"`
	SessionID   string             `json:"sessionId,omitempty"`
	SessionHome string             `json:"sessionHome,omitempty"`
	Resume      *nativelane.Resume `json:"resume,omitempty"`
}

type studioWorkItem struct {
	Loop         string           `json:"loop"`
	Group        string           `json:"group"`
	GroupLabel   string           `json:"groupLabel"`
	LastActiveAt *time.Time       `json:"lastActiveAt,omitempty"`
	Quiet        bool             `json:"quiet,omitempty"`
	Lanes        []studioWorkLane `json:"lanes"`
	Omitted      int              `json:"omitted"`
}

type studioWork struct {
	Availability      string           `json:"availability"`
	Usage             string           `json:"usage"`
	PullRequests      string           `json:"pullRequests"`
	QuietAfterSeconds int64            `json:"quietAfterSeconds"`
	Items             []studioWorkItem `json:"items"`
}

type studioNativeLanes struct {
	read    bool
	partial bool
	byLoop  map[string][]nativelane.Lane
}

type studioLaneFile struct {
	State  string `json:"state"`
	File   string `json:"file"`
	Bytes  int64  `json:"bytes,omitempty"`
	Digest string `json:"digest,omitempty"`
}

type studioLaneDoc struct {
	SchemaVersion int                       `json:"schemaVersion"`
	ReadAt        time.Time                 `json:"readAt"`
	Loop          string                    `json:"loop"`
	Lane          studioWorkLane            `json:"lane"`
	Brief         studioLaneFile            `json:"brief"`
	Report        studioLaneFile            `json:"report"`
	Transcript    studioLaneFile            `json:"transcript"`
	Checkpoint    *studioLaneCheckpointMeta `json:"checkpoint,omitempty"`
}

type studioLaneReport struct {
	SchemaVersion int       `json:"schemaVersion"`
	ReadAt        time.Time `json:"readAt"`
	Loop          string    `json:"loop"`
	Lane          string    `json:"lane"`
	File          string    `json:"file"`
	Bytes         int64     `json:"bytes"`
	Truncated     bool      `json:"truncated"`
	Text          string    `json:"text"`
}

func studioRegistryEntries(directory string) ([]registry.Entry, bool) {
	dir, err := registryDirectory(directory)
	if err != nil {
		return nil, false
	}
	f, err := registry.Load(dir)
	if err != nil {
		return nil, false
	}
	return f.Entries, true
}

func readStudioNativeLanes(directory string) studioNativeLanes {
	entries, ok := studioRegistryEntries(directory)
	if !ok {
		return studioNativeLanes{}
	}
	out := studioNativeLanes{read: true, byLoop: map[string][]nativelane.Lane{}}
	for _, e := range entries {
		cfg, ok := clientConfig(e)
		if !ok {
			continue
		}
		f, _, err := nativelane.Load(cfg.Loop.StateDir)
		if err != nil {
			out.partial = true
			continue
		}
		out.byLoop[dockKey(e.ID)] = f.Lanes
	}
	return out
}

func studioNativeLane(l nativelane.Lane, identifiers bool) studioWorkLane {
	phrase := studioNativePhrases[l.State]
	if phrase == "" {
		phrase = strings.ReplaceAll(l.State, "_", " ")
	}
	started := l.SpawnedAt.UTC()
	out := studioWorkLane{ID: l.ID, Kind: "native", Name: l.ID, Harness: l.Adapter, State: l.State, Phrase: phrase,
		Outcome: l.Outcome, ErrorClass: l.ErrorClass, StartedAt: &started}
	if identifiers {
		out.Route = l.Route
	}
	out.LastAt, out.LastBasis = &started, "started"
	if l.SettledAt != nil {
		settled := l.SettledAt.UTC()
		out.SettledAt = &settled
		out.LastAt, out.LastBasis = &settled, "settled"
	}
	return out
}

func studioQuiet(at *time.Time, now time.Time) bool {
	return at != nil && !now.IsZero() && now.Sub(*at) > studioQuietAfter
}

func studioWorkGroup(l dockLoop, succeeded map[string]bool) string {
	switch {
	case l.Hold.State == "superseded" || succeeded[l.Key]:
		return studioGroupHandedOff
	case l.Inactive:
		return studioGroupPaused
	}
	switch l.State {
	case "paused", "stopped", "off", "finished":
		return studioGroupPaused
	}
	return studioGroupLive
}

func studioChildLane(ln dockLane, identifiers bool) studioWorkLane {
	title := ln.Title
	if title == "" && identifiers {
		title = ln.Loop
	}
	name := title
	if name == "" {
		name = "Lane " + strconv.Itoa(ln.Number)
	}
	return studioWorkLane{ID: "bb-" + strconv.Itoa(ln.Number), Kind: "bb", Name: name, Harness: "bb", State: ln.State, Phrase: ln.Phrase}
}

func studioBBOrganizeKeys(loop string, lanes []dockLane) map[string]string {
	if !panelKeyPattern.MatchString(loop) {
		return nil
	}
	keys := make(map[string]string, len(lanes))
	for _, lane := range lanes {
		if !studioBBChildKey.MatchString(lane.Key) {
			continue
		}
		if _, seen := keys[lane.Key]; seen {
			keys[lane.Key] = ""
			continue
		}
		sum := sha256.Sum256([]byte("looptender-studio-work-bb-v1\x00" + loop + "\x00" + lane.Key))
		keys[lane.Key] = "bb-" + hex.EncodeToString(sum[:12])
	}
	return keys
}

func buildStudioWork(r dockReport, native studioNativeLanes) studioWork {
	out := studioWork{Availability: "available", Usage: "not_reported", PullRequests: "not_looked_up",
		QuietAfterSeconds: int64(studioQuietAfter / time.Second), Items: []studioWorkItem{}}
	now := r.ReadAt
	needs := map[string]bool{}
	for _, n := range r.NeedsYou {
		needs[n.Key] = true
	}
	succeeded := map[string]bool{}
	for _, l := range r.Loops {
		if l.Lineage != nil && l.Lineage.From != "" {
			succeeded[l.Lineage.From] = true
		}
	}
	switch {
	case !native.read:
		out.Availability = studioWorkNotRead
	case native.partial:
		out.Availability = "partial"
	}
	for _, l := range r.Loops {
		if l.Archived != nil {
			continue
		}
		group := studioWorkGroup(l, succeeded)
		item := studioWorkItem{Loop: l.Key, Group: group, GroupLabel: studioGroupLabels[group], Lanes: []studioWorkLane{}}
		if l.ActivityAt != nil {
			at := l.ActivityAt.UTC()
			item.LastActiveAt = &at
			item.Quiet = studioQuiet(&at, now)
		} else {
			item.Quiet = group != studioGroupLive
		}
		if needs[l.Key] {
			item.Quiet = false
		}
		add := func(lane studioWorkLane) {
			if len(item.Lanes) >= studioMaxLanes {
				item.Omitted++
				return
			}
			lane.Quiet = studioQuiet(lane.LastAt, now) && (lane.Stale || !studioLaneNeedsPerson[lane.State])
			item.Lanes = append(item.Lanes, lane)
		}
		for _, ln := range native.byLoop[l.Key] {
			add(studioNativeLane(ln, r.Identifiers))
		}
		availability := studioLaneAvailability(l.Lanes.Availability)
		var organizeKeys map[string]string
		if r.Identifiers {
			organizeKeys = studioBBOrganizeKeys(l.Key, l.Lanes.Lanes)
		}
		for _, ln := range l.Lanes.Lanes {
			lane := studioChildLane(ln, r.Identifiers)
			lane.OrganizeKey = organizeKeys[ln.Key]
			lane.Stale = availability == "stale"
			lane.Reason = studioLaneReason(ln.State, availability)
			if at := l.Children.CheckedAt; at != nil {
				listed := at.UTC()
				lane.LastAt, lane.LastBasis = &listed, "listed"
			}
			add(lane)
		}
		item.Omitted += l.Lanes.Omitted
		out.Items = append(out.Items, item)
	}
	sort.SliceStable(out.Items, func(i, j int) bool {
		a, b := out.Items[i], out.Items[j]
		if studioGroupOrder[a.Group] != studioGroupOrder[b.Group] {
			return studioGroupOrder[a.Group] < studioGroupOrder[b.Group]
		}
		switch {
		case a.LastActiveAt == nil || b.LastActiveAt == nil:
			return a.LastActiveAt != nil && b.LastActiveAt == nil
		default:
			return a.LastActiveAt.After(*b.LastActiveAt)
		}
	})
	return out
}

type studioWorkReader struct {
	directory string
	now       func() time.Time
	diffOpts  workdiff.Options
}

func newStudioWorkReader(directory string, now func() time.Time) *studioWorkReader {
	if now == nil {
		now = time.Now
	}
	return &studioWorkReader{directory: directory, now: now}
}

func (w *studioWorkReader) findWithConfig(key, id string) (*config.Config, nativelane.Lane, error) {
	if !panelKeyPattern.MatchString(key) || !nativelane.ValidID(id) {
		return nil, nativelane.Lane{}, errStudioNoLane
	}
	entries, ok := studioRegistryEntries(w.directory)
	if !ok {
		return nil, nativelane.Lane{}, errStudioLaneUnread
	}
	for _, e := range entries {
		if dockKey(e.ID) != key {
			continue
		}
		cfg, ok := clientConfig(e)
		if !ok {
			return nil, nativelane.Lane{}, errStudioLaneUnread
		}
		f, exists, err := nativelane.Load(cfg.Loop.StateDir)
		if err != nil {
			return nil, nativelane.Lane{}, errStudioLaneUnread
		}
		if !exists {
			if info, err := os.Stat(cfg.Loop.StateDir); err != nil || !info.IsDir() {
				return nil, nativelane.Lane{}, errStudioLaneUnread
			}
		}
		if l, ok := f.Find(id); ok {
			return cfg, l, nil
		}
		break
	}
	return nil, nativelane.Lane{}, errStudioNoLane
}

func (w *studioWorkReader) find(key, id string) (string, nativelane.Lane, error) {
	cfg, l, err := w.findWithConfig(key, id)
	if err != nil {
		return "", nativelane.Lane{}, err
	}
	return cfg.Loop.StateDir, l, nil
}

func studioLaneFolder(root *os.Root, rel string) error {
	info, err := root.Lstat(rel)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fs.ErrInvalid
	}
	return nil
}

func studioOpenLaneFile(stateDir, id, name string) (*os.File, int64, error) {
	root, err := os.OpenRoot(nativelane.Dir(stateDir))
	if err != nil {
		return nil, 0, fs.ErrInvalid
	}
	defer root.Close()
	if studioLaneFolder(root, id) != nil {
		return nil, 0, fs.ErrInvalid
	}
	if name == nativelane.ReportName {
		out := path.Join(id, nativelane.OutDirName)
		err := studioLaneFolder(root, out)
		if err == nil {
			var f *os.File
			var size int64
			if f, size, err = studioOpenLaneFileAt(root, path.Join(out, name)); err == nil {
				return f, size, nil
			}
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, 0, err
		}
	}
	return studioOpenLaneFileAt(root, path.Join(id, name))
}

func studioOpenLaneFileAt(root *os.Root, rel string) (*os.File, int64, error) {
	before, err := root.Lstat(rel)
	if err != nil {
		return nil, 0, err
	}
	if !before.Mode().IsRegular() {
		return nil, 0, fs.ErrInvalid
	}
	f, err := root.OpenFile(rel, os.O_RDONLY|studioNoFollow, 0)
	if err != nil {
		return nil, 0, fs.ErrInvalid
	}
	after, err := f.Stat()
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) {
		_ = f.Close()
		return nil, 0, fs.ErrInvalid
	}
	return f, after.Size(), nil
}

func studioReadLaneFile(stateDir, id, name string, limit int64) ([]byte, int64, error) {
	f, size, err := studioOpenLaneFile(stateDir, id, name)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	return b, size, err
}

func studioLaneFileOf(stateDir, id, name string, limit int64, digest bool) studioLaneFile {
	out := studioLaneFile{State: "missing", File: name}
	f, size, err := studioOpenLaneFile(stateDir, id, name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return out
	case err != nil:
		out.State = "unreadable"
		return out
	}
	defer f.Close()
	out.State, out.Bytes = "available", size
	if name != nativelane.ReportName && size > limit {
		out.State = "unreadable"
		return out
	}
	if !digest {
		return out
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, limit+1))
	if err != nil || n > limit {
		out.State, out.Bytes = "unreadable", 0
		return out
	}
	out.Digest = "sha256:" + hex.EncodeToString(h.Sum(nil))
	return out
}

func studioLaneDetail(l nativelane.Lane, identifiers bool) studioWorkLane {
	out := studioNativeLane(l, false)
	if identifiers {
		out.SessionID, out.SessionHome = l.SessionID, l.SessionHome
		if r, ok := nativelane.ResumeOf(l); ok {
			out.Resume = &r
		}
	}
	return out
}

func studioLaneTranscriptOf(stateDir, id string) studioLaneFile {
	return studioLaneFileOf(stateDir, id, worklog.FileName, worklog.MaxReadBytes, false)
}

func studioLaneTranscriptError(stateDir, id string) error {
	switch studioLaneTranscriptOf(stateDir, id).State {
	case "available":
		return nil
	case "missing":
		return errStudioWorkNoTranscript
	}
	return errStudioWorkEvents
}

func (w *studioWorkReader) Lane(key, id string, identifiers bool) (json.RawMessage, error) {
	stateDir, l, err := w.find(key, id)
	if err != nil {
		return nil, err
	}
	return json.Marshal(studioLaneDoc{
		SchemaVersion: studioSchemaVersion,
		ReadAt:        w.now().UTC(),
		Loop:          key,
		Lane:          studioLaneDetail(l, identifiers),
		Brief:         studioLaneFileOf(stateDir, l.ID, nativelane.PromptName, nativelane.MaxPrompt, true),
		Report:        studioLaneFileOf(stateDir, l.ID, nativelane.ReportName, studioReportMax, false),
		Transcript:    studioLaneTranscriptOf(stateDir, l.ID),
	})
}

func (w *studioWorkReader) Report(key, id string) (json.RawMessage, error) {
	stateDir, l, err := w.find(key, id)
	if err != nil {
		return nil, err
	}
	b, size, err := studioReadLaneFile(stateDir, l.ID, nativelane.ReportName, studioReportMax)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, errStudioNoReport
	case err != nil:
		return nil, errStudioReportUnread
	}
	truncated := int64(len(b)) > studioReportMax
	if truncated {
		b = b[:studioReportMax]
		for len(b) > 0 && !utf8.Valid(b) {
			b = b[:len(b)-1]
		}
	}
	return json.Marshal(studioLaneReport{
		SchemaVersion: studioSchemaVersion,
		ReadAt:        w.now().UTC(),
		Loop:          key,
		Lane:          l.ID,
		File:          nativelane.ReportName,
		Bytes:         size,
		Truncated:     truncated,
		Text:          strings.ToValidUTF8(string(b), "�"),
	})
}

func (w *studioWorkReader) serve(rest string) (json.RawMessage, bool, error) {
	tail, ok := strings.CutPrefix(rest, studioWorkPrefix)
	if !ok {
		return nil, false, nil
	}
	parts := strings.Split(tail, "/")
	switch {
	case len(parts) == 3 && parts[1] == "lanes":
		body, err := w.Lane(parts[0], parts[2], false)
		return body, true, err
	case len(parts) == 4 && parts[1] == "lanes" && parts[3] == "report":
		body, err := w.Report(parts[0], parts[2])
		return body, true, err
	}
	return nil, true, errStudioNoLane
}

func (s *studioAPI) serveWork(w http.ResponseWriter, r *http.Request, h *panelHandler, session, rest string, remoteAuthed bool) bool {
	if rest == studioCoordinatorNames {
		var changes *panelChanges
		if h != nil {
			changes = h.changes
		}
		changes.serveStudioNamesList(w, r, session, remoteAuthed || h == nil)
		return true
	}
	if rest == studioWorkNewOptionsPath || rest == studioCoordinatorOptions {
		var changes *panelChanges
		if h != nil {
			changes = h.changes
		}
		if rest == studioCoordinatorOptions {
			changes.serveStudioCoordinatorOptions(w, r, session, remoteAuthed || h == nil)
		} else {
			changes.serveStudioWorkNewOptions(w, r, session, remoteAuthed || h == nil)
		}
		return true
	}
	if s.work == nil {
		return false
	}
	if loopKey, laneID, leaf, ok := parseStudioWorkLaneRoute(rest); ok {
		switch leaf {
		case "":
			body, err := s.workLane(r.Context(), loopKey, laneID, !remoteAuthed && r.URL.Query().Get("identifiers") == "1")
			if err != nil {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				w.WriteHeader(studioLaneErrorStatus(err, http.StatusNotFound))
				_, _ = w.Write([]byte(err.Error() + "\n"))
				return true
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(append(body, '\n'))
			return true
		case "diff":
			if !remoteAuthed && !studioWorkPersonSession(h, session) {
				reason := studioNonPersonReason(h, session)
				if reason == "" {
					reason = "viewing lane diffs requires a person's Studio session"
				}
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte("refused: " + reason + "\n"))
				return true
			}
			body, err := s.workDiff(r.Context(), loopKey, laneID)
			if err != nil {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				code := studioLaneErrorStatus(err, http.StatusNotFound)
				if errors.Is(err, errStudioWorkDiffContainment) {
					code = http.StatusForbidden
				}
				w.WriteHeader(code)
				_, _ = w.Write([]byte(err.Error() + "\n"))
				return true
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(append(body, '\n'))
			return true
		case "events":
			after := parseInt64Param(r.URL.Query().Get("after"))
			limit := parseIntParam(r.URL.Query().Get("limit"))
			body, err := s.work.Events(loopKey, laneID, after, limit)
			if err != nil {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				w.WriteHeader(studioLaneErrorStatus(err, http.StatusNotFound))
				_, _ = w.Write([]byte(err.Error() + "\n"))
				return true
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(append(body, '\n'))
			return true
		case "events/stream":
			s.serveWorkEventsStream(w, r, loopKey, laneID, s.touch)
			return true
		}
	}
	body, handled, err := s.work.serve(rest)
	if !handled {
		return false
	}
	if err != nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(studioLaneErrorStatus(err, http.StatusNotFound))
		_, _ = w.Write([]byte(err.Error() + "\n"))
		return true
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(append(body, '\n'))
	return true
}

func (b studioBackend) WorkLane(ctx context.Context, loop, lane string) (json.RawMessage, error) {
	if b.api == nil || b.api.work == nil {
		return nil, errStudioLaneUnread
	}
	return b.api.workLane(ctx, loop, lane, true)
}

func (b studioBackend) WorkReport(_ context.Context, loop, lane string) (json.RawMessage, error) {
	if b.api == nil || b.api.work == nil {
		return nil, errStudioLaneUnread
	}
	return b.api.work.Report(loop, lane)
}
