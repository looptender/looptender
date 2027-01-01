package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"slices"
	"strings"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/sessionopen"
	"github.com/looptender/looptender/internal/winbatch"
)

const (
	studioLoopOpenPrefix     = "api/v2/loop-open/"
	studioOpenAction         = "open_session"
	studioOpenPauseAction    = "open_pause"
	studioOpenHandBackAction = "open_hand_back"
)

var studioOpenActions = map[string]bool{studioOpenAction: true, studioOpenPauseAction: true, studioOpenHandBackAction: true}

const studioOpenPersonOnly = "Only a person's local Studio session can open a loop's session, pause a loop for it or hand it back. Nothing was changed."

type studioSession struct {
	Key         string          `json:"key"`
	ID          string          `json:"id,omitempty"`
	State       string          `json:"state"`
	Turn        string          `json:"turn"`
	Held        bool            `json:"held"`
	Hold        string          `json:"hold,omitempty"`
	PersonOpen  bool            `json:"personOpen"`
	CanPause    bool            `json:"canPause"`
	Provider    string          `json:"provider,omitempty"`
	Unsupported string          `json:"unsupported,omitempty"`
	Ways        []studioOpenWay `json:"ways,omitempty"`
	Rule        string          `json:"rule,omitempty"`
}

type studioOpenWay struct {
	ID               string `json:"id"`
	Label            string `json:"label"`
	Kind             string `json:"kind"`
	Command          string `json:"command,omitempty"`
	DefaultLoginOnly bool   `json:"defaultLoginOnly,omitempty"`
	Tried            bool   `json:"tried"`
	Evidence         string `json:"evidence"`
	Allowed          bool   `json:"allowed"`
	Withheld         bool   `json:"withheld,omitempty"`
	Launch           bool   `json:"launch"`
	Note             string `json:"note,omitempty"`
	Setup            string `json:"setup,omitempty"`
	Doc              string `json:"doc"`
}

type panelStudioLoopOpenReview struct {
	entry   registry.Entry
	way     string
	session string
}

var studioOpenStart = func(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func studioSessionOf(key string, r openReport, identifiers bool) studioSession {
	out := studioSession{Key: key, State: r.SessionState, Turn: r.Turn, Held: r.Held, Hold: r.Hold, PersonOpen: r.PersonOpen, CanPause: r.CanPause, Provider: r.Provider, Unsupported: r.Unsupported}
	if r.Unsupported == "" {
		out.Rule = r.Rule
	}
	if identifiers {
		out.ID = r.Session
	}
	for _, w := range r.Ways {
		way := studioOpenWay{ID: w.ID, Label: w.Label, Kind: string(w.Kind), DefaultLoginOnly: w.DefaultLoginOnly, Tried: w.Tried, Evidence: w.Evidence, Allowed: w.Allowed, Withheld: w.Unavailable != "", Note: w.Note, Setup: w.Setup, Doc: w.Doc}
		way.Launch = w.Allowed && w.Kind == sessionopen.App
		if identifiers && w.Allowed {
			way.Command = w.Command
		}
		out.Ways = append(out.Ways, way)
	}
	return out
}

func (c *panelChanges) studioLoopSession(key string, identifiers bool) (json.RawMessage, error) {
	return studioLoopSessionIn(c.registry, key, identifiers)
}

func studioLoopSessionIn(registryDir, key string, identifiers bool) (json.RawMessage, error) {
	if !panelKeyPattern.MatchString(key) {
		return nil, errors.New("not a loop key")
	}
	_, cfg, r, refused := studioOpenLoopIn(registryDir, key)
	if refused != "" {
		return nil, errors.New(refused)
	}
	if cfg == nil || r.Adapter == "" || r.Adapter == "bb" {
		return json.RawMessage("null"), nil
	}
	return json.Marshal(studioSessionOf(key, r, identifiers))
}

func (b studioBackend) LoopSession(_ context.Context, key string) (json.RawMessage, error) {
	switch {
	case b.handler != nil && b.handler.changes != nil:
		return b.handler.changes.studioLoopSession(key, true)
	case b.api != nil && b.api.reader != nil:
		return studioLoopSessionIn(b.api.reader.directory, key, true)
	}
	return json.RawMessage("null"), nil
}

type studioOpenRequest struct {
	Action string `json:"action"`
	Way    string `json:"way,omitempty"`
}

func decodeStudioOpenRequest(body io.Reader) (studioOpenRequest, bool) {
	raw, err := io.ReadAll(body)
	if err != nil {
		return studioOpenRequest{}, false
	}
	var req studioOpenRequest
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF || !studioOpenActions[req.Action] {
		return studioOpenRequest{}, false
	}
	if req.Action == studioOpenAction && !slices.Contains(sessionopen.IDs(), req.Way) {
		return studioOpenRequest{}, false
	}
	if req.Action != studioOpenAction && req.Way != "" {
		return studioOpenRequest{}, false
	}
	return req, true
}

func (c *panelChanges) serveStudioLoopOpen(w http.ResponseWriter, r *http.Request, rest, session string) {
	key, step, ok := strings.Cut(strings.TrimPrefix(rest, studioLoopOpenPrefix), "/")
	if !ok || !panelKeyPattern.MatchString(key) || (step != "prepare" && step != "confirm") || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	req, ok := decodeStudioOpenRequest(http.MaxBytesReader(w, r.Body, panelMaxBody))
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
		reply = c.prepareStudioLoopOpen(session, key, req)
	} else {
		reply = c.confirmStudioLoopOpen(session, key, req, r.Header.Get(panelFormHeader))
	}
	reply.SchemaVersion = 1
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}

