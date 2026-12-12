package main

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/looptender/looptender/internal/control"
)

const studioRenewPersonMovesAction = "renew_person_moves"

const studioRenewPersonOnly = "Only a person's local Studio session can renew the threads a person's move may start. Nothing was asked."

func (c *panelChanges) serveStudioRenewPersonMoves(w http.ResponseWriter, r *http.Request, key, step, session string, raw []byte) {
	var req struct {
		Action string `json:"action"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF || req.Action != studioRenewPersonMovesAction {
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
		reply = c.prepareStudioRenewPersonMoves(session, key)
	} else {
		reply = c.confirmStudioRenewPersonMoves(session, key, r.Header.Get(panelFormHeader))
	}
	reply.SchemaVersion = 1
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}

func (c *panelChanges) studioPersonMovesNow(key string) (string, string, studioPersonMoves, string) {
	entry, _, _, ok := panelEntry(c.registry, key)
	if !ok {
		return "", "", studioPersonMoves{}, "This loop is no longer registered. Nothing was asked."
	}
	cfg, ok := clientConfig(entry)
	if !ok {
		return "", "", studioPersonMoves{}, "This loop's configuration cannot be read. Nothing was asked."
	}
	now := studioPersonMoves{Max: cfg.Loop.Limits.PersonThreads()}
	if p, err := control.LoadPersonThreads(cfg.Loop.StateDir); err != nil {
		now.Unreadable = true
	} else {
		now.Used, now.Renewals = p.Created, p.Renewals
	}
	return entry.Loop, cfg.Loop.StateDir, now, ""
}

func (c *panelChanges) prepareStudioRenewPersonMoves(session, key string) panelChangeReply {
	if c.studioAccountWho(session).Caller != "person" {
		return c.studioNonPersonRefused(session, studioRenewPersonOnly)
	}
	loop, _, now, refused := c.studioPersonMovesNow(key)
	if refused != "" {
		return studioAccountRefused(refused)
	}
	first := fmt.Sprintf("Sets the count of threads started by a person's move back to 0 of %d; %d are used now.", now.Max, now.Used)
	if now.Unreadable {
		first = fmt.Sprintf("The count of threads started by a person's move cannot be read, so moves that start a new BB thread are refused. Renewing replaces it with 0 of %d.", now.Max)
	}
	lines := []dockText{
		txt(first),
		txt("Each later move is still reviewed by you, waits at least an hour after the last new thread, and holds the loop for you on an unknown outcome."),
		txt("Threads the loop starts by itself are counted apart and are not changed."),
	}
	value, err := panelRandom(32)
	if err != nil {
		return studioAccountRefused("A review could not be created. Nothing was asked.")
	}
	expires := c.now().Add(panelHoldFormTTL)
	review := now
	c.keep(value, panelForm{session: session, key: key, action: studioRenewPersonMovesAction, expires: expires, studioPersonMovesRenew: &review})
	return panelChangeReply{Preview: &panelPreview{Action: studioRenewPersonMovesAction, Key: key, Title: "Renew person moves for " + loop + "?", Lines: lines, Confirm: "Renew", Form: value, ExpiresAt: expires}}
}

func (c *panelChanges) confirmStudioRenewPersonMoves(session, key, value string) panelChangeReply {
	f, ok := c.take(value)
	if !ok || f.session != session || f.key != key || f.action != studioRenewPersonMovesAction || f.studioPersonMovesRenew == nil || !c.now().Before(f.expires) {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This review expired, was already used, or belongs to another page. Review again; nothing was asked.", Retry: true}}
	}
	if c.studioAccountWho(session).Caller != "person" {
		return c.studioNonPersonRefused(session, studioRenewPersonOnly)
	}
	loop, stateDir, now, refused := c.studioPersonMovesNow(key)
	if refused != "" {
		return studioAccountRefused(refused)
	}
	if now != *f.studioPersonMovesRenew {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "The count changed since this review. Review again; nothing was asked.", Retry: true}}
	}
	if _, err := control.RenewPersonThreads(stateDir, c.now()); err != nil {
		return studioAccountRefused("The count could not be renewed. Nothing changed.")
	}
	c.reader.forget()
	return panelChangeReply{Result: &panelResult{Outcome: "done", Text: fmt.Sprintf("%s may start %d more threads by a person's move.", loop, now.Max)}}
}
