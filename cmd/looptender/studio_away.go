package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/away"
)

const (
	studioAwayPath   = "api/v2/away"
	studioAwayPrefix = "api/v2/away/"
	studioAwayKey    = "away"
	studioWithheld   = "withheld"
)

type studioAwayState struct {
	Active     bool      `json:"active"`
	ID         string    `json:"id,omitempty"`
	Level      string    `json:"level,omitempty"`
	Extras     []string  `json:"extras,omitempty"`
	Scope      []string  `json:"scope,omitempty"`
	Since      time.Time `json:"since,omitzero"`
	Until      time.Time `json:"until,omitzero"`
	Ceiling    time.Time `json:"ceiling,omitzero"`
	EndedAt    time.Time `json:"endedAt,omitzero"`
	EndedBy    string    `json:"endedBy,omitempty"`
	Notice     string    `json:"notice,omitempty"`
	Unreadable bool      `json:"unreadable,omitempty"`

	Digest *studioAwayDigest `json:"digest,omitempty"`
}

type studioAwayDigest struct {
	Every  string    `json:"every"`
	Sent   int       `json:"sent"`
	LastAt time.Time `json:"lastAt,omitzero"`
	Held   int       `json:"held"`
}

type studioAwayDigestEntry struct {
	At       time.Time `json:"at"`
	N        int       `json:"n"`
	NeedsYou int       `json:"needsYou"`
	Decided  int       `json:"decided"`
	Failed   int       `json:"failed"`
	Held     int       `json:"held"`
	Accepted bool      `json:"accepted"`
}

type studioAwayLevel struct {
	Level     string `json:"level"`
	Available bool   `json:"available"`
	MaxHours  int    `json:"maxHours,omitempty"`
}

type studioAwayDoc struct {
	SchemaVersion int               `json:"schemaVersion"`
	ReadAt        time.Time         `json:"readAt"`
	State         studioAwayState   `json:"state"`
	CanStart      bool              `json:"canStart"`
	Levels        []studioAwayLevel `json:"levels"`
	Projects      []string          `json:"projects"`
	Summary       *away.Summary     `json:"summary,omitempty"`
	Progress      *away.ProgressBar `json:"progress,omitempty"`

	Digests []studioAwayDigestEntry `json:"digests,omitempty"`
}

type studioAwayRequest struct {
	Action     string     `json:"action"`
	Level      string     `json:"level,omitempty"`
	ForMinutes int        `json:"forMinutes,omitempty"`
	Until      *time.Time `json:"until,omitempty"`
	Scope      []string   `json:"scope,omitempty"`

	DigestEvery string `json:"digestEvery,omitempty"`
}

func studioAwayRecord() (*away.Record, bool) {
	dir, err := awayDir()
	if err != nil {
		return nil, true
	}
	r, err := away.Current(dir, awayNow().UTC())
	if err != nil {
		return nil, true
	}
	return r, false
}

func studioAwayStateOf(r *away.Record, unreadable, identifiers bool) studioAwayState {
	if unreadable {
		return studioAwayState{Unreadable: true}
	}
	if r == nil {
		return studioAwayState{}
	}
	out := studioAwayState{Active: r.Active(), ID: r.ID, Level: r.Level, Extras: slices.Clone(r.Extras), Since: r.Since, Until: r.Until, Ceiling: r.Ceiling, EndedAt: r.EndedAt, EndedBy: r.EndedBy, Notice: r.Notice}
	if d := r.Digest; d != nil {
		out.Digest = &studioAwayDigest{Every: d.Every, Sent: d.Sent, LastAt: d.LastAt, Held: d.Held}
	}
	if identifiers {
		out.Scope = slices.Clone(r.Scope)
	}
	return out
}

func studioAwaySnapshot(identifiers bool) *studioAwayState {
	r, unreadable := studioAwayRecord()
	st := studioAwayStateOf(r, unreadable, identifiers)
	return &st
}

