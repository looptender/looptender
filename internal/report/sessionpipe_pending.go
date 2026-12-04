package report

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/lock"
)

var errPendingProtocol = errors.New("Sessionpipe discovery protocol unavailable")

// FlushSessionpipe performs at most one bounded attempt on an existing batch.
// The command layer owns tick/owner/transfer fences. There is no worker spawn.
func FlushSessionpipe(ctx context.Context, cfg config.Report, dir string) error {
	if cfg.Format != "sessionpipe" || cfg.Delivery != "pending" {
		return ErrSessionpipePending
	}
	if !pendingSupported() {
		return ErrSessionpipePlatform
	}
	w, e := New(cfg)
	if e != nil {
		return e
	}
	w.stateDir = dir
	var seq uint64
	var history error
	observe := func(d Delivery) {
		d.Sequence = seq
		id, e := saveDelivery(dir, d)
		if e != nil {
			history = ErrDeliveryHistory
		} else {
			seq = id
		}
	}
	e = w.pendingReport(ctx, nil, observe)
	if history != nil {
		if e == nil {
			e = ErrSessionpipeAccepted
		}
		return pendingResult(errors.Join(e, history))
	}
	return e
}

// reportPipe never calls this for default best-effort configurations.
func (w *Webhook) pendingReport(ctx context.Context, event *Event, observe func(Delivery)) (result error) {
	if !pendingSupported() {
		return ErrSessionpipePlatform
	}
	if e := ctx.Err(); e != nil {
		return pendingResult(e)
	}
	if !filepath.IsAbs(w.stateDir) {
		return pendingResult(ErrSessionpipePending)
	}
	receiverAccepted := false
	l, e := lock.AcquireNamed(w.stateDir, SessionpipeLock)
	if e != nil {
		return pendingResult(ErrSessionpipePending)
	}
	defer func() {
		if e := l.Release(); e != nil {
			if result == nil && receiverAccepted {
				result = ErrSessionpipeAccepted
			}
			result = pendingResult(errors.Join(result, ErrSessionpipePending))
		}
	}()
	r, e := loadPipeJournal(w.stateDir)
	if e != nil {
		return pendingResult(e)
	}
	g, e := presentPipeGate(w.stateDir)
	if e != nil {
		return pendingResult(e)
	}
	ops := w.pendingOps()
	if r.journal.Version == 1 {
		if event == nil || g.Status != "ready" {
			return pendingResult(ErrSessionpipePending)
		}
		r, e = publishPending(w.stateDir, r, r.journal, ops)
		if e != nil {
			return pendingResult(e)
		}
	}
	if event != nil && r.journal.Pending != nil {
		return pendingResult(ErrSessionpipePending)
	}
	// Accepted is terminal for network, irrespective of age/attempt/auth or a
	// restrictive gate. Its local clear never changes that gate.
	if event == nil && r.journal.Pending != nil && r.journal.Pending.Phase == "accepted" {
		receiverAccepted = true
		j := r.journal
		j.Pending = nil
		_, e = publishPending(w.stateDir, r, j, ops)
		if e != nil {
			return pendingResult(ErrSessionpipeAccepted)
		}
		return nil
	}
	if g.Status != "ready" {
		return pendingResult(ErrSessionpipePaused)
	}
	if event == nil && r.journal.Pending == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, min(w.cfg.Timeout.Duration, 15*time.Second))
	defer cancel()
	client := *w.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	now := w.now().UTC()
	if p := r.journal.Pending; p != nil {
		if p.Auth || p.Protocol || p.Expired {
			return pendingResult(ErrSessionpipePending)
		}
		ms := now.UnixMilli()
		if ms < p.Created || ms < p.LastAttempt || ms-p.Created >= int64(24*time.Hour/time.Millisecond) || p.Attempts >= 16 {
			p.Expired = true
			_, e = publishPending(w.stateDir, r, r.journal, ops)
			return pendingResult(errors.Join(ErrSessionpipePending, e))
		}
		if ms < p.NotBefore {
			return pendingResult(ErrSessionpipePending)
		}
		if p.Target != pendingHash(w.url) {
			return pendingResult(ErrSessionpipePending)
		}
	}
	endpoint, maxEvents, maxBytes, e := w.pendingDiscovery(ctx, &client)
	if e != nil {
		if errors.Is(e, errPendingProtocol) && r.journal.Pending != nil {
			r.journal.Pending.Protocol = true
			_, persistErr := publishPending(w.stateDir, r, r.journal, ops)
			return pendingResult(errors.Join(ErrSessionpipePending, persistErr))
		}
		return pendingResult(e)
	}
	if event != nil {
		if r.journal.Next > pendingMaxCounter-2 {
			return pendingResult(ErrSessionpipePending)
		}
		body, e := pipeBody(*event, pipeState{Version: 1, ID: r.journal.ID, Next: r.journal.Next}, now)
		if e != nil || len(body) > pendingMaxBody {
			return pendingResult(ErrSessionpipePending)
		}
		j := r.journal
		j.Next += 2
		j.Pending = &pipePending{Event: eventName(event.Type), Body: body, Target: pendingHash(w.url), Endpoint: pendingHash(endpoint), Created: now.UnixMilli(), Phase: "prepared"}
		if validatePendingBody(j) != nil {
			return pendingResult(ErrSessionpipePending)
		}
		r, e = publishPending(w.stateDir, r, j, ops)
		if e != nil {
			return pendingResult(e)
		}
	}
	p := r.journal.Pending
	var batch pipeBatch
	if json.Unmarshal(p.Body, &batch) != nil {
		return pendingResult(ErrSessionpipePending)
	}
	if p.Endpoint != pendingHash(endpoint) || maxEvents < len(batch.Events) || maxBytes < len(p.Body) {
		p.Protocol = true
		_, e = publishPending(w.stateDir, r, r.journal, ops)
		return pendingResult(errors.Join(ErrSessionpipePending, e))
	}
	d := Delivery{Event: p.Event, StartedAt: now, UpdatedAt: now, Receipt: "unverified", Outcome: "prepared", Attempts: []Attempt{}}
	save := func(outcome string) {
		d.Outcome = outcome
		d.UpdatedAt = w.now().UTC()
		if observe != nil {
			observe(d)
		}
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(p.Body))
	if e != nil {
		return pendingResult(ErrSessionpipePending)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+w.secret)
	req.Header.Set("sessionpipe-protocol", "1")
	if e = ctx.Err(); e != nil {
		return pendingResult(e)
	}
	now = w.now().UTC()
	if pendingClockExpired(p, now) {
		p.Expired = true
		_, e = publishPending(w.stateDir, r, r.journal, ops)
		return pendingResult(errors.Join(ErrSessionpipePending, e))
	}
	// Admission persisted before Do; an unrecorded response is unknown across
	// restart, including an observed401 whose block publication subsequently fails.
	p.Attempts++
	p.LastAttempt = now.UnixMilli()
	p.NotBefore = now.Add(pendingDelay(p.Attempts)).UnixMilli()
	p.Phase = "uncertain"
	r, e = publishPending(w.stateDir, r, r.journal, ops)
	if e != nil {
		return pendingResult(e)
	}
	p = r.journal.Pending
	if pendingClockExpired(p, w.now()) {
		p.Expired = true
		_, e = publishPending(w.stateDir, r, r.journal, ops)
		return pendingResult(errors.Join(ErrSessionpipePending, e))
	}
	if e = ctx.Err(); e != nil {
		return pendingResult(e)
	}
	d.Attempts = append(d.Attempts, Attempt{StartedAt: w.now().UTC(), Outcome: "unconfirmed"})
	save("attempt_started")
	resp, sendErr := client.Do(req)
	a := &d.Attempts[0]
	a.FinishedAt = w.now().UTC()
	if sendErr != nil {
		a.Outcome = "transport_failed"
		save("transport_failed")
		return pendingResult(ErrSessionpipePending)
	}
	defer resp.Body.Close()
	a.HTTPStatus = resp.StatusCode
	accepted := false
	switch {
	case resp.StatusCode == 202:
		accepted = strictPipeACK(resp.Body, len(batch.Events)) == nil
		if !accepted {
			p.Protocol = true
		}
	case resp.StatusCode == 401:
		p.Auth = true
	case resp.StatusCode == 429:
		delay, valid := pendingRetryAfter(resp.Header.Get("Retry-After"), w.now())
		if !valid {
			delay = time.Minute
		}
		p.NotBefore = max(p.NotBefore, w.now().Add(delay).UnixMilli())
	case resp.StatusCode >= 500 && resp.StatusCode <= 599:
	default:
		p.Protocol = true
	}
	if accepted {
		receiverAccepted = true
		p.Phase = "accepted"
	}
	next, persistErr := publishPending(w.stateDir, r, r.journal, ops)
	if accepted {
		a.Outcome = "http_accepted"
		save("http_accepted")
		if persistErr != nil {
			return pendingResult(ErrSessionpipeAccepted)
		}
		j := next.journal
		j.Pending = nil
		if _, e = publishPending(w.stateDir, next, j, ops); e != nil {
			return pendingResult(ErrSessionpipeAccepted)
		}
		return nil
	}
	a.Outcome = "protocol_failed"
	save("protocol_failed")
	return pendingResult(errors.Join(ErrSessionpipePending, persistErr))
}
func pendingDelay(attempt int) time.Duration {
	switch attempt {
	case 1:
		return 2 * time.Second
	case 2:
		return 10 * time.Second
	case 3:
		return time.Minute
	case 4:
		return 5 * time.Minute
	default:
		return 30 * time.Minute
	}
}
func pendingRetryAfter(s string, now time.Time) (time.Duration, bool) {
	if n, e := strconv.ParseInt(strings.TrimSpace(s), 10, 64); e == nil && n >= 0 {
		if n > int64(24*time.Hour/time.Second) {
			return 25 * time.Hour, true
		}
		return time.Duration(n) * time.Second, true
	}
	if at, e := http.ParseTime(s); e == nil {
		d := at.Sub(now)
		if d < 0 {
			d = 0
		}
		if d > 24*time.Hour {
			d = 25 * time.Hour
		}
		return d, true
	}
	return 0, false
}
func strictPipeACK(r io.Reader, count int) error {
	b, e := io.ReadAll(io.LimitReader(r, sessionpipeMaxResponse+1))
	if e != nil || len(b) > sessionpipeMaxResponse {
		return errSessionpipe
	}
	var a struct {
		Accepted   int               `json:"accepted"`
		Duplicates int               `json:"duplicates"`
		Rejected   []json.RawMessage `json:"rejected"`
		MaxTier    int               `json:"max_tier"`
	}
	if exactJSON(b, &a) != nil || a.Accepted < 0 || a.Duplicates < 0 || a.Accepted > count || a.Duplicates > count || a.Accepted+a.Duplicates != count || len(a.Rejected) != 0 || a.MaxTier < 0 || a.MaxTier > 3 {
		return errSessionpipe
	}
	return nil
}
func (w *Webhook) pendingDiscovery(ctx context.Context, client *http.Client) (string, int, int, error) {
	base, e := url.Parse(w.url)
	if e != nil {
		return "", 0, 0, errPendingProtocol
	}
	discovery := *base
	discovery.Path = "/.well-known/sessionpipe"
	discovery.RawPath = ""
	discovery.RawQuery = ""
	discovery.Fragment = ""
	req, e := http.NewRequestWithContext(ctx, "GET", discovery.String(), nil)
	if e != nil {
		return "", 0, 0, errPendingProtocol
	}
	resp, e := client.Do(req)
	if e != nil {
		return "", 0, 0, ErrSessionpipePending
	}
	defer resp.Body.Close()
	if resp.StatusCode == 429 || resp.StatusCode >= 500 {
		return "", 0, 0, ErrSessionpipePending
	}
	var m struct {
		Protocol     []int    `json:"protocol"`
		MaxTier      *int     `json:"max_tier"`
		Capabilities []string `json:"capabilities"`
		Auth         []string `json:"auth"`
		Endpoints    struct {
			Events string `json:"events"`
		} `json:"endpoints"`
		Batch struct {
			MaxEvents *int `json:"max_events"`
			MaxBytes  *int `json:"max_bytes"`
		} `json:"batch"`
	}
	has := func(xs []string, s string) bool {
		for _, x := range xs {
			if x == s {
				return true
			}
		}
		return false
	}
	if resp.StatusCode != 200 || readPipeJSON(resp.Body, &m) != nil || m.MaxTier == nil || *m.MaxTier < 0 || *m.MaxTier > 3 || !has(m.Capabilities, "events") || !has(m.Auth, "bearer") || m.Endpoints.Events == "" {
		return "", 0, 0, errPendingProtocol
	}
	protocol := false
	for _, v := range m.Protocol {
		if v == 1 {
			protocol = true
		}
	}
	u, e := url.Parse(m.Endpoints.Events)
	if !protocol || e != nil {
		return "", 0, 0, errPendingProtocol
	}
	u = base.ResolveReference(u)
	if u.Scheme != base.Scheme || u.Host != base.Host || u.User != nil || u.Fragment != "" {
		return "", 0, 0, errPendingProtocol
	}
	events, size := 50, 262144
	if m.Batch.MaxEvents != nil {
		events = *m.Batch.MaxEvents
	}
	if m.Batch.MaxBytes != nil {
		size = *m.Batch.MaxBytes
	}
	return u.String(), events, size, nil
}

// ResumeSessionpipePending never falls back to missing-as-ready legacy loads.
func ResumeSessionpipePending(dir string) (result error) {
	if !pendingSupported() {
		return ErrSessionpipePlatform
	}
	if !filepath.IsAbs(dir) {
		return ErrSessionpipePending
	}
	l, e := lock.AcquireNamed(dir, SessionpipeLock)
	if e != nil {
		return ErrSessionpipePending
	}
	defer func() {
		if e := l.Release(); e != nil {
			result = errors.Join(result, ErrSessionpipePending)
		}
	}()
	r, e := loadPipeJournal(dir)
	if e != nil {
		return e
	}
	if r.journal.Version == 1 {
		g, e := presentPipeGate(dir)
		if e != nil {
			return e
		}
		if g.Status == "ready" {
			return nil
		}
		return savePipeGate(dir, "ready")
	}
	return resumePending(dir, r, normalPendingIO())
}

func pendingClockExpired(p *pipePending, now time.Time) bool {
	ms := now.UnixMilli()
	return ms < p.Created || ms < p.LastAttempt || ms-p.Created >= int64(24*time.Hour/time.Millisecond)
}
