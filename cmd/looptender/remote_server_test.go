package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/looptender/looptender/internal/remote"
	"github.com/looptender/looptender/internal/remote/remotetest"
)

const remoteTestHost = "looptender-example.example-tailnet.ts.net"

type fakeRemoteTransport struct {
	public bool
	login  string
}

func (f *fakeRemoteTransport) Listener() net.Listener { return nil }
func (f *fakeRemoteTransport) Host() string           { return remoteTestHost }
func (f *fakeRemoteTransport) Public() bool           { return f.public }
func (f *fakeRemoteTransport) Close() error           { return nil }
func (f *fakeRemoteTransport) Peer(r *http.Request) (remote.Peer, error) {
	if f.login == "" {
		return remote.Peer{}, errRemoteNoPeer
	}
	return remote.Peer{Login: f.login, Addr: r.RemoteAddr}, nil
}

type remoteHarness struct {
	t       *testing.T
	svc     *remote.Service
	rs      *remoteServer
	tr      *fakeRemoteTransport
	key     *remotetest.SoftKey
	cookie  string
	token   string
	applied []string
}

func newRemoteHarness(t *testing.T) *remoteHarness {
	t.Helper()
	dir := t.TempDir()
	svc, err := remote.New(remote.Options{Dir: dir, Settings: remote.Settings{Version: 1, Enabled: true, Transport: remote.TransportNode, Host: remoteTestHost, AllowedLogins: []string{"person@example.com"}}, CanPair: true})
	if err != nil {
		t.Fatal(err)
	}
	tr := &fakeRemoteTransport{login: "person@example.com"}
	reader := &dockReader{ctx: context.Background(), directory: t.TempDir(), refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, query: inspectDaemon}
	rs, err := newRemoteServer(context.Background(), svc, tr, reader.directory, reader, dockDefaultRefresh, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	h := &remoteHarness{t: t, svc: svc, rs: rs, tr: tr, key: remotetest.New(t, remoteTestHost)}
	rs.review = func(_ context.Context, key, action string, now time.Time) (panelReviewed, *panelResult) {
		if key != "example-loop" {
			return panelReviewed{}, &panelResult{Outcome: "refused", Text: "This loop is no longer registered. Nothing was changed."}
		}
		return panelReviewed{preview: panelPreview{Action: action, Key: key, Title: action + " example-loop", ExpiresAt: now.Add(time.Minute)}, loop: "example-loop", digest: strings.Repeat("d", 64)}, nil
	}
	rs.apply = func(_ context.Context, _, action, expect string, _ bool) clientHoldReport {
		h.applied = append(h.applied, action+":"+expect[:4])
		return clientHoldReport{ControlSave: "confirmed"}
	}
	return h
}

func (h *remoteHarness) do(method, path string, body any, headers map[string]string) *httptest.ResponseRecorder {
	h.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	r := httptest.NewRequest(method, "https://"+remoteTestHost+path, rd)
	r.Host = remoteTestHost
	if method == http.MethodPost {
		r.Header.Set("Origin", "https://"+remoteTestHost)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set(remoteFormHeader, h.token)
	}
	if h.cookie != "" {
		r.AddCookie(&http.Cookie{Name: remoteCookie, Value: h.cookie})
	}
	for k, v := range headers {
		if v == "" {
			r.Header.Del(k)
		} else {
			r.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	h.rs.ServeHTTP(w, r)
	return w
}

func (h *remoteHarness) pairAndSignIn() {
	h.t.Helper()
	code, err := h.svc.StartPairing("Example phone")
	if err != nil {
		h.t.Fatal(err)
	}
	w := h.do(http.MethodPost, "/api/pair/begin", map[string]string{"code": code}, nil)
	if w.Code != http.StatusOK {
		h.t.Fatalf("pair begin %d %s", w.Code, w.Body)
	}
	var creation protocol.CredentialCreation
	_ = json.Unmarshal(w.Body.Bytes(), &creation)
	w = h.do(http.MethodPost, "/api/pair/finish", map[string]any{"code": code, "credential": json.RawMessage(h.key.Create(&creation))}, nil)
	if w.Code != http.StatusOK {
		h.t.Fatalf("pair finish %d %s", w.Code, w.Body)
	}
	var cmp struct{ Comparison string }
	_ = json.Unmarshal(w.Body.Bytes(), &cmp)
	if _, err := h.svc.ApprovePairing(cmp.Comparison, func() error { return nil }); err != nil {
		h.t.Fatal(err)
	}
	w = h.do(http.MethodPost, "/api/sign-in/begin", nil, nil)
	var begin struct {
		Challenge string
		Options   protocol.CredentialAssertion
	}
	_ = json.Unmarshal(w.Body.Bytes(), &begin)
	w = h.do(http.MethodPost, "/api/sign-in/finish", map[string]any{"challenge": begin.Challenge, "credential": json.RawMessage(h.key.Get(&begin.Options))}, nil)
	if w.Code != http.StatusOK {
		h.t.Fatalf("sign-in %d %s", w.Code, w.Body)
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == remoteCookie {
			if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" {
				h.t.Fatalf("cookie attributes %+v", c)
			}
			h.cookie = c.Value
		}
	}
	page := h.do(http.MethodGet, "/devices", nil, nil)
	if page.Code != http.StatusOK {
		h.t.Fatalf("devices page %d", page.Code)
	}
	i := strings.Index(page.Body.String(), `data-form="`)
	h.token = page.Body.String()[i+len(`data-form="`):]
	h.token = h.token[:strings.Index(h.token, `"`)]
}

type remotePrepared struct {
	Form      string
	Passkey   bool
	Challenge string
	Options   protocol.CredentialAssertion
	Result    *panelResult
}

func (h *remoteHarness) prepare(action string) remotePrepared {
	h.t.Helper()
	w := h.do(http.MethodPost, "/api/loops/example-loop/prepare", map[string]string{"action": action}, nil)
	var p remotePrepared
	_ = json.Unmarshal(w.Body.Bytes(), &p)
	if w.Code != http.StatusOK {
		p.Result = &panelResult{Outcome: "http", Text: w.Body.String()}
	}
	return p
}

func TestRemoteRefusesBeforeAnyPage(t *testing.T) {
	h := newRemoteHarness(t)
	r := httptest.NewRequest(http.MethodGet, "https://other.example.com/sign-in", nil)
	w := httptest.NewRecorder()
	h.rs.ServeHTTP(w, r)
	if w.Code != http.StatusMisdirectedRequest {
		t.Fatalf("wrong host: %d", w.Code)
	}
	h.tr.login = "someone@example.com"
	if w := h.do(http.MethodGet, "/sign-in", nil, nil); w.Code != http.StatusForbidden {
		t.Fatalf("login outside the allow-list: %d", w.Code)
	}
	h.tr.login = ""
	if w := h.do(http.MethodGet, "/sign-in", nil, nil); w.Code != http.StatusForbidden {
		t.Fatalf("unknown peer: %d", w.Code)
	}
	h.tr.login, h.tr.public = "person@example.com", true
	if w := h.do(http.MethodGet, "/sign-in", nil, nil); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("public: %d", w.Code)
	}
	h.tr.public = false
	if w := h.do(http.MethodGet, "/sign-in", nil, nil); w.Code != http.StatusOK || w.Header().Get("Content-Security-Policy") == "" {
		t.Fatalf("sign-in page: %d", w.Code)
	}
	if w := h.do(http.MethodGet, "/studio/", nil, nil); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/sign-in" {
		t.Fatalf("no session: %d %s", w.Code, w.Header().Get("Location"))
	}
	if w := h.do(http.MethodPost, "/api/sign-in/begin", nil, map[string]string{"Origin": "https://evil.example.com"}); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin post: %d", w.Code)
	}
	if w := h.do(http.MethodPost, "/api/sign-in/begin", nil, map[string]string{"Origin": ""}); w.Code != http.StatusForbidden {
		t.Fatalf("post without origin: %d", w.Code)
	}
}

