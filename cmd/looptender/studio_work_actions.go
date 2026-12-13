package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/worklog"
)

const (
	studioWorkStreamPoll = 500 * time.Millisecond
	studioWorkFormTTL    = 2 * time.Minute
	studioWorkMaxForms   = 32
	studioWorkMaxBody    = 36 << 10
)

var (
	errStudioWorkEvents       = errors.New("This lane's event log could not be read.")
	errStudioWorkBadAction    = errors.New("Unsupported lane action.")
	errStudioWorkNoPending    = errors.New("No matching pending request was found for this lane.")
	errStudioWorkEmptyText    = errors.New("A reply or queued message cannot be empty.")
	errStudioWorkReviewAgain  = errors.New("This review was already used, expired, or is no longer current. Review it again.")
	errStudioWorkNoTranscript = errors.New("This lane has no recorded transcript, so nothing sent from Studio would reach its session. Nothing was recorded.")
)

type studioLaneEventsDoc struct {
	SchemaVersion int                   `json:"schemaVersion"`
	ReadAt        time.Time             `json:"readAt"`
	Loop          string                `json:"loop"`
	Lane          string                `json:"lane"`
	EventsVersion int                   `json:"eventsVersion"`
	Events        []worklog.Event       `json:"events"`
	LastSeq       int64                 `json:"lastSeq"`
	HasMore       bool                  `json:"hasMore"`
	Pending       []worklog.PendingItem `json:"pending"`
}

type studioWorkPrepareRequest struct {
	Action    string `json:"action"`
	RequestID string `json:"requestId,omitempty"`
	OptionID  string `json:"optionId,omitempty"`
	Text      string `json:"text,omitempty"`
}

type studioWorkConfirmRequest struct {
	Action     string          `json:"action"`
	Form       string          `json:"form"`
	Challenge  string          `json:"challenge,omitempty"`
	Credential json.RawMessage `json:"credential,omitempty"`
}

