package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
)

// Local claim approvals in the panel. Granting authority (enroll, advance,
// re-enroll) needs three things: a session opened through the private socket
// by a process the system shows carries no agent identity (panel_peer.go),
// a prepare/confirm click with the session's prepare value and a single-use
// form value, and the operating system's user-presence check (Touch ID or
// password), asked inside this panel process. The click and the session
// checks can be scripted by any same-user process that reaches the socket
// and loopback: a script can request an opening, fetch it, and post both
// steps without a browser. Only the presence check needs a person, so a
// grant is refused while it is unavailable: on any build that pins no
// presence helper (presence_helper_darwin.go, docs/presence-helper.md).
// Withdrawal and rejection only remove authority: they need the person
// session and the click, not the presence check. A same-user agent that
// redeems a person's 30-second opening code (an address or launch page in
// the panel's private directory) before the person's browser does gets a
// person session, so it could withdraw or reject here, never grant.

const panelLocalEnrollPrefix = "api/v1/local-enrollment/"

var panelEnrollDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

// panelEnrollReview is what a prepared local enrollment confirmation binds.
type panelEnrollReview struct {
	digest string
}

// dockLocalEnrollRequest is the panel's projection of one pending request.
// Raw paths and incarnations are never exposed here.
type dockLocalEnrollRequest struct {
	Key         string    `json:"key"`
	Loop        string    `json:"loop"`
	Action      string    `json:"action"`
	Principal   string    `json:"principal,omitempty"`
	Generation  uint64    `json:"generation,omitempty"`
	Digest      string    `json:"digest"`
	RequestedAt time.Time `json:"requestedAt"`
	Grants      bool      `json:"grants"`
}

func projectDockLocalEnrollRequests(entries []registry.Entry) []dockLocalEnrollRequest {
	var out []dockLocalEnrollRequest
	for _, e := range entries {
		for _, q := range pendingEnrollRequests(e.StateDir) {
			out = append(out, dockLocalEnrollRequest{Key: dockKey(e.ID), Loop: clip(e.Loop, 80), Action: q.Action, Principal: q.Principal, Generation: q.Generation, Digest: q.Digest(), RequestedAt: q.RequestedAt, Grants: grantsAuthority(q.LocalEnrollRequest)})
		}
	}
	return out
}

// enrollPerson: a person-started panel, and a session whose opener the
// system (not the client's own JSON) showed carries no agent identity.
func (c *panelChanges) enrollPerson(session string) bool {
	return c.isPersonCaller() && enrollByPerson() && c.personSession != nil && c.personSession(session)
}

func (c *panelChanges) serveLocalEnroll(w http.ResponseWriter, r *http.Request, rest, session string) {
	parts := strings.Split(strings.TrimPrefix(rest, panelLocalEnrollPrefix), "/")
	if len(parts) != 3 || !panelEnrollDigest.MatchString(parts[1]) || (parts[2] != "prepare" && parts[2] != "confirm") {
		http.NotFound(w, r)
		return
	}
	key, digest, step := parts[0], parts[1], parts[2]
	action, ok := panelReadHandoffAction(http.MaxBytesReader(w, r.Body, panelMaxBody))
	if !ok {
		http.Error(w, "refused", http.StatusBadRequest)
		return
	}
	value := r.Header.Get(panelFormHeader)
	var reply panelChangeReply
	if step == "prepare" {
		want := c.prepareValue(session)
		if len(value) != len(want) || subtle.ConstantTimeCompare([]byte(value), []byte(want)) != 1 {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		reply = c.prepareLocalEnroll(session, key, digest, action)
	} else {
		reply = c.confirmLocalEnroll(session, key, digest, action, value)
	}
	reply.SchemaVersion = 1
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}

var errPanelEnrollNotPerson = &panelResult{Outcome: "refused", Text: "Local claim approvals require a panel started by a person outside BB (no BB thread identity or loop supervisor marker). Nothing was changed."}

// panelEnrollTarget maps a loop key to its configuration (nil when it does
// not load, which only a withdrawal tolerates) and canonical runtime.
func (c *panelChanges) panelEnrollTarget(key string) (*config.Config, string, bool) {
	entry, _, _, ok := panelEntry(c.registry, key)
	if !ok {
		return nil, "", false
	}
	runtime, err := filepath.EvalSymlinks(entry.StateDir)
	if err != nil {
		return nil, "", false
	}
	cfg, ok := clientConfig(entry)
	if !ok {
		cfg = nil
	}
	return cfg, runtime, true
}

func (c *panelChanges) prepareLocalEnroll(session, key, digest, action string) panelChangeReply {
	if !c.enrollPerson(session) {
		return panelChangeReply{Result: errPanelEnrollNotPerson}
	}
	_, runtime, ok := c.panelEnrollTarget(key)
	if !ok {
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "This loop is not registered or its runtime is unavailable. Nothing was changed."}}
	}
	q, ok := findEnrollRequest(runtime, digest)
	if !ok {
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "This request is no longer pending, or changed after it was shown. Nothing was changed."}}
	}
	expires := c.now().UTC().Add(panelHoldFormTTL)
	p := panelPreview{Action: action, Key: key, ExpiresAt: expires, Lines: []dockText{},
		Lost:    "looptender could not confirm whether this local claim request was applied. Refresh the panel before doing anything else.",
		Refused: "The panel refused this request before doing anything. Nothing was changed."}
	add := func(s string) { p.Lines = append(p.Lines, txt(s)) }
	who := q.Principal
	if who == "" {
		who = "the current owner"
	}
	if action == panelHandoffReject {
		p.Title = "Reject this local claim request?"
		p.Confirm = "Reject request"
		add("Discards the request only. The loop's control record is not touched.")
	} else {
		p.Title = "Approve: " + q.Action + " " + who + "?"
		p.Confirm = "Approve " + q.Action
		switch q.Action {
		case control.LocalEnroll:
			add("Makes " + who + " this loop's local owner: a new incarnation, generation 1.")
		case control.LocalAdvance:
			add("Keeps the owner and incarnation and raises the generation from " + strconv.FormatUint(q.Generation, 10) + ". Earlier acknowledgements stop counting until a review.")
		case control.LocalReenroll:
			add("Gives " + who + " a new incarnation and raises the generation from " + strconv.FormatUint(q.Generation, 10) + ". The old incarnation stops working.")
		case control.LocalWithdraw:
			add("Removes the local owner. Holds are kept; no goal or assignment write binds until a new enrollment.")
		}
		if grantsAuthority(q.LocalEnrollRequest) {
			if err := localPresence.Available(); err != nil {
				return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: errNoPresenceGrant(err)}}
			}
			add("This grants authority, so the system will also ask for your password or Touch ID.")
		}
		add("Request digest " + digest[:16] + "…; anything edited since it was shown is refused.")
	}
	value, err := panelRandom(32)
	if err != nil {
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "A review could not be prepared. Nothing was changed."}}
	}
	c.keep(value, panelForm{session: session, key: key + "/" + digest, action: action, expires: expires, enroll: &panelEnrollReview{digest: digest}})
	p.Form = value
	return panelChangeReply{Preview: &p}
}