func TestRemoteSessionActions(t *testing.T) {
	h := newRemoteHarness(t)
	h.pairAndSignIn()
	if w := h.do(http.MethodGet, "/studio/", nil, nil); w.Code != http.StatusOK {
		t.Fatalf("studio over remote: %d", w.Code)
	}
	wInfo := h.do(http.MethodGet, "/api/v2/", nil, nil)
	var info studioInfo
	if wInfo.Code != http.StatusOK || json.Unmarshal(wInfo.Body.Bytes(), &info) != nil || info.Changes != "remote" || info.Form == "" || info.Form != h.token {
		t.Fatalf("remote info: %d %s", wInfo.Code, wInfo.Body)
	}

	p := h.prepare("pause")
	if p.Passkey || p.Form == "" || p.Result != nil {
		t.Fatalf("pause prepare %+v", p)
	}
	w := h.do(http.MethodPost, "/api/loops/example-loop/confirm", map[string]string{"action": "pause", "form": p.Form}, nil)
	if w.Code != http.StatusOK || len(h.applied) != 1 || h.applied[0] != "pause:dddd" {
		t.Fatalf("pause confirm %d %v", w.Code, h.applied)
	}
	w = h.do(http.MethodPost, "/api/loops/example-loop/confirm", map[string]string{"action": "pause", "form": p.Form}, nil)
	if len(h.applied) != 1 || !strings.Contains(w.Body.String(), "review_again") {
		t.Fatalf("replayed form applied: %v", h.applied)
	}

	p = h.prepare("pause")
	if w := h.do(http.MethodPost, "/api/loops/example-loop/confirm", map[string]string{"action": "pause", "form": p.Form}, map[string]string{remoteFormHeader: ""}); w.Code != http.StatusForbidden || len(h.applied) != 1 {
		t.Fatalf("missing form token: %d", w.Code)
	}

	for _, action := range []string{"archive", "enroll", "routes"} {
		if p := h.prepare(action); p.Form != "" {
			t.Fatalf("%s prepared remotely", action)
		}
	}
}

