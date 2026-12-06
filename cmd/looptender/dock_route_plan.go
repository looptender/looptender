package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/routeplan"
	"github.com/looptender/looptender/internal/state"
)

const (
	dockRoutePlanPath    = "api/routes/plan"
	dockRoutePlanV1Path  = "api/v1/routes/plan"
	routePlanMaxBody     = 16 << 10
	routePlanMaxResponse = 256 << 10
	routePlanMaxLimited  = 32
	routePlanMaxIDLen    = 64
)

type routePlanRequest struct {
	Scope      string           `json:"scope,omitempty"`
	Loop       string           `json:"loop,omitempty"`
	Host       string           `json:"host,omitempty"`
	Limited    []int            `json:"limited,omitempty"`
	LimitedIDs []string         `json:"limitedIds,omitempty"`
	Draft      *routeplan.Draft `json:"draft,omitempty"`
}

var (
	errRoutePlanBadRequest = errors.New("invalid route plan request")
	errRoutePlanNotFound   = errors.New("loop not found")
)

func isRoutePlanPath(resource string) bool {
	return resource == dockRoutePlanPath || resource == dockRoutePlanV1Path
}

// dockAllowReadOnlyPost guards read-only POST preview endpoints (/api/routes/plan)
// with exact loopback host, same-origin Origin, same-origin fetch metadata, and
// JSON Content-Type. Unlike panelAllowPost, it requires no mutation anti-forgery
// header because the endpoint never writes state or invokes provider CLIs.
func dockAllowReadOnlyPost(r *http.Request, port int) bool {
	if r.Method != http.MethodPost {
		return false
	}
	p := strconv.Itoa(port)
	h := strings.ToLower(r.Host)
	if h != "127.0.0.1:"+p && h != "localhost:"+p {
		return false
	}
	if strings.ToLower(r.Header.Get("Origin")) != "http://"+h {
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
	// Reject declared bodies larger than routePlanMaxBody upfront; chunked
	// requests (ContentLength == -1) remain bounded by http.MaxBytesReader.
	if r.ContentLength > routePlanMaxBody {
		return false
	}
	return true
}

func (s *dockServer) serveRoutePlan(w http.ResponseWriter, r *http.Request) {
	var req routePlanRequest
	var err error
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		req, err = parseRoutePlanQuery(r)
	case http.MethodPost:
		req, err = parseRoutePlanBody(http.MaxBytesReader(w, r.Body, routePlanMaxBody))
	default:
		http.Error(w, "refused", http.StatusMethodNotAllowed)
		return
	}
	if err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	res, err := s.reader.routePlan(req)
	if err != nil {
		switch {
		case errors.Is(err, errRoutePlanBadRequest):
			http.Error(w, "invalid request", http.StatusBadRequest)
		case errors.Is(err, errRoutePlanNotFound):
			http.Error(w, "not found", http.StatusNotFound)
		default:
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		}
		return
	}
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(res); err != nil || buf.Len() > routePlanMaxResponse {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(buf.Bytes())
}

func parseRoutePlanQuery(r *http.Request) (routePlanRequest, error) {
	q := r.URL.Query()
	for k := range q {
		if !slices.Contains([]string{"scope", "ladder", "loop", "limited", "host"}, k) {
			return routePlanRequest{}, errRoutePlanBadRequest
		}
	}
	req := routePlanRequest{
		Scope: strings.TrimSpace(q.Get("scope")),
		Loop:  strings.TrimSpace(q.Get("loop")),
		Host:  strings.TrimSpace(q.Get("host")),
	}
	if ladder := strings.TrimSpace(q.Get("ladder")); ladder != "" {
		if ladder != routeplan.ScopeStandard {
			return routePlanRequest{}, errRoutePlanBadRequest
		}
		if req.Scope == "" {
			req.Scope = routeplan.ScopeStandard
		}
	}
	if rawLim := strings.TrimSpace(q.Get("limited")); rawLim != "" {
		parts := strings.Split(rawLim, ",")
		if len(parts) > routePlanMaxLimited {
			return routePlanRequest{}, errRoutePlanBadRequest
		}
		for _, part := range parts {
			tok := strings.TrimSpace(part)
			if tok == "" || len(tok) > routePlanMaxIDLen {
				return routePlanRequest{}, errRoutePlanBadRequest
			}
			if rank, err := strconv.Atoi(tok); err == nil {
				if rank < 1 || rank > config.MaxStandardRoutes {
					return routePlanRequest{}, errRoutePlanBadRequest
				}
				req.Limited = append(req.Limited, rank)
			} else {
				if !validRoutePlanID(tok) {
					return routePlanRequest{}, errRoutePlanBadRequest
				}
				req.LimitedIDs = append(req.LimitedIDs, tok)
			}
		}
	}
	if err := validateRoutePlanRequest(&req); err != nil {
		return routePlanRequest{}, err
	}
	return req, nil
}

func parseRoutePlanBody(body io.Reader) (routePlanRequest, error) {
	var req routePlanRequest
	raw, err := io.ReadAll(body)
	if err != nil || len(raw) == 0 {
		return req, errRoutePlanBadRequest
	}
	if !strictJSONObjectKeys(raw, []string{"scope", "loop", "host", "limited", "limitedIds", "draft"}, map[string][]string{
		"draft": {"order", "disabled", "newThreadsEnabled", "switchAt"},
	}) {
		return req, errRoutePlanBadRequest
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		return req, errRoutePlanBadRequest
	}
	if err := validateRoutePlanRequest(&req); err != nil {
		return routePlanRequest{}, err
	}
	return req, nil
}

func strictJSONObjectKeys(raw []byte, allowed []string, nested map[string][]string) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	t, err := d.Token()
	if err != nil || t != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		tok, err := d.Token()
		key, ok := tok.(string)
		if err != nil || !ok || seen[key] || !slices.Contains(allowed, key) {
			return false
		}
		seen[key] = true
		var val json.RawMessage
		if err := d.Decode(&val); err != nil {
			return false
		}
		if sub, ok := nested[key]; ok {
			trimmed := bytes.TrimSpace(val)
			if !bytes.Equal(trimmed, []byte("null")) && !strictJSONObjectKeys(trimmed, sub, nil) {
				return false
			}
		} else if key == "switchAt" {
			trimmed := bytes.TrimSpace(val)
			if !bytes.Equal(trimmed, []byte("null")) && !strictJSONNumberObject(trimmed) {
				return false
			}
		}
	}
	if t, err := d.Token(); err != nil || t != json.Delim('}') {
		return false
	}
	if _, err := d.Token(); err != io.EOF {
		return false
	}
	return true
}

