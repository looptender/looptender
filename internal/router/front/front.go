package front

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const Protocol = 1

const SecretHeader = "X-Looptender-Client"

const HealthPath = "/looptender/front"

type Health struct {
	Front  int    `json:"front"`
	Open   int64  `json:"open"`
	Folder string `json:"folder,omitempty"`
	Held   bool   `json:"heldPort,omitempty"`
}

var ErrNoRouter = errors.New("no router is running")

type Ask struct {
	Client       string
	Provider     string
	Conversation string
	Model        string
	Exclude      []string
	ExcludeOwn   bool
	Retry        bool
}

type Decision struct {
	Own           bool
	Subscription  string
	Authorization string
	Account       string
	Expires       time.Time
}

const (
	StreamCut       = "stream_cut"
	UpstreamTimeout = "upstream_timeout"
	Unreachable     = "unreachable"
	RetryExhausted  = "retry_exhausted"
	NotALimit       = "not_a_limit"
)

type Outcome struct {
	Client       string
	Provider     string
	Conversation string
	Model        string
	Subscription string
	Status       int
	RetryAfter   string
	Limits       map[string]string
	Event        string
	Limit        bool
	ErrorType    string
	RequestBytes int64
}

type Decider interface {
	Decide(context.Context, Ask) (Decision, error)
	Report(Outcome)
}

type Mount struct {
	Prefix   string
	Profile  Profile
	Upstream *url.URL
}

type Config struct {
	Upstream  *url.URL
	Profile   Profile
	Mounts    []Mount
	Port      int
	Client    func(secret string) (client string, ok bool)
	Folder    func() string
	Held      bool
	Transport http.RoundTripper
	Now       func() time.Time

	MaxBody                           int64
	FirstWait, MaxWait, RetryWait     time.Duration
	NoRouterPause                     time.Duration
	BodyWait, BodyTotal               time.Duration
	ConnectWait, HeaderWait, IdleWait time.Duration
	MaxDecisions                      int
}