// panelGrant asks the OS check for a grant of the request the person
// clicked. It refuses a grant of any other digest, and without a fresh,
// verified confirmation of that digest: the click alone can be scripted.
func (c *panelChanges) panelGrant(ctx context.Context, clicked string) func(string, control.LocalEnrollRequest) error {
	return func(digest string, q control.LocalEnrollRequest) error {
		if digest != clicked {
			return refuseEnroll(exitUsage, "This request is not the one reviewed. Nothing was changed.")
		}
		err := confirmPresence(ctx, localPresence, digest, q, c.now)
		var none *presenceUnavailable
		switch {
		case errors.As(err, &none):
			return refuseEnroll(exitUsage, errNoPresenceGrant(err))
		case err != nil:
			return refuseEnroll(exitUsage, "The system's password or Touch ID check did not confirm a person for this request. Nothing was changed.")
		}
		return nil
	}
}

func (c *panelChanges) confirmLocalEnroll(session, key, digest, action, value string) panelChangeReply {
	f, ok := c.take(value)
	switch {
	case !ok, f.session != session, f.key != key+"/"+digest, f.action != action, f.enroll == nil, f.enroll.digest != digest:
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This review was already used, or is not this page's. Nothing was changed. Review it again.", Retry: true}}
	case !c.now().Before(f.expires):
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This review expired. Nothing was changed. Review it again.", Retry: true}}
	}
	if !c.enrollPerson(session) {
		return panelChangeReply{Result: errPanelEnrollNotPerson}
	}
	cfg, runtime, ok := c.panelEnrollTarget(key)
	if !ok {
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "This loop is not registered or its runtime is unavailable. Nothing was changed."}}
	}
	defer c.reader.forget()
	if action == panelHandoffReject {
		q, ok := findEnrollRequest(runtime, digest)
		if !ok || os.Remove(q.path) != nil {
			return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "This request is no longer pending. Nothing was changed."}}
		}
		return panelChangeReply{Result: &panelResult{Outcome: "done", Text: "Request rejected. The loop's control record was not touched."}}
	}
	ctx, cancel := context.WithTimeout(c.ctx, presenceTTL) // room for the system prompt
	defer cancel()
	done, err := applyLocalEnroll(ctx, cfg, runtime, digest, c.panelGrant(ctx, f.enroll.digest))
	var refused *enrollRefusal
	switch {
	case errors.As(err, &refused):
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: refused.text}}
	case err != nil:
		return panelChangeReply{Result: &panelResult{Outcome: "uncertain", Text: err.Error()}}
	}
	return panelChangeReply{Result: &panelResult{Outcome: "done", Text: strings.Join(append(done.lines(), done.warnings...), " ")}}
}