// strictJSONNumberObject validates that raw is a JSON object with unique keys
// whose values are all finite JSON numbers (rejecting null, strings, booleans,
// arrays, and nested objects).
func strictJSONNumberObject(raw []byte) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	t, err := d.Token()
	if err != nil || t != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		tok, err := d.Token()
		key, ok := tok.(string)
		if err != nil || !ok || seen[key] {
			return false
		}
		seen[key] = true
		valTok, err := d.Token()
		if err != nil {
			return false
		}
		num, ok := valTok.(json.Number)
		if !ok {
			return false
		}
		f, err := num.Float64()
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return false
		}
	}
	if t, err := d.Token(); err != nil || t != json.Delim('}') {
		return false
	}
	_, err = d.Token()
	return err == io.EOF
}

func validateRoutePlanRequest(req *routePlanRequest) error {
	if req.Scope == "" {
		if req.Loop != "" {
			req.Scope = routeplan.ScopeLoop
		} else {
			req.Scope = routeplan.ScopeStandard
		}
	}
	if req.Scope != routeplan.ScopeStandard && req.Scope != routeplan.ScopeLoop {
		return errRoutePlanBadRequest
	}
	if req.Scope == routeplan.ScopeLoop {
		if !panelKeyPattern.MatchString(req.Loop) {
			return errRoutePlanBadRequest
		}
	} else if req.Loop != "" {
		return errRoutePlanBadRequest
	}
	if req.Host != "" && req.Host != "chat" && req.Host != "headless" {
		return errRoutePlanBadRequest
	}
	if len(req.Limited) > routePlanMaxLimited || len(req.LimitedIDs) > routePlanMaxLimited {
		return errRoutePlanBadRequest
	}
	for _, rank := range req.Limited {
		if rank < 1 || rank > config.MaxStandardRoutes {
			return errRoutePlanBadRequest
		}
	}
	for _, id := range req.LimitedIDs {
		if !validRoutePlanID(id) {
			return errRoutePlanBadRequest
		}
	}
	if req.Draft != nil {
		if len(req.Draft.Order) > config.MaxStandardRoutes+1 || len(req.Draft.Disabled) > config.MaxStandardRoutes+1 || len(req.Draft.SwitchAt) > config.MaxStandardRoutes+1 {
			return errRoutePlanBadRequest
		}
		for _, id := range req.Draft.Order {
			if !validRoutePlanID(id) {
				return errRoutePlanBadRequest
			}
		}
		for _, id := range req.Draft.Disabled {
			if !validRoutePlanID(id) {
				return errRoutePlanBadRequest
			}
		}
		for id, v := range req.Draft.SwitchAt {
			if !validRoutePlanID(id) || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
				return errRoutePlanBadRequest
			}
		}
	}
	return nil
}

