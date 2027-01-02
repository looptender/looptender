package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/schedule"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

const (
	panelFormHeader       = "X-Keepgoing-Form"
	panelMaxBody          = 4 << 10
	panelMaxForms         = 32
	panelHoldFormTTL      = 2 * time.Minute
	panelChangeTimeout    = 20 * time.Second
	panelChangesPrefix    = "api/v1/loops/"
	panelChangeOrigin     = "panel"
	panelPrepareContext   = "keepgoing-panel-prepare\x00"
	panelControlsExposure = "Anyone using this window can pause or stop loops and end away mode. With a reviewed form, anyone here can record deny or interrupt for an eligible lane. Recording does not deliver an action. Other changes need a window a person opened. The process that requested it and its parents must carry no BB thread or supervisor marker. From that window you can change Ask settings, record approve, reply or queue, resume loops, start lanes and coordinators, and change the name a coordinator is shown under. A resume is refused for a loop its own conversation, or anything its supervisor started, asks to clear. Approving or rejecting handoff and local claim requests, archiving, going away, and changing routes, accounts, schedules, skills or other settings need --allow-changes."
	panelExposure         = "While changes are allowed, anyone using this window can pause or stop loops, raise a usage reserve, and end away mode. With a reviewed form, anyone here can record deny or interrupt for an eligible lane. Recording does not deliver an action. Other changes need a window a person opened. The process that requested it and its parents must carry no BB thread or supervisor marker. From that window you can change Ask settings, record approve, reply or queue, resume, archive and move loops, open their sessions, start lanes and coordinators, rename coordinators, go away, edit routes, send allowances and timing, approve or reject handoff and local claim requests, review imported memory and account selections, start isolated provider sign-in, read Codex subscription quota or Claude usage (provider freshness unknown), remove accounts from the catalog, and change schedules, skills and settings."
)

type panelChanges struct {
	ctx           context.Context
	registry      string
	routeCatalog  string
	caller        string
	supervised    bool
	controlsOnly  bool
	reader        *dockReader
	since         time.Time
	now           func() time.Time
	secret        []byte
	lookPath      func(string) (string, error)
	personSession func(string) bool
	presence      PresenceVerifier

	mu              sync.Mutex
	forms           map[string]panelForm
	order           []string
	quotaEnv        []string
	quotaRun        accountQuotaRun
	checkRun        accountRun
	connectRun      accountConnectRun
	connectAdmit    accountConnectAdmit
	connectVerify   accountConnectVerifier
	connectClosing  bool
	connectAttempts map[string]*panelAccountConnectAttempt
	laneRun         doctorRun
	laneRemove      func(ctx context.Context, repo, path string) error
	scheduleDir     func() (string, error)
	scheduleRoutes  schedule.RouteLookup
	scheduleAdding  sync.Mutex
	scheduleSave    func(schedule.Store, schedule.Schedule) error
	limitModels     limitsModelLists
}

type panelForm struct {
	session, key, action, id, loop string
	digest                         string
	expires                        time.Time
	stop                           *stopChoices
	stopNow                        bool
	asLimit                        string
	group                          []panelGroupTarget
	names                          map[string]string
	reviewed                       []panelGroupItem
	route                          *panelRouteReview
	quota                          *accountQuotaSelection
	connect                        *panelAccountConnectReview
	selection                      *panelAccountSelectionReview
	remove                         *panelAccountRemoveReview
	allowance                      *panelSendAllowanceReview
	handoff                        *panelHandoffReview
	enroll                         *panelEnrollReview
	timing                         *panelTimingReview
	studioAccounts                 *panelStudioAccountReview
	studioLoopRoute                *panelStudioLoopRouteReview
	studioLoopMove                 *panelStudioLoopMoveReview
	studioLoopOpen                 *panelStudioLoopOpenReview
	studioLoopMoveTo               *panelStudioLoopMoveToReview
	studioPersonMovesRenew         *studioPersonMoves
	studioWorkNew                  *panelStudioWorkNewReview
	studioCoordinator              *panelStudioCoordinatorReview
	studioSettings                 *panelStudioSettingsReview
	studioSchedule                 *panelStudioScheduleReview
	studioScheduleAdd              *panelStudioScheduleAddReview
	studioRoutes                   *panelStudioRouteReview
	studioMemoryImport             *panelStudioMemoryImportReview
	studioLimits                   *limitsReview
}

func newPanelChanges(ctx context.Context, registryDir string, reader *dockReader, since time.Time, now func() time.Time) (*panelChanges, error) {
	secret, err := panelRandom(32)
	if err != nil {
		return nil, err
	}
	return &panelChanges{ctx: ctx, registry: registryDir, caller: os.Getenv("BB_THREAD_ID"), supervised: os.Getenv(control.SupervisedLoopVar) != "", reader: reader, since: since, now: now, secret: []byte(secret), forms: map[string]panelForm{}, quotaEnv: os.Environ()}, nil
}

func (c *panelChanges) prepareValue(session string) string {
	return panelFormValue(c.secret, session)
}

func panelFormValue(secret []byte, session string) string {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(panelPrepareContext + session))
	return hex.EncodeToString(m.Sum(nil))
}

func panelAllowPostLimit(r *http.Request, port int, maxBody int64) bool {
	host := "127.0.0.1:" + strconv.Itoa(port)
	if r.Method != http.MethodPost || r.Host != host || r.Header.Get("Origin") != "http://"+host {
		return false
	}
	if r.Header.Get("Sec-Fetch-Site") != "same-origin" || r.Header.Get("Sec-Fetch-Dest") != "empty" {
		return false
	}
	if m := r.Header.Get("Sec-Fetch-Mode"); m != "cors" && m != "same-origin" {
		return false
	}
	if t, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || t != "application/json" {
		return false
	}
	return r.ContentLength >= 0 && r.ContentLength <= maxBody && r.Header.Get(panelFormHeader) != ""
}

type panelChangeRequest struct {
	Action      string `json:"action"`
	Lanes       bool   `json:"lanes,omitempty"`
	Immediately bool   `json:"immediately,omitempty"`
	DropQueued  bool   `json:"dropQueued,omitempty"`
	AsLimit     string `json:"asLimit,omitempty"`
	Only        []string
}

func panelReadOnlyKeys(d *json.Decoder) ([]string, bool) {
	var only []string
	for d.More() {
		t, err := d.Token()
		key, ok := t.(string)
		if err != nil || !ok || !panelKeyPattern.MatchString(key) || slices.Contains(only, key) || len(only) == panelGroupOnlyMax {
			return nil, false
		}
		only = append(only, key)
	}
	if t, err := d.Token(); err != nil || t != json.Delim(']') || len(only) == 0 {
		return nil, false
	}
	return only, true
}

