package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/control"
)

const (
	studioApprovalsPath          = "api/v2/approvals"
	studioApprovalsPrefix        = "api/v2/approvals/"
	studioApprovalKindHandoff    = "handoff"
	studioApprovalKindLocalClaim = "local_claim"
	studioApprovalsMaxItems      = 100
)

type studioApprovalItem struct {
	Kind             string     `json:"kind"`
	Subkind          string     `json:"subkind"`
	ID               string     `json:"id,omitempty"`
	Key              string     `json:"key,omitempty"`
	Loop             string     `json:"loop"`
	Digest           string     `json:"digest"`
	Principal        string     `json:"principal,omitempty"`
	Generation       uint64     `json:"generation,omitempty"`
	Summary          string     `json:"summary"`
	ActionNote       string     `json:"actionNote,omitempty"`
	CreatedAt        *time.Time `json:"createdAt,omitempty"`
	ExpiresAt        *time.Time `json:"expiresAt,omitempty"`
	Grants           bool       `json:"grants"`
	RequiresPresence bool       `json:"requiresPresence"`
	Actions          []string   `json:"actions"`
	TargetLoop       string     `json:"targetLoop,omitempty"`
	TargetProvider   string     `json:"targetProvider,omitempty"`
	TargetThread     string     `json:"targetThread,omitempty"`
	RequestedBy      string     `json:"requestedBy,omitempty"`
	ArchiveNote      string     `json:"archiveNote,omitempty"`
}

type studioApprovalsDocument struct {
	SchemaVersion     int                  `json:"schemaVersion"`
	ReadAt            time.Time            `json:"readAt"`
	CanApprove        bool                 `json:"canApprove"`
	CanGrant          bool                 `json:"canGrant"`
	PresenceAvailable bool                 `json:"presenceAvailable"`
	PresenceReason    string               `json:"presenceReason,omitempty"`
	Items             []studioApprovalItem `json:"items"`
	Omitted           int                  `json:"omitted,omitempty"`
}

type studioApprovalRequest struct {
	Kind   string `json:"kind"`
	Action string `json:"action"`
	ID     string `json:"id,omitempty"`
	Key    string `json:"key,omitempty"`
	Digest string `json:"digest,omitempty"`
}

func studioLocalEnrollSummary(lr dockLocalEnrollRequest) string {
	who := lr.Principal
	if who == "" {
		who = "the current owner"
	}
	switch lr.Action {
	case control.LocalEnroll:
		return fmt.Sprintf("Enroll %s as local owner of %s (generation 1).", who, lr.Loop)
	case control.LocalAdvance:
		return fmt.Sprintf("Advance local owner generation of %s from %s.", lr.Loop, strconv.FormatUint(lr.Generation, 10))
	case control.LocalReenroll:
		return fmt.Sprintf("Re-enroll %s as local owner of %s with a new incarnation from generation %s.", who, lr.Loop, strconv.FormatUint(lr.Generation, 10))
	case control.LocalWithdraw:
		return fmt.Sprintf("Withdraw local owner of %s (keeps holds).", lr.Loop)
	default:
		return fmt.Sprintf("Local claim request (%s) for %s.", lr.Action, lr.Loop)
	}
}

func studioLocalEnrollActionNote(lr dockLocalEnrollRequest) string {
	if lr.Grants {
		return "Approving grants local authority and requires the operating system's Touch ID or password check. Rejecting never prompts."
	}
	return "Withdrawing removes the local owner and keeps holds. Withdrawing and rejecting never prompt for Touch ID or password."
}