func validRoutePlanID(id string) bool {
	if id == "" || len(id) > routePlanMaxIDLen {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.'
		if !ok {
			return false
		}
	}
	return true
}

// routePlanAccountMeta holds strictly privacy-safe account metadata plus
// internal-only comparison keys used to detect sameLoginAs.
type routePlanAccountMeta struct {
	handle              string
	label               string
	provider            string
	fingerprint         string
	configDirKey        string
	signedOut           bool
	limitActive         bool
	limitResets         *time.Time
	usedPercent         *float64
	usedPercentByFamily map[string]float64
	limitActiveByFamily map[string]bool
	limitResetsByFamily map[string]*time.Time
}

func antigravityBucketFamily(bucketKey string) string {
	switch {
	case strings.HasPrefix(bucketKey, "gemini-"):
		return "gemini"
	case strings.HasPrefix(bucketKey, "3p-"):
		return "3p"
	default:
		return ""
	}
}

func antigravityModelFamily(model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.Contains(m, "gemini"):
		return "gemini"
	case strings.Contains(m, "claude"), strings.Contains(m, "gpt"), strings.Contains(m, "oss"):
		return "3p"
	default:
		return ""
	}
}

func loadRoutePlanAccounts(accountsDir string, now time.Time) map[string]routePlanAccountMeta {
	out := map[string]routePlanAccountMeta{}
	dir, err := accountsDirectory(accountsDir)
	if err != nil {
		return out
	}
	f, err := accounts.Load(dir)
	if err != nil {
		return out
	}
	view := accounts.Project(f, now)
	qViews := accounts.QuotaViews(dir, f, os.Environ(), now)
	accounts.AttachQuota(&view, qViews)
	logins, _ := accounts.LoadLogins(dir)
	accounts.AttachLogins(&view, logins)
	attachLocalAccountStatus(&view, f, os.Environ(), now)
	return buildRoutePlanAccountMap(&f, view, qViews, logins, now)
}