func panelReadAction(body io.Reader) (panelChangeRequest, bool) {
	var req panelChangeRequest
	d := json.NewDecoder(body)
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return req, false
	}
	seen := map[string]bool{}
	for d.More() {
		t, err := d.Token()
		key, ok := t.(string)
		if err != nil || !ok || seen[key] {
			return req, false
		}
		seen[key] = true
		v, err := d.Token()
		if err != nil {
			return req, false
		}
		switch key {
		case "only":
			if v != json.Delim('[') {
				return req, false
			}
			only, ok := panelReadOnlyKeys(d)
			if !ok {
				return req, false
			}
			req.Only = only
		case "action":
			s, ok := v.(string)
			if !ok {
				return req, false
			}
			req.Action = s
		case "asLimit":
			s, ok := v.(string)
			if !ok || !control.QuestionIDPattern.MatchString(s) {
				return req, false
			}
			req.AsLimit = s
		case "lanes", "immediately", "dropQueued":
			b, ok := v.(bool)
			if !ok {
				return req, false
			}
			switch key {
			case "lanes":
				req.Lanes = b
			case "immediately":
				req.Immediately = b
			default:
				req.DropQueued = b
			}
		default:
			return req, false
		}
	}
	if t, err := d.Token(); err != nil || t != json.Delim('}') || !seen["action"] {
		return req, false
	}
	if _, err := d.Token(); err != io.EOF {
		return req, false
	}
	if (req.Action != "stop" && (req.Lanes || req.Immediately || req.DropQueued)) || (req.DropQueued && !req.Lanes) {
		return req, false
	}
	return req, panelActions[req.Action] != "" || panelBuildActions[req.Action] != "" || req.Action == panelAccountUsageEnable || req.Action == panelAccountUsageDisable || req.Action == panelAccountQuotaAction || req.Action == panelAccountSelectionAction || req.Action == panelAccountCheckAction || req.Action == panelAccountRemoveAction
}

type panelPreview struct {
	AttemptID string       `json:"attemptId,omitempty"`
	Action    string       `json:"action"`
	Key       string       `json:"key"`
	Title     string       `json:"title"`
	Summary   string       `json:"summary,omitempty"`
	Lines     []dockText   `json:"lines"`
	Details   []dockText   `json:"details,omitempty"`
	Caveats   []int        `json:"caveats,omitempty"`
	Confirm   string       `json:"confirm"`
	Form      string       `json:"form"`
	ExpiresAt time.Time    `json:"expiresAt"`
	Lost      string       `json:"lost"`
	Refused   string       `json:"refused"`
	Stop      *stopChoices `json:"stop,omitempty"`

	configChanged bool
	targetChanged bool
	endsTurn      bool

	LoopsAtLimit []studioReviewAtLimit `json:"loopsAtLimit,omitempty"`
}

func (p panelPreview) MarshalJSON() ([]byte, error) {
	type fields panelPreview
	if at := caveatPositions(p.Lines); at != nil {
		p.Caveats = at
	}
	return json.Marshal(fields(p))
}

type panelResult struct {
	Outcome string                     `json:"outcome"`
	Text    string                     `json:"text"`
	Retry   bool                       `json:"retry,omitempty"`
	Code    string                     `json:"code,omitempty"`
	Lines   []string                   `json:"lines,omitempty"`
	Choices []routerDefaultLoginChoice `json:"choices,omitempty"`
}

type panelChangeReply struct {
	SchemaVersion int                       `json:"schemaVersion"`
	Connect       *panelAccountConnectState `json:"connect,omitempty"`
	Preview       *panelPreview             `json:"preview,omitempty"`
	Result        *panelResult              `json:"result,omitempty"`
	MoveChoices   *studioMoveToOptions      `json:"moveChoices,omitempty"`
}

var panelActions = map[string]string{"pause": "Pause", "stop": "Stop", "resume": "Resume", "archive": "Archive", "unarchive": "Unarchive"}
var panelPersonOnlyActions = map[string]bool{"resume": true, "archive": true, "unarchive": true}

var panelDone = map[string]string{"pause": "paused", "stop": "stopped", "resume": "resumed", "archive": "archived", "unarchive": "unarchived"}

var panelAnyCallerActions = map[string]bool{"pause": true, "stop": true}

const panelPersonOnlyRefusal = "refused: this window was not opened by a person. The process that asked for it, or one of its parents, carries a BB thread or supervisor marker, or could not be read. Pause and stop still work here; open the panel from an ordinary terminal outside BB for the rest."

func (c *panelChanges) personOpened(session string) bool {
	if !c.isPersonCaller() {
		return true
	}
	return c.personSession != nil && c.personSession(session)
}

func (c *panelChanges) isPersonStudioSession(session string) bool {
	return c != nil && c.isPersonCaller() && c.personSession != nil && c.personSession(session)
}

func (c *panelChanges) presenceVerifier() PresenceVerifier {
	if c != nil && c.presence != nil {
		return c.presence
	}
	return localPresence
}

func (c *panelChanges) nonPersonSessionReason(session string) string {
	switch {
	case c == nil:
		return ""
	case c.caller != "":
		return "this Studio session was opened from a BB thread environment, not a person's terminal; open Studio from a plain terminal or relaunch LooptenderMenu from Finder"
	case c.supervised:
		return "this Studio session was opened from a supervised loop environment, not a person's terminal; open Studio from a plain terminal or relaunch LooptenderMenu from Finder"
	case !c.personOpened(session):
		return "this Studio session was opened from a supervised or BB thread environment, not a person's terminal; open Studio from a plain terminal or relaunch LooptenderMenu from Finder"
	default:
		return ""
	}
}