func (c *panelChanges) studioOpenLoop(key string) (registry.Entry, *config.Config, openReport, string) {
	return studioOpenLoopIn(c.registry, key)
}

func studioOpenLoopIn(registryDir, key string) (registry.Entry, *config.Config, openReport, string) {
	entry, _, _, ok := panelEntry(registryDir, key)
	if !ok {
		return entry, nil, openReport{}, "This loop is no longer registered. Nothing was changed."
	}
	cfg, ok := clientConfig(entry)
	if !ok {
		return entry, nil, openReport{}, "This loop's configuration cannot be read. Nothing was changed."
	}
	r, err := buildOpenReport(cfg)
	if err != nil {
		return entry, cfg, r, "This loop's state or controls cannot be read. Nothing was changed."
	}
	return entry, cfg, r, ""
}

func studioOpenWayOf(r openReport, id string) (openWay, string) {
	if r.Unsupported != "" {
		return openWay{}, r.Unsupported + " Nothing was opened."
	}
	for _, w := range r.Ways {
		if w.ID != id {
			continue
		}
		switch {
		case !w.Allowed:
			return w, w.Note + " Nothing was opened."
		case w.Kind != sessionopen.App:
			return w, "Studio does not open a terminal; copy the command into one. Nothing was opened."
		}
		return w, ""
	}
	return openWay{}, "That way is not offered for this loop's session now. Nothing was opened."
}

func studioOpenPauseRefusal(r openReport) string {
	switch {
	case r.Held:
		return "This loop is already " + r.Hold + ", so nothing was changed. Open its session on that hold; lifting it is up to whoever set it."
	case !r.CanPause:
		return "This loop has a note or a hold of its own, so nothing was changed. Pause it yourself, which keeps the note, then open its session."
	}
	return ""
}

func (c *panelChanges) prepareStudioLoopOpen(session, key string, req studioOpenRequest) panelChangeReply {
	if c.studioAccountWho(session).Caller != "person" {
		return c.studioNonPersonRefused(session, studioOpenPersonOnly)
	}
	entry, cfg, r, refused := c.studioOpenLoop(key)
	if refused != "" {
		return studioAccountRefused(refused)
	}
	value, err := panelRandom(32)
	if err != nil {
		return studioAccountRefused("A review could not be created. Nothing was changed.")
	}
	expires := c.now().Add(panelHoldFormTTL)
	review := &panelStudioLoopOpenReview{entry: entry}
	switch req.Action {
	case studioOpenPauseAction:
		if text := studioOpenPauseRefusal(r); text != "" {
			return studioAccountRefused(text)
		}
		lines := []dockText{
			txt("Pauses " + entry.Loop + " with a note that you have its session open, so it does not wake meanwhile."),
			txt("A running turn is not stopped. Opening is offered once it ends."),
			txt("Hand back lifts only this pause. Any hold set while you have the session stays."),
		}
		c.keep(value, panelForm{session: session, key: key, action: req.Action, expires: expires, studioLoopOpen: review})
		return panelChangeReply{Preview: &panelPreview{Action: req.Action, Key: key, Title: "Pause " + entry.Loop + " to open its session?", Lines: lines, Confirm: "Pause", Form: value, ExpiresAt: expires}}
	case studioOpenHandBackAction:
		if !r.PersonOpen {
			return studioAccountRefused("This loop is not paused for a person with its session open, so there is nothing to hand back. Nothing was changed.")
		}
		lines := []dockText{
			txt("Lifts the pause you added to open " + entry.Loop + "'s session, so the loop can wake it again."),
			txt("Nothing else changes: a hold set while you had the session stays."),
		}
		c.keep(value, panelForm{session: session, key: key, action: req.Action, expires: expires, studioLoopOpen: review})
		return panelChangeReply{Preview: &panelPreview{Action: req.Action, Key: key, Title: "Hand " + entry.Loop + "'s session back?", Lines: lines, Confirm: "Hand back", Form: value, ExpiresAt: expires}}
	}
	if record, changed := configChanged(cfg); changed {
		return studioAccountRefused(record.note() + " Nothing was opened.")
	}
	w, refused := studioOpenWayOf(r, req.Way)
	if refused != "" {
		return studioAccountRefused(refused)
	}
	lines := studioOpenLines(w, r, entry.Loop)
	review.way, review.session = w.ID, r.Session
	c.keep(value, panelForm{session: session, key: key, action: studioOpenAction, expires: expires, studioLoopOpen: review})
	return panelChangeReply{Preview: &panelPreview{Action: studioOpenAction, Key: key, Title: "Open " + entry.Loop + " in " + w.Label + "?", Lines: lines, Confirm: "Open", Form: value, ExpiresAt: expires}}
}