func buildRoutePlanAccountMap(catalog *accounts.File, view accounts.View, qViews map[string]accounts.QuotaView, logins map[string]accounts.LoginEntry, now time.Time) map[string]routePlanAccountMeta {
	out := map[string]routePlanAccountMeta{}
	if catalog == nil {
		return out
	}
	cardByID := make(map[string]accounts.Card, len(view.Cards))
	for _, c := range view.Cards {
		cardByID[c.ID] = c
	}
	for _, e := range catalog.Entries {
		meta := routePlanAccountMeta{
			handle:       catalog.Handle(e.ID),
			label:        clip(e.Label, dockMaxText),
			provider:     e.Provider,
			fingerprint:  logins[e.ID].Last.Fingerprint,
			configDirKey: opaqueDirKey(e.Directory),
		}
		if c, ok := cardByID[e.ID]; ok && c.Auth.State == "reported_absent" {
			meta.signedOut = true
		}
		if qv, ok := qViews[e.ID]; ok && qv.State == "reported" {
			fresh := qv.Freshness != "stale" && qv.Freshness != "unavailable"
			if qv.Summary != nil && qv.Summary.State != "reported" {
				fresh = false
			}
			at := qv.ObservedAt
			if at == nil {
				at = qv.RetrievedAt
			}
			if at == nil || at.IsZero() || at.After(now) || now.Sub(*at) > config.DefaultProbeTTL {
				fresh = false
			}
			var highestUsed float64
			hasUsed := false
			considerWindow := func(bucketKey string, used float64, resetsAt *time.Time) {
				if resetsAt != nil && !resetsAt.After(now) {
					return
				}
				if math.IsNaN(used) || math.IsInf(used, 0) || used < 0 || used > 100 {
					return
				}
				if e.Provider == "antigravity" {
					fam := antigravityBucketFamily(bucketKey)
					if fam == "" {
						return
					}
					if fresh {
						if meta.usedPercentByFamily == nil {
							meta.usedPercentByFamily = map[string]float64{}
						}
						if cur, exists := meta.usedPercentByFamily[fam]; !exists || used > cur {
							meta.usedPercentByFamily[fam] = used
						}
					}
					if used >= 100 {
						if meta.limitActiveByFamily == nil {
							meta.limitActiveByFamily = map[string]bool{}
						}
						meta.limitActiveByFamily[fam] = true
						if resetsAt != nil {
							if meta.limitResetsByFamily == nil {
								meta.limitResetsByFamily = map[string]*time.Time{}
							}
							t := resetsAt.UTC()
							if prev := meta.limitResetsByFamily[fam]; prev == nil || t.Before(*prev) {
								cp := t
								meta.limitResetsByFamily[fam] = &cp
							}
						}
					}
					return
				}
				if fresh && (!hasUsed || used > highestUsed) {
					highestUsed = used
					hasUsed = true
				}
				if used >= 100 {
					meta.limitActive = true
					if resetsAt != nil {
						t := resetsAt.UTC()
						if meta.limitResets == nil || t.Before(*meta.limitResets) {
							cp := t
							meta.limitResets = &cp
						}
					}
				}
			}
			if qv.Details != nil {
				for _, b := range qv.Details.Buckets {
					for _, w := range b.Windows {
						considerWindow(b.Key, w.UsedPercent, w.ResetsAt)
					}
				}
			} else {
				for _, w := range qv.Windows {
					considerWindow("", float64(w.UsedPercent), w.ResetsAt)
				}
			}
			if hasUsed {
				cp := highestUsed
				meta.usedPercent = &cp
			}
		}
		out[e.ID] = meta
	}
	return out
}

func opaqueDirKey(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("looptender-routeplan-dir\x00" + filepath.Clean(dir)))
	return hex.EncodeToString(sum[:16])
}

func standardRoutesRevision(rs *config.Routes) string {
	if rs == nil {
		return ""
	}
	h := sha256.New()
	for _, rt := range rs.Routes {
		_, _ = io.WriteString(h, rt.ID+"\x00"+rt.Provider+"\x00"+rt.Model+"\x00"+rt.Effort+"\x00"+rt.Group+"\x00"+rt.Account+"\x00"+rt.Enter+"\x00"+strconv.FormatFloat(rt.SwitchAt, 'f', -1, 64)+"\x00")
		if rt.Disabled {
			_, _ = io.WriteString(h, "1\n")
		} else {
			_, _ = io.WriteString(h, "0\n")
		}
	}
	return "r-" + hex.EncodeToString(h.Sum(nil))[:12]
}

func loopRoutesRevision(fb *config.Fallbacks) string {
	if fb == nil {
		return ""
	}
	h := sha256.New()
	for _, c := range fb.Candidates {
		enter := routePlanTakeoverForAgent(c.Agent)
		_, _ = io.WriteString(h, c.ID+"\x00"+c.Provider+"\x00"+c.Agent.Model()+"\x00"+agentEffort(c.Agent)+"\x00"+c.Group+"\x00"+enter+"\x00"+strconv.FormatFloat(c.SwitchAt, 'f', -1, 64)+"\x00")
		if c.Disabled {
			_, _ = io.WriteString(h, "1\n")
		} else {
			_, _ = io.WriteString(h, "0\n")
		}
	}
	return "r-" + hex.EncodeToString(h.Sum(nil))[:12]
}

func routePlanTakeoverForEnter(enter string) string {
	switch enter {
	case config.EnterNewConversation:
		return routeplan.TakeoverNewThread
	case config.EnterHeadless:
		return routeplan.TakeoverHeadless
	default:
		return routeplan.TakeoverSameThread
	}
}

func routePlanTakeoverForAgent(a config.Agent) string {
	switch a.Adapter {
	case "bb":
		if a.BB != nil && a.BB.NewThread {
			return routeplan.TakeoverNewThread
		}
		return routeplan.TakeoverSameThread
	default:
		return routeplan.TakeoverHeadless
	}
}

func routePlanHostLabel(adapter string) string {
	switch adapter {
	case "bb":
		return "BB"
	case "claude", "codex":
		return "Headless"
	case "cursor":
		return grokBuildName
	case "process":
		return "Process"
	case "sessionpipe":
		return "Sessionpipe"
	default:
		return "Headless"
	}
}