func (c *panelChanges) serve(w http.ResponseWriter, r *http.Request, rest, session string) {
	if c.controlsOnly && strings.HasPrefix(rest, studioSettingsPrefix) {
		c.serveStudioSettings(w, r, rest, session)
		return
	}
	if c.controlsOnly {
		for _, p := range []string{panelRoutesPrefix, studioAccountsPrefix, studioLoopRoutesPrefix, studioLoopMovePrefix, studioLoopOpenPrefix, studioLoopArchivePrefix, studioSchedulesPrefix, studioSettingsPrefix, studioApprovalsPrefix, studioRoutesPrefix, studioMemoryImportsPrefix, studioLimitsPrefix} {
			if strings.HasPrefix(rest, p) {
				if strings.HasPrefix(rest, studioAccountsPrefix) || strings.HasPrefix(rest, studioLoopRoutesPrefix) || strings.HasPrefix(rest, studioLoopMovePrefix) || strings.HasPrefix(rest, studioLoopOpenPrefix) || strings.HasPrefix(rest, studioLoopArchivePrefix) || strings.HasPrefix(rest, studioSchedulesPrefix) || strings.HasPrefix(rest, studioSettingsPrefix) || strings.HasPrefix(rest, studioApprovalsPrefix) || strings.HasPrefix(rest, studioRoutesPrefix) || strings.HasPrefix(rest, studioMemoryImportsPrefix) || strings.HasPrefix(rest, studioLimitsPrefix) {
					if !c.isPersonStudioSession(session) {
						reason := c.nonPersonSessionReason(session)
						if reason == "" {
							reason = "this Studio session does not carry person authority; open Studio from a plain terminal or relaunch LooptenderMenu from Finder"
						}
						http.Error(w, "refused: "+reason, http.StatusForbidden)
						return
					}
					if strings.HasPrefix(rest, studioApprovalsPrefix) {
						http.Error(w, "refused: this Studio session only allows loop controls (pause, stop, resume); restart with looptender panel --allow-changes --studio for approvals", http.StatusForbidden)
						return
					}
					if strings.HasPrefix(rest, studioLoopArchivePrefix) {
						http.Error(w, "refused: this Studio session only allows loop controls (pause, stop, resume); restart with looptender panel --allow-changes --studio to archive or ignore loops", http.StatusForbidden)
						return
					}
					if strings.HasPrefix(rest, studioSettingsPrefix) {
						http.Error(w, "refused: this Studio session only allows loop controls (pause, stop, resume); restart with looptender panel --allow-changes --studio for settings changes", http.StatusForbidden)
						return
					}
					if strings.HasPrefix(rest, studioSchedulesPrefix) {
						http.Error(w, "refused: this Studio session only allows loop controls (pause, stop, resume); restart with looptender panel --allow-changes --studio for schedule changes", http.StatusForbidden)
						return
					}
					if strings.HasPrefix(rest, studioMemoryImportsPrefix) {
						http.Error(w, "refused: this Studio session only allows loop controls (pause, stop, resume); restart with looptender panel --allow-changes --studio to review imported memory", http.StatusForbidden)
						return
					}
					http.Error(w, "refused: this Studio session only allows loop controls (pause, stop, resume); restart with looptender panel --allow-changes --studio for account and route changes", http.StatusForbidden)
					return
				}
				http.Error(w, "refused", http.StatusForbidden)
				return
			}
		}
	}
	if strings.HasPrefix(rest, panelRoutesPrefix) {
		if !c.personOpened(session) {
			http.Error(w, panelPersonOnlyRefusal, http.StatusForbidden)
			return
		}
		c.serveRoutes(w, r, rest, session)
		return
	}
	if strings.HasPrefix(rest, studioAccountsPrefix) {
		c.serveStudioAccounts(w, r, rest, session)
		return
	}
	if strings.HasPrefix(rest, studioLoopRoutesPrefix) {
		c.serveStudioLoopRoute(w, r, rest, session)
		return
	}
	if strings.HasPrefix(rest, studioLoopMovePrefix) {
		c.serveStudioLoopMove(w, r, rest, session)
		return
	}
	if strings.HasPrefix(rest, studioLoopOpenPrefix) {
		c.serveStudioLoopOpen(w, r, rest, session)
		return
	}
	if strings.HasPrefix(rest, studioLoopArchivePrefix) {
		c.serveStudioLoopArchive(w, r, rest, session)
		return
	}
	if strings.HasPrefix(rest, studioSchedulesPrefix) {
		c.serveStudioSchedules(w, r, rest, session)
		return
	}
	if strings.HasPrefix(rest, studioMemoryImportsPrefix) {
		c.serveStudioMemoryImports(w, r, rest, session)
		return
	}
	if strings.HasPrefix(rest, studioRoutesPrefix) {
		c.serveStudioRoutes(w, r, rest, session)
		return
	}
	if strings.HasPrefix(rest, studioLimitsPrefix) {
		c.serveStudioLimits(w, r, rest, session)
		return
	}
	if isStudioNamesChangePath(rest) {
		c.serveStudioNamesChange(w, r, rest, session)
		return
	}
	if isStudioCoordinatorPath(rest) {
		c.serveStudioCoordinator(w, r, rest, session)
		return
	}
	if isStudioWorkNewPath(rest) {
		c.serveStudioWorkNew(w, r, rest, session)
		return
	}
	if strings.HasPrefix(rest, studioSettingsPrefix) {
		c.serveStudioSettings(w, r, rest, session)
		return
	}
	if strings.HasPrefix(rest, studioApprovalsPrefix) {
		c.serveStudioApprovals(w, r, rest, session)
		return
	}
	if strings.HasPrefix(rest, studioAwayPrefix) {
		c.serveStudioAway(w, r, rest, session)
		return
	}
	key, step, ok := strings.Cut(strings.TrimPrefix(rest, panelChangesPrefix), "/")
	if !strings.HasPrefix(rest, panelChangesPrefix) || !ok || !(panelKeyPattern.MatchString(key) || key == panelGroupKey) || (step != "prepare" && step != "confirm") {
		http.NotFound(w, r)
		return
	}
	req, ok := panelReadAction(http.MaxBytesReader(w, r.Body, panelMaxBody))
	if !ok || req.Action == panelAccountUsageEnable || req.Action == panelAccountUsageDisable || req.Action == panelAccountQuotaAction || req.Action == panelAccountSelectionAction || req.Action == panelAccountCheckAction || req.Action == panelAccountRemoveAction || (req.AsLimit != "" && (step != "prepare" || req.Action != "resume" || key == panelGroupKey)) || (step == "prepare" && (req.Lanes || req.Immediately || req.DropQueued)) || (len(req.Only) > 0 && (step != "prepare" || key != panelGroupKey || req.Action != "pause")) || (key == panelGroupKey && panelBuildActions[req.Action] != "") || (c.controlsOnly && panelBuildActions[req.Action] != "") {
		http.Error(w, "refused", http.StatusBadRequest)
		return
	}
	action := req.Action
	if !panelAnyCallerActions[action] && !c.personOpened(session) {
		http.Error(w, panelPersonOnlyRefusal, http.StatusForbidden)
		return
	}
	if panelPersonOnlyActions[action] && !c.isPersonStudioSession(session) {
		http.Error(w, panelPersonOnlyRefusal, http.StatusForbidden)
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
		if len(req.Only) > 0 {
			ctx, cancel := context.WithTimeout(c.ctx, panelChangeTimeout)
			reply = c.prepareGroup(ctx, session, action, wantsStudioReview(r), req.Only)
			cancel()
		} else {
			reply = c.prepareAnswering(session, key, action, wantsStudioReview(r), req.AsLimit)
		}
	} else {
		reply = c.confirm(session, key, action, value, holdOptions{Lanes: req.Lanes, Now: req.Immediately, DropQueued: req.DropQueued})
	}
	reply.SchemaVersion = 1
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}