type studioWorkPreview struct {
	Action    string    `json:"action"`
	Loop      string    `json:"loop"`
	Lane      string    `json:"lane"`
	RequestID string    `json:"requestId,omitempty"`
	OptionID  string    `json:"optionId,omitempty"`
	Risk      string    `json:"risk,omitempty"`
	Elevated  bool      `json:"elevated,omitempty"`
	Summary   string    `json:"summary"`
	Digest    string    `json:"digest"`
	Form      string    `json:"form"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type studioWorkActionResult struct {
	Outcome string `json:"outcome"`
	Text    string `json:"text"`
	Retry   bool   `json:"retry,omitempty"`
	Seq     int64  `json:"seq,omitempty"`
}

type studioWorkActionReply struct {
	Preview   *studioWorkPreview      `json:"preview,omitempty"`
	Result    *studioWorkActionResult `json:"result,omitempty"`
	Form      string                  `json:"form,omitempty"`
	Passkey   bool                    `json:"passkey,omitempty"`
	Challenge string                  `json:"challenge,omitempty"`
	Options   any                     `json:"options,omitempty"`
}

type studioWorkPrepared struct {
	stateDir  string
	lane      nativelane.Lane
	action    string
	requestID string
	optionID  string
	text      string
	risk      string
	elevated  bool
	summary   string
	digest    string
	expires   time.Time
}

type studioWorkForm struct {
	session   string
	loop      string
	lane      string
	action    string
	requestID string
	optionID  string
	text      string
	digest    string
	challenge string
	expires   time.Time
}

type studioWorkFormStore struct {
	mu    sync.Mutex
	forms map[string]studioWorkForm
}

func (f *studioWorkFormStore) keep(value string, item studioWorkForm, now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.forms == nil {
		f.forms = map[string]studioWorkForm{}
	}
	for k, existing := range f.forms {
		if !now.Before(existing.expires) {
			delete(f.forms, k)
		}
	}
	if len(f.forms) >= studioWorkMaxForms {
		for k := range f.forms {
			delete(f.forms, k)
			break
		}
	}
	f.forms[value] = item
}

func (f *studioWorkFormStore) take(value string) (studioWorkForm, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, item := range f.forms {
		if len(k) == len(value) && subtle.ConstantTimeCompare([]byte(k), []byte(value)) == 1 {
			delete(f.forms, k)
			return item, true
		}
	}
	return studioWorkForm{}, false
}

func studioWorkActionValid(action string) bool {
	switch action {
	case worklog.ActionApprove, worklog.ActionDeny, worklog.ActionInterrupt, worklog.ActionReply, worklog.ActionQueue:
		return true
	default:
		return false
	}
}

func studioWorkNeedsPerson(action string) bool {
	switch action {
	case worklog.ActionApprove, worklog.ActionReply, worklog.ActionQueue:
		return true
	default:
		return false
	}
}

func studioWorkActionDigest(loopKey, laneID, action, requestID, optionID, pendingDigest, text string) string {
	h := sha256.New()
	for _, part := range []string{loopKey, laneID, action, requestID, optionID, pendingDigest, worklog.Redact(text)} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (w *studioWorkReader) Events(key, id string, after int64, limit int) (json.RawMessage, error) {
	stateDir, l, err := w.find(key, id)
	if err != nil {
		return nil, err
	}
	store := worklog.NewStore(nativelane.LaneDir(stateDir, l.ID), w.now)
	page, err := store.Read(after, limit)
	if err != nil {
		return nil, errStudioWorkEvents
	}
	return json.Marshal(studioLaneEventsDoc{
		SchemaVersion: studioSchemaVersion,
		ReadAt:        w.now().UTC(),
		Loop:          key,
		Lane:          l.ID,
		EventsVersion: page.Version,
		Events:        page.Events,
		LastSeq:       page.LastSeq,
		HasMore:       page.HasMore,
		Pending:       page.Pending,
	})
}

func studioWorkHasTranscript(store *worklog.Store) bool {
	fi, err := os.Lstat(store.Path())
	return err == nil && fi.Mode().IsRegular()
}

func (w *studioWorkReader) prepareAction(key, id string, req studioWorkPrepareRequest) (studioWorkPrepared, error) {
	if !studioWorkActionValid(req.Action) {
		return studioWorkPrepared{}, errStudioWorkBadAction
	}
	stateDir, l, err := w.find(key, id)
	if err != nil {
		return studioWorkPrepared{}, err
	}
	store := worklog.NewStore(nativelane.LaneDir(stateDir, l.ID), w.now)
	if !studioWorkHasTranscript(store) {
		return studioWorkPrepared{}, errStudioWorkNoTranscript
	}
	now := w.now().UTC()
	out := studioWorkPrepared{
		stateDir: stateDir,
		lane:     l,
		action:   req.Action,
		expires:  now.Add(studioWorkFormTTL),
	}
	switch req.Action {
	case worklog.ActionApprove, worklog.ActionDeny:
		if strings.TrimSpace(req.RequestID) == "" {
			return studioWorkPrepared{}, errStudioWorkNoPending
		}
		pending, ok, err := store.PendingByID(req.RequestID)
		if err != nil {
			return studioWorkPrepared{}, errStudioWorkEvents
		}
		if !ok {
			return studioWorkPrepared{}, errStudioWorkNoPending
		}
		out.requestID = pending.RequestID
		out.optionID = strings.TrimSpace(req.OptionID)
		out.risk = pending.Risk
		out.elevated = pending.Risk == worklog.RiskElevated
		out.summary = pending.Summary
		out.digest = studioWorkActionDigest(key, l.ID, req.Action, pending.RequestID, out.optionID, pending.Digest, "")
	case worklog.ActionInterrupt:
		out.summary = "Interrupt the current turn on " + l.ID
		out.digest = studioWorkActionDigest(key, l.ID, req.Action, "", "", "", "")
	case worklog.ActionReply, worklog.ActionQueue:
		text := strings.TrimSpace(req.Text)
		if text == "" || len(text) > worklog.MaxTextBytes {
			return studioWorkPrepared{}, errStudioWorkEmptyText
		}
		out.text = text
		out.summary = worklog.SingleLineSummary(text)
		out.digest = studioWorkActionDigest(key, l.ID, req.Action, "", "", "", text)
	}
	return out, nil
}

func (w *studioWorkReader) confirmAction(key, id string, f studioWorkForm, origin, device string) (studioWorkActionResult, error) {
	stateDir, l, err := w.find(key, id)
	if err != nil {
		return studioWorkActionResult{}, err
	}
	store := worklog.NewStore(nativelane.LaneDir(stateDir, l.ID), w.now)
	if !studioWorkHasTranscript(store) {
		return studioWorkActionResult{}, errStudioWorkNoTranscript
	}
	by := "local"
	if origin == remoteOrigin {
		by = "remote"
	}
	provider := l.Adapter
	if strings.TrimSpace(provider) != "" {
		provider = worklog.Lookup(provider).Provider()
	}
	var ev *worklog.Event
	switch f.action {
	case worklog.ActionApprove, worklog.ActionDeny:
		pending, ok, err := store.PendingByID(f.requestID)
		if err != nil {
			return studioWorkActionResult{}, errStudioWorkEvents
		}
		if !ok {
			return studioWorkActionResult{Outcome: "review_again", Text: errStudioWorkNoPending.Error(), Retry: true}, nil
		}
		currentDigest := studioWorkActionDigest(key, l.ID, f.action, pending.RequestID, f.optionID, pending.Digest, "")
		if currentDigest != f.digest {
			return studioWorkActionResult{Outcome: "review_again", Text: errStudioWorkReviewAgain.Error(), Retry: true}, nil
		}
		decision := worklog.DecisionDeny
		if f.action == worklog.ActionApprove {
			decision = worklog.DecisionApprove
		}
		kind := worklog.KindPermissionResolved
		if pending.Kind == worklog.KindQuestionRequested {
			kind = worklog.KindQuestionResolved
		}
		ev = &worklog.Event{
			Provider:  provider,
			Kind:      kind,
			RequestID: f.requestID,
			Decision:  decision,
			OptionID:  f.optionID,
			By:        by,
		}
	case worklog.ActionReply, worklog.ActionQueue:
		ev = &worklog.Event{
			Provider: provider,
			Kind:     worklog.KindUserMessage,
			Text:     f.text,
			By:       by,
		}
	case worklog.ActionInterrupt:
		ev = &worklog.Event{
			Provider:   provider,
			Kind:       worklog.KindTurnEnded,
			StopReason: "interrupted",
			By:         by,
		}
	default:
		return studioWorkActionResult{}, errStudioWorkBadAction
	}
	rec, savedEv, err := store.RecordAction(worklog.ActionRecord{
		Action:    f.action,
		RequestID: f.requestID,
		OptionID:  f.optionID,
		Digest:    f.digest,
		Text:      f.text,
		Origin:    origin,
		Device:    device,
	}, ev)
	if err != nil {
		return studioWorkActionResult{}, err
	}
	seq := rec.Seq
	if savedEv != nil {
		seq = savedEv.Seq
	}
	return studioWorkActionResult{Outcome: "done", Text: "Recorded " + f.action + ".", Seq: seq}, nil
}

func parseStudioWorkLaneRoute(rest string) (loopKey, laneID, leaf string, ok bool) {
	tail, hasPrefix := strings.CutPrefix(rest, studioWorkPrefix)
	if !hasPrefix {
		return "", "", "", false
	}
	parts := strings.Split(tail, "/")
	if len(parts) < 3 || parts[1] != "lanes" {
		return "", "", "", false
	}
	loopKey, laneID = parts[0], parts[2]
	switch len(parts) {
	case 3:
		return loopKey, laneID, "", true
	case 4:
		return loopKey, laneID, parts[3], true
	case 5:
		if parts[3] == "events" && parts[4] == "stream" {
			return loopKey, laneID, "events/stream", true
		}
		if parts[3] == "checkpoint" && (parts[4] == "prepare" || parts[4] == "confirm") {
			return loopKey, laneID, "checkpoint/" + parts[4], true
		}
	}
	return "", "", "", false
}

func parseInt64Param(raw string) int64 {
	v, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || v < 0 {
		return 0
	}
	return v
}

func parseIntParam(raw string) int {
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || v < 0 {
		return 0
	}
	return v
}

func (s *studioAPI) serveWorkEventsStream(w http.ResponseWriter, r *http.Request, loopKey, laneID string, touch func()) {
	if r.Method != http.MethodGet {
		http.Error(w, "refused", http.StatusMethodNotAllowed)
		return
	}
	if _, _, err := s.work.find(loopKey, laneID); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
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
	after := parseInt64Param(r.URL.Query().Get("after"))
	if lastID := parseInt64Param(r.Header.Get("Last-Event-ID")); lastID > after {
		after = lastID
	}
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(2 * studioKeepAlive))
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	if _, err := io.WriteString(w, "retry: 3000\n\n"); err != nil {
		return
	}
	ctx := r.Context()
	deadline := func() { _ = rc.SetWriteDeadline(time.Now().Add(2 * studioKeepAlive)) }
	sentInitial := false
	send := func() bool {
		for {
			body, err := s.work.Events(loopKey, laneID, after, worklog.DefaultPageLimit)
			if err != nil {
				return ctx.Err() == nil
			}
			var doc studioLaneEventsDoc
			if json.Unmarshal(body, &doc) != nil {
				return true
			}
			if len(doc.Events) == 0 {
				if sentInitial {
					return true
				}
				sentInitial = true
				deadline()
				if _, err := fmt.Fprintf(w, "id: %d\nevent: worklog\ndata: %s\n\n", after, bytes.TrimRight(body, "\n")); err != nil {
					return false
				}
				return rc.Flush() == nil
			}
			after = doc.Events[len(doc.Events)-1].Seq
			sentInitial = true
			deadline()
			if _, err := fmt.Fprintf(w, "id: %d\nevent: worklog\ndata: %s\n\n", after, bytes.TrimRight(body, "\n")); err != nil {
				return false
			}
			if rc.Flush() != nil {
				return false
			}
			if !doc.HasMore {
				return true
			}
		}
	}
	if !send() {
		return
	}
	poll := time.NewTicker(studioWorkStreamPoll)
	defer poll.Stop()
	alive := time.NewTicker(studioKeepAlive)
	defer alive.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
			if touch != nil {
				touch()
			}
			if !send() {
				return
			}
		case <-alive.C:
			deadline()
			if _, err := io.WriteString(w, ": keep-alive\n\n"); err != nil || rc.Flush() != nil {
				return
			}
		}
	}
}

func studioReadJSONBody(r *http.Request, limit int64, dst any) error {
	b, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil || int64(len(b)) > limit {
		return errors.New("body too large")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

func (s *studioAPI) serveWorkPost(w http.ResponseWriter, r *http.Request, h *panelHandler, rest, session string) {
	loopKey, laneID, leaf, ok := parseStudioWorkLaneRoute(rest)
	if !ok {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "refused: work is read-only", http.StatusMethodNotAllowed)
		return
	}
	if leaf == "checkpoint/prepare" {
		s.serveWorkCheckpointPost(w, r, h, loopKey, laneID, "prepare", session)
		return
	}
	if leaf == "checkpoint/confirm" {
		s.serveWorkCheckpointPost(w, r, h, loopKey, laneID, "confirm", session)
		return
	}
	if leaf != "prepare" && leaf != "confirm" {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "refused: work is read-only", http.StatusMethodNotAllowed)
		return
	}
	if h.changes == nil {
		http.Error(w, "refused: this panel is read-only; open Studio from a plain terminal or relaunch LooptenderMenu from Finder", http.StatusForbidden)
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get(panelFormHeader)), []byte(h.changes.prepareValue(session))) != 1 {
		http.Error(w, "refused", http.StatusForbidden)
		return
	}
	switch leaf {
	case "prepare":
		var req studioWorkPrepareRequest
		if studioReadJSONBody(r, studioWorkMaxBody, &req) != nil {
			http.Error(w, "refused", http.StatusBadRequest)
			return
		}
		if !studioWorkActionValid(req.Action) {
			http.Error(w, errStudioWorkBadAction.Error(), http.StatusBadRequest)
			return
		}
		if studioWorkNeedsPerson(req.Action) && !h.changes.isPersonStudioSession(session) {
			reason := studioNonPersonReason(h, session)
			if reason == "" {
				reason = "this action requires a person's Studio session"
			}
			http.Error(w, "refused: "+reason, http.StatusForbidden)
			return
		}
		prep, err := s.work.prepareAction(loopKey, laneID, req)
		if err != nil {
			code := http.StatusBadRequest
			if errors.Is(err, errStudioNoLane) {
				code = http.StatusNotFound
			}
			http.Error(w, err.Error(), code)
			return
		}
		token, err := panelRandom(32)
		if err != nil {
			http.Error(w, "unavailable", http.StatusInternalServerError)
			return
		}
		s.workForms.keep(token, studioWorkForm{
			session:   session,
			loop:      loopKey,
			lane:      laneID,
			action:    prep.action,
			requestID: prep.requestID,
			optionID:  prep.optionID,
			text:      prep.text,
			digest:    prep.digest,
			expires:   prep.expires,
		}, s.work.now().UTC())
		preview := &studioWorkPreview{
			Action:    prep.action,
			Loop:      loopKey,
			Lane:      laneID,
			RequestID: prep.requestID,
			OptionID:  prep.optionID,
			Risk:      prep.risk,
			Elevated:  prep.elevated,
			Summary:   prep.summary,
			Digest:    prep.digest,
			Form:      token,
			ExpiresAt: prep.expires,
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(studioWorkActionReply{Preview: preview, Form: token})
	case "confirm":
		var req studioWorkConfirmRequest
		if studioReadJSONBody(r, studioWorkMaxBody, &req) != nil {
			http.Error(w, "refused", http.StatusBadRequest)
			return
		}
		if studioWorkNeedsPerson(req.Action) && !h.changes.isPersonStudioSession(session) {
			reason := studioNonPersonReason(h, session)
			if reason == "" {
				reason = "this action requires a person's Studio session"
			}
			http.Error(w, "refused: "+reason, http.StatusForbidden)
			return
		}
		f, found := s.workForms.take(req.Form)
		now := s.work.now().UTC()
		if !found || f.session != session || f.loop != loopKey || f.lane != laneID || f.action != req.Action || !now.Before(f.expires) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(studioWorkActionReply{Result: &studioWorkActionResult{
				Outcome: "review_again",
				Text:    errStudioWorkReviewAgain.Error(),
				Retry:   true,
			}})
			return
		}
		res, err := s.work.confirmAction(loopKey, laneID, f, panelChangeOrigin, "")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(studioWorkActionReply{Result: &res})
	}
}