var studioAwayStarts = []string{away.Quiet, away.Routine}

func studioAwayLevels() []studioAwayLevel {
	out := make([]studioAwayLevel, 0, len(away.Levels))
	for _, l := range away.Levels {
		out = append(out, studioAwayLevel{Level: l, Available: slices.Contains(studioAwayStarts, l), MaxHours: int(away.MaxFor(l) / time.Hour)})
	}
	return out
}

const studioAwayUnreadable = "The away record could not be read, so it counts as ended. Nothing was changed."

func studioAwayQuestionGuard(person, identifiers bool) string {
	switch {
	case !person:
		return awayTextPersons
	case !identifiers:
		return awayTextHidden
	}
	return ""
}

func studioAwayQuestions(id string, s away.Summary, withhold string) away.Summary {
	dir, err := awayDir()
	if err != nil {
		s.Questions = nil
		return s
	}
	return awayShowQuestions(dir, id, s, withhold)
}

func studioAwayMask(s *away.Summary) {
	s.Device = ""
	s.Scope = []string{}
	for i := range s.Decisions {
		s.Decisions[i].File = studioWithheld
	}
	s.Progress = studioAwayMaskProgress(s.Progress)
}

func studioAwayMaskProgress(p *away.ProgressBar) *away.ProgressBar {
	if p == nil {
		return nil
	}
	out := *p
	out.Items = make([]away.ProgressItem, len(p.Items))
	for i, item := range p.Items {
		item.ID = studioWithheld
		item.Label = studioWithheld
		item.Commit = ""
		if item.EvidenceWriter != "" {
			if item.WriterKind == away.WriterAgent {
				item.EvidenceWriter = away.WriterAgent
			} else {
				item.EvidenceWriter = studioWithheld
			}
		}
		out.Items[i] = item
	}
	return &out
}

func studioAwayCanStart(c *panelChanges, session string) bool {
	return c != nil && !c.controlsOnly && c.isPersonStudioSession(session) && enrollByPerson() && overrideByPerson() == nil
}