func routePlanSafeErrorReason(errClass string) string {
	switch errClass {
	case "auth":
		return "signed out"
	case "rate_limit":
		return "usage limit"
	case "restricted", "refused":
		return "restricted"
	case "network":
		return "network error"
	case "overloaded":
		return "provider overloaded"
	case "model_unavailable":
		return "model unavailable"
	default:
		return "check failed"
	}
}

const routePlanProbeClockSlack = time.Minute

func routePlanProbeTTL(p config.ProbePolicy) time.Duration {
	if p.TTL.Duration > 0 {
		return p.TTL.Duration
	}
	return config.DefaultProbeTTL
}

func probeTimestampUsable(last *probe.Result, now time.Time) bool {
	if last == nil || last.At.IsZero() {
		return false
	}
	return !last.At.After(now.Add(routePlanProbeClockSlack))
}

func applyProbeToRung(r *routeplan.RungInput, last *probe.Result, now time.Time, ttl time.Duration) {
	if !probeTimestampUsable(last, now) {
		return
	}
	if ttl <= 0 {
		ttl = config.DefaultProbeTTL
	}
	at := last.At.UTC()
	fresh := now.Sub(at) <= ttl
	if last.OK {
		if !fresh {
			return
		}
		r.Probe = routeplan.ProbeState{Status: routeplan.ProbeOK, At: &at}
		return
	}
	switch last.ErrorClass {
	case "auth":
		r.Health = routeplan.HealthSignedOut
		r.Probe = routeplan.ProbeState{Status: routeplan.ProbeFailed, At: &at, Reason: "signed out"}
	case "restricted", "refused":
		r.Health = routeplan.HealthRestricted
		r.Probe = routeplan.ProbeState{Status: routeplan.ProbeFailed, At: &at, Reason: "restricted"}
	case "model_unavailable":
		r.Health = routeplan.HealthModelUnavailable
		r.Probe = routeplan.ProbeState{Status: routeplan.ProbeFailed, At: &at, Reason: "model unavailable"}
	case "rate_limit":
		if fresh {
			r.Probe = routeplan.ProbeState{Status: routeplan.ProbeOK, At: &at}
		}
		if last.ResetsAt != nil {
			if last.ResetsAt.After(now) {
				t := last.ResetsAt.UTC()
				r.Limit.Active = true
				r.Limit.ResetsAt = &t
				r.Limit.Source = routeplan.LimitSourceRecorded
			}
		} else if fresh {
			// Unknown reset time expires with the probe TTL so an old
			// rate-limit reading never freezes a route forever.
			r.Limit.Active = true
			r.Limit.Source = routeplan.LimitSourceRecorded
		}
	default:
		r.Probe = routeplan.ProbeState{Status: routeplan.ProbeFailed, At: &at, Reason: routePlanSafeErrorReason(last.ErrorClass)}
	}
}

func applyAccountMetaToRung(r *routeplan.RungInput, meta routePlanAccountMeta, ok bool) {
	if !ok {
		return
	}
	r.AccountHandle = meta.handle
	r.AccountLabel = meta.label
	r.LoginFingerprint = meta.fingerprint
	if meta.configDirKey != "" {
		r.ConfigDirKey = meta.configDirKey
	}
	if meta.signedOut && r.Health == routeplan.HealthOK {
		r.Health = routeplan.HealthSignedOut
	}
	if meta.provider == "antigravity" {
		fam := antigravityModelFamily(r.Model)
		if fam == "" {
			return
		}
		if meta.limitActiveByFamily[fam] {
			r.Limit.Active = true
			if resets := meta.limitResetsByFamily[fam]; resets != nil && (r.Limit.ResetsAt == nil || resets.Before(*r.Limit.ResetsAt)) {
				cp := *resets
				r.Limit.ResetsAt = &cp
			}
			if r.Limit.Source == "" {
				r.Limit.Source = routeplan.LimitSourceRecorded
			}
		}
		if used, exists := meta.usedPercentByFamily[fam]; exists {
			cp := used
			r.UsedPercent = &cp
		}
		return
	}
	if meta.limitActive {
		r.Limit.Active = true
		if meta.limitResets != nil && (r.Limit.ResetsAt == nil || meta.limitResets.Before(*r.Limit.ResetsAt)) {
			cp := *meta.limitResets
			r.Limit.ResetsAt = &cp
		}
		if r.Limit.Source == "" {
			r.Limit.Source = routeplan.LimitSourceRecorded
		}
	}
	if meta.usedPercent != nil {
		cp := *meta.usedPercent
		r.UsedPercent = &cp
	}
}