func (c *Config) defaults() {
	def := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	def(&c.FirstWait, 150*time.Millisecond)
	def(&c.MaxWait, 500*time.Millisecond)
	def(&c.RetryWait, 2*time.Second)
	def(&c.NoRouterPause, 5*time.Second)
	def(&c.BodyWait, 2*time.Minute)
	def(&c.BodyTotal, 15*time.Minute)
	def(&c.ConnectWait, 10*time.Second)
	def(&c.HeaderWait, 15*time.Minute)
	if c.MaxBody <= 0 {
		c.MaxBody = 32 << 20
	}
	if c.MaxDecisions <= 0 {
		c.MaxDecisions = 4096
	}
	if c.Profile.Name == "" {
		c.Profile = ClaudeCode()
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Client == nil {
		c.Client = func(string) (string, bool) { return "", false }
	}
	if c.Transport == nil {
		c.Transport = &http.Transport{
			Proxy:                 tunnelOnly,
			DialContext:           (&net.Dialer{Timeout: c.ConnectWait}).DialContext,
			TLSHandshakeTimeout:   c.ConnectWait,
			ResponseHeaderTimeout: c.HeaderWait,
			ForceAttemptHTTP2:     true,
			DisableCompression:    true,
		}
	}
}

func tunnelOnly(r *http.Request) (*url.URL, error) {
	if r.URL.Scheme != "https" {
		return nil, nil
	}
	return http.ProxyFromEnvironment(r)
}

type Counts struct {
	Open                         int64
	Missed                       int64
	Skipped                      int64
	Unroutable                   int64
	Handshakes, HandshakesFailed int64
}

type Front struct {
	cfg Config
	dec Decider
	srv *http.Server

	open, missed, skipped, unroutable atomic.Int64
	handshakes, handshakesFailed      atomic.Int64

	stopping chan struct{}
	stopOnce sync.Once

	mu         sync.Mutex
	decisions  map[string]Decision
	pauseUntil time.Time
	answerTime time.Duration
}

func New(cfg Config, dec Decider) (*Front, error) {
	if cfg.Upstream == nil || cfg.Upstream.Host == "" || (cfg.Upstream.Scheme != "https" && cfg.Upstream.Scheme != "http") {
		return nil, errors.New("front: an upstream address is required")
	}
	for _, m := range cfg.Mounts {
		if m.Upstream == nil || m.Upstream.Host == "" || (m.Upstream.Scheme != "https" && m.Upstream.Scheme != "http") {
			return nil, errors.New("front: every mount needs an upstream address")
		}
		if len(m.Prefix) < 2 || m.Prefix[0] != '/' || path.Clean(m.Prefix) != m.Prefix || strings.ContainsAny(m.Prefix, "%?#") || m.Profile.Name == "" {
			return nil, errors.New("front: a mount needs a plain path prefix and a profile")
		}
	}
	cfg.defaults()
	f := &Front{cfg: cfg, dec: dec, decisions: map[string]Decision{}, stopping: make(chan struct{})}
	f.srv = &http.Server{
		Handler:           f,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	return f, nil
}

func (f *Front) Serve(ln net.Listener) error {
	if err := f.srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func (f *Front) ServeTLS(ln net.Listener, cert func() (*tls.Certificate, error)) error {
	return f.Serve(&handshaking{
		Listener: ln,
		front:    f,
		config: &tls.Config{
			GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return cert() },
			MinVersion:     tls.VersionTLS12,
		},
		ready: make(chan net.Conn),
		done:  make(chan struct{}),
		slots: make(chan struct{}, maxHandshakes),
	})
}

const maxHandshakes = 256

type handshaking struct {
	net.Listener
	front  *Front
	config *tls.Config
	once   sync.Once
	ready  chan net.Conn
	done   chan struct{}
	slots  chan struct{}
}

func (h *handshaking) Accept() (net.Conn, error) {
	h.once.Do(func() { go h.accept() })
	select {
	case c := <-h.ready:
		return c, nil
	case <-h.done:
		return nil, net.ErrClosed
	}
}

func (h *handshaking) accept() {
	var wait time.Duration
	for {
		c, err := h.Listener.Accept()
		if err != nil {
			var ne net.Error
			if !errors.Is(err, net.ErrClosed) && errors.As(err, &ne) && (ne.Timeout() || temporaryAccept(err)) {
				if wait == 0 {
					wait = 5 * time.Millisecond
				} else if wait *= 2; wait > time.Second {
					wait = time.Second
				}
				select {
				case <-time.After(wait):
					continue
				case <-h.stopped():
				}
			}
			close(h.done)
			return
		}
		wait = 0
		select {
		case h.slots <- struct{}{}:
		default:
			h.front.handshakesFailed.Add(1)
			c.Close()
			continue
		}
		go func() {
			defer func() { <-h.slots }()
			t := tls.Server(c, h.config)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := t.HandshakeContext(ctx); err != nil {
				h.front.handshakesFailed.Add(1)
				c.Close()
				return
			}
			h.front.handshakes.Add(1)
			select {
			case h.ready <- t:
			case <-h.done:
				t.Close()
			}
		}()
	}
}

func (h *handshaking) stopped() <-chan struct{} { return h.front.stopping }

func temporaryAccept(err error) bool {
	var t interface{ Temporary() bool }
	return errors.As(err, &t) && t.Temporary()
}

func (f *Front) Stop(ctx context.Context) (open, cut int) {
	f.stopOnce.Do(func() { close(f.stopping) })
	open = int(f.open.Load())
	if err := f.srv.Shutdown(ctx); err != nil {
		cut = int(f.open.Load())
		f.srv.Close()
	}
	return open, cut
}

func (f *Front) Counts() Counts {
	return Counts{Open: f.open.Load(), Missed: f.missed.Load(), Skipped: f.skipped.Load(), Unroutable: f.unroutable.Load(), Handshakes: f.handshakes.Load(), HandshakesFailed: f.handshakesFailed.Load()}
}

func (f *Front) Replace(client, conversation string, d Decision) {
	f.keep(key(client, conversation), d)
}

func (f *Front) Forget(client, conversation string) {
	f.mu.Lock()
	delete(f.decisions, key(client, conversation))
	f.mu.Unlock()
}

func key(client, conversation string) string {
	if conversation == "" {
		return ""
	}
	return client + "\x00" + conversation
}

var own = Decision{Own: true}

func (f *Front) keep(k string, d Decision) {
	if k == "" || !d.Expires.After(f.cfg.Now()) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.decisions) >= f.cfg.MaxDecisions {
		now := f.cfg.Now()
		for old, v := range f.decisions {
			if !v.Expires.After(now) {
				delete(f.decisions, old)
			}
		}
		for old := range f.decisions {
			if len(f.decisions) < f.cfg.MaxDecisions {
				break
			}
			delete(f.decisions, old)
		}
	}
	f.decisions[k] = d
}

func (f *Front) held(k string) (Decision, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.decisions[k]
	if ok && !d.Expires.After(f.cfg.Now()) {
		delete(f.decisions, k)
		ok = false
	}
	return d, ok
}

func (f *Front) wait() time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	w := 4 * f.answerTime
	if w < f.cfg.FirstWait {
		w = f.cfg.FirstWait
	}
	if w > f.cfg.MaxWait {
		w = f.cfg.MaxWait
	}
	return w
}

