package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"html/template"
	"io/fs"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/looptender/looptender-studio/studio"
	"github.com/looptender/looptender/internal/remote"
)

//go:embed remote_assets
var remoteAssets embed.FS

const (
	remoteCookie     = "__Host-lt_remote"
	remoteFormHeader = "X-Looptender-Form"
	remoteMaxBody    = 64 << 10
	remoteMaxForms   = 32
	remoteOrigin     = "studio_remote"
)

type remoteForm struct {
	session, key, action, id, loop, digest, challenge string
	expires                                           time.Time
	stop                                              *stopChoices
	stopNow                                           bool
	group                                             []panelGroupTarget
	names                                             map[string]string
	reviewed                                          []panelGroupItem
}

type remoteServer struct {
	svc       *remote.Service
	transport remoteTransport
	registry  string
	reader    *dockReader
	studio    *studioAPI
	pages     http.Handler
	tmpl      *template.Template
	assets    http.Handler
	now       func() time.Time
	ctx       context.Context

	review      func(ctx context.Context, key, action string, now time.Time) (panelReviewed, *panelResult)
	apply       func(ctx context.Context, id, action, expect string, stopNow bool) clientHoldReport
	reviewGroup func(ctx context.Context, action string, now time.Time) (panelGroupReviewed, *panelResult)
	applyGroup  func(ctx context.Context, action string, targets []panelGroupTarget, names map[string]string, lanes bool) panelGroupResult

	mu              sync.Mutex
	forms           map[string]remoteForm
	workForms       studioWorkFormStore
	checkpointForms studioWorkCheckpointFormStore
}

type remoteStudioBackend struct {
	*studioMemory
	api *studioAPI
}

func (remoteStudioBackend) Info(context.Context, string) (json.RawMessage, error) {
	return json.Marshal(studioInfo{SchemaVersion: studioSchemaVersion, Build: dockBuildLabel(version), Changes: "remote"})
}

func (b remoteStudioBackend) Snapshot(ctx context.Context) (json.RawMessage, error) {
	return b.api.snapshot(ctx)
}

func (b remoteStudioBackend) Schedules(ctx context.Context, _ bool) (json.RawMessage, error) {
	body, err := b.api.schedulesBody(ctx, false)
	return json.RawMessage(body), err
}

func (b remoteStudioBackend) WorkLane(ctx context.Context, loop, lane string) (json.RawMessage, error) {
	return b.api.workLane(ctx, loop, lane, false)
}

func (b remoteStudioBackend) WorkReport(_ context.Context, loop, lane string) (json.RawMessage, error) {
	return b.api.work.Report(loop, lane)
}

func (b remoteStudioBackend) Subscribe(ctx context.Context) (<-chan json.RawMessage, error) {
	return b.api.subscribe(ctx, false)
}

func (remoteStudioBackend) Prepare(context.Context, string, string, json.RawMessage, string) (json.RawMessage, error) {
	return nil, errStudioChangesViaAPI
}

func (remoteStudioBackend) Confirm(context.Context, string, string, json.RawMessage, string) (json.RawMessage, error) {
	return nil, errStudioChangesViaAPI
}

func newRemoteServer(ctx context.Context, svc *remote.Service, t remoteTransport, registryDir string, reader *dockReader, refresh time.Duration, now func() time.Time) (*remoteServer, error) {
	api, err := newStudioAPI(reader, refresh, "")
	if err != nil {
		return nil, err
	}
	api.memory = newStudioMemory(reader.directory, reader.clock)
	api.work = newStudioWorkReader(reader.directory, now)
	tmpl, err := template.ParseFS(remoteAssets, "remote_assets/*.html")
	if err != nil {
		return nil, err
	}
	sub, err := fs.Sub(remoteAssets, "remote_assets")
	if err != nil {
		return nil, err
	}
	s := &remoteServer{svc: svc, transport: t, registry: registryDir, reader: reader, studio: api, tmpl: tmpl, assets: http.FileServer(http.FS(sub)), now: now, ctx: ctx, forms: map[string]remoteForm{}}
	s.pages = studio.New(remoteStudioBackend{studioMemory: api.memory, api: api}, studio.WithRefresh(refresh))
	s.review = func(ctx context.Context, key, action string, now time.Time) (panelReviewed, *panelResult) {
		return panelReviewForCaller(ctx, registryDir, reader, key, action, "", now)
	}
	s.apply = func(ctx context.Context, id, action, expect string, stopNow bool) clientHoldReport {
		return panelApply(ctx, registryDir, id, action, remoteOrigin, "", expect, holdOptions{Now: stopNow})
	}
	s.reviewGroup = func(ctx context.Context, action string, now time.Time) (panelGroupReviewed, *panelResult) {
		return panelGroupReview(ctx, registryDir, reader, action, now)
	}
	s.applyGroup = func(ctx context.Context, action string, targets []panelGroupTarget, names map[string]string, lanes bool) panelGroupResult {
		return panelGroupApply(ctx, registryDir, action, remoteOrigin, "", targets, names, lanes)
	}
	return s, nil
}

func remoteJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func remoteRefuse(w http.ResponseWriter, code int, why string) {
	remoteJSON(w, code, map[string]string{"error": why})
}

func (s *remoteServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	dockSecurityHeaders(w.Header())
	w.Header().Set("Strict-Transport-Security", "max-age=31536000")
	if s.transport.Public() {
		http.Error(w, "Remote access is refused while this address is public on the internet (Funnel). Turn Funnel off.", http.StatusServiceUnavailable)
		return
	}
	if !strings.EqualFold(r.Host, s.svc.Host()) && !strings.EqualFold(r.Host, s.svc.Host()+":443") {
		http.Error(w, "refused", http.StatusMisdirectedRequest)
		return
	}
	peer, err := s.transport.Peer(r)
	if err == nil {
		err = s.svc.AllowPeer(peer)
	}
	if err != nil {
		s.svc.Record(remote.AuditEntry{Action: "connect", Login: peer.Login, Outcome: "refused", Reason: err.Error()})
		http.Error(w, "refused", http.StatusForbidden)
		return
	}
	if r.Method == http.MethodPost {
		if r.Header.Get("Origin") != s.svc.Origin() || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			s.svc.Record(remote.AuditEntry{Action: "post " + r.URL.Path, Login: peer.Login, Outcome: "refused", Reason: "origin or content type"})
			remoteRefuse(w, http.StatusForbidden, "refused")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, remoteMaxBody)
	} else if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "refused", http.StatusMethodNotAllowed)
		return
	}
	path := r.URL.Path
	switch {
	case r.Method == http.MethodGet && path == "/pair":
		s.page(w, "pair.html", nil)
		return
	case r.Method == http.MethodGet && path == "/sign-in":
		s.page(w, "signin.html", nil)
		return
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/assets/"):
		r2 := r.Clone(r.Context())
		r2.URL.Path = strings.TrimPrefix(path, "/assets")
		w.Header().Set("Cache-Control", "no-cache")
		s.assets.ServeHTTP(w, r2)
		return
	case r.Method == http.MethodPost && path == "/api/pair/begin":
		s.pairBegin(w, r, peer)
		return
	case r.Method == http.MethodPost && path == "/api/pair/finish":
		s.pairFinish(w, r, peer)
		return
	case r.Method == http.MethodPost && path == "/api/sign-in/begin":
		s.signInBegin(w, peer)
		return
	case r.Method == http.MethodPost && path == "/api/sign-in/finish":
		s.signInFinish(w, r, peer)
		return
	}
	sess, ok := s.session(r, peer)
	if !ok {
		if r.Method == http.MethodGet {
			http.Redirect(w, r, "/sign-in", http.StatusSeeOther)
			return
		}
		remoteRefuse(w, http.StatusUnauthorized, remote.ErrNoSession.Error())
		return
	}
	if r.Method == http.MethodPost {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get(remoteFormHeader)), []byte(sess.Token)) != 1 {
			s.svc.Record(remote.AuditEntry{Action: "post " + path, Device: s.svc.DeviceName(sess.DeviceID), Login: peer.Login, Outcome: "refused", Reason: "form token"})
			remoteRefuse(w, http.StatusForbidden, "refused")
			return
		}
		s.post(w, r, peer, sess)
		return
	}
	s.get(w, r, sess)
}