func TestRemoteResumeNeedsFreshPasskey(t *testing.T) {
	h := newRemoteHarness(t)
	h.pairAndSignIn()

	p := h.prepare("resume")
	if !p.Passkey || p.Challenge == "" {
		t.Fatalf("resume prepare %+v", p)
	}
	w := h.do(http.MethodPost, "/api/loops/example-loop/confirm", map[string]string{"action": "resume", "form": p.Form}, nil)
	if w.Code != http.StatusForbidden || len(h.applied) != 0 {
		t.Fatalf("resume without passkey: %d %v", w.Code, h.applied)
	}

	p = h.prepare("resume")
	other := remotetest.New(t, remoteTestHost)
	w = h.do(http.MethodPost, "/api/loops/example-loop/confirm", map[string]any{"action": "resume", "form": p.Form, "challenge": p.Challenge, "credential": json.RawMessage(other.Get(&p.Options))}, nil)
	if w.Code != http.StatusForbidden || len(h.applied) != 0 {
		t.Fatalf("resume with an unpaired passkey: %d %v", w.Code, h.applied)
	}

	p = h.prepare("resume")
	body := json.RawMessage(h.key.Get(&p.Options))
	w = h.do(http.MethodPost, "/api/loops/example-loop/confirm", map[string]any{"action": "resume", "form": p.Form, "challenge": p.Challenge, "credential": body}, nil)
	if w.Code != http.StatusOK || len(h.applied) != 1 || h.applied[0] != "resume:dddd" {
		t.Fatalf("resume with passkey: %d %s %v", w.Code, w.Body, h.applied)
	}

	entries, _ := h.svc.Audit().Recent(100)
	var resumed bool
	for _, e := range entries {
		if e.Action == "resume" && e.Outcome == "done" && e.Device == "Example phone" && e.Key != "" && e.Loop == "example-loop" {
			resumed = true
		}
	}
	if !resumed {
		t.Fatalf("resume not audited: %+v", entries)
	}
}