func (f *Front) ask(ctx context.Context, a Ask, wait time.Duration) Decision {
	now := f.cfg.Now()
	f.mu.Lock()
	paused := now.Before(f.pauseUntil)
	f.mu.Unlock()
	if paused || f.dec == nil {
		f.skipped.Add(1)
		return own
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	type answer struct {
		d   Decision
		err error
	}
	ch := make(chan answer, 1)
	start := time.Now()
	go func() {
		d, err := f.dec.Decide(ctx, a)
		ch <- answer{d, err}
	}()
	var got answer
	select {
	case got = <-ch:
	case <-ctx.Done():
		got.err = ctx.Err()
	}
	took := time.Since(start)
	f.mu.Lock()
	switch {
	case errors.Is(got.err, ErrNoRouter):
		f.pauseUntil = now.Add(f.cfg.NoRouterPause)
	default:
		f.answerTime = (3*f.answerTime + took) / 4
	}
	f.mu.Unlock()
	if got.err != nil {
		if errors.Is(got.err, ErrNoRouter) {
			f.skipped.Add(1)
		} else {
			f.missed.Add(1)
		}
		return own
	}
	if !got.d.Own && (got.d.Authorization == "" || got.d.Subscription == "") {
		return own
	}
	f.keep(key(a.Client, a.Conversation), got.d)
	return got.d
}

func (f *Front) hostOK(host string) bool {
	port := strconv.Itoa(f.cfg.Port)
	return host == "127.0.0.1:"+port || host == "localhost:"+port
}

func say(w http.ResponseWriter, status int, text string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if status == http.StatusServiceUnavailable {
		w.Header().Set("Retry-After", "5")
	}
	w.WriteHeader(status)
	fmt.Fprintln(w, "looptender router front: "+text)
}

func (f *Front) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !f.hostOK(r.Host) || r.Header.Get("Origin") != "" {
		say(w, http.StatusForbidden, "not a request for this front")
		return
	}
	if r.URL.Path == HealthPath {
		w.Header().Set("Content-Type", "application/json")
		health := Health{Front: Protocol, Open: f.open.Load(), Held: f.cfg.Held}
		if f.cfg.Folder != nil {
			health.Folder = f.cfg.Folder()
		}
		_ = json.NewEncoder(w).Encode(health)
		return
	}
	tg, ok := f.target(r)
	p := tg.profile
	if !ok || !p.forwards(tg.path) {
		say(w, http.StatusForbidden, "this path is not forwarded")
		return
	}
	f.open.Add(1)
	defer f.open.Add(-1)

	secret := r.Header.Get(SecretHeader)
	r.Header.Del(SecretHeader)
	client, known := "", false
	if secret != "" {
		client, known = f.cfg.Client(secret)
	}

	if !known || r.Method != http.MethodPost || !p.Routed[tg.path] {
		f.finish(w, r, tg, r.Body, r.ContentLength, Outcome{Client: client, Provider: p.Name}, own)
		return
	}
	reading := http.NewResponseController(w)
	latest := time.Now().Add(f.cfg.BodyTotal)
	body, whole, err := readUpTo(r.Body, f.cfg.MaxBody, func() {
		until := time.Now().Add(f.cfg.BodyWait)
		if until.After(latest) {
			until = latest
		}
		reading.SetReadDeadline(until)
	})
	if err != nil {
		panic(http.ErrAbortHandler)
	}
	reading.SetReadDeadline(time.Time{})
	if !whole {
		rest := io.MultiReader(bytes.NewReader(body), r.Body)
		f.finish(w, r, tg, rest, r.ContentLength, Outcome{Client: client, Provider: p.Name}, own)
		return
	}
	var model, conversation string
	if p.Body != nil {
		model, conversation = p.Body(body)
	}
	if h := r.Header.Get(p.ConversationHeader); p.ConversationHeader != "" && h != "" {
		conversation = h
	}
	o := Outcome{Client: client, Provider: p.Name, Conversation: conversation, Model: model, RequestBytes: int64(len(body))}
	a := Ask{Client: client, Provider: p.Name, Conversation: conversation, Model: model}

	d, ok := f.held(key(client, conversation))
	if !ok {
		d = f.ask(r.Context(), a, f.wait())
	}
	sent, d := f.shaped(p, body, d)
	resp, err := f.send(r.Context(), r, tg, bytes.NewReader(sent), int64(len(sent)), d)
	if err != nil {
		f.failed(w, r, tg, o, d, err)
		return
	}
	o.ErrorType = refusal(resp, d)
	limit := classify(p, resp, &o)
	switch {
	case !d.Own && refused(resp.StatusCode):
		f.Forget(client, conversation)
		f.report(tg, o, d, resp, "")
		discard(resp)
		o.ErrorType, o.Event, d = "", "", own
		if resp, err = f.send(r.Context(), r, tg, bytes.NewReader(body), int64(len(body)), own); err != nil {
			f.failed(w, r, tg, o, own, err)
			return
		}
		o.ErrorType = refusal(resp, own)
		if classify(p, resp, &o) {
			o.Event = RetryExhausted
		}
	case d.Own && limit:
		f.Forget(client, conversation)
		a.Retry, a.ExcludeOwn = true, true
		next := f.ask(r.Context(), a, f.cfg.RetryWait)
		if next.Own {
			break
		}
		sent, next = f.shaped(p, body, next)
		if next.Own {
			break
		}
		answer, whole := hold(resp)
		if !whole {
			break
		}
		f.report(tg, o, own, resp, "")
		borrowed := o
		other, err := f.send(r.Context(), r, tg, bytes.NewReader(sent), int64(len(sent)), next)
		if err != nil {
			f.report(tg, borrowed, next, nil, Unreachable)
			resp.Body, o.Event = answer, RetryExhausted
			break
		}
		borrowed.ErrorType = refusal(other, next)
		classify(p, other, &borrowed)
		if refused(other.StatusCode) {
			f.report(tg, borrowed, next, other, "")
			discard(other)
			resp.Body, o.Event = answer, RetryExhausted
			break
		}
		resp.Body.Close()
		resp, o, d = other, borrowed, next
	}
	f.stream(w, r, tg, resp, o, d)
}

