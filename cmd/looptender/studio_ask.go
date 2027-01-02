package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/ask"
)

const (
	studioAskPath     = "api/v2/ask"
	studioAskPrefix   = "api/v2/ask/"
	studioAskMaxBody  = 16 << 10
	studioAskKeepOpen = 25 * time.Second
	studioAskRefusal  = "refused: Ask answers a person's own Studio session on this device only"
)

var studioAskEngines = ask.Engines{"claude-code": ask.Claude{}}

var studioAskModels = map[string][]string{
	"claude-code": {"claude-haiku-5-5", "claude-sonnet-5-5", "claude-sonnet-5-6", "claude-fable-5-2", "claude-opus-5-5", "claude-opus-5-6"},
}

var studioAskSuggested = map[string]ask.Route{
	"claude-code": {Model: "claude-haiku-5-5", Effort: "low"},
}

type studioAsk struct {
	svc         *ask.Service
	accountsDir string
	resolve     ask.AccountResolver
}

type studioAskReader struct{ api *studioAPI }

func (r studioAskReader) Snapshot(ctx context.Context) (json.RawMessage, error) {
	return r.api.snapshot(ctx)
}
func (r studioAskReader) Records(ctx context.Context) ask.Records {
	var out ask.Records
	if ctx.Err() != nil || r.api == nil {
		return out
	}
	if r.api.schedules != nil {
		if doc, err := r.api.schedules.build(false); err == nil {
			for _, item := range doc.Schedules {
				out.Schedules = append(out.Schedules, ask.CatalogSchedule{ID: item.ID, Name: item.Name, Enabled: item.Enabled})
			}
		}
	}
	if doc, err := r.api.buildRoutes(false); err == nil {
		out.SendAllowances = map[string]int64{}
		out.Steps = map[string][]ask.CatalogStep{}
		for _, loop := range doc.Loops {
			if loop.Mode == "own" && !loop.ListUnreadable && slices.Contains(loop.Can, "off") && slices.Contains(loop.Can, "on") {
				steps := []ask.CatalogStep{}
				for _, row := range loop.Routes {
					if row.NotInList || row.Model == "" {
						continue
					}
					label := strings.TrimSpace(row.ProviderName + " " + row.Model)
					if row.Effort != "" {
						label += " (" + row.Effort + ")"
					}
					steps = append(steps, ask.CatalogStep{Rank: row.Rank, Model: row.Model, Label: label, Names: []string{row.Model, row.ProviderName + " " + row.Model}, Disabled: row.Disabled})
				}
				out.Steps[loop.Key] = steps
			}
			if sa := loop.SendAllowance; sa != nil && !sa.Unreadable && slices.Contains(loop.Can, panelSendAllowanceAction) {
				out.SendAllowances[loop.Key] = sa.Max
			}
		}
	}
	if r.api.reader != nil && menuLoginOffered() {
		st := readMenuLoginState(panelClientsDir(r.api.reader.panelDir))
		out.StartAtLogin = st.Problem == "" && st.StartAtLogin
	}
	return out
}

func (r studioAskReader) LimitsPlan(ctx context.Context) (json.RawMessage, error) {
	d := r.api.reader
	p, err := buildLimitsPlan(ctx, limitsPlanOptions{directory: d.directory, accountsDir: d.accountsDir, routerDir: d.routerDir, now: d.clock(), staleAfter: d.staleAfter})
	if err != nil {
		return nil, err
	}
	return json.Marshal(p)
}
func (r studioAskReader) MemoryIndex(ctx context.Context) (json.RawMessage, error) {
	return r.api.memory.MemoryIndex(ctx)
}
func (r studioAskReader) MemoryRecall(ctx context.Context, q string) (json.RawMessage, error) {
	return r.api.memory.MemoryRecall(ctx, q)
}
func (r studioAskReader) MemoryDue(ctx context.Context) (json.RawMessage, error) {
	return r.api.memory.MemoryDue(ctx)
}
func (r studioAskReader) MemoryDecisions(ctx context.Context) (json.RawMessage, error) {
	return r.api.memory.MemoryDecisions(ctx)
}
func (r studioAskReader) MemoryRecord(ctx context.Context, id string) (json.RawMessage, error) {
	return r.api.memory.MemoryRecord(ctx, id)
}