func studioApprovalItemsFromReport(r dockReport, identifiers bool) ([]studioApprovalItem, int) {
	items := []studioApprovalItem{}
	omitted := 0
	for _, hr := range r.HandoffRequests {
		if len(items) >= studioApprovalsMaxItems {
			omitted++
			continue
		}
		var createdAt, expiresAt *time.Time
		if !hr.CreatedAt.IsZero() {
			t := hr.CreatedAt
			createdAt = &t
		}
		if !hr.ExpiresAt.IsZero() {
			t := hr.ExpiresAt
			expiresAt = &t
		}
		item := studioApprovalItem{
			Kind:             studioApprovalKindHandoff,
			Subkind:          hr.Kind,
			ID:               hr.ID,
			Key:              hr.PredecessorKey,
			Loop:             hr.Predecessor,
			Digest:           hr.Digest,
			Summary:          hr.Summary,
			ActionNote:       hr.ActionNote,
			CreatedAt:        createdAt,
			ExpiresAt:        expiresAt,
			Grants:           false,
			RequiresPresence: false,
			Actions:          []string{panelHandoffApprove, panelHandoffReject},
			TargetLoop:       hr.TargetLoop,
			TargetProvider:   hr.TargetProvider,
		}
		if identifiers {
			item.TargetThread = hr.TargetThread
			item.RequestedBy = hr.RequestedBy
			item.ArchiveNote = hr.ArchiveNote
		}
		items = append(items, item)
	}
	for _, lr := range r.LocalEnrollRequests {
		if len(items) >= studioApprovalsMaxItems {
			omitted++
			continue
		}
		var createdAt *time.Time
		if !lr.RequestedAt.IsZero() {
			t := lr.RequestedAt
			createdAt = &t
		}
		items = append(items, studioApprovalItem{
			Kind:             studioApprovalKindLocalClaim,
			Subkind:          lr.Action,
			Key:              lr.Key,
			Loop:             lr.Loop,
			Digest:           lr.Digest,
			Principal:        lr.Principal,
			Generation:       lr.Generation,
			Summary:          studioLocalEnrollSummary(lr),
			ActionNote:       studioLocalEnrollActionNote(lr),
			CreatedAt:        createdAt,
			Grants:           lr.Grants,
			RequiresPresence: lr.Grants,
			Actions:          []string{panelHandoffApprove, panelHandoffReject},
		})
	}
	return items, omitted
}

func studioApprovalNeedsFromReport(r dockReport) []studioNeed {
	var out []studioNeed
	for _, hr := range r.HandoffRequests {
		key := hr.PredecessorKey
		if key == "" {
			key = hr.ID
		}
		var since, expiresAt *time.Time
		if !hr.CreatedAt.IsZero() {
			t := hr.CreatedAt
			since = &t
		}
		if !hr.ExpiresAt.IsZero() {
			t := hr.ExpiresAt
			expiresAt = &t
		}
		out = append(out, studioNeed{
			Key:              key,
			Loop:             hr.Predecessor,
			Kind:             "handoff_approval",
			Reason:           hr.Summary,
			Since:            since,
			Actions:          []string{panelHandoffApprove, panelHandoffReject},
			ApprovalKind:     hr.Kind,
			ApprovalID:       hr.ID,
			Digest:           hr.Digest,
			Grants:           false,
			RequiresPresence: false,
			ExpiresAt:        expiresAt,
			ActionNote:       hr.ActionNote,
		})
	}
	for _, lr := range r.LocalEnrollRequests {
		var since *time.Time
		if !lr.RequestedAt.IsZero() {
			t := lr.RequestedAt
			since = &t
		}
		out = append(out, studioNeed{
			Key:              lr.Key,
			Loop:             lr.Loop,
			Kind:             "local_claim_approval",
			Reason:           studioLocalEnrollSummary(lr),
			Since:            since,
			Actions:          []string{panelHandoffApprove, panelHandoffReject},
			ApprovalKind:     studioApprovalKindLocalClaim,
			ApprovalAction:   lr.Action,
			Digest:           lr.Digest,
			Principal:        lr.Principal,
			Generation:       lr.Generation,
			Grants:           lr.Grants,
			RequiresPresence: lr.Grants,
			ActionNote:       studioLocalEnrollActionNote(lr),
		})
	}
	return out
}

