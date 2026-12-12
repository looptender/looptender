package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"os/exec"
	"slices"
	"strings"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/sessionopen"
)

const (
	studioLoopOpenPrefix  = "api/v2/loop-open/"
	studioOpenAction      = "open_session"
	studioOpenPauseAction = "open_pause"
)

var studioOpenActions = map[string]bool{studioOpenAction: true, studioOpenPauseAction: true}

const studioOpenPersonOnly = "Only a person's local Studio session can open a loop's session or pause a loop for it. Nothing was changed."

type studioSession struct {
	ID          string          `json:"id,omitempty"`
	State       string          `json:"state"`
	Turn        string          `json:"turn"`
	Paused      bool            `json:"paused"`
	PersonOpen  bool            `json:"personOpen"`
	Provider    string          `json:"provider,omitempty"`
	Unsupported string          `json:"unsupported,omitempty"`
	Ways        []studioOpenWay `json:"ways,omitempty"`
	Rule        string          `json:"rule,omitempty"`
}

type studioOpenWay struct {
	ID               string `json:"id"`
	Label            string `json:"label"`
	Kind             string `json:"kind"`
	Use              string `json:"use"`
	Command          string `json:"command,omitempty"`
	DefaultLoginOnly bool   `json:"defaultLoginOnly,omitempty"`
	Allowed          bool   `json:"allowed"`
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

func studioLoopOpenOf(cfg *config.Config) *openReport {
	if cfg == nil {
		return nil
	}
	r, err := buildOpenReport(cfg)
	if err != nil || r.Adapter == "" || r.Adapter == "bb" {
		return nil
	}
	return &r
}

func (s *studioLoop) setSession(r *openReport, identifiers bool) {
	if r == nil || s.Archived {
		return
	}
	out := &studioSession{State: r.SessionState, Turn: r.Turn, Paused: r.Paused, PersonOpen: r.PersonOpen, Provider: r.Provider, Unsupported: r.Unsupported}
	if r.Unsupported == "" {
		out.Rule = r.Rule
	}
	if identifiers {
		out.ID = r.Session
	}
	for _, w := range r.Ways {
		way := studioOpenWay{ID: w.ID, Label: w.Label, Kind: string(w.Kind), Use: string(w.Use), DefaultLoginOnly: w.DefaultLoginOnly, Allowed: w.Allowed, Note: w.Note, Setup: w.Setup, Doc: w.Doc}
		way.Launch = w.Allowed && w.Kind == sessionopen.App && !s.Inactive
		if identifiers {
			way.Command = w.Command
		}
		out.Ways = append(out.Ways, way)
	}
	s.Session = out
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
	if req.Action == studioOpenPauseAction && req.Way != "" {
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
	entry, _, _, ok := panelEntry(c.registry, key)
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

func (c *panelChanges) prepareStudioLoopOpen(session, key string, req studioOpenRequest) panelChangeReply {
	if c.studioAccountWho(session).Caller != "person" {
		return c.studioNonPersonRefused(session, studioOpenPersonOnly)
	}
	entry, _, r, refused := c.studioOpenLoop(key)
	if refused != "" {
		return studioAccountRefused(refused)
	}
	value, err := panelRandom(32)
	if err != nil {
		return studioAccountRefused("A review could not be created. Nothing was changed.")
	}
	expires := c.now().Add(panelHoldFormTTL)
	if req.Action == studioOpenPauseAction {
		if r.PersonOpen {
			return studioAccountRefused("This loop is already paused for a person. Nothing was changed.")
		}
		lines := []dockText{
			txt("Pauses " + entry.Loop + " so it does not wake while you have its session open."),
			txt("A running turn is not stopped. Continuing is offered once it ends."),
			txt("This is an ordinary pause: resuming hands the session back, and only a person can resume."),
		}
		c.keep(value, panelForm{session: session, key: key, action: studioOpenPauseAction, expires: expires, studioLoopOpen: &panelStudioLoopOpenReview{entry: entry}})
		return panelChangeReply{Preview: &panelPreview{Action: studioOpenPauseAction, Key: key, Title: "Pause " + entry.Loop + " to continue its session?", Lines: lines, Confirm: "Pause", Form: value, ExpiresAt: expires}}
	}
	w, refused := studioOpenWayOf(r, req.Way)
	if refused != "" {
		return studioAccountRefused(refused)
	}
	lines := []dockText{txt("Opens " + entry.Loop + "'s session in " + w.Label + " on this computer.")}
	if w.DefaultLoginOnly {
		lines = append(lines, txt("Default login only: the app opens sessions of the login it is signed in with."))
	}
	if w.Note != "" {
		lines = append(lines, txt(w.Note))
	}
	if w.Setup != "" {
		lines = append(lines, txt(w.Setup))
	}
	if w.Use == sessionopen.Continue {
		lines = append(lines, txt("Resume the loop when you are done to hand the session back."))
	}
	c.keep(value, panelForm{session: session, key: key, action: studioOpenAction, expires: expires, studioLoopOpen: &panelStudioLoopOpenReview{entry: entry, way: w.ID, session: r.Session}})
	return panelChangeReply{Preview: &panelPreview{Action: studioOpenAction, Key: key, Title: "Open " + entry.Loop + " in " + w.Label + "?", Lines: lines, Confirm: "Open", Form: value, ExpiresAt: expires}}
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
	if req.Action == studioOpenPauseAction {
		var errOut bytes.Buffer
		if controlCmd(env{ctx: context.Background(), stdout: io.Discard, stderr: &errOut}, cfg, "pause", openPersonNote) != exitOK {
			return studioAccountRefused("The loop could not be paused. Nothing was changed.")
		}
		c.reader.forget()
		return panelChangeReply{Result: &panelResult{Outcome: "done", Text: entry.Loop + " is paused for you. Continuing is offered once no turn is running."}}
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
	}
	if err := studioOpenStart(cmd); err != nil {
		return studioAccountRefused(w.Label + " could not be started. Nothing was opened.")
	}
	return panelChangeReply{Result: &panelResult{Outcome: "done", Text: "Opened " + entry.Loop + "'s session in " + w.Label + "."}}
}
