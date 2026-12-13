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
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, panelMaxBody))
	if err != nil {
		http.Error(w, "refused", http.StatusBadRequest)
		return
	}
	switch studioMoveToBodyAction(raw) {
	case studioMoveToAction, studioMoveToOptionsAction:
		c.serveStudioLoopMoveTo(w, r, key, step, session, raw)
		return
	case studioRenewPersonMovesAction:
		c.serveStudioRenewPersonMoves(w, r, key, step, session, raw)
		return
	}
	route, ok := decodeStudioMoveRequest(bytes.NewReader(raw))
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
	switch {
	case text == "":
	case strings.HasPrefix(text, route):
		text = "The route " + text
	default:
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
		lines = append(lines, txt("Starts a new BB thread in the same BB project and environment, at least an hour after the last one."), txt(personThreadsLine(cfg, p)))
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
	if err := control.IssueMove(cfg.Loop.StateDir, control.MoveRequest{ID: id, Route: route, From: p.Current, RequestedAt: c.now().UTC()}, decide.PersonMoveTTL); err != nil {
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
	Route       string    `json:"route,omitempty"`
	From        string    `json:"from,omitempty"`
	RequestedAt time.Time `json:"requestedAt"`
	Drop        string    `json:"drop,omitempty"`
	Text        string    `json:"text"`
}

type studioMoveOutcome struct {
	Route   string    `json:"route,omitempty"`
	Outcome string    `json:"outcome"`
	Reason  string    `json:"reason"`
	Text    string    `json:"text"`
	At      time.Time `json:"at"`
}

type studioPersonMoves struct {
	Used       int  `json:"used"`
	Max        int  `json:"max"`
	Renewals   int  `json:"renewals,omitempty"`
	Unreadable bool `json:"unreadable,omitempty"`
}

type studioLoopMove struct {
	persons  *studioPersonMoves
	provider bool
	to       []studioMoveTarget
	waiting  *studioMoveWaiting
	outcome  *studioMoveOutcome
}

var studioMoveDropText = map[string]string{
	"":         "Waits for the loop's next check.",
	"expired":  "It has waited more than 30 minutes, so the next check drops it.",
	"stopped":  "Stop was requested, so the next check drops it.",
	"held":     "The loop is paused, off, completed or holding for you, so the next check drops it.",
	"inactive": "No check has read this loop recently, so nothing will take it.",
}

var studioMoveOutcomeText = map[string]string{
	"moved":                   "Moved as a person asked.",
	"moved_new_thread":        "Moved to a new BB thread as a person asked.",
	"not_moved":               "The route could not take over, so nothing moved.",
	"held":                    "The move's outcome is unknown, so the loop holds for you.",
	"failed":                  "The move failed; the loop's log has the error.",
	"unreadable":              "The move request could not be read, so it was dropped.",
	"check_stopped":           "The check stopped before it could decide, so the move was dropped.",
	"person_claim":            "A person's claim on the loop's session stood (looptender claim session), so the move was dropped.",
	"gate_changed":            "A later step of the check did not hand off, so the move was dropped.",
	"stopped":                 "Stop was requested, so the move was dropped.",
	"expired":                 "It waited more than 30 minutes, so the move was dropped.",
	"observed_only":           "This loop's route is observed only, so the move was dropped.",
	"unknown_route":           "The route is no longer an enabled route of this loop, so the move was dropped.",
	"already_there":           "The loop was already on that route.",
	"moved_away":              "The loop left the route the move was reviewed from, so the move was dropped.",
	"check_held":              "The check decided something other than waiting, so the move was dropped.",
	"skip_once":               "A person resumed after a brief that may have been delivered, so the move was dropped.",
	"declined":                "The provider refused or restricted this loop, so the move was dropped.",
	"new_thread_pending":      "A BB thread creation with an unknown outcome is on record, so the move was dropped.",
	"new_thread_cap":          "The loop has started its maximum of new BB threads by a person's move, so the move was dropped. A person renews that in Studio.",
	"person_count_unreadable": "The count of threads started by a person's move cannot be read, so the move was dropped. A person renews it in Studio.",
	"not_issued":              "A move request no person's Studio session issued was found, so it was dropped.",
	"new_thread_spacing":      "The last new BB thread was less than an hour ago, so the move was dropped.",
	"network_down":            "The network was down, so the move was dropped.",
	"admission":               "The host was at its admission limit, so the move was dropped.",
}

var studioMoveOutcomeFallback = map[string]string{
	"moved":     "Moved as a person asked.",
	"not_moved": "The route could not take over, so nothing moved.",
	"held":      "The move's outcome is unknown, so the loop holds for you.",
	"failed":    "The move failed; the loop's log has the error.",
	"refused":   "The move was dropped.",
}

func studioLoopMoveOf(cfg *config.Config, now time.Time) *studioLoopMove {
	if cfg == nil {
		return nil
	}
	out := &studioLoopMove{}
	ctl, ctlErr := control.Load(cfg.Loop.StateDir)
	gate := ctl.Gate()
	if persons, err := control.LoadPersonThreads(cfg.Loop.StateDir); err != nil {
		out.persons = &studioPersonMoves{Max: cfg.Loop.Limits.PersonThreads(), Unreadable: true}
	} else {
		out.persons = &studioPersonMoves{Used: persons.Created, Max: cfg.Loop.Limits.PersonThreads(), Renewals: persons.Renewals}
	}
	if st, err := state.Load(cfg.Loop.StateDir); err == nil && ctlErr == nil {
		if cfg.Loop.Adapter == "bb" && cfg.Loop.BB != nil && !cfg.Loop.FollowsStandard() {
			fb, _ := supervise.EffectiveRoutes(cfg, st)
			out.provider = studioMoveToFromBB(fb, st)
		}
		for _, t := range supervise.MoveTargets(cfg, st, gate, now) {
			out.to = append(out.to, studioMoveTarget{ID: t.ID, Mode: t.Mode})
		}
	}
	if m, err := control.LoadMove(cfg.Loop.StateDir); err == nil && m != nil {
		w := &studioMoveWaiting{Route: m.Route, From: m.From, RequestedAt: m.RequestedAt}
		age := now.Sub(m.RequestedAt)
		switch {
		case ctlErr == nil && gate.Stop:
			w.Drop = "stopped"
		case ctlErr == nil && (!gate.Enabled || gate.Paused || gate.AwaitingUser || gate.Completed):
			w.Drop = "held"
		case age < 0 || age > decide.PersonMoveTTL:
			w.Drop = "expired"
		}
		out.waiting = w
	}
	if o, err := control.LoadMoveOutcome(cfg.Loop.StateDir, now); err == nil && o != nil && now.Sub(o.At) <= studioMoveOutcomeShown {
		text, ok := studioMoveOutcomeText[o.Reason]
		if !ok {
			text = studioMoveOutcomeFallback[o.Outcome]
		}
		out.outcome = &studioMoveOutcome{Route: o.Route, Outcome: o.Outcome, Reason: o.Reason, Text: text, At: o.At}
	}
	return out
}

func (s *studioLoop) setMove(m *studioLoopMove, identifiers bool) {
	if m == nil {
		return
	}
	if identifiers && !s.Archived && !s.Inactive {
		s.MoveTo = m.to
		s.MoveToProvider = m.provider
	}
	if !s.Archived && !s.Inactive {
		s.PersonMoves = m.persons
	}
	if m.waiting != nil {
		w := *m.waiting
		if w.Drop == "" && (s.Inactive || s.Archived) {
			w.Drop = "inactive"
		}
		w.Text = studioMoveDropText[w.Drop]
		if !identifiers {
			w.Route, w.From = "", ""
		}
		s.MoveWaiting = &w
	}
	if m.outcome != nil {
		o := *m.outcome
		if !identifiers {
			o.Route = ""
		}
		s.MoveOutcome = &o
	}
}

func personThreadsLine(cfg *config.Config, p supervise.MovePreview) string {
	return fmt.Sprintf("A person's move does not count toward the %d threads this loop may start by itself. It counts toward its own limit of %d threads started by a person's move (%d used), which only a person renews in Studio.", cfg.Loop.Limits.MaxNewThreads, p.PersonMax, p.PersonUsed)
}