type target struct {
	profile  Profile
	upstream *url.URL
	path     string
	escaped  string
}

func (f *Front) target(r *http.Request) (target, bool) {
	p, esc := r.URL.Path, r.URL.EscapedPath()
	for _, m := range f.cfg.Mounts {
		if p != m.Prefix && !strings.HasPrefix(p, m.Prefix+"/") {
			continue
		}
		if !strings.HasPrefix(esc, m.Prefix) {
			return target{}, false
		}
		return target{profile: m.Profile, upstream: m.Upstream, path: strings.TrimPrefix(p, m.Prefix), escaped: strings.TrimPrefix(esc, m.Prefix)}, true
	}
	return target{profile: f.cfg.Profile, upstream: f.cfg.Upstream, path: p, escaped: esc}, true
}

const limitPeek = 64 << 10

func limitAnswer(p Profile, resp *http.Response) bool {
	if p.LimitAnswer == nil {
		return false
	}
	return p.LimitAnswer(resp.Header, answerHead(resp))
}

var errorTypeShape = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

func errorType(resp *http.Response) string {
	var v struct {
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	if json.Unmarshal(answerHead(resp), &v) != nil || !errorTypeShape.MatchString(v.Error.Type) {
		return ""
	}
	return v.Error.Type
}

func classify(p Profile, resp *http.Response, o *Outcome) bool {
	o.Limit = false
	if resp.StatusCode != http.StatusTooManyRequests {
		return false
	}
	if limitAnswer(p, resp) {
		o.Limit = true
		return true
	}
	o.Event = NotALimit
	return false
}

func refused(status int) bool {
	return status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusTooManyRequests
}

func discard(resp *http.Response) {
	io.Copy(io.Discard, io.LimitReader(resp.Body, limitPeek))
	resp.Body.Close()
}

func hold(resp *http.Response) (io.ReadCloser, bool) {
	held, _ := io.ReadAll(io.LimitReader(resp.Body, limitPeek+1))
	if len(held) > limitPeek {
		resp.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(held), resp.Body), resp.Body}
		return nil, false
	}
	resp.Body.Close()
	return io.NopCloser(bytes.NewReader(held)), true
}