func panelEntry(registryDir, key string) (registry.Entry, []registry.Entry, string, bool) {
	dir, err := registryDirectory(registryDir)
	if err != nil {
		return registry.Entry{}, nil, "", false
	}
	f, err := registry.Load(dir)
	if err != nil {
		return registry.Entry{}, nil, dir, false
	}
	for _, e := range f.Entries {
		if dockKey(e.ID) == key {
			return e, f.Entries, dir, true
		}
	}
	return registry.Entry{}, nil, dir, false
}

func (c *panelChanges) prepare(session, key string, action string) panelChangeReply {
	return c.prepareAs(session, key, action, false)
}

func (c *panelChanges) prepareAs(session, key, action string, studioReview bool) panelChangeReply {
	return c.prepareAnswering(session, key, action, studioReview, "")
}

func (c *panelChanges) prepareAnswering(session, key, action string, studioReview bool, asLimit string) panelChangeReply {
	ctx, cancel := context.WithTimeout(c.ctx, panelChangeTimeout)
	defer cancel()
	if key == panelGroupKey {
		return c.prepareGroup(ctx, session, action, studioReview, nil)
	}
	if panelBuildActions[action] != "" {
		return c.prepareBuild(ctx, session, key, action)
	}
	r, refused := panelReviewForCaller(ctx, c.registry, c.reader, key, action, c.caller, c.now().UTC())
	if refused != nil {
		return panelChangeReply{Result: refused}
	}
	if asLimit != "" {
		if refused := asLimitReview(&r, asLimit, c.now().UTC()); refused != nil {
			return panelChangeReply{Result: refused}
		}
	}
	form := panelForm{asLimit: asLimit, session: session, key: key, action: action, id: r.entry.ID, loop: r.loop, digest: r.digest, expires: r.preview.ExpiresAt, stop: r.preview.Stop}
	value, err := panelRandom(32)
	if err != nil {
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "A review could not be prepared. Nothing was changed."}}
	}
	p := r.preview
	if studioReview {
		p, form.stopNow = r.studio, r.stopNow
	}
	c.keep(value, form)
	p.Form = value
	return panelChangeReply{Preview: &p}
}

func (c *panelChanges) prepareBuild(ctx context.Context, session, key, action string) panelChangeReply {
	entry, all, dir, ok := panelEntry(c.registry, key)
	if !ok {
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "This loop is no longer registered. Nothing was changed."}}
	}
	ctl, why := panelReadControl(entry.StateDir)
	if why != "" {
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: why, Retry: true}}
	}
	now := c.now().UTC()
	loop := panelLoopNow(ctx, c.reader, dir, entry, all, now)
	daemon := c.reader.query(ctx, entry.StateDir, version, false)
	r, refused := c.reader.builds.review(ctx, entry, loop, ctl, action, daemon, now)
	if refused != nil {
		return panelChangeReply{Result: refused}
	}
	value, err := panelRandom(32)
	if err != nil {
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "A review could not be prepared. Nothing was changed."}}
	}
	c.keep(value, panelForm{session: session, key: key, action: action, id: entry.ID, loop: loop.Name, digest: r.digest, expires: r.preview.ExpiresAt})
	p := r.preview
	p.Form = value
	return panelChangeReply{Preview: &p}
}

func (c *panelChanges) confirmBuild(f panelForm) panelChangeReply {
	ctx, cancel := context.WithTimeout(c.ctx, buildChangeTimeout)
	defer cancel()
	entry, _, _, ok := panelEntry(c.registry, f.key)
	if !ok || entry.ID != f.id {
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "This loop is no longer registered. Nothing was changed."}}
	}
	daemon := c.reader.query(ctx, entry.StateDir, version, false)
	res := c.reader.builds.apply(ctx, entry, f.action, f.digest, daemon, c.now)
	c.reader.forget()
	return panelChangeReply{Result: &res}
}

func (c *panelChanges) prepareGroup(ctx context.Context, session, action string, studioReview bool, only []string) panelChangeReply {
	g, refused := panelGroupReviewOnly(ctx, c.registry, c.reader, action, c.now().UTC(), only)
	if refused != nil {
		return panelChangeReply{Result: refused}
	}
	form := panelForm{session: session, key: panelGroupKey, action: action, expires: g.preview.ExpiresAt, names: map[string]string{}, stop: g.preview.Stop}
	for _, it := range g.items {
		if it.Fits {
			form.group = append(form.group, panelGroupTarget{Key: it.Key, Digest: it.digest, Lanes: it.lanes(), Now: it.now()})
			form.names[it.Key] = it.Name
		}
	}
	value, err := panelRandom(32)
	if err != nil {
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "A review could not be prepared. Nothing was changed."}}
	}
	p := g.preview
	if studioReview {
		p, form.reviewed = g.studio, g.items
		form.group = studioGroupTargets(form.group, g.items)
	}
	c.keep(value, form)
	p.Form = value
	return panelChangeReply{Preview: &p}
}

type panelReviewed struct {
	preview panelPreview
	studio  panelPreview
	stopNow bool
	entry   registry.Entry
	loop    string
	digest  string
}

func panelReview(ctx context.Context, registryDir string, reader *dockReader, key, action string, now time.Time) (panelReviewed, *panelResult) {
	return panelReviewForCaller(ctx, registryDir, reader, key, action, "", now)
}