func studioOpenLines(w openWay, r openReport, loop string) []dockText {
	lines := []dockText{txt("Opens " + loop + "'s session in " + w.Label + " on this computer, where you can type into it.")}
	if w.DefaultLoginOnly {
		lines = append(lines, txt("Default login only: the app reads the default config folder, which is where this session was saved."))
	}
	if !w.Tried {
		lines = append(lines, caveat("Unverified: "+w.Evidence))
	}
	if w.Setup != "" {
		lines = append(lines, txt(w.Setup))
	}
	if r.PersonOpen {
		lines = append(lines, txt("Hand the session back when you are done."))
	} else {
		lines = append(lines, txt("The loop stays "+r.Hold+"; lifting that hold is up to whoever set it."))
	}
	return lines
}

func (c *panelChanges) confirmStudioLoopOpen(session, key string, req studioOpenRequest, value string) panelChangeReply {
	f, ok := c.take(value)
	if !ok || f.session != session || f.key != key || f.action != req.Action || f.studioLoopOpen == nil || f.studioLoopOpen.way != req.Way || !c.now().Before(f.expires) {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This review expired, was already used, or belongs to another page. Review again; nothing was changed.", Retry: true}}
	}
	if c.studioAccountWho(session).Caller != "person" {
		return c.studioNonPersonRefused(session, studioOpenPersonOnly)
	}
	review := f.studioLoopOpen
	entry, cfg, r, refused := c.studioOpenLoop(key)
	if entry.Loop != review.entry.Loop || entry.ConfigPath != review.entry.ConfigPath || entry.StateDir != review.entry.StateDir {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This loop's registration changed since this review. Review again; nothing was changed.", Retry: true}}
	}
	if refused != "" {
		return studioAccountRefused(refused)
	}
	switch req.Action {
	case studioOpenPauseAction:
		held, err := openMarkForPerson(cfg)
		switch {
		case err != nil:
			return studioAccountRefused("The loop was not paused: " + err.Error())
		case held != "":
			return studioAccountRefused("This loop is already " + held + ", so nothing was changed. Open its session on that hold.")
		}
		c.reader.forget()
		return panelChangeReply{Result: &panelResult{Outcome: "done", Text: entry.Loop + " is paused for you. Opening is offered once no turn is running."}}
	case studioOpenHandBackAction:
		after, err := openReturnToLoop(cfg)
		if err != nil {
			return studioAccountRefused("Nothing was handed back: " + err.Error())
		}
		c.reader.forget()
		text := "Handed " + entry.Loop + "'s session back; only your pause was lifted."
		if after.Paused {
			text = "Handed " + entry.Loop + "'s session back; it was paused again while you had the session, and that pause stays."
		}
		if still := openStillHeldText(after); still != "" {
			text += " " + still
		}
		return panelChangeReply{Result: &panelResult{Outcome: "done", Text: text}}
	}
	if record, changed := configChanged(cfg); changed {
		return studioAccountRefused(record.note() + " Nothing was opened.")
	}
	w, refused := studioOpenWayOf(r, review.way)
	if refused != "" {
		return studioAccountRefused(refused)
	}
	if r.Session != review.session {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "The loop's saved session changed since this review. Review again; nothing was opened.", Retry: true}}
	}
	var cmd *exec.Cmd
	if w.URL != "" {
		cmd = exec.Command(openURLCommand, w.URL)
	} else {
		cmd = exec.Command(w.Argv[0], w.Argv[1:]...)
		cmd.Dir = w.Dir
		cmd.Env = openEnviron(w.Way)
		winbatch.Quote(cmd)
	}
	if err := studioOpenStart(cmd); err != nil {
		return studioAccountRefused(w.Label + " could not be started. Nothing was opened.")
	}
	return panelChangeReply{Result: &panelResult{Outcome: "done", Text: "Opened " + entry.Loop + "'s session in " + w.Label + "."}}
}