func newStudioAsk(api *studioAPI, accountsDir, panelDir string, now func() time.Time) *studioAsk {
	if panelDir == "" {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	a := &studioAsk{accountsDir: accountsDir}
	a.resolve = a.account
	a.svc = ask.NewService(ask.AskDir(filepath.Dir(panelDir)), studioAskEngines, studioAskReader{api: api}, a.resolve, exe, now)
	a.svc.WithSetup(newLimitsAsk(api, now).plan)
	a.svc.Prune()
	return a
}

func (a *studioAsk) catalog() (accounts.File, error) {
	dir, err := accountsDirectory(a.accountsDir)
	if err != nil {
		return accounts.File{}, err
	}
	return accounts.Load(dir)
}

func (a *studioAsk) account(id string) (ask.Account, error) {
	f, err := a.catalog()
	if err != nil {
		return ask.Account{}, err
	}
	e := accounts.Find(&f, id)
	if e == nil {
		return ask.Account{}, errors.New("no such account")
	}
	return studioAskAccount(*e, os.Environ()), nil
}

type studioAskInfo struct {
	State string `json:"state"`
	Route string `json:"route,omitempty"`
}

func (a *studioAsk) info(person bool) *studioAskInfo {
	if a == nil || !person {
		return nil
	}
	st := a.svc.Status()
	return &studioAskInfo{State: st.State, Route: st.Route}
}

func studioAskPerson(h *panelHandler, session string) bool {
	if h.terminal != nil {
		return h.terminal.caller == "" && h.studio != nil && h.studio.ask != nil && h.state.personSession(session)
	}
	return h.changes != nil && h.changes.isPersonCaller() && h.state.personSession(session)
}

func isStudioAskPath(rest string) bool {
	return rest == studioAskPath || strings.HasPrefix(rest, studioAskPrefix)
}

func studioAskJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func studioAskError(w http.ResponseWriter, status int, text string) {
	studioAskJSON(w, status, map[string]string{"error": text})
}

func studioAskRefusalText(h *panelHandler, session string) string {
	if h != nil && h.terminal != nil {
		return studioAskRefusal + "; " + h.terminal.askRefusal()
	}
	if reason := studioNonPersonReason(h, session); reason != "" {
		return studioAskRefusal + "; " + reason
	}
	if h == nil || h.changes == nil {
		return studioAskRefusal + "; this panel is read-only; open Studio from a plain terminal or relaunch LooptenderMenu from Finder"
	}
	return studioAskRefusal
}

func (a *studioAsk) serveGet(w http.ResponseWriter, r *http.Request, h *panelHandler, rest, session string) {
	if a == nil && h.terminal == nil {
		http.NotFound(w, r)
		return
	}
	if !studioAskPerson(h, session) {
		http.Error(w, studioAskRefusalText(h, session), http.StatusForbidden)
		return
	}
	tail := strings.TrimPrefix(strings.TrimPrefix(rest, studioAskPath), "/")
	switch {
	case tail == "" || tail == "status":
		studioAskJSON(w, http.StatusOK, a.svc.Status())
	case tail == "settings":
		a.serveSettings(w, r, h)
	case strings.HasSuffix(tail, "/events"):
		a.serveEvents(w, r, strings.TrimSuffix(tail, "/events"))
	default:
		c, err := a.svc.Conversation(tail)
		if err != nil {
			studioAskError(w, http.StatusNotFound, "no such conversation")
			return
		}
		studioAskJSON(w, http.StatusOK, c)
	}
}

type studioAskChoice struct {
	Account   string   `json:"account"`
	Label     string   `json:"label"`
	Provider  string   `json:"provider"`
	Supported bool     `json:"supported"`
	Models    []string `json:"models"`
	Weekly    *float64 `json:"weeklyRemainingPercent,omitempty"`
}

type studioAskSettings struct {
	Config    ask.Config        `json:"config"`
	Choices   []studioAskChoice `json:"choices"`
	Suggested *ask.Route        `json:"suggested,omitempty"`
	Status    ask.Status        `json:"status"`
}

func (a *studioAsk) serveSettings(w http.ResponseWriter, r *http.Request, h *panelHandler) {
	cfg, err := a.svc.Config()
	if err != nil {
		studioAskError(w, http.StatusConflict, err.Error())
		return
	}
	f, err := a.catalog()
	if err != nil {
		studioAskError(w, http.StatusInternalServerError, "the accounts list could not be read, so Ask cannot offer an account; check Accounts")
		return
	}
	out := studioAskSettings{Config: cfg, Choices: []studioAskChoice{}, Status: a.svc.Status()}
	weekly := map[string]*float64{}
	if body, err := h.studio.snapshot(r.Context()); err == nil {
		weekly = studioWeeklyRoom(body)
	}
	for _, e := range f.Entries {
		_, ok := studioAskEngines.For(e.Provider)
		c := studioAskChoice{Account: e.ID, Label: e.Label, Provider: e.Provider, Supported: ok, Models: studioAskModels[e.Provider], Weekly: weekly[e.ID]}
		if c.Models == nil {
			c.Models = []string{}
		}
		out.Choices = append(out.Choices, c)
	}
	out.Suggested = studioAskSuggestion(out.Choices)
	studioAskJSON(w, http.StatusOK, out)
}

var studioModelWeek = map[string]bool{"Opus week": true, "Sonnet week": true, "Apps week": true, "Other week": true}

func studioWeeklyRoom(snapshot []byte) map[string]*float64 {
	var snap studioSnapshot
	out := map[string]*float64{}
	if json.Unmarshal(snapshot, &snap) != nil {
		return out
	}
	for _, acct := range snap.Accounts.Items {
		for _, win := range acct.Windows {
			if acct.ID != "" && win.RemainingPercent != nil && win.Kind == "weekly" && !studioModelWeek[win.Name] {
				v := *win.RemainingPercent
				if cur := out[acct.ID]; cur == nil || v < *cur {
					out[acct.ID] = &v
				}
			}
		}
	}
	return out
}

func studioAskSuggestion(choices []studioAskChoice) *ask.Route {
	var best *studioAskChoice
	for i := range choices {
		c := &choices[i]
		if !c.Supported {
			continue
		}
		if best == nil || (c.Weekly != nil && (best.Weekly == nil || *c.Weekly > *best.Weekly)) {
			best = c
		}
	}
	if best == nil {
		return nil
	}
	r := studioAskSuggested[best.Provider]
	r.Account = best.Account
	return &r
}

func (a *studioAsk) serveEvents(w http.ResponseWriter, r *http.Request, conv string) {
	if !ask.ValidID(conv) {
		studioAskError(w, http.StatusNotFound, "no such conversation")
		return
	}
	events, cancel := a.svc.Subscribe(conv)
	defer cancel()
	c, err := a.svc.Conversation(conv)
	if err != nil {
		studioAskError(w, http.StatusNotFound, "no such conversation")
		return
	}
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	send := func(kind string, v any) bool {
		body, _ := json.Marshal(v)
		_ = rc.SetWriteDeadline(time.Now().Add(2 * studioAskKeepOpen))
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, body); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !send("conversation", c) {
		return
	}
	alive := time.NewTicker(studioAskKeepOpen)
	defer alive.Stop()
	timeout := time.NewTimer(ask.MaxRoutes*time.Duration(ask.DefaultSeconds)*time.Second + time.Minute)
	defer timeout.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-timeout.C:
			return
		case ev := <-events:
			if !send(ev.Kind, ev.Exchange) {
				return
			}
		case <-alive.C:
			_ = rc.SetWriteDeadline(time.Now().Add(2 * studioAskKeepOpen))
			if _, err := io.WriteString(w, ": keep-alive\n\n"); err != nil || rc.Flush() != nil {
				return
			}
		}
	}
}