func panelReviewForCaller(ctx context.Context, registryDir string, reader *dockReader, key, action, caller string, now time.Time) (panelReviewed, *panelResult) {
	entry, all, dir, ok := panelEntry(registryDir, key)
	if !ok {
		return panelReviewed{}, &panelResult{Outcome: "refused", Text: "This loop is no longer registered. Nothing was changed."}
	}
	hold := action == "stop" || action == "pause"
	if hold && stateFolderUnknown(entry) {
		return panelOutsideReview(ctx, reader, dir, entry, all, key, action, outsideFolder, now), nil
	}
	ctl, why := panelReadControl(entry.StateDir)
	if hold && !panelGroupLocal(entry, action) {
		if why != "" {
			return panelOutsideReview(ctx, reader, dir, entry, all, key, action, outsideControls, now), nil
		}
		if !panelGroupConfigured(entry, action) && !panelGroupArchived(entry.StateDir, ctl) {
			return panelOutsideReview(ctx, reader, dir, entry, all, key, action, outsideConfig, now), nil
		}
	}
	if why != "" {
		return panelReviewed{}, &panelResult{Outcome: "refused", Text: why, Retry: true}
	}
	if action == "resume" && control.CheckTransferReady(ctl) != nil {
		return panelReviewed{}, &panelResult{Outcome: "refused", Text: "This loop is superseded or has a pending transfer. Resume is unavailable; inspect its status. Nothing was changed."}
	}
	if (action == "resume" || action == "archive" || action == "unarchive") && control.CheckOwner(ctl, caller, false) != nil {
		return panelReviewed{}, &panelResult{Outcome: "refused", Text: "This panel cannot " + action + " the loop with its startup caller. Nothing was changed."}
	}
	if (action == "resume" || action == "archive" || action == "unarchive") && entryHoldClearer(entry, caller) != nil {
		return panelReviewed{}, &panelResult{Outcome: "refused", Text: panelSupervisedSession + " Nothing was changed."}
	}
	if action == "resume" {
		if cfg, ok := clientConfig(entry); ok && resumeDeadlineRefusal(cfg, now) != nil {
			return panelReviewed{}, &panelResult{Outcome: "refused", Text: resumeDeadlineMessage + " Nothing was changed."}
		}
	}
	stays := ""
	if action == "resume" {
		if _, _, unread, _ := outsideHolds(entry); unread.text != "" {
			return panelReviewed{}, &panelResult{Outcome: "refused", Text: unread.short + " Nothing was changed.", Retry: true}
		}
		if cfg, ok := clientConfig(entry); ok {
			ctl = withSavedHold(entry.ConfigPath, cfg, ctl)
			_, stays = resumeEndsAt(entry.ConfigPath, cfg)
		}
	}
	loop := panelLoopNow(ctx, reader, dir, entry, all, now)
	if action == "archive" && loop.Archived != nil {
		return panelReviewed{}, &panelResult{Outcome: "refused", Text: "This loop is already archived. Nothing was changed."}
	}
	if action == "unarchive" && loop.Archived == nil {
		return panelReviewed{}, &panelResult{Outcome: "refused", Text: "This loop is not archived. Nothing was changed."}
	}
	ttl := panelHoldFormTTL
	if action == "resume" {
		ttl = clientResumeTTL
	}
	expires := now.Add(ttl)
	p := panelPreviewOf(action, loop, ctl, expires, now)
	p.Key, p.ExpiresAt = key, expires
	reach, stopNow := supervise.StopReachUnknown, false
	if action == "stop" {
		if cfg, ok := clientHoldConfig(entry); ok {
			_, p.configChanged = configChanged(cfg)
			p.endsTurn = p.configChanged && recordedTurnRuns(cfg)
			p.targetChanged = !p.configChanged && targetChanged(cfg)
			if !p.configChanged && !p.targetChanged {
				reach = supervise.CurrentStopReach(cfg)
				stopNow = studioStopsNow(cfg, reach)
			}
			p.Stop, p.Lines = stopChoicesFor(ctx, cfg, p.Lines)
		}
	}
	if stays != "" {
		p.Lines = append(p.Lines, txt(strings.TrimSpace(stays)))
	}
	if action == "resume" {
		if cfg, ok := clientConfig(entry); ok {
			if line := spentSendAllowanceLine(entry.StateDir, cfg.Loop.Limits.MaxSends); line != "" {
				p.Lines = append(p.Lines, txt(line))
			}
			if line := progressRenewalLine(runtime.GOOS, cfg, ctl); line != "" {
				p.Lines = append(p.Lines, txt(line))
			}
		}
	}
	return panelReviewed{preview: p, studio: studioHoldReview(p, loop, ctl, reach, stopNow, now), stopNow: stopNow, entry: entry, loop: loop.Name, digest: controlDigest(ctl)}, nil
}

func panelOutsideReview(ctx context.Context, reader *dockReader, dir string, entry registry.Entry, all []registry.Entry, key, action, kind string, now time.Time) panelReviewed {
	loop := panelLoopNow(ctx, reader, dir, entry, all, now)
	expires := now.Add(panelHoldFormTTL)
	p := panelPreviewOf(action, loop, control.File{}, expires, now)
	p.Key, p.ExpiresAt, p.Lines = key, expires, []dockText{}
	for _, line := range outsideReviewLines(action, kind) {
		p.Lines = append(p.Lines, txt(line))
	}
	p.Lines = append(p.Lines, txt("If the loop's own controls can be used again when you confirm, the "+action+" is saved in them."))
	studio := p
	studio.Confirm = panelActions[action]
	studio.Details = []dockText{txt("This review expires at ", tm(expires, "clock"), ".")}
	p.Lines = append(p.Lines, txt("This review expires ", dockUntil(now, expires), "."))
	return panelReviewed{preview: p, studio: studio, entry: entry, loop: loop.Name}
}

func (c *panelChanges) keep(value string, f panelForm) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	kept := c.order[:0]
	for _, v := range c.order {
		if g, ok := c.forms[v]; ok && now.Before(g.expires) {
			kept = append(kept, v)
		} else {
			delete(c.forms, v)
		}
	}
	c.order = kept
	for len(c.order) >= panelMaxForms {
		delete(c.forms, c.order[0])
		c.order = c.order[1:]
	}
	c.forms[value] = f
	c.order = append(c.order, value)
}

func (c *panelChanges) take(value string) (panelForm, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var found panelForm
	ok := false
	for v, f := range c.forms {
		if len(v) == len(value) && subtle.ConstantTimeCompare([]byte(v), []byte(value)) == 1 {
			found, ok = f, true
			delete(c.forms, v)
			c.order = slices.DeleteFunc(c.order, func(x string) bool { return x == v })
		}
	}
	return found, ok
}

func (c *panelChanges) confirm(session, key, action, value string, opts holdOptions) panelChangeReply {
	f, ok := c.take(value)
	now := c.now()
	switch {
	case !ok, f.session != session, f.key != key, f.action != action, !f.stop.offers(opts):
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This review was already used, or is not this page's. Nothing was changed. Review it again.", Retry: true}}
	case !now.Before(f.expires):
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This review expired. Nothing was changed. Review it again.", Retry: true}}
	}
	if panelBuildActions[action] != "" {
		return c.confirmBuild(f)
	}
	ctx, cancel := context.WithTimeout(c.ctx, panelChangeTimeout)
	defer cancel()
	if key == panelGroupKey {
		g := panelGroupApply(ctx, c.registry, action, panelChangeOrigin, c.caller, f.group, f.names, opts.Lanes)
		c.reader.forget()
		g = studioGroupResult(action, g, f.reviewed)
		return panelChangeReply{Result: &panelResult{Outcome: g.Outcome, Text: g.Text, Retry: g.Retry, Lines: g.Lines}}
	}
	opts.Now, opts.AsLimit = opts.Now || f.stopNow, f.asLimit
	r := panelApply(ctx, c.registry, f.id, action, panelChangeOrigin, c.caller, f.digest, opts)
	c.reader.forget()
	res := studioHoldOutcome(action, r, f.stopNow)
	if f.asLimit != "" && res.Outcome == "done" {
		res.Text = strings.Replace(res.Text, "the next check decides what to send.", "the next check treats that error as a usage limit, once.", 1)
	}
	return panelChangeReply{Result: &res}
}

