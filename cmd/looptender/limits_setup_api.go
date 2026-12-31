package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
)

const (
	studioLimitsPrefix    = "api/v2/limits/"
	studioLimitsSetupPath = studioLimitsPrefix + "setup"
	limitsFormSetup       = "studio-limits"
	limitsFormCheck       = "studio-limits-check"
	limitsMaxBody         = 64 << 10
	limitsCheckAtOnce     = 4
)

type limitsConfirmation struct {
	Confirmation string `json:"confirmation"`
}

type limitsPrepared struct {
	SchemaVersion int           `json:"schemaVersion"`
	Confirmation  string        `json:"confirmation,omitempty"`
	ExpiresAt     *time.Time    `json:"expiresAt,omitempty"`
	Preview       limitsPreview `json:"preview"`
}

type limitsConfirmed struct {
	SchemaVersion int            `json:"schemaVersion"`
	Results       []limitsResult `json:"results"`
	Summary       string         `json:"summary"`
	Check         *limitsCheck   `json:"check,omitempty"`
}

type limitsCheck struct {
	SchemaVersion int        `json:"schemaVersion,omitempty"`
	Confirmation  string     `json:"confirmation,omitempty"`
	ExpiresAt     *time.Time `json:"expiresAt,omitempty"`
	Loops         []string   `json:"loops"`
	Requests      int        `json:"requests"`
	Text          string     `json:"text"`

	print string
}

func limitsError(w http.ResponseWriter, status int, code, text string) {
	studioAskJSON(w, status, map[string]string{"error": text, "code": code})
}