func (s *remoteServer) session(r *http.Request, peer remote.Peer) (*remote.Session, bool) {
	var ids []string
	for _, c := range r.Cookies() {
		if c.Name == remoteCookie {
			ids = append(ids, c.Value)
		}
	}
	if len(ids) != 1 {
		return nil, false
	}
	sess, err := s.svc.Session(ids[0], peer)
	return sess, err == nil
}

func (s *remoteServer) page(w http.ResponseWriter, name string, data any) {
	var buf bytes.Buffer
	if err := s.tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		http.Error(w, "page unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(buf.Bytes())
}

func readRemoteBody(r *http.Request, v any) error {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	return d.Decode(v)
}

type remotePairRequest struct {
	Code       string          `json:"code"`
	Credential json.RawMessage `json:"credential,omitempty"`
}

func (s *remoteServer) pairBegin(w http.ResponseWriter, r *http.Request, peer remote.Peer) {
	var q remotePairRequest
	if readRemoteBody(r, &q) != nil {
		remoteRefuse(w, http.StatusBadRequest, "refused")
		return
	}
	creation, err := s.svc.PairBegin(peer, q.Code)
	if err != nil {
		remoteRefuse(w, http.StatusForbidden, err.Error())
		return
	}
	remoteJSON(w, http.StatusOK, creation)
}

func (s *remoteServer) pairFinish(w http.ResponseWriter, r *http.Request, peer remote.Peer) {
	var q remotePairRequest
	if readRemoteBody(r, &q) != nil || len(q.Credential) == 0 {
		remoteRefuse(w, http.StatusBadRequest, "refused")
		return
	}
	cmp, err := s.svc.PairFinish(peer, q.Code, r.UserAgent(), bytes.NewReader(q.Credential))
	if err != nil {
		remoteRefuse(w, http.StatusForbidden, err.Error())
		return
	}
	remoteJSON(w, http.StatusOK, map[string]string{"comparison": cmp})
}

func (s *remoteServer) signInBegin(w http.ResponseWriter, peer remote.Peer) {
	id, assertion, err := s.svc.SignInBegin(peer)
	if err != nil {
		remoteRefuse(w, http.StatusForbidden, err.Error())
		return
	}
	remoteJSON(w, http.StatusOK, map[string]any{"challenge": id, "options": assertion})
}

type remoteAssertion struct {
	Challenge  string          `json:"challenge"`
	Credential json.RawMessage `json:"credential"`
}

func (s *remoteServer) signInFinish(w http.ResponseWriter, r *http.Request, peer remote.Peer) {
	var q remoteAssertion
	if readRemoteBody(r, &q) != nil || len(q.Credential) == 0 {
		remoteRefuse(w, http.StatusBadRequest, "refused")
		return
	}
	sess, err := s.svc.SignInFinish(peer, q.Challenge, bytes.NewReader(q.Credential))
	if err != nil {
		remoteRefuse(w, http.StatusForbidden, err.Error())
		return
	}
	http.SetCookie(w, &http.Cookie{Name: remoteCookie, Value: sess.ID, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	remoteJSON(w, http.StatusOK, map[string]string{"next": "/studio/"})
}

type remoteDeviceView struct {
	ID, Name, Paired, LastUsed string
	Synced, Current            bool
}

type remoteLoopPage struct {
	Key, Token, Device string
}

type remoteDevicesPage struct {
	Token, Device string
	Devices       []remoteDeviceView
}

func (s *remoteServer) get(w http.ResponseWriter, r *http.Request, sess *remote.Session) {
	path := r.URL.Path
	device := s.svc.DeviceName(sess.DeviceID)
	switch {
	case path == "/":
		http.Redirect(w, r, "/studio/", http.StatusFound)
	case path == "/api/v2/" || path == "/api/v2":
		remoteJSON(w, http.StatusOK, studioInfo{SchemaVersion: studioSchemaVersion, Build: dockBuildLabel(version), Changes: "remote", Form: sess.Token})
	case path == "/"+studioSnapshotPath:
		body, err := s.studio.snapshot(r.Context())
		if err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		remoteJSON(w, http.StatusOK, json.RawMessage(body))
	case path == "/api/v2/settings":
		remoteJSON(w, http.StatusOK, s.studio.settingsDoc(r.Context(), true, false, false))
	case strings.HasPrefix(path, "/api/v2/work/"):
		s.getWork(w, r, sess, strings.TrimPrefix(path, "/"))
	case path == "/api/v2/schedules":
		s.studio.serveSchedules(w, r, false)
	case path == "/"+studioScheduleAddOptions:
		remoteRefuse(w, http.StatusForbidden, "Schedules are not added from a remote device. "+openStudioLocally)
	case path == "/"+studioLimitsPlanPath:
		s.studio.serveLimitsPlan(w, r, false)
	case path == "/api/v2/routes":
		s.studio.serveRoutes(w, r, false)
	case path == "/api/v2/routes/preview":
		s.studio.serveRoutesPreview(w, r, false)
	case path == "/api/v2/approvals" || strings.HasPrefix(path, "/api/v2/approvals/"):
		s.svc.Record(remote.AuditEntry{Action: "get " + path, Device: device, Login: sess.Login, Outcome: "refused", Reason: "not available remotely"})
		remoteRefuse(w, http.StatusForbidden, "Approvals and grants are not available from a remote device. "+openStudioLocally)
	case path == "/"+studioAwayPath || strings.HasPrefix(path, "/"+studioAwayPrefix):
		s.svc.Record(remote.AuditEntry{Action: "get " + path, Device: device, Login: sess.Login, Outcome: "refused", Reason: "not available remotely"})
		remoteRefuse(w, http.StatusForbidden, "Away mode is not available from a remote device yet. "+openStudioLocally)
	case path == "/devices":
		var out []remoteDeviceView
		for _, d := range s.svc.List() {
			if !d.Active() {
				continue
			}
			v := remoteDeviceView{ID: d.ID, Name: d.Name, Paired: d.PairedAt.UTC().Format("2006-01-02 15:04 UTC"), Synced: d.Synced, Current: d.ID == sess.DeviceID}
			if !d.LastUsed.IsZero() {
				v.LastUsed = d.LastUsed.UTC().Format("2006-01-02 15:04 UTC")
			}
			out = append(out, v)
		}
		s.page(w, "devices.html", remoteDevicesPage{Token: sess.Token, Device: device, Devices: out})
	case strings.HasPrefix(path, "/loops/"):
		key := strings.TrimPrefix(path, "/loops/")
		if key == "" || strings.Contains(key, "/") {
			http.NotFound(w, r)
			return
		}
		s.page(w, "loop.html", remoteLoopPage{Key: key, Token: sess.Token, Device: device})
	case path == "/studio" || strings.HasPrefix(path, "/studio/"):
		if strings.TrimPrefix(path, "/studio") == "/events" {
			if !s.svc.OpenStream(sess.ID) {
				http.Error(w, "too many open streams", http.StatusTooManyRequests)
				return
			}
			defer s.svc.CloseStream(sess.ID)
		}
		r2 := r.Clone(r.Context())
		u := *r.URL
		u.Path = strings.TrimPrefix(path, "/studio")
		u.RawPath = ""
		r2.URL = &u
		s.pages.ServeHTTP(w, r2)
	default:
		http.NotFound(w, r)
	}
}

func (s *remoteServer) post(w http.ResponseWriter, r *http.Request, peer remote.Peer, sess *remote.Session) {
	path := r.URL.Path
	device := s.svc.DeviceName(sess.DeviceID)
	switch {
	case path == "/api/sign-out":
		s.svc.SignOut(sess.ID)
		http.SetCookie(w, &http.Cookie{Name: remoteCookie, Value: "", Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
		remoteJSON(w, http.StatusOK, map[string]string{"next": "/sign-in"})
	case strings.HasPrefix(path, "/api/devices/") && strings.HasSuffix(path, "/revoke"):
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/api/devices/"), "/revoke")
		if err := s.svc.Revoke(id, peer); err != nil {
			remoteRefuse(w, http.StatusNotFound, err.Error())
			return
		}
		remoteJSON(w, http.StatusOK, map[string]string{"outcome": "revoked"})
	case strings.HasPrefix(path, "/api/loops/") || strings.HasPrefix(path, "/api/v2/loops/"):
		rest := strings.TrimPrefix(path, "/api/v2/loops/")
		if rest == path {
			rest = strings.TrimPrefix(path, "/api/loops/")
		}
		key, step, ok := strings.Cut(rest, "/")
		if !ok || key == "" || strings.Contains(step, "/") {
			remoteRefuse(w, http.StatusNotFound, "refused")
			return
		}
		if strings.HasPrefix(path, "/api/v2/loops/") {
			r = withStudioReview(r)
		}
		switch step {
		case "prepare":
			s.prepare(w, r, peer, sess, key, device)
		case "confirm":
			s.confirm(w, r, peer, sess, key, device)
		default:
			remoteRefuse(w, http.StatusNotFound, "refused")
		}
	case strings.HasPrefix(path, "/api/v2/work/") || strings.HasPrefix(path, "/api/work/"):
		rest := strings.TrimPrefix(path, "/")
		if _, _, leaf, ok := parseStudioWorkLaneRoute(rest); ok && (leaf == "prepare" || leaf == "confirm" || leaf == "checkpoint/prepare" || leaf == "checkpoint/confirm") {
			s.postWork(w, r, peer, sess, rest, device)
			return
		}
		s.svc.Record(remote.AuditEntry{Action: "post " + path, Device: device, Login: peer.Login, Outcome: "refused", Reason: "not available remotely"})
		remoteRefuse(w, http.StatusForbidden, "Starting work is not available from a remote device. "+openStudioLocally)
	case strings.HasPrefix(path, "/api/v2/accounts/"):
		s.svc.Record(remote.AuditEntry{Action: "post " + path, Device: device, Login: peer.Login, Outcome: "refused", Reason: "not available remotely"})
		remoteRefuse(w, http.StatusForbidden, "Account changes, quota refresh, and re-authentication are not available from a remote device. "+openStudioLocally)
	case path == "/api/v2/settings" || strings.HasPrefix(path, "/api/v2/settings/"):
		s.svc.Record(remote.AuditEntry{Action: "post " + path, Device: device, Login: peer.Login, Outcome: "refused", Reason: "not available remotely"})
		remoteRefuse(w, http.StatusForbidden, "Settings changes are not available from a remote device. "+openStudioLocally)
	case path == "/api/v2/schedules" || strings.HasPrefix(path, "/api/v2/schedules/"):
		s.svc.Record(remote.AuditEntry{Action: "post " + path, Device: device, Login: peer.Login, Outcome: "refused", Reason: "not available remotely"})
		remoteRefuse(w, http.StatusForbidden, "Schedule changes are not available from a remote device. "+openStudioLocally)
	case strings.HasPrefix(path, "/"+studioMemoryImportsPrefix):
		s.svc.Record(remote.AuditEntry{Action: "post " + path, Device: device, Login: peer.Login, Outcome: "refused", Reason: "not available remotely"})
		remoteRefuse(w, http.StatusForbidden, "Reviewing imported memory and asking for an import are not available from a remote device. "+openStudioLocally)
	case path == "/api/v2/routes" || strings.HasPrefix(path, "/api/v2/routes/"):
		s.svc.Record(remote.AuditEntry{Action: "post " + path, Device: device, Login: peer.Login, Outcome: "refused", Reason: "not available remotely"})
		remoteRefuse(w, http.StatusForbidden, "Route, threshold, send allowance, and timing changes are not available from a remote device. "+openStudioLocally)
	case path == "/api/v2/approvals" || strings.HasPrefix(path, "/api/v2/approvals/"):
		s.svc.Record(remote.AuditEntry{Action: "post " + path, Device: device, Login: peer.Login, Outcome: "refused", Reason: "not available remotely"})
		remoteRefuse(w, http.StatusForbidden, "Approvals and grants are not available from a remote device. "+openStudioLocally)
	case path == "/"+studioAwayPath || strings.HasPrefix(path, "/"+studioAwayPrefix):
		s.svc.Record(remote.AuditEntry{Action: "post " + path, Device: device, Login: peer.Login, Outcome: "refused", Reason: "not available remotely"})
		remoteRefuse(w, http.StatusForbidden, "Away mode is not available from a remote device yet. "+openStudioLocally)
	default:
		remoteRefuse(w, http.StatusNotFound, "refused")
	}
}

type remotePrepareRequest struct {
	Action string `json:"action"`
}

type remotePrepareReply struct {
	Preview   *panelPreview `json:"preview,omitempty"`
	Result    *panelResult  `json:"result,omitempty"`
	Form      string        `json:"form,omitempty"`
	Passkey   bool          `json:"passkey"`
	Challenge string        `json:"challenge,omitempty"`
	Options   any           `json:"options,omitempty"`
}

func remoteActionAllowed(action string) bool {
	if _, ok := panelActions[action]; !ok {
		return false
	}
	n := remote.NeedFor(action)
	return n == remote.NeedSession || n == remote.NeedPasskey
}

func (s *remoteServer) prepare(w http.ResponseWriter, r *http.Request, peer remote.Peer, sess *remote.Session, key, device string) {
	var q remotePrepareRequest
	if readRemoteBody(r, &q) != nil {
		remoteRefuse(w, http.StatusBadRequest, "refused")
		return
	}
	if !remoteActionAllowed(q.Action) || (key == panelGroupKey && !panelGroupActions[q.Action]) {
		s.svc.Record(remote.AuditEntry{Action: q.Action, Loop: key, Device: device, Login: peer.Login, Outcome: "refused", Reason: "not available remotely"})
		remoteRefuse(w, http.StatusForbidden, "This is not available from a remote device. Nothing was changed.")
		return
	}
	ctx, cancel := context.WithTimeout(s.ctx, panelChangeTimeout)
	defer cancel()
	now := s.now().UTC()
	if key == panelGroupKey {
		g, refused := s.reviewGroup(ctx, q.Action, now)
		if refused != nil {
			remoteJSON(w, http.StatusOK, remotePrepareReply{Result: refused})
			return
		}
		value, err := panelRandom(32)
		if err != nil {
			remoteRefuse(w, http.StatusInternalServerError, "A review could not be prepared. Nothing was changed.")
			return
		}
		f := remoteForm{session: sess.ID, key: panelGroupKey, action: q.Action, expires: g.preview.ExpiresAt, stop: g.preview.Stop, names: map[string]string{}}
		for _, it := range g.items {
			if it.Fits {
				f.group = append(f.group, panelGroupTarget{Key: it.Key, Digest: it.digest, Lanes: it.lanes(), Now: it.now()})
				f.names[it.Key] = it.Name
			}
		}
		p := g.preview
		if wantsStudioReview(r) {
			p, f.reviewed = g.studio, g.items
			f.group = studioGroupTargets(f.group, g.items)
		}
		p.Form = value
		s.keep(value, f)
		remoteJSON(w, http.StatusOK, remotePrepareReply{Form: value, Preview: &p})
		return
	}
	rv, refused := s.review(ctx, key, q.Action, now)
	if refused != nil {
		remoteJSON(w, http.StatusOK, remotePrepareReply{Result: refused})
		return
	}
	value, err := panelRandom(32)
	if err != nil {
		remoteRefuse(w, http.StatusInternalServerError, "A review could not be prepared. Nothing was changed.")
		return
	}
	f := remoteForm{session: sess.ID, key: key, action: q.Action, id: rv.entry.ID, loop: rv.loop, digest: rv.digest, expires: rv.preview.ExpiresAt}
	reply := remotePrepareReply{Form: value}
	if remote.NeedFor(q.Action) == remote.NeedPasskey {
		cid, opts, err := s.svc.ConfirmBegin(sess.ID, peer, rv.digest, key, q.Action)
		if err != nil {
			remoteRefuse(w, http.StatusForbidden, err.Error())
			return
		}
		f.challenge, reply.Passkey, reply.Challenge, reply.Options = cid, true, cid, opts
		if exp := now.Add(remote.ChallengeTTL); exp.Before(f.expires) {
			f.expires = exp
		}
	}
	p := rv.preview
	if wantsStudioReview(r) {
		p, f.stopNow = rv.studio, rv.stopNow
	}
	p.Form = value
	reply.Preview = &p
	s.keep(value, f)
	remoteJSON(w, http.StatusOK, reply)
}

func (s *remoteServer) keep(value string, f remoteForm) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for v, g := range s.forms {
		if !now.Before(g.expires) {
			delete(s.forms, v)
		}
	}
	if len(s.forms) >= remoteMaxForms {
		for v := range s.forms {
			delete(s.forms, v)
			break
		}
	}
	s.forms[value] = f
}

func (s *remoteServer) take(value string) (remoteForm, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for v, f := range s.forms {
		if len(v) == len(value) && subtle.ConstantTimeCompare([]byte(v), []byte(value)) == 1 {
			delete(s.forms, v)
			return f, true
		}
	}
	return remoteForm{}, false
}

type remoteConfirmRequest struct {
	Action     string          `json:"action"`
	Form       string          `json:"form"`
	Lanes      bool            `json:"lanes,omitempty"`
	Challenge  string          `json:"challenge,omitempty"`
	Credential json.RawMessage `json:"credential,omitempty"`
}

var errRemoteReviewAgain = errors.New("This review was already used, expired, or is not this page's. Nothing was changed. Review it again.")

func (s *remoteServer) confirm(w http.ResponseWriter, r *http.Request, peer remote.Peer, sess *remote.Session, key, device string) {
	var q remoteConfirmRequest
	if readRemoteBody(r, &q) != nil || (q.Lanes && q.Action != "stop") {
		remoteRefuse(w, http.StatusBadRequest, "refused")
		return
	}
	f, ok := s.take(q.Form)
	audit := remote.AuditEntry{Action: q.Action, Loop: key, Device: device, Login: peer.Login}
	if !ok || f.session != sess.ID || f.key != key || f.action != q.Action || !s.now().Before(f.expires) || !remoteActionAllowed(q.Action) || (key == panelGroupKey && (!panelGroupActions[q.Action] || !f.stop.offers(holdOptions{Lanes: q.Lanes}))) {
		audit.Outcome, audit.Reason = "refused", "review again"
		s.svc.Record(audit)
		remoteJSON(w, http.StatusOK, remotePrepareReply{Result: &panelResult{Outcome: "review_again", Text: errRemoteReviewAgain.Error(), Retry: true}})
		return
	}
	if key == panelGroupKey {
		ctx, cancel := context.WithTimeout(s.ctx, panelChangeTimeout)
		defer cancel()
		g := studioGroupResult(q.Action, s.applyGroup(ctx, q.Action, f.group, f.names, q.Lanes), f.reviewed)
		s.reader.forget()
		res := panelResult{Outcome: g.Outcome, Text: g.Text, Retry: g.Retry, Lines: g.Lines}
		audit.Outcome = res.Outcome
		if res.Outcome != "done" {
			audit.Reason = cutRunes(res.Text, 200)
		}
		s.svc.Record(audit)
		remoteJSON(w, http.StatusOK, remotePrepareReply{Result: &res})
		return
	}
	if remote.NeedFor(q.Action) == remote.NeedPasskey {
		if q.Challenge != f.challenge || len(q.Credential) == 0 {
			audit.Outcome, audit.Reason = "refused", remote.ErrBinding.Error()
			s.svc.Record(audit)
			remoteRefuse(w, http.StatusForbidden, remote.ErrBinding.Error()+". Nothing was changed.")
			return
		}
		got, err := s.svc.ConfirmFinish(sess.ID, peer, q.Challenge, f.digest, key, q.Action, bytes.NewReader(q.Credential))
		if err != nil {
			remoteRefuse(w, http.StatusForbidden, err.Error()+". Nothing was changed.")
			return
		}
		audit.Key = got.Key
	}
	ctx, cancel := context.WithTimeout(s.ctx, panelChangeTimeout)
	defer cancel()
	rep := s.apply(ctx, f.id, q.Action, f.digest, f.stopNow)
	s.reader.forget()
	res := studioHoldOutcome(q.Action, rep, f.stopNow)
	audit.Outcome = res.Outcome
	if res.Outcome != "done" {
		audit.Reason = cutRunes(res.Text, 200)
	}
	s.svc.Record(audit)
	remoteJSON(w, http.StatusOK, remotePrepareReply{Result: &res})
}