func refusal(resp *http.Response, d Decision) string {
	if resp.StatusCode < 400 || (d.Own && resp.StatusCode != http.StatusForbidden) {
		return ""
	}
	return errorType(resp)
}

func answerHead(resp *http.Response) []byte {
	head, _ := io.ReadAll(io.LimitReader(resp.Body, limitPeek))
	resp.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(head), resp.Body), resp.Body}
	switch strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding"))) {
	case "", "identity":
		return head
	case "gzip":
		z, err := gzip.NewReader(bytes.NewReader(head))
		if err != nil {
			return nil
		}
		defer z.Close()
		out, _ := io.ReadAll(io.LimitReader(z, limitPeek))
		return out
	default:
		return nil
	}
}

func (f *Front) shaped(p Profile, body []byte, d Decision) ([]byte, Decision) {
	if d.Own || (p.Rewrite == nil && p.AccountHeader == "") {
		return body, d
	}
	if !accountID.MatchString(d.Account) {
		f.unroutable.Add(1)
		return body, own
	}
	if p.Rewrite == nil {
		return body, d
	}
	changed, ok := p.Rewrite(body, d.Account)
	if !ok {
		f.unroutable.Add(1)
		return body, own
	}
	return changed, d
}

func (f *Front) finish(w http.ResponseWriter, r *http.Request, tg target, body io.Reader, n int64, o Outcome, d Decision) {
	resp, err := f.send(r.Context(), r, tg, body, n, d)
	if err != nil {
		f.failed(w, r, tg, o, d, err)
		return
	}
	classify(tg.profile, resp, &o)
	f.stream(w, r, tg, resp, o, d)
}

func (f *Front) failed(w http.ResponseWriter, r *http.Request, tg target, o Outcome, d Decision, err error) {
	if r.Context().Err() != nil {
		return
	}
	var op *net.OpError
	var ne net.Error
	if errors.As(err, &op) && op.Op == "dial" {
	} else if errors.As(err, &ne) && ne.Timeout() {
		o.Event = UpstreamTimeout
		f.report(tg, o, d, nil, o.Event)
		say(w, http.StatusGatewayTimeout, "the provider did not answer within "+f.cfg.HeaderWait.String())
		return
	}
	f.report(tg, o, d, nil, Unreachable)
	say(w, http.StatusBadGateway, "the provider could not be reached")
}

var hopByHop = []string{"Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization", "Proxy-Connection", "Te", "Trailer", "Transfer-Encoding", "Upgrade"}