func limitsDecode(body io.Reader, v any) bool {
	raw, err := io.ReadAll(body)
	if err != nil {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(v) == nil && d.Decode(new(any)) == io.EOF
}

func (c *panelChanges) serveStudioLimits(w http.ResponseWriter, r *http.Request, rest, session string) {
	step := strings.TrimPrefix(rest, studioLimitsPrefix)
	if !slices.Contains([]string{"prepare", "confirm", "check/prepare", "check/confirm"}, step) || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	if !c.isPersonStudioSession(session) {
		http.Error(w, c.studioStrictPersonRefusal(session, "Only a person's local Studio session can change fallbacks or check them."), http.StatusForbidden)
		return
	}
	body := http.MaxBytesReader(w, r.Body, limitsMaxBody)
	if strings.HasSuffix(step, "prepare") {
		value, want := r.Header.Get(panelFormHeader), c.prepareValue(session)
		if len(value) != len(want) || subtle.ConstantTimeCompare([]byte(value), []byte(want)) != 1 {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		var req limitsSetupRequest
		if !limitsDecode(body, &req) {
			limitsError(w, http.StatusBadRequest, "not_understood", "This list could not be read. Nothing was changed. Reload the page, then try again.")
			return
		}
		if step == "prepare" {
			c.prepareLimits(w, session, req)
		} else {
			c.prepareLimitsCheck(w, session, req.Loops)
		}
		return
	}
	var in limitsConfirmation
	if !limitsDecode(body, &in) {
		limitsError(w, http.StatusBadRequest, "not_understood", "This confirmation could not be read. Nothing was changed. Review again.")
		return
	}
	key := map[string]string{"confirm": limitsFormSetup, "check/confirm": limitsFormCheck}[step]
	f, ok := c.take(in.Confirmation)
	if !ok || f.session != session || f.key != key || f.studioLimits == nil || !c.now().Before(f.expires) {
		limitsError(w, http.StatusConflict, "expired", "This review expired or was already used. Review again; nothing was changed.")
		return
	}
	if step == "confirm" {
		c.confirmLimits(w, f.studioLimits)
	} else {
		c.confirmLimitsCheck(w, f.studioLimits)
	}
}

func (c *panelChanges) keepLimits(session, key string, review *limitsReview) (string, *time.Time, bool) {
	value, err := panelRandom(32)
	if err != nil {
		return "", nil, false
	}
	expires := c.now().UTC().Add(panelHoldFormTTL)
	c.keep(value, panelForm{session: session, key: key, expires: expires, studioLimits: review})
	return value, &expires, true
}

func (c *panelChanges) prepareLimits(w http.ResponseWriter, session string, req limitsSetupRequest) {
	accountsDir := usageWatchAccountsDir
	if c.reader != nil {
		accountsDir = c.reader.accountsDir
	}
	review, err := newLimitsSetup(c.registry, accountsDir, c.caller, req, c.now().UTC()).review("studio")
	if err != nil {
		limitsError(w, http.StatusUnprocessableEntity, "refused", err.Error()+" Nothing was changed.")
		return
	}
	out := limitsPrepared{SchemaVersion: 1, Preview: review.preview()}
	if out.Preview.Can {
		var ok bool
		if out.Confirmation, out.ExpiresAt, ok = c.keepLimits(session, limitsFormSetup, review); !ok {
			limitsError(w, http.StatusServiceUnavailable, "unavailable", "A review could not be created. Nothing was changed. Try again.")
			return
		}
	}
	studioAskJSON(w, http.StatusOK, out)
}

func (c *panelChanges) confirmLimits(w http.ResponseWriter, review *limitsReview) {
	dir, err := registryDirectory(c.registry)
	if err != nil {
		limitsError(w, http.StatusServiceUnavailable, "unavailable", "The list of coordinators cannot be read. Nothing was changed. Check it with looptender registry list, then try again.")
		return
	}
	held, err := lock.AcquireNamed(dir, registry.LockName)
	if err != nil {
		limitsError(w, http.StatusConflict, "busy", "The list of coordinators is changing. Nothing was changed; try again in a moment.")
		return
	}
	results, ok := review.save("studio")
	_ = held.Release()
	if !ok {
		limitsError(w, http.StatusConflict, "changed", "Something changed since this review. Nothing was changed; review again.")
		return
	}
	if c.reader != nil {
		c.reader.forget()
	}
	out := limitsConfirmed{SchemaVersion: 1, Results: results, Summary: limitsResultSummary(results)}
	if check := limitsCheckOf(c.registry, review.check); check.Requests > 0 {
		out.Check = &check
	}
	studioAskJSON(w, http.StatusOK, out)
}

type limitsCheckLoop struct {
	entry registry.Entry
	title string
	cfg   *config.Config
	steps []config.Candidate
}

func limitsCheckLoops(registryDir string, keys []string) []limitsCheckLoop {
	var out []limitsCheckLoop
	for _, key := range keys {
		entry, ok := panelRouteEntry(registryDir, key)
		if !ok {
			continue
		}
		cfg, ok := clientConfig(entry)
		if !ok {
			out = append(out, limitsCheckLoop{entry: entry, title: entry.Loop})
			continue
		}
		x := limitsCheckLoop{entry: entry, title: namingForConfig(cfg).DisplayName, cfg: cfg}
		if cfg.FallbackSet != nil {
			for _, step := range cfg.FallbackSet.Candidates {
				if !step.Disabled && step.BillingBasis() != billing.Metered {
					x.steps = append(x.steps, step)
				}
			}
		}
		out = append(out, x)
	}
	return out
}

func limitsCheckPrint(loops []limitsCheckLoop) string {
	h := sha256.New()
	for _, x := range loops {
		if len(x.steps) > 0 {
			steps, _ := json.Marshal(x.steps)
			fmt.Fprintf(h, "%s\x00%s\x00", x.entry.ID, steps)
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func limitsCheckOf(registryDir string, keys []string) limitsCheck {
	out := limitsCheck{Loops: []string{}}
	provider, loops := "", limitsCheckLoops(registryDir, keys)
	for _, x := range loops {
		if len(x.steps) > 0 {
			out.Loops, out.Requests = append(out.Loops, dockKey(x.entry.ID)), out.Requests+len(x.steps)
			provider = studioProviderName(x.steps[0].Provider)
		}
	}
	out.print = limitsCheckPrint(loops)
	out.Text = fmt.Sprintf("Sends %d small real requests, one for each step. It uses a little of those accounts' usage.", out.Requests)
	if out.Requests == 1 {
		out.Text = "Sends 1 small real request to " + provider + ". It uses a little of that account's usage."
	}
	return out
}

func (c *panelChanges) prepareLimitsCheck(w http.ResponseWriter, session string, loops []string) {
	out := limitsCheckOf(c.registry, loops)
	if out.Requests == 0 {
		limitsError(w, http.StatusUnprocessableEntity, "refused", "There is no step to check. Nothing was sent.")
		return
	}
	var ok bool
	if out.Confirmation, out.ExpiresAt, ok = c.keepLimits(session, limitsFormCheck, &limitsReview{check: out.Loops, sent: out.print}); !ok {
		limitsError(w, http.StatusServiceUnavailable, "unavailable", "A review could not be created. Nothing was sent. Try again.")
		return
	}
	out.SchemaVersion = 1
	studioAskJSON(w, http.StatusOK, out)
}

func (c *panelChanges) confirmLimitsCheck(w http.ResponseWriter, review *limitsReview) {
	loops := limitsCheckLoops(c.registry, review.check)
	if limitsCheckPrint(loops) != review.sent {
		limitsError(w, http.StatusConflict, "changed", "The steps changed since this review. Nothing was sent; review the check again.")
		return
	}
	longest := time.Duration(0)
	for _, x := range loops {
		if x.cfg != nil && x.cfg.FallbackSet != nil {
			longest = max(longest, time.Duration(len(x.steps))*(x.cfg.FallbackSet.Probe.Timeout.Duration+10*time.Second))
		}
	}
	rounds := time.Duration((len(loops) + limitsCheckAtOnce - 1) / limitsCheckAtOnce)
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(rounds*longest + 30*time.Second))
	results := make([]limitsResult, len(loops))
	var wait sync.WaitGroup
	slots := make(chan struct{}, limitsCheckAtOnce)
	for i, x := range loops {
		wait.Add(1)
		go func() {
			defer wait.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			results[i] = limitsRunCheck(c.ctx, x)
		}()
	}
	wait.Wait()
	if c.reader != nil {
		c.reader.forget()
	}
	studioAskJSON(w, http.StatusOK, map[string]any{"schemaVersion": 1, "results": results})
}

func limitsRunCheck(ctx context.Context, x limitsCheckLoop) limitsResult {
	out := limitsResult{Key: dockKey(x.entry.ID), Title: x.title, Outcome: limitsUnknown, Text: "Its configuration cannot be read, so nothing was checked. Check it with looptender doctor, then try again."}
	if x.cfg == nil || x.cfg.FallbackSet == nil {
		return out
	}
	started := time.Now()
	code := fallbacksCheck(env{ctx: ctx, stdout: io.Discard, stderr: io.Discard}, x.cfg, started, "", true, false, false)
	if code == exitSkipped {
		out.Text = "Another check of it is running. Nothing was sent; try again in a moment."
		return out
	}
	reg, err := health.Load(x.cfg.Loop.StateDir)
	if err != nil {
		out.Text = "The results could not be read."
		return out
	}
	var failed []string
	for i, step := range x.cfg.FallbackSet.Candidates {
		if !slices.ContainsFunc(x.steps, func(c config.Candidate) bool { return c.ID == step.ID }) {
			continue
		}
		e := reg.Candidates[step.ID]
		if e == nil || e.Last == nil || e.Last.At.Before(started.Add(-time.Second)) {
			out.Text = "Not every step was checked. Look at it before checking again."
			return out
		}
		if !e.Last.OK {
			failed = append(failed, fmt.Sprintf("Step %d, %s: %s.", i+1, limitsAgentWords(step.Agent), limitsProblem(e.Last.ErrorClass)))
		}
	}
	if len(failed) > 0 {
		out.Outcome, out.Text = "failed", strings.Join(failed, " ")
		return out
	}
	out.Outcome, out.Text = "passed", "Every step answered."
	return out
}