func panelApply(ctx context.Context, registryDir, id, action, origin, caller, expect string, opts holdOptions) clientHoldReport {
	if action == "resume" {
		prepared, _ := clientResumeAnswering(ctx, registryDir, id, "prepare-resume", "", false, caller, origin, expect, time.Now, nil, false, opts.AsLimit)
		if prepared.Ticket == "" {
			return prepared.clientHoldReport
		}
		done, _ := clientResumeAnswering(ctx, registryDir, id, "resume", prepared.Ticket, false, caller, origin, prepared.expect, time.Now, nil, true, opts.AsLimit)
		return done.clientHoldReport
	}
	if action == "archive" || action == "unarchive" {
		return applyClientArchive(ctx, registryDir, id, action, origin, caller, expect)
	}
	if opts.Now {
		opts.CallerThread = caller
	}
	r, _ := applyClientHoldWith(ctx, registryDir, id, action, origin, expect, opts)
	return r
}

func applyClientArchive(ctx context.Context, directory, id, operation, origin, caller, expect string) clientHoldReport {
	r := clientHoldReport{SchemaVersion: 1, RegistrationID: id, Operation: operation, ControlSave: "not_attempted", Issues: []string{}}
	reject := errors.New("client archive rejected")
	fail := func(issue string) error { r.Issues = append(r.Issues, issue); return reject }
	didPauseWrite := false
	dir, err := registryDirectory(directory)
	if err != nil {
		r.Issues = append(r.Issues, "registry_unavailable")
		return r
	}
	err = registry.WithEntry(dir, id, func(entry registry.Entry) error {
		if ctx.Err() != nil {
			return fail("cancelled")
		}
		if _, ok := clientConfig(entry); !ok {
			return fail("binding_unavailable")
		}
		var initial control.File
		if readTransferRecord(entry.StateDir, control.FileName, &initial) != nil {
			return fail("control_unavailable")
		}
		checkLocked := func(f control.File) error {
			if ctx.Err() != nil {
				return fail("cancelled")
			}
			current, ok := clientEntry(dir, id)
			if !ok || current != entry {
				return fail("registration_changed")
			}
			if expect != "" && !expectDigestMatches(controlDigest(f), expect) {
				return fail("observation_changed")
			}
			if err := control.CheckOwner(f, caller, false); err != nil {
				return fail("owned")
			}
			if err := entryHoldClearer(entry, caller); err != nil {
				return fail("supervised_session")
			}
			r.ControlSave = "unconfirmed"
			return nil
		}
		if operation == "archive" {
			if arch, aerr := control.LoadArchive(entry.StateDir); aerr != nil {
				return fail("control_unavailable")
			} else if arch != nil {
				return fail("already_archived")
			}
			if initial.Supervising() {
				f, uerr := updateControlFrom(entry.StateDir, "pause", origin, func(f *control.File) error {
					if err := checkLocked(*f); err != nil {
						return err
					}
					f.Paused = true
					didPauseWrite = true
					return nil
				})
				if uerr == nil || errors.Is(uerr, errControlHistory) {
					recordRegistration(entry.StateDir, entry.ID)
				}
				if uerr != nil && !errors.Is(uerr, errControlHistory) {
					return uerr
				}
				r.Controls = &clientControls{f.Enabled, f.Paused, f.Stop, f.AwaitingUser, f.Completed}
				expect = controlDigest(f)
			}
			_, f, aerr := control.ArchiveLoop(entry.StateDir, "", time.Now().UTC(), checkLocked)
			if aerr != nil {
				if !errors.Is(aerr, reject) {
					if errors.Is(aerr, control.ErrArchiveSupervising) {
						return fail("observation_changed")
					}
					return aerr
				}
				return aerr
			}
			r.ControlSave = "confirmed"
			r.Controls = &clientControls{f.Enabled, f.Paused, f.Stop, f.AwaitingUser, f.Completed}
			if state.Append(entry.StateDir, state.Event{Loop: entry.Loop, Event: "control", Action: "archive", Reason: f.Summary()}) != nil {
				r.Issues = append(r.Issues, "run_history_unavailable")
			}
			if closeArchivedReplies(entry.StateDir, time.Now().UTC()) != nil {
				r.Issues = append(r.Issues, "replies_unavailable")
			}
			if releaseArchivedClaims(entry.StateDir, time.Now().UTC()) != nil {
				r.Issues = append(r.Issues, "claims_unavailable")
			}
			return nil
		}
		arch, uerr := control.UnarchiveLoop(entry.StateDir, checkLocked)
		if uerr != nil {
			if !errors.Is(uerr, reject) {
				return uerr
			}
			return uerr
		}
		if arch == nil {
			r.ControlSave = "not_attempted"
			return fail("not_archived")
		}
		f, lerr := control.Load(entry.StateDir)
		if lerr != nil {
			return fail("control_unavailable")
		}
		r.ControlSave = "confirmed"
		r.Controls = &clientControls{f.Enabled, f.Paused, f.Stop, f.AwaitingUser, f.Completed}
		if state.Append(entry.StateDir, state.Event{Loop: entry.Loop, Event: "control", Action: "unarchive", Reason: f.Summary()}) != nil {
			r.Issues = append(r.Issues, "run_history_unavailable")
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, lock.ErrHeld) {
			if !didPauseWrite {
				r.ControlSave = "not_attempted"
			}
			r.Issues = append(r.Issues, "busy")
			return r
		}
		if !errors.Is(err, reject) && r.ControlSave == "not_attempted" {
			r.Issues = append(r.Issues, "control_or_registration_unavailable")
		}
		return r
	}
	return r
}

func panelReadControl(stateDir string) (control.File, string) {
	var f control.File
	lk, err := lock.AcquireNamed(stateDir, lock.Control)
	if err != nil {
		if errors.Is(err, lock.ErrHeld) {
			return f, "looptender is in the middle of a check on this loop. Nothing was changed."
		}
		return f, "Its control record could not be read. Nothing was changed."
	}
	defer lk.Release()
	if readTransferRecord(stateDir, control.FileName, &f) != nil {
		return f, "Its control record could not be read. Nothing was changed."
	}
	return f, ""
}

type panelLoop struct {
	dockLoop
}

func panelLoopNow(ctx context.Context, reader *dockReader, dir string, entry registry.Entry, all []registry.Entry, now time.Time) panelLoop {
	validated := map[string]*config.Config{}
	if cfg, ok := clientConfig(entry); ok {
		validated[entry.ID] = cfg
	}
	in := reader.readLoop(ctx, dir, entry, all, validated, now)
	l, _ := projectDockLoop(in, now, reader.staleAfter, false)
	return panelLoop{dockLoop: l}
}

const (
	resumeAnswerLine       = "Ends the wait for your answer."
	resumeNewEpisodeLine   = "The hold was raised because re-prompts or nudges were spent, so resume starts a new error episode: those counts start over. Loop-wide limits are unchanged."
	resumeSendsNothingLine = "Resume does not turn supervision on or start a turn; the next check decides what to send."
	resumeTicketLine       = "Confirming prepares this resume's own ticket, so a resume another client prepared and has not used yet can no longer be used."
)

func panelPreviewOf(action string, l panelLoop, ctl control.File, expires, now time.Time) panelPreview {
	label := panelActions[action]
	if l.Observed && (action == "pause" || action == "resume") {
		label += " checking"
	}
	p := panelPreview{Action: action, Title: label + " " + l.Name + "?", Confirm: label + " " + l.Name, Lines: []dockText{},
		Lost:    "looptender could not confirm whether " + l.Name + " was " + panelDone[action] + ". Check its state before doing anything else.",
		Refused: "The panel refused this request before doing anything. Nothing was changed."}
	add := func(a ...any) { p.Lines = append(p.Lines, txt(a...)) }
	owned := ctl.Ownership != nil
	add("Now: " + l.Phrase + ". Last check: " + strings.ToLower(l.LastCheck.Text[:1]) + l.LastCheck.Text[1:] + ".")
	switch action {
	case "pause":
		switch {
		case l.Observed && !l.ObservedWakes:
			add("looptender stops checking this session until you resume checking; nothing is ever sent to it. A check already running finishes. Its note and other holds do not change.")
		case l.Observed && l.ObservedWakes:
			add("looptender stops checking and idle wakes until you resume checking. A check already running finishes. Its note and other holds do not change.")
		default:
			add("looptender sends it nothing until it is resumed. A check already running finishes. Its route, note, other holds and ownership do not change.")
		}
	case "stop":
		add("The loop's next check carries out the stop; this review cannot confirm that the session stopped. Nothing is sent until it is resumed.")
		add("This stops the conversation only: its lanes, if it has any, keep running.")
		if owned {
			add("This loop is supervised for a conversation. Stopping here holds it for that conversation too; it does not tell the conversation why.")
		}
	case "resume":
		after := ctl
		e := clearForResume(&after)
		asked := ctl.AwaitingUser && ctl.Question != nil && ctl.Question.Kind == control.QuestionUnknownError
		if asked {
			p.Title, p.Confirm = "Let "+l.Name+" try again?", "Try again"
			add(resumeAnswerLine)
			e.AwaitingUser, e.Note = false, false
		}
		holds := []string{}
		for _, x := range []struct {
			on   bool
			word string
		}{{e.Paused, "paused"}, {e.Stop, "stop requested"}, {e.AwaitingUser, "waiting for you"}, {e.Completed, "finished"}, {e.Note, "the note left with the hold"}} {
			if x.on {
				holds = append(holds, x.word)
			}
		}
		if asked && len(holds) == 0 {
			holds = nil
		} else if len(holds) == 0 {
			add("No hold is recorded, so resume clears none.")
		} else {
			add("Resume clears: " + panelJoin(holds) + ".")
		}
		if e.AwaitingUser {
			add("Waiting for you stays set until a person lifts it: an answer in the conversation does not lift it. To lift only that hold and keep a pause, stop or completion, run the command looptender status prints for it, looptender resume --await-user-only --since TIME, from an ordinary terminal.")
		}
		if e.OpenQuestion {
			add("It also removes the record of the question that was open for a person when the loop was marked finished.")
		}
		if e.NewEpisode {
			add(resumeNewEpisodeLine)
		}
		switch {
		case l.Observed && !l.ObservedWakes:
			add("Resume continues checking; nothing is ever sent to this session.")
		case l.Observed && l.ObservedWakes:
			add("Resume continues checking and idle wakes; nothing is sent by resuming, and the next check decides whether the idle session should be woken.")
		default:
			add(resumeSendsNothingLine)
		}
		if !ctl.Enabled {
			add("Supervision is off for this loop, and resume does not turn it on.")
		}
		if owned {
			add("This loop is supervised for a conversation. Resuming here clears the holds that conversation or looptender set; it does not answer any question the conversation asked.")
		}
		if l.CurrentRoute.Availability == "known" {
			for _, entry := range l.Chain.Entries {
				if entry.Current {
					route := entry.Title
					if entry.TitleAccount != "" {
						route += " on " + entry.TitleAccount
					}
					add("Its current route: " + route + ".")
				}
			}
		}
		if n := l.NextCheck; n.Availability == "known" {
			add("Next check: ", n.Text, ".")
		} else if n.Detail != "" {
			add("Next check: unknown; " + strings.TrimSuffix(n.Detail, ".") + ".")
		}
		add(resumeTicketLine)
	case "archive":
		if ctl.Supervising() {
			add("Archiving pauses supervision first, then moves this loop into the archived list. No files or records are deleted.")
		} else {
			add("Moves this loop into the archived list without deleting any files or records.")
		}
		add("An archived loop needs nobody, stops daemon checks, and stays out of your active list and badge count. You can bring it back later with Unarchive.")
	case "unarchive":
		add("Brings this loop back from the archived list into the normal list without deleting or changing any holds.")
		add("Nothing is resumed automatically: if its supervision was paused or held, it stays that way until you resume it.")
	}
	add("If the loop's control record changes before you confirm, nothing is changed and you are asked to review again.")
	add("This review expires ", dockUntil(now, expires), ".")
	return p
}

func panelJoin(words []string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

func panelOutcome(action string, r clientHoldReport) panelResult {
	has := func(code string) bool { return slices.Contains(r.Issues, code) }
	switch {
	case r.ControlSave == "confirmed" && r.outside != "" && r.CarriedOut != "now" && !r.TurnEnded && !r.TurnAsked:
		outcome := "done"
		if r.outside == outsideTarget {
			outcome = "partial"
		}
		return panelResult{Outcome: outcome, Text: outsideOutcome(action, r.outside)}
	case r.ControlSave == "confirmed" && action == "stop" && r.CarriedOut == "now":
		text, outcome := "Stopped now, as a check would stop it.", "done"
		if r.Lanes != nil && r.Lanes.Result != nil {
			text += " " + strings.ToUpper(describeLaneStop(*r.Lanes.Result)[:1]) + describeLaneStop(*r.Lanes.Result)[1:] + "."
			if laneStopShort(*r.Lanes.Result) {
				outcome = "partial"
			}
		}
		if has("incident_history_unavailable") || has("run_history_unavailable") {
			text += " Its history could not record this change."
		}
		return panelResult{Outcome: outcome, Text: text + alsoOutside(r)}
	case r.ControlSave == "confirmed" && action == "stop" && r.LeftBecause == configChangedReason:
		text, outcome := strings.Join(stopChangedTurn(r.TurnAsked, r.TurnEnded), " "), "partial"
		if r.TurnEnded {
			outcome = "done"
		}
		if r.Lanes != nil {
			text, outcome = text+" "+stopChangedLanes, "partial"
		}
		return panelResult{Outcome: outcome, Text: text + alsoOutside(r) + " " + stopChangedMove + savedOutsideToo(r)}
	case r.ControlSave == "confirmed" && action == "stop" && r.LeftBecause == targetChangedReason:
		return panelResult{Outcome: "partial", Text: stopTargetLine + " " + stopTargetEndIt}
	case r.ControlSave == "confirmed" && action == "stop" && r.CarriedOut == "saved_only":
		return panelResult{Outcome: "partial", Text: stopLocalSaved + savedOutsideToo(r)}
	case r.ControlSave == "confirmed" && action == "stop" && r.LeftBecause != "":
		text := "Stop requested: " + map[string]string{
			"check_running":   "a check of this loop was running, so that check or the next one carries it out.",
			"session_claimed": "another loop's check is acting on this session, so the next check carries it out.",
			"bb_not_found":    "bb could not be found from here, so the next check carries it out.",
		}[r.LeftBecause]
		if strings.HasSuffix(text, ": ") {
			text = "Stop requested, but it could not be carried out now: the next check carries it out."
		}
		if r.Lanes != nil {
			text += " That check stops the lanes too."
		}
		return panelResult{Outcome: "done", Text: text}
	case r.ControlSave == "confirmed":
		text := map[string]string{
			"pause":     "Paused: looptender will send nothing; a check already running finishes.",
			"stop":      "Stop requested: the next check carries it out.",
			"resume":    "Resumed: holds cleared; the next check decides what to send.",
			"archive":   "Archived: moved into the archived list without deleting files.",
			"unarchive": "Unarchived: returned to the normal list. Nothing was resumed.",
		}[action]
		if has("incident_history_unavailable") || has("run_history_unavailable") {
			text += " Its history could not record this change."
		}
		if action == "resume" {
			text += r.stays
		}
		return panelResult{Outcome: "done", Text: text + alsoOutside(r) + savedOutsideToo(r)}
	case r.outsideErr != nil:
		return panelResult{Outcome: "uncertain", Text: "The " + action + " is saved in the state folder the loop registry names, but it could not be saved outside it as well. If the configuration names another folder once it loads, the loop is not held there: check its state then."}
	case r.ControlSave == "unconfirmed", has("ticket_consumption_unconfirmed"), has("interrupted_after_consumption"):
		return panelResult{Outcome: "uncertain", Text: "looptender could not confirm whether this loop was " + panelDone[action] + ". Check its state before doing anything else."}
	case has("busy"):
		return panelResult{Outcome: "refused", Text: "looptender is in the middle of a check on this loop. Nothing was changed.", Retry: true}
	case has("observation_changed"), has("ticket_unavailable_or_expired"):
		return panelResult{Outcome: "review_again", Text: "The loop changed since you reviewed it, or the review expired. Nothing was changed. Review it again.", Retry: true}
	}
	if r.notSaved != nil {
		return panelResult{Outcome: "refused", Text: "Nothing was changed: the " + action + " could be saved neither in the loop's own controls nor outside them: " + r.notSaved.Error() + ".", Retry: true}
	}
	for _, code := range []string{issueQuestionChanged, issueNotOffered, issueWindowReset} {
		if has(code) {
			return asLimitRefused(code)
		}
	}
	why, said := "It could not be done.", ""
	if len(r.Issues) > 0 {
		switch code := r.Issues[0]; code {
		case "deadline_reached":
			why = resumeDeadlineMessage
		case "resume_evidence_unavailable":
			why = "Its records could not be read and checked the way a resume requires."
		case "progress_limit_unrenewed":
			why = "Its time limit without Git progress could not be renewed."
		case "supervised_session":
			why = panelSupervisedSession
		case issueAnswerUnsaved:
			why, said = "The answer could not be saved, so the loop is still waiting for you.", code
		case "archived":
			why = "The loop is archived. Unarchive it first with looptender unarchive; unarchiving resumes nothing."
		case "already_archived":
			why = "This loop is already archived."
		case "not_archived":
			why = "This loop is not archived."
		case "owned":
			why = "This loop is supervised for another conversation."
		case "ticket_unavailable":
			why = "A review could not be prepared."
		case "cancelled":
			why = "The request was cut off before anything was saved."
		case controlLockIssue:
			why = controlLockFix
		case "control_or_registration_unavailable":
			why = "Its control record or registration could not be read."
		default:
			if s, ok := dockIssues[code]; ok {
				why = s
			}
		}
	}
	return panelResult{Outcome: "refused", Code: said, Text: why + " Nothing was changed."}
}

func (d *dockReader) forget() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.cache = nil
}

const panelSupervisedSession = "This was asked from the session the loop supervises, and supervision never clears its own hold. A person resumes it from Needs you in Looptender Studio, or from an ordinary terminal outside BB."

func entryHoldClearer(entry registry.Entry, caller string) error {
	cfg, ok := clientConfig(entry)
	if !ok {
		return nil
	}
	return checkHoldClearer(cfg, caller)
}

func (c *panelChanges) serveStudioLoopArchive(w http.ResponseWriter, r *http.Request, rest, session string) {
	if !c.isPersonStudioSession(session) {
		reason := c.nonPersonSessionReason(session)
		if reason == "" {
			reason = "this Studio session does not carry person authority; open Studio from a plain terminal or relaunch LooptenderMenu from Finder"
		}
		http.Error(w, "refused: "+reason, http.StatusForbidden)
		return
	}
	key, step, ok := strings.Cut(strings.TrimPrefix(rest, studioLoopArchivePrefix), "/")
	if !ok || !panelKeyPattern.MatchString(key) || (step != "prepare" && step != "confirm") || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	req, ok := panelReadAction(http.MaxBytesReader(w, r.Body, panelMaxBody))
	if !ok || req.AsLimit != "" || !studioArchiveAction[req.Action] {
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
		reply = c.prepare(session, key, req.Action)
	} else {
		reply = c.confirm(session, key, req.Action, value, holdOptions{})
	}
	reply.SchemaVersion = studioSchemaVersion
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}

func spentSendAllowanceLine(stateDir string, limit int64) string {
	if limit <= 0 {
		return ""
	}
	used, err := state.LoadSends(stateDir)
	if err != nil || used < limit {
		return ""
	}
	n := strconv.FormatInt(limit, 10)
	return "Send allowance spent (" + strconv.FormatInt(used, 10) + " of " + n + "). Resume renews it: " + n + " more automatic sends, with earlier attempts kept in the lifetime count."
}