func TestRemoteLocalCookieNotAccepted(t *testing.T) {
	h := newRemoteHarness(t)
	h.pairAndSignIn()
	h.cookie = ""
	r := httptest.NewRequest(http.MethodGet, "https://"+remoteTestHost+"/studio/", nil)
	r.Host = remoteTestHost
	r.AddCookie(&http.Cookie{Name: panelCookieName, Value: strings.Repeat("a", 43)})
	w := httptest.NewRecorder()
	h.rs.ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("panel cookie on the remote listener: %d", w.Code)
	}
}

func TestRemoteRevokeAndSignOut(t *testing.T) {
	h := newRemoteHarness(t)
	h.pairAndSignIn()
	d := h.svc.List()[0]
	if w := h.do(http.MethodPost, "/api/devices/"+d.ID+"/revoke", nil, nil); w.Code != http.StatusOK {
		t.Fatalf("revoke %d", w.Code)
	}
	if w := h.do(http.MethodGet, "/studio/", nil, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("session after revoke: %d", w.Code)
	}
}

func TestServeTransportPeerAndFunnel(t *testing.T) {
	tr := &serveTransport{host: remoteTestHost}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	if _, err := tr.Peer(r); !errors.Is(err, errRemoteNoPeer) {
		t.Fatalf("no header: %v", err)
	}
	r.Header.Add(remoteLoginHeader, "person@example.com")
	r.Header.Add(remoteLoginHeader, "someone@example.com")
	if _, err := tr.Peer(r); !errors.Is(err, errRemoteNoPeer) {
		t.Fatalf("two headers: %v", err)
	}
	if !serveFunnelOn([]byte(`{"AllowFunnel":{"`+remoteTestHost+`:443":true}}`), remoteTestHost) {
		t.Fatal("funnel not detected")
	}
	if !serveFunnelOn([]byte(`{"AllowFunnel":{"`+strings.ToUpper(remoteTestHost)+`:443":true}}`), remoteTestHost) {
		t.Fatal("funnel not detected for mixed-case host")
	}
	if !serveFunnelOn([]byte(`not json`), remoteTestHost) || !serveFunnelOn([]byte(``), remoteTestHost) {
		t.Fatal("malformed funnel status failed open")
	}
	if serveFunnelOn([]byte(`{"AllowFunnel":{"other.example-tailnet.ts.net:443":true}}`), remoteTestHost) || serveFunnelOn([]byte(`{}`), remoteTestHost) {
		t.Fatal("funnel detected where it is off")
	}
	tr.tsRun = func(context.Context, ...string) ([]byte, error) { return []byte(`not json`), nil }
	tr.checkFunnel(context.Background())
	if !tr.Public() {
		t.Fatal("malformed serve status json was taken as private")
	}
	tr.tsRun = func(context.Context, ...string) ([]byte, error) { return nil, errors.New("unreadable") }
	tr.checkFunnel(context.Background())
	if !tr.Public() {
		t.Fatal("an unreadable serve status was taken as private")
	}
}