func (s *studioAPI) serveApprovalsGet(w http.ResponseWriter, r *http.Request, h *panelHandler, session string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "refused", http.StatusMethodNotAllowed)
		return
	}
	rctx, cancel := context.WithTimeout(r.Context(), dockReadTimeout)
	defer cancel()
	identifiers := r.URL.Query().Get("identifiers") == "1"
	report := s.reader.read(rctx, identifiers)
	if r.Context().Err() != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	items, omitted := studioApprovalItemsFromReport(report, identifiers)
	canApprove := h != nil && h.changes != nil && !h.changes.controlsOnly && h.changes.isPersonStudioSession(session) && enrollByPerson() && overrideByPerson() == nil
	var verifier PresenceVerifier = localPresence
	if h != nil && h.changes != nil {
		verifier = h.changes.presenceVerifier()
	}
	presenceErr := verifier.Available()
	presenceAvailable := canApprove && presenceErr == nil
	presenceReason := ""
	if canApprove && presenceErr != nil {
		presenceReason = presenceErr.Error()
	}
	doc := studioApprovalsDocument{
		SchemaVersion:     studioSchemaVersion,
		ReadAt:            report.ReadAt,
		CanApprove:        canApprove,
		CanGrant:          canApprove && presenceAvailable,
		PresenceAvailable: presenceAvailable,
		PresenceReason:    presenceReason,
		Items:             items,
		Omitted:           omitted,
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(doc)
}

func decodeStudioApprovalRequest(body io.Reader) (studioApprovalRequest, bool) {
	raw, err := io.ReadAll(body)
	if err != nil || !strictJSONObjectKeys(raw, []string{"kind", "action", "id", "key", "digest"}, nil) {
		return studioApprovalRequest{}, false
	}
	var req studioApprovalRequest
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF {
		return studioApprovalRequest{}, false
	}
	if req.Action != panelHandoffApprove && req.Action != panelHandoffReject {
		return studioApprovalRequest{}, false
	}
	switch req.Kind {
	case studioApprovalKindHandoff:
		if !handoffRequestIDPattern.MatchString(req.ID) || req.Key != "" {
			return studioApprovalRequest{}, false
		}
		if req.Digest != "" && !panelEnrollDigest.MatchString(req.Digest) {
			return studioApprovalRequest{}, false
		}
		return req, true
	case studioApprovalKindLocalClaim:
		if !panelKeyPattern.MatchString(req.Key) || !panelEnrollDigest.MatchString(req.Digest) || req.ID != "" {
			return studioApprovalRequest{}, false
		}
		return req, true
	default:
		return studioApprovalRequest{}, false
	}
}

func (c *panelChanges) serveStudioApprovals(w http.ResponseWriter, r *http.Request, rest, session string) {
	step := strings.TrimPrefix(rest, studioApprovalsPrefix)
	if r.Method != http.MethodPost || (step != "prepare" && step != "confirm") {
		http.NotFound(w, r)
		return
	}
	if !c.isPersonStudioSession(session) || !enrollByPerson() || overrideByPerson() != nil {
		http.Error(w, c.studioStrictPersonRefusal(session, "Approvals require a person's own local Studio session."), http.StatusForbidden)
		return
	}
	if c.controlsOnly {
		http.Error(w, "refused: this Studio session only allows loop controls (pause, stop, resume); restart with looptender panel --allow-changes --studio for approvals", http.StatusForbidden)
		return
	}
	req, ok := decodeStudioApprovalRequest(http.MaxBytesReader(w, r.Body, panelMaxBody))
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
		switch req.Kind {
		case studioApprovalKindHandoff:
			if req.Digest != "" {
				now := c.now().UTC()
				hr, st, err := findHandoffRequest(c.handoffRequestsDir(), req.ID, now)
				if err != nil || st != handoffStatusPending || hr.Digest != req.Digest {
					reply = panelChangeReply{Result: &panelResult{
						Outcome: "refused",
						Text:    "This handoff request digest does not match the pending request. Nothing was changed.",
					}}
					break
				}
			}
			reply = c.prepareHandoffRequest(session, req.ID, req.Action)
		case studioApprovalKindLocalClaim:
			reply = c.prepareLocalEnroll(session, req.Key, req.Digest, req.Action)
		}
	} else {
		switch req.Kind {
		case studioApprovalKindHandoff:
			reply = c.confirmHandoffRequest(session, req.ID, req.Action, value)
		case studioApprovalKindLocalClaim:
			reply = c.confirmLocalEnroll(session, req.Key, req.Digest, req.Action, value)
		}
	}
	reply.SchemaVersion = studioSchemaVersion
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}