func (d *dockReader) routePlan(req routePlanRequest) (routeplan.PlanResult, error) {
	now := d.clock()
	accts := loadRoutePlanAccounts(d.accountsDir, now)

	var entries []registry.Entry
	if dir, err := registryDirectory(d.directory); err == nil {
		if f, err := registry.Load(dir); err == nil {
			entries = f.Entries
		}
	}

	var planIn routeplan.PlanInput
	if req.Scope == routeplan.ScopeLoop {
		var err error
		planIn, err = buildLoopRoutePlanInput(entries, req.Loop, accts, now)
		if err != nil {
			return routeplan.PlanResult{}, err
		}
	} else {
		hostIsChat := req.Host != "headless"
		planIn = buildStandardRoutePlanInput(entries, accts, now, hostIsChat)
	}

	if req.Draft != nil {
		rungs, budget, err := routeplan.ApplyDraft(planIn.Scope, planIn.Rungs, planIn.NewThreads, *req.Draft)
		if err != nil {
			return routeplan.PlanResult{}, errRoutePlanBadRequest
		}
		planIn.Rungs = rungs
		planIn.NewThreads = budget
		planIn.Draft = true
	}

	planIn.LimitedRanks = req.Limited
	planIn.LimitedIDs = req.LimitedIDs
	return routeplan.Plan(planIn), nil
}

func buildStandardRoutePlanInput(entries []registry.Entry, accts map[string]routePlanAccountMeta, now time.Time, hostIsChat bool) routeplan.PlanInput {
	in := routeplan.PlanInput{
		Scope:      routeplan.ScopeStandard,
		HostIsChat: hostIsChat,
		NewThreads: routeplan.NewThreadsBudget{Enabled: false, Max: config.DefaultMaxNewThreads, Used: 0},
		Now:        now,
	}

	var std *config.Routes
	if path, err := config.StandardRoutesPath(); err == nil {
		if loaded, err := config.LoadRoutes(path); err == nil {
			std = loaded
			in.Revision = standardRoutesRevision(loaded)
		}
	}

	runningByID := map[string]int{}
	latestProbe := map[string]*probe.Result{}
	anyNewThreads := false

	for _, e := range entries {
		cfg, ok := clientConfig(e)
		if !ok {
			continue
		}
		ctl, ctlErr := control.Load(e.StateDir)
		if ctlErr != nil && !errors.Is(ctlErr, os.ErrNotExist) {
			continue
		}
		arch, archErr := control.LoadArchive(e.StateDir)
		if archErr != nil || control.Archived(arch, ctl) {
			continue
		}
		if cfg.Loop.FollowsStandard() {
			in.Usage.Loops++
			if cfg.Loop.AllowsNewConversation() {
				anyNewThreads = true
			}
			if st, err := state.Load(e.StateDir); err == nil {
				if active := st.Target(); active != "" && active != state.Primary {
					runningByID[active]++
				}
			}
			if reg, err := health.Load(e.StateDir); err == nil {
				for id, ent := range reg.Candidates {
					if ent == nil || !probeTimestampUsable(ent.Last, now) {
						continue
					}
					if prev := latestProbe[id]; prev == nil || ent.Last.At.After(prev.At) {
						cp := *ent.Last
						latestProbe[id] = &cp
					}
				}
			}
		} else if cfg.Loop.Fallbacks != "" {
			in.Usage.Custom++
		}
	}

	if std == nil {
		return in
	}

	stdTTL := routePlanProbeTTL(std.Probe)
	hasNewConvRoute := false
	for _, rt := range std.Routes {
		takeover := routePlanTakeoverForEnter(rt.Enter)
		if takeover == routeplan.TakeoverNewThread {
			hasNewConvRoute = true
		}
		host := "BB"
		if takeover == routeplan.TakeoverHeadless {
			host = "Headless"
		}
		rung := routeplan.RungInput{
			ID:           rt.ID,
			Provider:     rt.Provider,
			Group:        rt.Group,
			Host:         host,
			Model:        rt.Model,
			Effort:       rt.Effort,
			Takeover:     takeover,
			Probe:        routeplan.ProbeState{Status: routeplan.ProbeNone},
			Health:       routeplan.HealthOK,
			ConfigDirKey: opaqueDirKey(rt.AccountDir),
			RunningLoops: runningByID[rt.ID],
			Disabled:     rt.Disabled,
			SwitchAt:     rt.SwitchAt,
		}
		if rt.Account != "" {
			if meta, ok := accts[rt.Account]; ok && meta.provider == rt.Provider {
				applyAccountMetaToRung(&rung, meta, true)
			}
		}
		if p, ok := latestProbe[rt.ID]; ok {
			applyProbeToRung(&rung, p, now, stdTTL)
		}
		in.Rungs = append(in.Rungs, rung)
	}

	if anyNewThreads || (hasNewConvRoute && in.Usage.Loops == 0) {
		in.NewThreads.Enabled = true
	}
	return in
}