func TestRemoteTSEnvAndDetection(t *testing.T) {
	if !remoteTSEnvSet([]string{"HOME=/example", "TS_AUTHKEY=x"}) || remoteTSEnvSet([]string{"HOME=/example", "XTS_A=1"}) {
		t.Fatal("TS_ environment detection")
	}
	if remoteTSEnvSet([]string{"TS_USE_CACHED_NETMAP=false", "TS_DEBUG_MAX_QUEUES=1", "TS_NO_LOGS_NO_SUPPORT=true"}) {
		t.Fatal("the node's own settings were refused")
	}
	for _, kv := range []string{"TS_USE_CACHED_NETMAP=true", "TS_USE_CACHED_NETMAP=", "TS_DEBUG_MAX_QUEUES=16", "TS_NO_LOGS_NO_SUPPORT=false"} {
		if !remoteTSEnvSet([]string{kv}) {
			t.Fatalf("%s set from outside was accepted", kv)
		}
	}
	run := func(context.Context, ...string) ([]byte, error) {
		return []byte(`{"BackendState":"Running","Self":{"DNSName":"example.example-tailnet.ts.net.","UserID":7},"User":{"7":{"LoginName":"person@example.com"}},"CertDomains":["example.example-tailnet.ts.net"]}`), nil
	}
	d := detectTailscale(context.Background(), run)
	if !d.Running || d.Host != "example.example-tailnet.ts.net" || d.Login != "person@example.com" || !d.HTTPS {
		t.Fatalf("detected %+v", d)
	}
	bad := func(context.Context, ...string) ([]byte, error) { return []byte(`not json`), nil }
	if d := detectTailscale(context.Background(), bad); d.Running {
		t.Fatal("unreadable status reported running")
	}
}

func TestRemotePairApproveNeedsPresence(t *testing.T) {
	h := newRemoteHarness(t)
	live := &remoteLive{svc: h.svc, host: remoteTestHost, stop: func() {}, presence: noPresence{}, now: time.Now}
	r := live.answer(context.Background(), remoteSocketRequest{Op: "pair-start", Name: "Example phone"})
	code := r.Link[strings.Index(r.Link, "#")+1:]
	w := h.do(http.MethodPost, "/api/pair/begin", map[string]string{"code": code}, nil)
	var creation protocol.CredentialCreation
	_ = json.Unmarshal(w.Body.Bytes(), &creation)
	w = h.do(http.MethodPost, "/api/pair/finish", map[string]any{"code": code, "credential": json.RawMessage(h.key.Create(&creation))}, nil)
	var cmp struct{ Comparison string }
	_ = json.Unmarshal(w.Body.Bytes(), &cmp)
	if p := live.answer(context.Background(), remoteSocketRequest{Op: "pair-pending"}); !p.Comparison {
		t.Fatalf("pending %+v", p)
	}
	if r := live.answer(context.Background(), remoteSocketRequest{Op: "pair-approve", Code: cmp.Comparison}); r.Error == "" {
		t.Fatal("paired without a presence helper")
	}
	if len(h.svc.List()) != 0 {
		t.Fatal("a device was stored")
	}
}

func TestRemoteLiveConcurrentStartupStatus(t *testing.T) {
	h := newRemoteHarness(t)
	dir, err := os.MkdirTemp("", "lt-rs-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	live := &remoteLive{dir: dir, stop: cancel, presence: noPresence{}, now: time.Now}
	closeSocket, err := serveRemoteSocket(ctx, dir, live)
	if err != nil {
		t.Fatal(err)
	}
	defer closeSocket()
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			live.setNode(nodeStatus{State: "NeedsLogin", AuthURL: "https://login.example.com/a/example"})
			live.setHost(remoteTestHost)
			live.setService(h.svc)
			live.setNode(nodeStatus{State: "Running"})
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			_ = live.answer(ctx, remoteSocketRequest{Op: "status"})
			_ = live.answer(ctx, remoteSocketRequest{Op: "pair-pending"})
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 15; i++ {
			var reply remoteSocketReply
			if err := remoteAsk(ctx, dir, remoteSocketRequest{Op: "status"}, &reply); err != nil {
				t.Errorf("socket status: %v", err)
				return
			}
		}
	}()
	wg.Wait()
	var final remoteSocketReply
	if err := remoteAsk(ctx, dir, remoteSocketRequest{Op: "status"}, &final); err != nil {
		t.Fatalf("final status: %v", err)
	}
	if final.Host != remoteTestHost || final.Node != "Running" {
		t.Fatalf("final status %+v", final)
	}
}