func (s *studioAPI) serveAway(w http.ResponseWriter, r *http.Request, h *panelHandler, session string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "refused", http.StatusMethodNotAllowed)
		return
	}
	identifiers := r.URL.Query().Get("identifiers") == "1"
	rec, unreadable := studioAwayRecord()
	var changes *panelChanges
	if h != nil {
		changes = h.changes
	}
	doc := studioAwayDoc{SchemaVersion: studioSchemaVersion, ReadAt: awayNow().UTC().Truncate(time.Second), State: studioAwayStateOf(rec, unreadable, identifiers),
		CanStart: studioAwayCanStart(changes, session), Levels: studioAwayLevels(), Projects: []string{}}
	loops, err := awayLoops(s.reader.directory)
	if err == nil && (identifiers || doc.CanStart) {
		doc.Projects = awayProjects(loops)
	}
	if rec != nil {
		doc.Digests = studioAwayDigests(rec.ID)
		if bar := awayLoadProgressBar(*rec); bar != nil {
			if !identifiers {
				bar = studioAwayMaskProgress(bar)
			}
			doc.Progress = bar
		}
		if sum, ok := awayBuildSummaryWithin(r.Context(), *rec, s.reader.directory, awayNow().UTC()); ok {
			sum = studioAwayQuestions(rec.ID, sum, studioAwayQuestionGuard(doc.CanStart, identifiers))
			sum.Device = awayDevice()
			if !identifiers {
				studioAwayMask(&sum)
			}
			doc.Summary = &sum
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(doc)
}

func studioAwayDigests(id string) []studioAwayDigestEntry {
	dir, err := awayDir()
	if err != nil {
		return nil
	}
	entries, err := away.Digests(dir, id)
	if err != nil {
		return nil
	}
	var out []studioAwayDigestEntry
	for _, d := range entries {
		out = append(out, studioAwayDigestEntry{At: d.At, N: d.N, NeedsYou: d.NeedsYou, Decided: d.Decided, Failed: d.Failed, Held: d.Held, Accepted: d.Accepted})
	}
	return out
}

func decodeStudioAwayRequest(body io.Reader) (studioAwayRequest, string, bool) {
	raw, err := io.ReadAll(body)
	if err != nil {
		return studioAwayRequest{}, "", false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return studioAwayRequest{}, "", false
	}
	var req studioAwayRequest
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF {
		return studioAwayRequest{}, "", false
	}
	switch req.Action {
	case "end":
		if len(fields) != 1 {
			return studioAwayRequest{}, "", false
		}
	case "start":
		_, hasFor := fields["forMinutes"]
		_, hasUntil := fields["until"]
		if !slices.Contains(studioAwayStarts, req.Level) || len(req.Scope) != 1 || (hasFor && hasUntil) || (hasFor && (req.ForMinutes < 5 || req.ForMinutes > 72*60)) || (hasUntil && req.Until == nil) {
			return studioAwayRequest{}, "", false
		}
		if _, has := fields["digestEvery"]; has && !slices.Contains(away.DigestCadences, req.DigestEvery) {
			return studioAwayRequest{}, "", false
		}
		for _, sc := range req.Scope {
			if kind, _, err := away.ParseScope(sc); err != nil || kind != away.ScopeProject {
				return studioAwayRequest{}, "", false
			}
		}
	default:
		return studioAwayRequest{}, "", false
	}
	canon, _ := json.Marshal(req)
	sum := sha256.Sum256(canon)
	return req, hex.EncodeToString(sum[:]), true
}

func studioAwayRefused(outcome, text string) panelChangeReply {
	return panelChangeReply{Result: &panelResult{Outcome: outcome, Text: text}}
}

func (c *panelChanges) studioAwayPlan(req studioAwayRequest, now time.Time) (awayStartPlan, error) {
	loops, err := awayLoops(c.reader.directory)
	if err != nil {
		return awayStartPlan{}, errors.New("the loop registry could not be read")
	}
	var until time.Time
	if req.Until != nil {
		until = req.Until.UTC()
	}
	return awayPlanStart(nil, req.Level, nil, req.DigestEvery, req.Scope, nil, loops, until, time.Duration(req.ForMinutes)*time.Minute, now)
}

var studioAwayHandsOver = map[string]string{
	away.Quiet:   "Quiet: agents in scope are told you are away with their next wake. You hand over no decisions.",
	away.Routine: "Routine: agents in scope are told with their next wake, and take the decisions the project's own rules already let the coordinator take, recording each one.",
}

func studioAwayLevelName(level string) string {
	if level == "" {
		return ""
	}
	return strings.ToUpper(level[:1]) + level[1:]
}

func studioAwayScopeText(scope []string) string {
	names := make([]string, 0, len(scope))
	for _, sc := range scope {
		_, name, _ := away.ParseScope(sc)
		names = append(names, name)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

func (c *panelChanges) prepareStudioAway(session string, req studioAwayRequest, digest string) panelChangeReply {
	now := awayNow().UTC()
	expires := c.now().UTC().Add(panelHoldFormTTL)
	p := panelPreview{Action: req.Action, Key: studioAwayKey, ExpiresAt: expires, Lines: []dockText{},
		Lost:    "looptender could not confirm whether away mode changed. Refresh Studio before doing anything else.",
		Refused: "Studio refused this request before doing anything. Nothing was changed."}
	add := func(s string) { p.Lines = append(p.Lines, txt(s)) }
	cur, unreadable := studioAwayRecord()
	switch req.Action {
	case "start":
		if !studioAwayCanStart(c, session) {
			return studioAwayRefused("refused", "Going away is a person's step: start it from your own Studio session on this device, opened from a plain terminal or LooptenderMenu. Nothing was changed.")
		}
		plan, err := c.studioAwayPlan(req, now)
		if err != nil {
			return studioAwayRefused("refused", "Away mode was not started: "+err.Error()+". Nothing was changed.")
		}
		trial, _, _ := away.Begin(nil, plan.start, now)
		verb := "Go away"
		if cur != nil && cur.Active() {
			verb = "Stay away"
		}
		p.Title = verb + " · " + studioAwayLevelName(trial.Level) + " · " + studioAwayScopeText(trial.Scope)
		p.Confirm = "Start away"
		end := "until you're back (at most " + trial.Ceiling.Local().Format("Mon 15:04") + ")"
		if !trial.Until.IsZero() {
			end = "until " + trial.Until.Local().Format("Mon 15:04")
		}
		add("Away from " + studioAwayScopeText(trial.Scope) + " " + end + ".")
		add(studioAwayHandsOver[trial.Level] + " No permission, route, control or hold changes.")
		if cur != nil && cur.Active() && cur.Level != trial.Level {
			verb := "lowers"
			if slices.Index(away.Levels, trial.Level) > slices.Index(away.Levels, cur.Level) {
				verb = "raises"
			}
			add("This " + verb + " the current level, " + cur.Level + ", to " + trial.Level + ".")
		}
		add("Digests: " + awayDigestText(trial) + ".")
		unused := awayUnusedNote(plan.unused)
		if unused != "" {
			add(unused)
		}
		if len(plan.channels) > 0 {
			add("A notice goes to " + awayChannelList(plan.channels) + ": “" + awayNoticeFor(trial, cur != nil && cur.Active(), plan.loops, now).Text() + "”. It names no project or loop.")
			add("If no channel accepts it, the system asks for your password or Touch ID, and without it away mode ends at once.")
		} else {
			if err := c.presenceVerifier().Available(); err != nil {
				return studioAwayRefused("refused", "No channel is set up to tell you (a Telegram pairing, or a report channel on a loop in scope), so nobody would be told, and the password or Touch ID check is not available here ("+err.Error()+"). "+strings.TrimSpace(unused+" Nothing was changed."))
			}
			add("No channel is set up to tell you, so the system will ask for your password or Touch ID.")
		}
		if text, fix := telegramNoticesText(awayTelegramNotices()); text != "" {
			add(text + " " + fix)
		}
	case "end":
		if unreadable {
			return studioAwayRefused("unchanged", studioAwayUnreadable)
		}
		if cur == nil || !cur.Active() {
			return studioAwayRefused("unchanged", "You are not away. Nothing was changed.")
		}
		p.Title, p.Confirm = "I'm back", "End away mode"
		add("Ends away mode now and shows the summary.")
	}
	value, err := panelRandom(32)
	if err != nil {
		return studioAwayRefused("refused", "A review could not be prepared. Nothing was changed.")
	}
	form := panelForm{session: session, key: studioAwayKey, action: req.Action, digest: digest, expires: expires}
	if req.Action == "end" && cur != nil {
		form.id = cur.ID
	}
	c.keep(value, form)
	p.Form = value
	return panelChangeReply{Preview: &p}
}

func (c *panelChanges) confirmStudioAway(session string, req studioAwayRequest, digest, value string) panelChangeReply {
	f, ok := c.take(value)
	switch {
	case !ok, f.session != session, f.key != studioAwayKey, f.action != req.Action, f.digest != digest:
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This review was already used, or is not this page's. Nothing was changed. Review it again.", Retry: true}}
	case !c.now().Before(f.expires):
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This review expired. Nothing was changed. Review it again.", Retry: true}}
	}
	dir, err := awayDir()
	if err != nil {
		return studioAwayRefused("refused", "The away state could not be reached. Nothing was changed.")
	}
	now := awayNow().UTC()
	if req.Action == "end" {
		if cur, err := away.Current(dir, now); err == nil && cur != nil && cur.Active() && cur.ID != f.id {
			return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "Away mode was started again since this review, so this is not the away state you reviewed. Nothing was changed. Review it again.", Retry: true}}
		}
		endedBy := away.EndAgent
		if c.isPersonStudioSession(session) && enrollByPerson() && overrideByPerson() == nil {
			endedBy = away.EndPerson
		}
		_, ended, err := awayEndNow(dir, endedBy, now)
		switch {
		case errors.Is(err, away.ErrUnreadable):
			return studioAwayRefused("unchanged", studioAwayUnreadable)
		case errors.Is(err, errAwayNotAway) || (err == nil && !ended):
			return studioAwayRefused("unchanged", "You were not away. Nothing was changed.")
		case err != nil:
			return studioAwayRefused("uncertain", "Away mode may not have ended: "+err.Error())
		}
		return panelChangeReply{Result: &panelResult{Outcome: "done", Text: "Away mode ended. The summary is ready."}}
	}
	if !studioAwayCanStart(c, session) {
		return studioAwayRefused("refused", "Going away is a person's step. Nothing was changed.")
	}
	plan, err := c.studioAwayPlan(req, now)
	if err != nil {
		return studioAwayRefused("refused", "Away mode was not started: "+err.Error()+". Nothing was changed.")
	}
	ctx, cancel := context.WithTimeout(c.ctx, presenceTTL)
	defer cancel()
	res, err := awayRunStart(ctx, plan, dir, c.presenceVerifier())
	level := studioAwayLevelName(plan.level)
	unused := ""
	if note := awayUnusedNote(plan.unused); note != "" {
		unused = " " + note
	}
	var refusedPresence *awayPresenceRefused
	switch {
	case errors.As(err, &refusedPresence):
		return studioAwayRefused("refused", "Away mode was not started: "+err.Error()+".")
	case err != nil && res.record == nil:
		return studioAwayRefused("refused", "Away mode was not started: "+err.Error()+". Nothing was changed.")
	case err != nil:
		return studioAwayRefused("uncertain", "Away mode started, but "+err.Error()+". Check its state before doing anything else.")
	case res.unseen:
		return studioAwayRefused("refused", "Away mode ended at once: no channel accepted the start notice, so nobody was told, and the password or Touch ID check did not confirm it."+unused)
	case res.noChannel:
		return panelChangeReply{Result: &panelResult{Outcome: "done", Text: "Away mode is on at " + level + ". No channel is set up to tell you; you confirmed with your password or Touch ID." + unused}}
	case !res.accepted:
		return panelChangeReply{Result: &panelResult{Outcome: "done", Text: "Away mode is on at " + level + ". No channel accepted the start notice; you confirmed with your password or Touch ID." + unused}}
	}
	return panelChangeReply{Result: &panelResult{Outcome: "done", Text: "Away mode is on at " + level + ". " + awayAcceptedBy(res.results) + " accepted the notice, which does not prove it reached you." + unused}}
}

func (c *panelChanges) serveStudioAway(w http.ResponseWriter, r *http.Request, rest, session string) {
	step := strings.TrimPrefix(rest, studioAwayPrefix)
	if r.Method != http.MethodPost || (step != "prepare" && step != "confirm") {
		http.NotFound(w, r)
		return
	}
	req, digest, ok := decodeStudioAwayRequest(http.MaxBytesReader(w, r.Body, panelMaxBody))
	if !ok {
		http.Error(w, "refused: Studio sent an away request this build does not take; from Studio, away mode starts at Quiet or Routine only", http.StatusBadRequest)
		return
	}
	if req.Action == "start" && c.controlsOnly {
		http.Error(w, "refused: this Studio session only allows loop controls (pause, stop, resume); restart with looptender panel --allow-changes --studio to go away", http.StatusForbidden)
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
		reply = c.prepareStudioAway(session, req, digest)
	} else {
		reply = c.confirmStudioAway(session, req, digest, value)
	}
	reply.SchemaVersion = studioSchemaVersion
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}