func buildLoopRoutePlanInput(entries []registry.Entry, loopKey string, accts map[string]routePlanAccountMeta, now time.Time) (routeplan.PlanInput, error) {
	var matched *registry.Entry
	matches := 0
	for i := range entries {
		if dockKey(entries[i].ID) == loopKey {
			matched = &entries[i]
			matches++
		}
	}
	if matches != 1 || matched == nil {
		return routeplan.PlanInput{}, errRoutePlanNotFound
	}
	cfg, ok := clientConfig(*matched)
	if !ok {
		return routeplan.PlanInput{}, errRoutePlanNotFound
	}
	st, _ := state.Load(matched.StateDir)
	ctl, _ := control.Load(matched.StateDir)
	reg, _ := health.Load(matched.StateDir)

	maxNew := cfg.Loop.Limits.MaxNewThreads
	if maxNew <= 0 {
		maxNew = config.DefaultMaxNewThreads
	}
	budget := routeplan.NewThreadsBudget{
		Enabled: cfg.Loop.AllowsNewConversation(),
		Max:     maxNew,
		Used:    st.NewThreadsCreated,
	}
	if !st.LastNewThreadAt.IsZero() {
		next := st.LastNewThreadAt.UTC().Add(config.MinNewThreadInterval)
		if next.After(now) {
			budget.NextAllowedAt = &next
		}
	}

	activeTarget := st.Target()
	isRunning := ctl.Enabled && !ctl.Paused && !ctl.Stop && !ctl.Completed && !ctl.AwaitingUser

	primaryCand := cfg.Loop.PrimaryCandidate()
	_, primaryDir := accounts.RouteSelection(primaryCand.Agent)
	primaryRung := routeplan.RungInput{
		ID:           state.Primary,
		Provider:     primaryCand.Agent.Provider,
		Group:        primaryCand.Agent.Group,
		Host:         routePlanHostLabel(primaryCand.Agent.Adapter),
		Model:        primaryCand.Agent.Model(),
		Effort:       agentEffort(primaryCand.Agent),
		Takeover:     routePlanTakeoverForAgent(primaryCand.Agent),
		Probe:        routeplan.ProbeState{Status: routeplan.ProbeNone},
		Health:       routeplan.HealthOK,
		ConfigDirKey: opaqueDirKey(primaryDir),
		SwitchAt:     primaryCand.SwitchAt,
	}
	if isRunning && activeTarget == state.Primary {
		primaryRung.RunningLoops = 1
	}
	if primaryCand.Agent.Account != "" {
		if meta, ok := accts[primaryCand.Agent.Account]; ok && meta.provider == primaryCand.Agent.Provider {
			applyAccountMetaToRung(&primaryRung, meta, true)
		}
	}
	fb := currentRoutes(cfg)
	loopTTL := config.DefaultProbeTTL
	if fb != nil {
		loopTTL = routePlanProbeTTL(fb.Probe)
	}
	if reg != nil && reg.Candidates[state.Primary] != nil && reg.Candidates[state.Primary].Last != nil {
		applyProbeToRung(&primaryRung, reg.Candidates[state.Primary].Last, now, loopTTL)
	} else if !st.CheckedAt.IsZero() && !st.CheckedAt.After(now.Add(routePlanProbeClockSlack)) && (st.LastState == "active" || st.LastState == "idle") {
		at := st.CheckedAt.UTC()
		primaryRung.Probe = routeplan.ProbeState{Status: routeplan.ProbeOK, At: &at}
	}
	if st.DeclineHeldTarget == state.Primary {
		primaryRung.Health = routeplan.HealthRestricted
	}
	if !st.PrimaryResetsAt.IsZero() && st.PrimaryResetsAt.After(now) {
		t := st.PrimaryResetsAt.UTC()
		primaryRung.Limit = routeplan.LimitState{Active: true, ResetsAt: &t, Source: routeplan.LimitSourceRecorded}
	} else if activeTarget == state.Primary && !st.LimitResetsAt.IsZero() && st.LimitResetsAt.After(now) {
		t := st.LimitResetsAt.UTC()
		primaryRung.Limit = routeplan.LimitState{Active: true, ResetsAt: &t, Source: routeplan.LimitSourceRecorded}
	}

	rungs := []routeplan.RungInput{primaryRung}
	if fb != nil {
		for _, c := range fb.Candidates {
			if c.Agent.Adapter == "bb" && c.Agent.BB != nil && c.Agent.BB.NewThread {
				budget.Enabled = true
			}
			_, dir := accounts.RouteSelection(c.Agent)
			rung := routeplan.RungInput{
				ID:           c.ID,
				Provider:     c.Agent.Provider,
				Group:        c.Agent.Group,
				Host:         routePlanHostLabel(c.Agent.Adapter),
				Model:        c.Agent.Model(),
				Effort:       agentEffort(c.Agent),
				Takeover:     routePlanTakeoverForAgent(c.Agent),
				Probe:        routeplan.ProbeState{Status: routeplan.ProbeNone},
				Health:       routeplan.HealthOK,
				ConfigDirKey: opaqueDirKey(dir),
				Disabled:     c.Disabled,
				SwitchAt:     c.SwitchAt,
			}
			if isRunning && activeTarget == c.ID {
				rung.RunningLoops = 1
			}
			if c.Agent.Account != "" {
				if meta, ok := accts[c.Agent.Account]; ok && meta.provider == c.Agent.Provider {
					applyAccountMetaToRung(&rung, meta, true)
				}
			}
			if reg != nil && reg.Candidates[c.ID] != nil && reg.Candidates[c.ID].Last != nil {
				applyProbeToRung(&rung, reg.Candidates[c.ID].Last, now, loopTTL)
			}
			if st.DeclineHeldTarget == c.ID {
				rung.Health = routeplan.HealthRestricted
			}
			if activeTarget == c.ID && !st.LimitResetsAt.IsZero() && st.LimitResetsAt.After(now) {
				t := st.LimitResetsAt.UTC()
				rung.Limit = routeplan.LimitState{Active: true, ResetsAt: &t, Source: routeplan.LimitSourceRecorded}
			}
			rungs = append(rungs, rung)
		}
	}

	name := cfg.Loop.Name
	if dn := namingOf(cfg.Loop, "").DisplayName; dn != "" {
		name = dn
	}
	rev := ""
	if !cfg.Loop.FollowsStandard() {
		rev = loopRoutesRevision(fb)
	} else if path, err := config.StandardRoutesPath(); err == nil {
		if loaded, err := config.LoadRoutes(path); err == nil {
			rev = standardRoutesRevision(loaded)
		}
	}
	return routeplan.PlanInput{
		Scope:        routeplan.ScopeLoop,
		LoopKey:      loopKey,
		LoopName:     clip(name, dockMaxText),
		UsesStandard: cfg.Loop.FollowsStandard(),
		Revision:     rev,
		HostIsChat:   cfg.Loop.Adapter == "bb",
		NewThreads:   budget,
		Rungs:        rungs,
		Now:          now,
	}, nil
}

// dockStandardRouteLadder builds the read-only Standard Route Ladder summary
// for dockReport from the account data already loaded by dockReader.read.
func dockStandardRouteLadder(directory string, catalog *accounts.File, view accounts.View, qViews map[string]accounts.QuotaView, logins map[string]accounts.LoginEntry, now time.Time) *routeplan.PlanResult {
	var entries []registry.Entry
	if dir, err := registryDirectory(directory); err == nil {
		if f, err := registry.Load(dir); err == nil {
			entries = f.Entries
		}
	}
	accts := buildRoutePlanAccountMap(catalog, view, qViews, logins, now)
	in := buildStandardRoutePlanInput(entries, accts, now, true)
	res := routeplan.Plan(in)
	return &res
}