type studioAskRequest struct {
	Question     string      `json:"question"`
	Conversation string      `json:"conversation"`
	Larger       string      `json:"larger"`
	Ticked       []string    `json:"ticked"`
	Config       *ask.Config `json:"config"`
	Exchange     string      `json:"exchange"`
	Outcome      string      `json:"outcome"`
}

func (a *studioAsk) servePost(w http.ResponseWriter, r *http.Request, h *panelHandler, rest, session string) {
	if a == nil {
		http.NotFound(w, r)
		return
	}
	if !studioAskPerson(h, session) {
		http.Error(w, studioAskRefusalText(h, session), http.StatusForbidden)
		return
	}
	form := ""
	if h.terminal != nil {
		form = h.terminal.formValue(session)
	} else {
		form = h.changes.prepareValue(session)
	}
	if r.Header.Get(panelFormHeader) != form {
		http.Error(w, studioAskRefusal, http.StatusForbidden)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, studioAskMaxBody+1))
	if err != nil || len(body) > studioAskMaxBody {
		studioAskError(w, http.StatusBadRequest, "request too large")
		return
	}
	var req studioAskRequest
	d := json.NewDecoder(strings.NewReader(string(body)))
	d.DisallowUnknownFields()
	if len(body) > 0 && d.Decode(&req) != nil {
		studioAskError(w, http.StatusBadRequest, "unreadable request")
		return
	}
	tail := strings.TrimPrefix(strings.TrimPrefix(rest, studioAskPath), "/")
	switch {
	case tail == "":
		conv, ex, err := a.svc.AskTicked(req.Question, req.Conversation, req.Larger, req.Ticked)
		if err != nil {
			studioAskJSON(w, studioAskStatus(err), map[string]string{"error": err.Error()})
			return
		}
		studioAskJSON(w, http.StatusAccepted, map[string]string{"conversation": conv, "exchange": ex})
	case tail == "clear":
		n, err := a.svc.Clear()
		if err != nil {
			studioAskError(w, http.StatusInternalServerError, "history could not be cleared")
			return
		}
		studioAskJSON(w, http.StatusOK, map[string]int{"removed": n})
	case tail == "settings":
		if req.Config == nil {
			studioAskError(w, http.StatusBadRequest, "no settings")
			return
		}
		cfg := *req.Config
		if cfg.Routes == nil {
			cfg.Routes = []ask.Route{}
		}
		for _, rt := range cfg.Routes {
			acct, err := a.resolve(rt.Account)
			if err != nil {
				studioAskError(w, http.StatusBadRequest, "a route names an account that is not configured")
				return
			}
			if _, ok := studioAskEngines.For(acct.Provider); !ok {
				studioAskError(w, http.StatusBadRequest, "Ask cannot answer on "+acct.Label+" yet")
				return
			}
		}
		if err := a.svc.SetConfig(cfg); err != nil {
			studioAskError(w, http.StatusBadRequest, err.Error())
			return
		}
		studioAskJSON(w, http.StatusOK, a.svc.Status())
	case strings.HasSuffix(tail, "/outcome"):
		ex, err := a.svc.RecordPrepared(strings.TrimSuffix(tail, "/outcome"), req.Exchange, req.Outcome)
		switch {
		case errors.Is(err, ask.ErrNoSuchThread):
			studioAskError(w, http.StatusNotFound, "no such answer")
		case errors.Is(err, ask.ErrPreparedOutcome), errors.Is(err, ask.ErrNothingPrepared):
			studioAskError(w, http.StatusBadRequest, err.Error())
		case err != nil:
			studioAskError(w, http.StatusInternalServerError, "the outcome could not be saved")
		default:
			studioAskJSON(w, http.StatusOK, map[string]any{"exchange": ex.ID, "prepared": ex.Prepared})
		}
	case strings.HasSuffix(tail, "/stop"):
		if err := a.svc.Stop(strings.TrimSuffix(tail, "/stop")); err != nil {
			studioAskError(w, http.StatusConflict, err.Error())
			return
		}
		studioAskJSON(w, http.StatusOK, map[string]string{"stopped": "requested"})
	default:
		http.NotFound(w, r)
	}
}

func studioAskStatus(err error) int {
	switch {
	case errors.Is(err, ask.ErrBusy), errors.Is(err, ask.ErrDailyCap):
		return http.StatusTooManyRequests
	case errors.Is(err, ask.ErrOff), errors.Is(err, ask.ErrUsageUnreadable):
		return http.StatusConflict
	case errors.Is(err, ask.ErrNoSuchThread):
		return http.StatusNotFound
	default:
		return http.StatusBadRequest
	}
}
