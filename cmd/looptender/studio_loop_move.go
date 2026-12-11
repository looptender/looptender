package main

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/displayname"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

const (
	studioLoopMovePrefix = "api/v2/loop-move/"
	studioMoveAction     = "move"
	studioMoveRouteMax   = 128
)

type panelStudioLoopMoveReview struct {
	entry     registry.Entry
	route     string
	from      string
	newThread bool
	inPlace   bool
	threadsBy int
	replaces  string
}

type studioMoveRequest struct {
	Action string `json:"action"`
	Route  string `json:"route"`
}

func decodeStudioMoveRequest(body io.Reader) (string, bool) {
	raw, err := io.ReadAll(body)
	if err != nil {
		return "", false
	}
	var req studioMoveRequest
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF || req.Action != studioMoveAction || !studioMoveRouteValid(req.Route) {
		return "", false
	}
	return req.Route, true
}

func studioMoveRouteValid(route string) bool {
	if route == "" || len(route) > studioMoveRouteMax || route == state.Primary {
		return false
	}
	for _, r := range route {
		if !unicode.IsPrint(r) || unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

func (c *panelChanges) serveStudioLoopMove(w http.ResponseWriter, r *http.Request, rest, session string) {
	key, step, ok := strings.Cut(strings.TrimPrefix(rest, studioLoopMovePrefix), "/")
	if !ok || !panelKeyPattern.MatchString(key) || (step != "prepare" && step != "confirm") || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	route, ok := decodeStudioMoveRequest(http.MaxBytesReader(w, r.Body, panelMaxBody))
	if !ok {
		http.Error(w, "refused", http.StatusBadRequest)
		return
	}
	var reply panelChangeReply
	if step == "prepare" {
		value, want := r.Header.Get(panelFormHeader), c.prepareValue(session)
		if len(value) != len(want) || subtle.ConstantTimeCompare([]byte(value), []byte(want)) != 1 {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		reply = c.prepareStudioLoopMove(session, key, route)
	} else {
		reply = c.confirmStudioLoopMove(session, key, route, r.Header.Get(panelFormHeader))
	}
	reply.SchemaVersion = 1
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}

const studioMovePersonOnly = "Only a person's local Studio session can move a loop to another route. Nothing was asked."

func (c *panelChanges) studioMovePreview(key, route string) (registry.Entry, *config.Config, supervise.MovePreview, string) {
	entry, _, _, ok := panelEntry(c.registry, key)
	if !ok {
		return entry, nil, supervise.MovePreview{}, "This loop is no longer registered. Nothing was asked."
	}
	cfg, ok := clientConfig(entry)
	if !ok {
		return entry, nil, supervise.MovePreview{}, "This loop's configuration cannot be read. Nothing was asked."
	}
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil {
		return entry, cfg, supervise.MovePreview{}, "This loop's state cannot be read. Nothing was asked."
	}
	ctl, err := control.Load(cfg.Loop.StateDir)
	if err != nil {
		return entry, cfg, supervise.MovePreview{}, "This loop's controls cannot be read. Nothing was asked."
	}
	p := supervise.PreviewPersonMove(cfg, st, ctl.Gate(), route, c.now().UTC())
	if p.Verdict != decide.MoveAllowed {
		return entry, cfg, p, studioMoveRefusalText(p.Verdict, route)
	}
	return entry, cfg, p, ""
}

func studioMoveAlreadyWaiting(stateDir string) (string, bool) {
	m, err := control.LoadMove(stateDir)
	if err != nil {
		return "", false
	}
	if m == nil {
		return "", true
	}
	return m.Route, true
}

func studioMoveRefusalText(v decide.MoveVerdict, route string) string {
	text := v.Reason(route)
	if text != "" {
		text = strings.ToUpper(text[:1]) + text[1:]
	}
	return text + ". Nothing was asked."
}

func (c *panelChanges) prepareStudioLoopMove(session, key, route string) panelChangeReply {
	if c.studioAccountWho(session).Caller != "person" {
		return c.studioNonPersonRefused(session, studioMovePersonOnly)
	}
	entry, cfg, p, refused := c.studioMovePreview(key, route)
	if refused != "" {
		return studioAccountRefused(refused)
	}
	replaces, ok := studioMoveAlreadyWaiting(cfg.Loop.StateDir)
	if !ok {
		return studioAccountRefused("A move already waiting for this loop cannot be read. Nothing was asked.")
	}
	lines := []dockText{
		txt("Moves from " + p.Current + " to " + route + " on the loop's next check, at most once."),
	}
	if replaces != "" {
		lines = append(lines, txt("Replaces the move to "+replaces+" already waiting."))
	}
	switch {
	case p.NewThread:
		lines = append(lines, txt(fmt.Sprintf("Starts a new BB thread: %d of %d this loop may start, at least an hour apart.", p.NewThreadsBy+1, cfg.Loop.Limits.MaxNewThreads)))
	case p.InPlace:
		lines = append(lines, txt("Switches this thread in place."))
	default:
		lines = append(lines, txt("Briefs the route's own session."))
	}
	lines = append(lines,
		txt("The conversation it leaves is not stopped, archived or messaged."),
		txt("Dropped if stop, pause or a hold comes first, or if it waits more than 30 minutes."),
		txt("Switch-back rules are unchanged; the loop may return to a more preferred route."),
	)
	value, err := panelRandom(32)
	if err != nil {
		return studioAccountRefused("A review could not be created. Nothing was asked.")
	}
	expires := c.now().Add(panelHoldFormTTL)
	review := &panelStudioLoopMoveReview{entry: entry, route: route, from: p.Current, newThread: p.NewThread, inPlace: p.InPlace, threadsBy: p.NewThreadsBy, replaces: replaces}
	c.keep(value, panelForm{session: session, key: key, action: studioMoveAction, expires: expires, studioLoopMove: review})
	return panelChangeReply{Preview: &panelPreview{Action: studioMoveAction, Key: key, Title: "Move " + entry.Loop + " to " + route + "?", Lines: lines, Confirm: "Move", Form: value, ExpiresAt: expires}}
}

func (c *panelChanges) confirmStudioLoopMove(session, key, route, value string) panelChangeReply {
	f, ok := c.take(value)
	if !ok || f.session != session || f.key != key || f.action != studioMoveAction || f.studioLoopMove == nil || f.studioLoopMove.route != route || !c.now().Before(f.expires) {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This review expired, was already used, or belongs to another page. Review again; nothing was asked.", Retry: true}}
	}
	if c.studioAccountWho(session).Caller != "person" {
		return c.studioNonPersonRefused(session, studioMovePersonOnly)
	}
	review := f.studioLoopMove
	entry, cfg, p, refused := c.studioMovePreview(key, route)
	if entry.Loop != review.entry.Loop || entry.ConfigPath != review.entry.ConfigPath || entry.StateDir != review.entry.StateDir {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This loop's registration changed since this review. Review again; nothing was asked.", Retry: true}}
	}
	if refused != "" {
		return studioAccountRefused(refused)
	}
	replaces, ok := studioMoveAlreadyWaiting(cfg.Loop.StateDir)
	if p.Current != review.from || p.NewThread != review.newThread || p.InPlace != review.inPlace || p.NewThreadsBy != review.threadsBy || !ok || replaces != review.replaces {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "The loop's route, this route's settings, the threads it has started or the move already waiting changed since this review. Review again; nothing was asked.", Retry: true}}
	}
	id, err := panelRandom(16)
	if err != nil {
		return studioAccountRefused("The move could not be recorded. Nothing was asked.")
	}
	if err := control.SaveMove(cfg.Loop.StateDir, control.MoveRequest{ID: id, Route: route, From: p.Current, RequestedAt: c.now().UTC()}); err != nil {
		return studioAccountRefused("The move could not be recorded. Nothing was asked.")
	}
	c.reader.forget()
	return panelChangeReply{Result: &panelResult{Outcome: "done", Text: entry.Loop + " moves to " + route + " on its next check."}}
}

const studioMoveOutcomeShown = 24 * time.Hour

type studioMoveTarget struct {
	ID   string `json:"id"`
	Mode string `json:"mode"`
}

type studioMoveWaiting struct {
	Route       string    `json:"route"`
	From        string    `json:"from,omitempty"`
	RequestedAt time.Time `json:"requestedAt"`
}

type studioMoveOutcome struct {
	Route   string    `json:"route,omitempty"`
	Outcome string    `json:"outcome"`
	Text    string    `json:"text"`
	At      time.Time `json:"at"`
}

type studioLoopMove struct {
	to      []studioMoveTarget
	waiting *studioMoveWaiting
	outcome *studioMoveOutcome
}

func studioLoopMoveOf(cfg *config.Config, now time.Time) *studioLoopMove {
	if cfg == nil {
		return nil
	}
	out := &studioLoopMove{}
	if st, err := state.Load(cfg.Loop.StateDir); err == nil {
		for _, t := range supervise.MoveTargets(cfg, st) {
			out.to = append(out.to, studioMoveTarget{ID: t.ID, Mode: t.Mode})
		}
	}
	if m, err := control.LoadMove(cfg.Loop.StateDir); err == nil && m != nil {
		out.waiting = &studioMoveWaiting{Route: m.Route, From: m.From, RequestedAt: m.RequestedAt}
	}
	if o, err := control.LoadMoveOutcome(cfg.Loop.StateDir); err == nil && o != nil && now.Sub(o.At) <= studioMoveOutcomeShown {
		text, _ := displayname.MaskLocalPaths(o.Text)
		out.outcome = &studioMoveOutcome{Route: o.Route, Outcome: o.Outcome, Text: text, At: o.At}
	}
	return out
}

func (s *studioLoop) setMove(m *studioLoopMove) {
	if m == nil {
		return
	}
	if !s.Archived && !s.Inactive {
		s.MoveTo = m.to
	}
	s.MoveWaiting, s.MoveOutcome = m.waiting, m.outcome
}
