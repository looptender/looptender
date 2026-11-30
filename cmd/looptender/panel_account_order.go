package main

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/lock"
)

const panelAccountOrderPrefix = "api/v1/account-order"
const panelAccountOrderAction = "account_order"

type panelAccountOrderRequest struct {
	Action string   `json:"action"`
	IDs    []string `json:"ids"`
}

// serveAccountOrder saves the order the Accounts page shows entries in. It is
// display order only: it never writes the catalog, so no entry's revision or
// binding changes, and no route order or loop reads it. It is reached after
// the panel's session, origin, fetch-metadata and allow-changes guards, and
// spends no review: the change is presentation and is undone the same way.
func (c *panelChanges) serveAccountOrder(w http.ResponseWriter, r *http.Request, rest, session string) {
	if rest != panelAccountOrderPrefix {
		http.NotFound(w, r)
		return
	}
	value, want := r.Header.Get(panelFormHeader), c.prepareValue(session)
	if len(value) != len(want) || subtle.ConstantTimeCompare([]byte(value), []byte(want)) != 1 {
		http.Error(w, "refused", http.StatusForbidden)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, panelMaxBody))
	var req panelAccountOrderRequest
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err != nil || d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF || req.Action != panelAccountOrderAction || len(req.IDs) == 0 || len(req.IDs) > accounts.MaxEntries {
		http.Error(w, "refused", http.StatusBadRequest)
		return
	}
	for _, id := range req.IDs {
		if !panelAccountID.MatchString(id) {
			http.Error(w, "refused", http.StatusBadRequest)
			return
		}
	}
	reply := panelChangeReply{SchemaVersion: 1, Result: c.saveAccountOrder(req.IDs)}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}

func (c *panelChanges) saveAccountOrder(ids []string) *panelResult {
	refused := &panelResult{Outcome: "refused", Text: "The order could not be saved. Nothing was changed."}
	dir, err := accountsDirectory(c.reader.accountsDir)
	if err != nil {
		return refused
	}
	f, err := accounts.Load(dir)
	if err != nil {
		return refused
	}
	resolved := make([]string, 0, len(ids))
	for _, id := range ids {
		got := accountOrderResolve(f, id)
		if got == "" {
			return &panelResult{Outcome: "review_again", Text: "The account list changed. Read it again, then move the account again."}
		}
		resolved = append(resolved, got)
	}
	if _, err := accounts.SetOrder(dir, resolved); err != nil {
		switch {
		case errors.Is(err, lock.ErrHeld):
			return &panelResult{Outcome: "refused", Text: "Another order change is running. Try again."}
		case errors.Is(err, accounts.ErrChanged):
			return &panelResult{Outcome: "review_again", Text: "The account list changed. Read it again, then move the account again."}
		}
		return refused
	}
	c.reader.forget()
	return &panelResult{Outcome: "done", Text: "Order saved. " + accountOrderNote}
}