func copyHeaders(dst, src http.Header) {
	drop := map[string]bool{SecretHeader: true}
	for _, h := range hopByHop {
		drop[h] = true
	}
	for _, v := range src.Values("Connection") {
		for _, name := range strings.Split(v, ",") {
			drop[http.CanonicalHeaderKey(strings.TrimSpace(name))] = true
		}
	}
	for name, values := range src {
		if drop[name] || strings.HasPrefix(name, "Proxy-") {
			continue
		}
		dst[name] = append([]string(nil), values...)
	}
}

func (f *Front) send(ctx context.Context, r *http.Request, tg target, body io.Reader, n int64, d Decision) (*http.Response, error) {
	up := tg.upstream
	address := up.Scheme + "://" + up.Host + strings.TrimSuffix(up.EscapedPath(), "/") + tg.escaped
	if r.URL.RawQuery != "" {
		address += "?" + r.URL.RawQuery
	}
	out, err := http.NewRequestWithContext(ctx, r.Method, address, body)
	if err != nil {
		return nil, err
	}
	out.ContentLength = n
	if n == 0 {
		out.Body = http.NoBody
	}
	copyHeaders(out.Header, r.Header)
	out.Host = up.Host
	if !d.Own {
		out.Header.Set("Authorization", d.Authorization)
		for _, name := range tg.profile.DropWithLogin {
			out.Header.Del(name)
		}
		if name := tg.profile.AccountHeader; name != "" {
			out.Header.Set(name, d.Account)
		}
	}
	return f.cfg.Transport.RoundTrip(out)
}

func (f *Front) report(tg target, o Outcome, d Decision, resp *http.Response, event string) {
	if f.dec == nil {
		return
	}
	if !d.Own {
		o.Subscription = d.Subscription
	}
	if event != "" {
		o.Event = event
	}
	if resp != nil {
		o.Status = resp.StatusCode
		o.RetryAfter = resp.Header.Get("Retry-After")
		for name, values := range resp.Header {
			if l := strings.ToLower(name); tg.profile.limit(l) && len(values) > 0 {
				if o.Limits == nil {
					o.Limits = map[string]string{}
				}
				o.Limits[l] = values[0]
			}
		}
	}
	go f.dec.Report(o)
}

func (f *Front) stream(w http.ResponseWriter, r *http.Request, tg target, resp *http.Response, o Outcome, d Decision) {
	defer resp.Body.Close()
	copyHeaders(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	flush := http.NewResponseController(w)
	flush.Flush()

	var silent atomic.Bool
	heard := func() {}
	if f.cfg.IdleWait > 0 {
		idle := time.AfterFunc(f.cfg.IdleWait, func() {
			silent.Store(true)
			resp.Body.Close()
		})
		defer idle.Stop()
		heard = func() { idle.Reset(f.cfg.IdleWait) }
	}

	buf := make([]byte, 32<<10)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			heard()
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			flush.Flush()
		}
		if err == io.EOF {
			f.report(tg, o, d, resp, "")
			return
		}
		if err != nil {
			if r.Context().Err() != nil {
				return
			}
			event := StreamCut
			if silent.Load() {
				event = UpstreamTimeout
			}
			f.report(tg, o, d, resp, event)
			panic(http.ErrAbortHandler)
		}
	}
}

func readUpTo(r io.Reader, max int64, waiting func()) (body []byte, whole bool, err error) {
	buf := make([]byte, 32<<10)
	for {
		waiting()
		n, err := r.Read(buf)
		body = append(body, buf[:n]...)
		if int64(len(body)) > max {
			return body, false, nil
		}
		if err == io.EOF {
			return body, true, nil
		}
		if err != nil {
			return nil, false, err
		}
	}
}

func skip(dec *json.Decoder) error {
	depth := 0
	for {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		switch t {
		case json.Delim('{'), json.Delim('['):
			depth++
		case json.Delim('}'), json.Delim(']'):
			depth--
		}
		if depth == 0 {
			return nil
		}
	}
}
