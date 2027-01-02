package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/routeplan"
	"github.com/looptender/looptender/internal/state"
)

const (
	studioRoutesPath        = "api/v2/routes"
	studioRoutesPreviewPath = "api/v2/routes/preview"
	studioRoutesPrefix      = "api/v2/routes/"
	studioRoutesMaxLoops    = 200
)

var (
	errStudioRoutesUnread = errors.New("routes were not read")
	studioRouteActions    = map[string]bool{
		"ladder":             true,
		"add":                true,
		"move":               true,
		"off":                true,
		"on":                 true,
		"remove":             true,
		"follow_standard":    true,
		"own":                true,
		"set_send_allowance": true,
		"timing_off":         true,
		"timing_on":          true,
		"set_timing_reserve": true,
	}
)

type studioTimingSwitch struct {
	State   string             `json:"state"`
	Off     bool               `json:"off"`
	Can     []string           `json:"can"`
	History []timingChangeView `json:"history"`
}

type studioStandardRoute struct {
	Rank         int      `json:"rank"`
	ID           string   `json:"id,omitempty"`
	Provider     string   `json:"provider"`
	ProviderName string   `json:"providerName"`
	Model        string   `json:"model"`
	Effort       string   `json:"effort,omitempty"`
	Group        string   `json:"group,omitempty"`
	Enter        string   `json:"enter"`
	Account      string   `json:"account,omitempty"`
	AccountLabel string   `json:"accountLabel,omitempty"`
	ProbeModel   string   `json:"probeModel,omitempty"`
	SwitchAt     *float64 `json:"switchAt,omitempty"`
	Disabled     bool     `json:"disabled"`
	StartsLane   *bool    `json:"startsLane,omitempty"`
}

type studioStandardRoutes struct {
	State             string                `json:"state"`
	Revision          string                `json:"revision,omitempty"`
	Problem           string                `json:"problem,omitempty"`
	DefaultRouteOrder bool                  `json:"defaultRouteOrder"`
	Redundancy        *redundancyView       `json:"redundancy,omitempty"`
	Routes            []studioStandardRoute `json:"routes"`
	Followers         []string              `json:"followers"`
	Can               []string              `json:"can"`
	CanReason         string                `json:"canReason,omitempty"`
}

type studioLoopRouteRow struct {
	Rank         int         `json:"rank"`
	ID           string      `json:"id,omitempty"`
	Provider     string      `json:"provider"`
	ProviderName string      `json:"providerName"`
	Model        string      `json:"model,omitempty"`
	Effort       string      `json:"effort,omitempty"`
	Group        string      `json:"group,omitempty"`
	Enter        string      `json:"enter"`
	Source       string      `json:"source"`
	SwitchAt     *float64    `json:"switchAt,omitempty"`
	Current      bool        `json:"current"`
	NotInList    bool        `json:"notInList,omitempty"`
	Disabled     bool        `json:"disabled"`
	Healthy      bool        `json:"healthy"`
	LastCheck    *routeCheck `json:"lastCheck,omitempty"`
	StartsLane   *bool       `json:"startsLane,omitempty"`
}

type studioSendAllowance struct {
	Configured       bool       `json:"configured"`
	Used             int64      `json:"used"`
	Max              int64      `json:"max,omitempty"`
	Remaining        int64      `json:"remaining,omitempty"`
	Unreadable       bool       `json:"unreadable,omitempty"`
	Reserve          int64      `json:"reserve,omitempty"`
	HoldingIdleWakes bool       `json:"holdingIdleWakes,omitempty"`
	Renewals         int64      `json:"renewals,omitempty"`
	RenewedBy        string     `json:"renewedBy,omitempty"`
	RenewedAt        *time.Time `json:"renewedAt,omitempty"`
	Lifetime         int64      `json:"lifetime,omitempty"`
}

type studioLoopRoutes struct {
	Key                   string               `json:"key"`
	Name                  string               `json:"name"`
	Mode                  string               `json:"mode"`
	Revision              string               `json:"revision,omitempty"`
	Problem               string               `json:"problem,omitempty"`
	ListUnreadable        bool                 `json:"listUnreadable,omitempty"`
	Handoff               string               `json:"handoff"`
	AllowsNewConversation bool                 `json:"allowsNewConversation"`
	Current               string               `json:"current,omitempty"`
	First                 *studioLoopRouteRow  `json:"first,omitempty"`
	Routes                []studioLoopRouteRow `json:"routes"`
	Skipped               []skippedRoute       `json:"skipped"`
	Redundancy            *health.Summary      `json:"redundancy,omitempty"`
	Warnings              []string             `json:"warnings"`
	SendAllowance         *studioSendAllowance `json:"sendAllowance,omitempty"`
	Timing                *dockTimingView      `json:"timing,omitempty"`
	Can                   []string             `json:"can"`
	CanReason             string               `json:"canReason,omitempty"`
	AddReason             string               `json:"addReason,omitempty"`
}

type studioRoutes struct {
	SchemaVersion      int                     `json:"schemaVersion"`
	ReadAt             time.Time               `json:"readAt"`
	Identifiers        bool                    `json:"identifiers"`
	TimingSwitch       studioTimingSwitch      `json:"timingSwitch"`
	Standard           studioStandardRoutes    `json:"standard"`
	AddAccounts        []studioRouteAddAccount `json:"addAccounts"`
	AddAccountsOmitted int                     `json:"addAccountsOmitted,omitempty"`
	AddEfforts         []studioRouteAddEfforts `json:"addEfforts,omitempty"`
	Loops              []studioLoopRoutes      `json:"loops"`
	Omitted            int                     `json:"omitted"`
}

type studioRoutesPreview struct {
	SchemaVersion int                  `json:"schemaVersion"`
	ReadAt        time.Time            `json:"readAt"`
	Identifiers   bool                 `json:"identifiers"`
	Plan          routeplan.PlanResult `json:"plan"`
}

type studioRouteActionRequest struct {
	Action           string             `json:"action"`
	Loop             string             `json:"loop,omitempty"`
	ID               string             `json:"id,omitempty"`
	To               int                `json:"to,omitempty"`
	Order            []string           `json:"order,omitempty"`
	Disabled         []string           `json:"disabled,omitempty"`
	SwitchAt         map[string]float64 `json:"switchAt,omitempty"`
	ExpectedRevision string             `json:"expectedRevision,omitempty"`
	Allowance        *int64             `json:"allowance,omitempty"`
	LowerOnly        bool               `json:"lowerOnly,omitempty"`
	Rank             int                `json:"rank,omitempty"`
	Reserve          *int64             `json:"reserve,omitempty"`
	Account          string             `json:"account,omitempty"`
	Model            string             `json:"model,omitempty"`
	Effort           string             `json:"effort,omitempty"`
	Limit            string             `json:"limit,omitempty"`
	Behavior         string             `json:"behavior,omitempty"`
	NewConversation  bool               `json:"newConversation,omitempty"`
	At               int                `json:"at,omitempty"`
	supplied         map[string]bool
}

type panelStudioRouteReview struct {
	action           string
	loopKey          string
	route            *panelRouteReview
	allowance        *panelSendAllowanceReview
	timing           *panelTimingReview
	expectedRevision string
}

func studioTimingChangesOrEmpty(in []timingChangeView) []timingChangeView {
	if len(in) == 0 {
		return []timingChangeView{}
	}
	return in
}

func redactHealthSummary(in *health.Summary, identifiers bool) *health.Summary {
	if in == nil || identifiers {
		return in
	}
	cp := *in
	cp.Healthy = []string{}
	cp.Eligible = []string{}
	return &cp
}

func redactRoutePlan(res routeplan.PlanResult, identifiers bool) routeplan.PlanResult {
	if identifiers {
		return res
	}
	out := res
	if len(res.Ladder) > 0 {
		out.Ladder = make([]routeplan.Rung, len(res.Ladder))
		for i, r := range res.Ladder {
			r.ID = ""
			r.AccountHandle = ""
			r.Group = ""
			r.SameLoginAs = ""
			out.Ladder[i] = r
		}
	}
	if res.Simulation != nil {
		sim := *res.Simulation
		sim.LimitedIDs = []string{}
		sim.WinnerID = ""
		if len(res.Simulation.Steps) > 0 {
			sim.Steps = make([]routeplan.SimStep, len(res.Simulation.Steps))
			for i, st := range res.Simulation.Steps {
				st.From = ""
				st.To = ""
				sim.Steps[i] = st
			}
		}
		out.Simulation = &sim
	}
	return out
}

func studioRoutesAccountLabels(accountsDir string) (map[string]string, bool) {
	labels := map[string]string{}
	dir, err := accountsDirectory(accountsDir)
	if err != nil {
		return labels, false
	}
	if f, err := accounts.Load(dir); err == nil {
		for _, a := range f.Entries {
			labels[a.ID] = studioAccountLabel(a.Label, a.Provider)
		}
	}
	defaultOrder := false
	if routing, err := accounts.LoadRouting(dir); err == nil {
		defaultOrder = routing.DefaultRouteOrder
	}
	return labels, defaultOrder
}

func studioRoutesSwitchAtPtr(v float64) *float64 {
	if v <= 0 {
		return nil
	}
	cp := v
	return &cp
}

func studioLoopSendAllowance(cfg *config.Config) *studioSendAllowance {
	maxSends := cfg.Loop.Limits.MaxSends
	used, err := state.LoadSends(cfg.Loop.StateDir)
	if err != nil {
		return &studioSendAllowance{
			Configured: maxSends > 0,
			Max:        maxSends,
			Unreadable: true,
		}
	}
	sa := &studioSendAllowance{
		Configured: maxSends > 0,
		Used:       used,
		Max:        maxSends,
	}
	if maxSends > 0 {
		sa.Remaining = max(int64(0), maxSends-used)
		sa.Reserve = decide.SendReserve(maxSends)
		sa.HoldingIdleWakes = holdingIdleWakes(cfg.Loop.StateDir)
		if w := describeSendWindow(cfg.Loop.StateDir, used); w != nil && w.Error == "" {
			sa.Renewals, sa.RenewedBy, sa.RenewedAt, sa.Lifetime = w.Number, w.Cause, w.OpenedAt, *w.Lifetime
		}
	}
	return sa
}

func holdingIdleWakes(stateDir string) bool {
	st, err := state.Load(stateDir)
	return err == nil && st.LastCheck != nil && decide.WithheldForReserve(st.LastCheck.Reason)
}

func (s *studioAPI) buildRoutes(identifiers bool) (studioRoutes, error) {
	if s == nil || s.reader == nil {
		return studioRoutes{}, errStudioRoutesUnread
	}
	now := s.reader.clock().UTC()
	var sw config.TimingSwitch
	swErr := error(config.ErrTimingSwitchUnreadable)
	if path, err := config.TimingSwitchPath(); err == nil {
		sw, swErr = config.LoadTimingSwitch(path)
	}
	swState := timingSwitchState(sw, swErr)
	var swHistory []timingChangeView
	if swErr == nil {
		swHistory = studioTimingChangesOrEmpty(timingChangesOf(sw.History, nil, timingChangeLimit))
	} else {
		swHistory = []timingChangeView{}
	}
	swCan := []string{panelTimingOff}
	if swState == "off" {
		swCan = []string{panelTimingOn}
	}
	acctLabels, defaultOrder := studioRoutesAccountLabels(s.reader.accountsDir)

	stdView := standardList()
	stdOut := studioStandardRoutes{
		State:             stdView.State,
		Problem:           stdView.Problem,
		DefaultRouteOrder: defaultOrder,
		Redundancy:        stdView.Redundancy,
		Routes:            []studioStandardRoute{},
		Followers:         []string{},
		Can:               append([]string{}, stdView.Can...),
		CanReason:         stdView.CanReason,
	}
	var stdLoaded *config.Routes
	if path, err := config.StandardRoutesPath(); err == nil {
		if loaded, err := config.LoadRoutes(path); err == nil {
			stdLoaded = loaded
			stdOut.Revision = standardRoutesRevision(loaded)
		}
	}
	if stdOut.State == "ok" && len(stdView.Routes) > 0 && !slices.Contains(stdOut.Can, "ladder") && stdOut.CanReason == "" {
		stdOut.Can = append(stdOut.Can, "ladder")
	}
	successorRoutes, successorErr := studioWorkLoadStandardRoutes(s.reader.accountsDir)
	for i, rt := range stdView.Routes {
		row := studioStandardRoute{
			Rank:         i + 1,
			Provider:     rt.Provider,
			ProviderName: studioProviderName(rt.Provider),
			Model:        rt.Model,
			Effort:       rt.Effort,
			Enter:        rt.Enter,
			Disabled:     rt.Disabled,
		}
		if successorErr == nil {
			row.StartsLane = studioStandardRouteStartsLane(successorRoutes, rt.ID)
		}
		if stdLoaded != nil && i < len(stdLoaded.Routes) {
			raw := stdLoaded.Routes[i]
			row.SwitchAt = studioRoutesSwitchAtPtr(raw.SwitchAt)
			if raw.Account != "" {
				if lbl, ok := acctLabels[raw.Account]; ok {
					row.AccountLabel = lbl
				}
				if identifiers {
					row.Account = raw.Account
				}
			}
		}
		if identifiers {
			row.ID = rt.ID
			row.Group = rt.Group
			row.ProbeModel = rt.ProbeModel
		}
		stdOut.Routes = append(stdOut.Routes, row)
	}

	out := studioRoutes{
		SchemaVersion: studioSchemaVersion,
		ReadAt:        now,
		Identifiers:   identifiers,
		TimingSwitch: studioTimingSwitch{
			State:   swState,
			Off:     swErr == nil && sw.Off,
			Can:     swCan,
			History: swHistory,
		},
		Standard: stdOut,
		Loops:    []studioLoopRoutes{},
	}
	out.AddAccounts, out.AddAccountsOmitted = studioRouteAddAccounts(s.reader.accountsDir, identifiers)
	out.AddEfforts = studioRouteAddEffortsFor(out.AddAccounts, func(provider string) []bbModel {
		if !identifiers {
			return nil
		}
		return s.addModels.known(provider, now)
	})

	dir, err := registryDirectory(s.reader.directory)
	if err != nil {
		return out, nil
	}
	regFile, err := registry.Load(dir)
	if err != nil {
		return out, nil
	}
	for _, entry := range regFile.Entries {
		key := dockKey(entry.ID)
		lv := loopRoutes(routeLoopRef{path: entry.ConfigPath, name: entry.Loop}, now)
		if lv.List == config.RoutesStandard {
			out.Standard.Followers = append(out.Standard.Followers, key)
		}
		if len(out.Loops) >= studioRoutesMaxLoops {
			out.Omitted++
			continue
		}
		mode := lv.List
		if mode != config.RoutesStandard && mode != "own" {
			mode = "none"
		}
		loopOut := studioLoopRoutes{
			Key:                   key,
			Name:                  lv.Loop,
			Mode:                  mode,
			Problem:               lv.Problem,
			ListUnreadable:        lv.ListUnreadable,
			Handoff:               lv.Handoff,
			AllowsNewConversation: lv.AllowsNewConversation,
			Routes:                []studioLoopRouteRow{},
			Skipped:               []skippedRoute{},
			Redundancy:            redactHealthSummary(lv.Redundancy, identifiers),
			Warnings:              []string{},
			Can:                   append([]string{}, lv.Can...),
			CanReason:             lv.CanReason,
		}
		if identifiers {
			loopOut.Current = lv.Current
			loopOut.Skipped = append(loopOut.Skipped, lv.Skipped...)
			loopOut.Warnings = append(loopOut.Warnings, lv.Warnings...)
		} else {
			for _, sk := range lv.Skipped {
				loopOut.Skipped = append(loopOut.Skipped, skippedRoute{Reason: sk.Reason})
			}
			for _, warn := range lv.Warnings {
				if !strings.Contains(warn, "route \"") {
					loopOut.Warnings = append(loopOut.Warnings, warn)
				}
			}
		}

		cfg, cfgErr := config.Load(entry.ConfigPath)
		successorCfg, successorKnown := clientConfig(entry)
		var fb *config.Fallbacks
		if cfgErr == nil {
			if cfg.Loop.FollowsStandard() {
				loopOut.Revision = stdOut.Revision
			} else if cur := currentRoutes(cfg); cur != nil {
				fb = cur
				loopOut.Revision = loopRoutesRevision(cur)
			}
			loopOut.SendAllowance = studioLoopSendAllowance(cfg)
			reg, _ := health.Load(cfg.Loop.StateDir)
			if tv := dockTimingOf(cfg, reg, sw, swErr, now); tv != nil {
				tv.Changes = studioTimingChangesOrEmpty(tv.Changes)
				loopOut.Timing = tv
			}
			if !slices.Contains(loopOut.Can, panelSendAllowanceAction) {
				loopOut.Can = append(loopOut.Can, panelSendAllowanceAction)
			}
			if cfg.Loop.Timing != nil && !slices.Contains(loopOut.Can, panelTimingReserve) {
				loopOut.Can = append(loopOut.Can, panelTimingReserve)
			}
			if mode == "own" && fb != nil && len(fb.Candidates) > 0 && !slices.Contains(loopOut.Can, "ladder") {
				loopOut.Can = append(loopOut.Can, "ladder")
			}
			if loopOut.AddReason = studioLoopAddReason(cfg); loopOut.AddReason == "" {
				loopOut.Can = append(loopOut.Can, "add")
			}
		} else {
			loopOut.AddReason = studioAddReasonUnreadable
		}

		if lv.First != nil {
			firstRow := studioLoopRouteRow{
				Rank:         1,
				Provider:     lv.First.Provider,
				ProviderName: studioProviderName(lv.First.Provider),
				Model:        lv.First.Model,
				Effort:       lv.First.Effort,
				Enter:        lv.First.Enter,
				Source:       lv.First.Source,
				Current:      lv.First.Current,
				Healthy:      lv.First.Healthy,
			}
			if cfgErr == nil {
				firstRow.SwitchAt = studioRoutesSwitchAtPtr(cfg.Loop.SwitchAt)
			}
			if successorKnown {
				firstRow.StartsLane = studioLoopRouteStartsLane(successorCfg, s.reader.accountsDir, lv.First.ID)
			}
			if identifiers {
				firstRow.ID = lv.First.ID
				firstRow.Group = lv.First.Group
			}
			loopOut.First = &firstRow
		}

		switchAtByID := map[string]float64{}
		if fb != nil {
			for _, cand := range fb.Candidates {
				switchAtByID[cand.ID] = cand.SwitchAt
			}
		} else if stdLoaded != nil && mode == config.RoutesStandard {
			for _, rt := range stdLoaded.Routes {
				switchAtByID[rt.ID] = rt.SwitchAt
			}
		}
		for i, r := range lv.Routes {
			row := studioLoopRouteRow{
				Rank:         i + 2,
				Provider:     r.Provider,
				ProviderName: studioProviderName(r.Provider),
				Model:        r.Model,
				Effort:       r.Effort,
				Enter:        r.Enter,
				Source:       r.Source,
				SwitchAt:     studioRoutesSwitchAtPtr(switchAtByID[r.ID]),
				Current:      r.Current,
				NotInList:    r.NotInList,
				Disabled:     r.Disabled,
				Healthy:      r.Healthy,
				LastCheck:    r.LastCheck,
			}
			if successorKnown {
				row.StartsLane = studioLoopRouteStartsLane(successorCfg, s.reader.accountsDir, r.ID)
			}
			if identifiers {
				row.ID = r.ID
				row.Group = r.Group
			}
			loopOut.Routes = append(loopOut.Routes, row)
		}
		out.Loops = append(out.Loops, loopOut)
	}
	return out, nil
}

func (s *studioAPI) routesBody(ctx context.Context, identifiers bool) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	doc, err := s.buildRoutes(identifiers)
	if err != nil {
		return nil, err
	}
	return json.Marshal(doc)
}

func (s *studioAPI) serveRoutes(w http.ResponseWriter, r *http.Request, allowIdentifiers bool) bool {
	identifiers := allowIdentifiers && r.URL.Query().Get("identifiers") == "1"
	body, err := s.routesBody(r.Context(), identifiers)
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return true
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodHead {
		return true
	}
	_, _ = w.Write(body)
	return true
}

func parseStudioRoutePreviewQuery(r *http.Request, allowIdentifiers bool) (routePlanRequest, bool, error) {
	q := r.URL.Query()
	for k := range q {
		if !slices.Contains([]string{"scope", "ladder", "loop", "limited", "host", "identifiers"}, k) {
			return routePlanRequest{}, false, errRoutePlanBadRequest
		}
	}
	identifiers := allowIdentifiers && q.Get("identifiers") == "1"
	req := routePlanRequest{
		Scope: strings.TrimSpace(q.Get("scope")),
		Loop:  strings.TrimSpace(q.Get("loop")),
		Host:  strings.TrimSpace(q.Get("host")),
	}
	if ladder := strings.TrimSpace(q.Get("ladder")); ladder != "" {
		if ladder != routeplan.ScopeStandard {
			return routePlanRequest{}, false, errRoutePlanBadRequest
		}
		if req.Scope == "" {
			req.Scope = routeplan.ScopeStandard
		}
	}
	if rawLim := strings.TrimSpace(q.Get("limited")); rawLim != "" {
		parts := strings.Split(rawLim, ",")
		if len(parts) > routePlanMaxLimited {
			return routePlanRequest{}, false, errRoutePlanBadRequest
		}
		for _, part := range parts {
			tok := strings.TrimSpace(part)
			if tok == "" || len(tok) > routePlanMaxIDLen {
				return routePlanRequest{}, false, errRoutePlanBadRequest
			}
			if rank, err := strconv.Atoi(tok); err == nil {
				if rank < 1 || rank > config.MaxStandardRoutes {
					return routePlanRequest{}, false, errRoutePlanBadRequest
				}
				req.Limited = append(req.Limited, rank)
			} else {
				if !validRoutePlanID(tok) {
					return routePlanRequest{}, false, errRoutePlanBadRequest
				}
				req.LimitedIDs = append(req.LimitedIDs, tok)
			}
		}
	}
	if err := validateRoutePlanRequest(&req); err != nil {
		return routePlanRequest{}, false, err
	}
	return req, identifiers, nil
}

func (s *studioAPI) serveRoutesPreview(w http.ResponseWriter, r *http.Request, allowIdentifiers bool) bool {
	req, identifiers, err := parseStudioRoutePreviewQuery(r, allowIdentifiers)
	if err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return true
	}
	if s == nil || s.reader == nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return true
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
		return true
	}
	doc := studioRoutesPreview{
		SchemaVersion: studioSchemaVersion,
		ReadAt:        s.reader.clock().UTC(),
		Identifiers:   identifiers,
		Plan:          redactRoutePlan(res, identifiers),
	}
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(doc); err != nil || buf.Len() > routePlanMaxResponse {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return true
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodHead {
		return true
	}
	_, _ = w.Write(buf.Bytes())
	return true
}

func decodeStudioRouteRequest(body io.Reader, prepare bool) (studioRouteActionRequest, bool) {
	raw, err := io.ReadAll(body)
	if err != nil || len(raw) == 0 {
		return studioRouteActionRequest{}, false
	}
	allowed := []string{"action", "loop", "id", "to", "order", "disabled", "switchAt", "expectedRevision", "allowance", "lowerOnly", "rank", "reserve", "account", "model", "effort", "limit", "behavior", "newConversation", "at"}
	if !strictJSONObjectKeys(raw, allowed, nil) {
		return studioRouteActionRequest{}, false
	}
	var seenMap map[string]json.RawMessage
	if json.Unmarshal(raw, &seenMap) != nil {
		return studioRouteActionRequest{}, false
	}
	seen := make(map[string]bool, len(seenMap))
	for k := range seenMap {
		seen[k] = true
	}
	var req studioRouteActionRequest
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF {
		return studioRouteActionRequest{}, false
	}
	if !studioRouteActions[req.Action] {
		return studioRouteActionRequest{}, false
	}
	if req.Loop != "" && !panelKeyPattern.MatchString(req.Loop) {
		return studioRouteActionRequest{}, false
	}
	if len(req.Order) > config.MaxStandardRoutes+1 || len(req.Disabled) > config.MaxStandardRoutes+1 || len(req.SwitchAt) > config.MaxStandardRoutes+1 || len(req.ExpectedRevision) > 64 {
		return studioRouteActionRequest{}, false
	}
	if !prepare {
		for k := range seen {
			if k != "action" && k != "loop" {
				return studioRouteActionRequest{}, false
			}
		}
		req.supplied = seen
		return req, true
	}
	switch req.Action {
	case "ladder":
		if !seen["order"] {
			return studioRouteActionRequest{}, false
		}
		for k := range seen {
			if !slices.Contains([]string{"action", "loop", "order", "disabled", "switchAt", "expectedRevision"}, k) {
				return studioRouteActionRequest{}, false
			}
		}
		for _, id := range req.Order {
			if !validRoutePlanID(id) {
				return studioRouteActionRequest{}, false
			}
		}
		for _, id := range req.Disabled {
			if !validRoutePlanID(id) {
				return studioRouteActionRequest{}, false
			}
		}
		for id, v := range req.SwitchAt {
			if !validRoutePlanID(id) || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
				return studioRouteActionRequest{}, false
			}
		}
	case "add":
		if !seen["account"] || !seen["model"] || !seen["limit"] || !seen["behavior"] || req.At < 0 || len(req.Account) > 64 || len(req.Model) > 128 || len(req.Effort) > 64 || len(req.Limit) > 128 {
			return studioRouteActionRequest{}, false
		}
		for k := range seen {
			if !slices.Contains([]string{"action", "loop", "account", "model", "effort", "limit", "behavior", "newConversation", "at"}, k) {
				return studioRouteActionRequest{}, false
			}
		}
	case "move":
		if !seen["id"] || !seen["to"] || !validRoutePlanID(req.ID) || req.To < 1 {
			return studioRouteActionRequest{}, false
		}
		for k := range seen {
			if !slices.Contains([]string{"action", "loop", "id", "to"}, k) {
				return studioRouteActionRequest{}, false
			}
		}
	case "off", "on", "remove":
		if seen["rank"] {
			if req.Action == "remove" || req.Loop == "" || req.Rank < 2 || req.Rank > config.MaxStandardRoutes+1 || req.Model == "" || len(req.Model) > 128 {
				return studioRouteActionRequest{}, false
			}
			for k := range seen {
				if !slices.Contains([]string{"action", "loop", "rank", "model"}, k) {
					return studioRouteActionRequest{}, false
				}
			}
			break
		}
		if !seen["id"] || !validRoutePlanID(req.ID) {
			return studioRouteActionRequest{}, false
		}
		for k := range seen {
			if !slices.Contains([]string{"action", "loop", "id"}, k) {
				return studioRouteActionRequest{}, false
			}
		}
	case "follow_standard", "own":
		if req.Loop == "" {
			return studioRouteActionRequest{}, false
		}
		for k := range seen {
			if k != "action" && k != "loop" {
				return studioRouteActionRequest{}, false
			}
		}
	case panelSendAllowanceAction:
		if req.Loop == "" || req.Allowance == nil || *req.Allowance <= 0 {
			return studioRouteActionRequest{}, false
		}
		for k := range seen {
			if !slices.Contains([]string{"action", "loop", "allowance", "lowerOnly"}, k) {
				return studioRouteActionRequest{}, false
			}
		}
		if seen["lowerOnly"] && !req.LowerOnly {
			return studioRouteActionRequest{}, false
		}
	case panelTimingOff, panelTimingOn:
		if req.Loop != "" {
			return studioRouteActionRequest{}, false
		}
		for k := range seen {
			if k != "action" {
				return studioRouteActionRequest{}, false
			}
		}
	case panelTimingReserve:
		if req.Loop == "" || req.Reserve == nil || *req.Reserve < 0 || *req.Reserve > 99 {
			return studioRouteActionRequest{}, false
		}
		for k := range seen {
			if !slices.Contains([]string{"action", "loop", "reserve"}, k) {
				return studioRouteActionRequest{}, false
			}
		}
	}
	req.supplied = seen
	return req, true
}

func (c *panelChanges) serveStudioRoutes(w http.ResponseWriter, r *http.Request, rest, session string) {
	step := strings.TrimPrefix(rest, studioRoutesPrefix)
	if (step != "prepare" && step != "confirm") || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	if !c.isPersonStudioSession(session) {
		http.Error(w, c.studioStrictPersonRefusal(session, "Only a person's local Studio session can change routes, thresholds, send allowance, or timing."), http.StatusForbidden)
		return
	}
	if step == "prepare" {
		value, want := r.Header.Get(panelFormHeader), c.prepareValue(session)
		if len(value) != len(want) || subtle.ConstantTimeCompare([]byte(value), []byte(want)) != 1 {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
	}
	req, ok := decodeStudioRouteRequest(http.MaxBytesReader(w, r.Body, panelMaxBody), step == "prepare")
	if !ok {
		http.Error(w, "refused", http.StatusBadRequest)
		return
	}
	var reply panelChangeReply
	status := http.StatusOK
	if step == "prepare" {
		reply, status = c.prepareStudioRoute(session, req)
		if status == http.StatusNotFound {
			http.Error(w, "No such loop.", http.StatusNotFound)
			return
		}
	} else {
		reply, status = c.confirmStudioRoute(session, req, r.Header.Get(panelFormHeader))
	}
	reply.SchemaVersion = studioSchemaVersion
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if status != http.StatusOK {
		w.WriteHeader(status)
	}
	_ = json.NewEncoder(w).Encode(reply)
}

func studioRouteRefused(text string) panelChangeReply {
	return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: text}}
}

func studioRouteReviewAgain(text string) panelChangeReply {
	return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: text, Retry: true}}
}

func (c *panelChanges) prepareStudioRoute(session string, req studioRouteActionRequest) (panelChangeReply, int) {
	now := c.now().UTC()
	switch req.Action {
	case panelSendAllowanceAction:
		if _, _, _, ok := panelEntry(c.registry, req.Loop); !ok {
			return panelChangeReply{}, http.StatusNotFound
		}
		review, err := c.sendAllowanceChange(req.Loop, *req.Allowance, nil)
		if err != nil {
			return studioRouteRefused("This send allowance cannot be edited here. Check the loop's configuration and send records. Nothing was changed."), http.StatusOK
		}
		if review.current == *req.Allowance {
			return panelChangeReply{Result: &panelResult{Outcome: "unchanged", Text: "The send allowance is already " + strconv.FormatInt(*req.Allowance, 10) + ". Nothing was changed."}}, http.StatusOK
		}
		if req.LowerOnly && review.current != 0 && *req.Allowance > review.current {
			return studioRouteRefused("The send allowance is now " + strconv.FormatInt(review.current, 10) + ", so " + strconv.FormatInt(*req.Allowance, 10) + " would raise it. Ask only lowers a send allowance; raise it on the Routes page. Nothing was changed."), http.StatusOK
		}
		value, err := panelRandom(32)
		if err != nil {
			return studioRouteRefused("A review could not be created. Nothing was changed."), http.StatusOK
		}
		expires := now.Add(panelHoldFormTTL)
		c.keep(value, panelForm{
			session: session,
			key:     "studio-routes",
			action:  req.Action,
			loop:    req.Loop,
			expires: expires,
			studioRoutes: &panelStudioRouteReview{
				action:    req.Action,
				loopKey:   req.Loop,
				allowance: review,
			},
		})
		current := strconv.FormatInt(review.current, 10)
		if review.current == 0 {
			current = "unlimited"
		}
		remaining := max(int64(0), *req.Allowance-review.used)
		return panelChangeReply{Preview: &panelPreview{
			Action:    req.Action,
			Key:       req.Loop,
			Title:     "Change send allowance for " + review.entry.Loop + "?",
			Confirm:   "Save send allowance",
			Form:      value,
			ExpiresAt: expires,
			Lines: []dockText{
				txt("Current allowance: " + current + ". Proposed allowance: " + strconv.FormatInt(*req.Allowance, 10) + "."),
				txt("Counted attempts: " + strconv.FormatInt(review.used, 10) + ". Remaining under the proposed allowance: " + strconv.FormatInt(remaining, 10) + "."),
				txt("Existing holds stay in place. This does not resume the loop or reset counted attempts."),
			},
		}}, http.StatusOK

	case panelTimingOff, panelTimingOn:
		off := req.Action == panelTimingOff
		who := c.timingWho(session)
		r, ref := reviewTimingSwitch(off, who, true)
		if ref != nil {
			return studioRouteRefused("The timing switch cannot be changed here: " + strings.TrimPrefix(ref.text, "timing on: ") + "."), http.StatusOK
		}
		if r.out.Outcome == "unchanged" {
			return panelChangeReply{Result: &panelResult{
				Outcome: "unchanged",
				Text:    map[bool]string{true: "Timing is already off on this device. Nothing was changed.", false: "Timing is already on on this device. Nothing was changed."}[off],
			}}, http.StatusOK
		}
		value, err := panelRandom(32)
		if err != nil {
			return studioRouteRefused("A review could not be created. Nothing was changed."), http.StatusOK
		}
		expires := now.Add(panelHoldFormTTL)
		c.keep(value, panelForm{
			session: session,
			key:     "studio-routes",
			action:  req.Action,
			expires: expires,
			studioRoutes: &panelStudioRouteReview{
				action: req.Action,
				timing: &panelTimingReview{who: who, sw: r},
			},
		})
		title, confirm := "Turn timing on on this device?", "Turn timing on"
		lines := []dockText{
			txt("Timing: off → on, for every loop on this device."),
			txt("From each loop's next check, loops whose own timing is on probe and step again as configured, within their reserve."),
		}
		if off {
			title, confirm = "Turn timing off on this device?", "Turn timing off"
			lines = []dockText{
				txt("Timing: " + r.out.Switch + " → off, for every loop on this device."),
				txt("From each loop's next check: no timing probe and no step. Each loop's own timing setting is kept."),
			}
		}
		return panelChangeReply{Preview: &panelPreview{
			Action:    req.Action,
			Key:       "device",
			Title:     title,
			Confirm:   confirm,
			Form:      value,
			ExpiresAt: expires,
			Lines:     lines,
		}}, http.StatusOK

	case panelTimingReserve:
		entry, _, _, ok := panelEntry(c.registry, req.Loop)
		if !ok {
			return panelChangeReply{}, http.StatusNotFound
		}
		cfg, ok := clientConfig(entry)
		if !ok {
			return studioRouteRefused("This loop's configuration cannot be read. Nothing was changed."), http.StatusOK
		}
		who := c.timingWho(session)
		r, ref := reviewTimingReserve(cfg, float64(*req.Reserve)/100, true)
		if ref != nil {
			if cfg.Loop.Timing == nil {
				return studioRouteRefused("This loop has no timing section, so it has no reserve. Nothing was changed."), http.StatusOK
			}
			return studioRouteRefused("This reserve cannot be changed here. Nothing was changed."), http.StatusOK
		}
		if r.out.Outcome == "unchanged" {
			return panelChangeReply{Result: &panelResult{
				Outcome: "unchanged",
				Text:    "The reserve is already " + config.ReservePercent(r.out.After) + ". Nothing was changed.",
			}}, http.StatusOK
		}
		value, err := panelRandom(32)
		if err != nil {
			return studioRouteRefused("A review could not be created. Nothing was changed."), http.StatusOK
		}
		expires := now.Add(panelHoldFormTTL)
		c.keep(value, panelForm{
			session: session,
			key:     "studio-routes",
			action:  req.Action,
			loop:    req.Loop,
			expires: expires,
			studioRoutes: &panelStudioRouteReview{
				action:  req.Action,
				loopKey: req.Loop,
				timing:  &panelTimingReview{entry: entry, who: who, reserve: r},
			},
		})
		return panelChangeReply{Preview: &panelPreview{
			Action:    req.Action,
			Key:       req.Loop,
			Title:     "Change the timing reserve for " + entry.Loop + "?",
			Confirm:   "Save reserve",
			Form:      value,
			ExpiresAt: expires,
			Lines: []dockText{
				txt("Reserve: " + config.ReservePercent(r.out.Before) + " → " + config.ReservePercent(r.out.After) + " of each named window."),
				txt("Only loop.timing.reserve changes in the configuration file. A running daemon uses it after its next configuration reload."),
			},
		}}, http.StatusOK

	case "add":
		return c.prepareStudioRouteAdd(session, req, now)

	default:
		if req.Rank > 0 {
			entry, ok := panelRouteEntry(c.registry, req.Loop)
			if !ok {
				return panelChangeReply{}, http.StatusNotFound
			}
			lv := loopRoutes(routeLoopRef{path: entry.ConfigPath, name: entry.Loop}, now)
			at := req.Rank - 2
			if lv.List != "own" || lv.ListUnreadable || at >= len(lv.Routes) || lv.Routes[at].Model != req.Model || !validRoutePlanID(lv.Routes[at].ID) {
				return studioRouteReviewAgain("That step is not where it was in this loop's own list. Look at the list and ask again; nothing was changed."), http.StatusOK
			}
			req.ID = lv.Routes[at].ID
		}
		return c.prepareStudioRouteEdit(session, req, now)
	}
}

func (c *panelChanges) prepareStudioRouteEdit(session string, req studioRouteActionRequest, now time.Time) (panelChangeReply, int) {
	review := &panelRouteReview{}
	base := routeChangeRequest{
		op:       req.Action,
		id:       req.ID,
		to:       req.To,
		caller:   c.caller,
		source:   "studio",
		registry: c.registry,
		now:      now,
	}
	targetLabel := "the standard route list"
	previewKey := "standard"
	if req.Loop != "" {
		entry, ok := panelRouteEntry(c.registry, req.Loop)
		if !ok {
			return panelChangeReply{}, http.StatusNotFound
		}
		review.loopKey = req.Loop
		review.entry = &entry
		base.loop = entry.Loop
		targetLabel = entry.Loop
		previewKey = req.Loop
	}
	if req.Action == "ladder" {
		orderSet := make(map[string]bool, len(req.Order))
		for _, id := range req.Order {
			orderSet[id] = true
		}
		if req.supplied["switchAt"] {
			sw := make(map[string]float64, len(req.SwitchAt))
			for id, v := range req.SwitchAt {
				if !orderSet[id] {
					return studioRouteRefused("Every switchAt route ID must appear in the route order. Nothing was changed."), http.StatusOK
				}
				sw[id] = v
			}
			base.switchAt = sw
		}
		if req.ExpectedRevision != "" {
			curRev, revOK := c.currentRouteRevision(req.Loop)
			if !revOK || curRev != req.ExpectedRevision {
				return panelChangeReply{Result: &panelResult{
					Outcome: "conflict",
					Text:    "Routes changed elsewhere. Reload and review again; nothing was changed.",
					Retry:   true,
				}}, http.StatusConflict
			}
			review.expectedRevision = req.ExpectedRevision
		}
		base.order = append([]string{}, req.Order...)
		base.disabled = append([]string{}, req.Disabled...)
	}
	review.requests = []routeChangeRequest{base}
	out, _ := panelRouteChange(base, false)
	if out.Outcome == "unchanged" {
		return panelChangeReply{Result: &panelResult{Outcome: "unchanged", Text: "Routes already match the requested arrangement. Nothing was changed."}}, http.StatusOK
	}
	if out.Outcome != "preview" {
		reason := "The route change could not be prepared. Nothing was changed."
		if out.Refusal != nil && out.Refusal.Code != "" {
			reason = "The route change was refused (" + out.Refusal.Code + "). Review the current list before trying again."
		}
		return studioRouteRefused(reason), http.StatusOK
	}
	review.requests[0].expect = out.Expect
	value, err := panelRandom(32)
	if err != nil {
		return studioRouteRefused("A review could not be created. Nothing was changed."), http.StatusOK
	}
	expires := now.Add(panelHoldFormTTL)
	c.keep(value, panelForm{
		session: session,
		key:     "studio-routes",
		action:  req.Action,
		loop:    req.Loop,
		expires: expires,
		studioRoutes: &panelStudioRouteReview{
			action:           req.Action,
			loopKey:          req.Loop,
			route:            review,
			expectedRevision: review.expectedRevision,
		},
	})
	title := fmt.Sprintf("Update routes for %s?", targetLabel)
	confirm := "Save route change"
	lines := []dockText{
		txt(fmt.Sprintf("Action: %s on %s.", req.Action, targetLabel)),
	}
	if len(out.Before) > 0 || len(out.After) > 0 {
		lines = append(lines, txt("Order: "+strings.Join(out.Before, " → ")+" → "+strings.Join(out.After, " → ")+"."))
	}
	for _, w := range out.Warnings {
		lines = append(lines, caveat(w))
	}
	lines = append(lines, txt("Holds, budgets, ownership and conversation-creation limits stay in place. No model or probe is run."))
	return panelChangeReply{Preview: &panelPreview{
		Action:    req.Action,
		Key:       previewKey,
		Title:     title,
		Confirm:   confirm,
		Form:      value,
		ExpiresAt: expires,
		Lines:     lines,
	}}, http.StatusOK
}

func (c *panelChanges) confirmStudioRoute(session string, req studioRouteActionRequest, value string) (panelChangeReply, int) {
	f, ok := c.take(value)
	if !ok || f.session != session || f.key != "studio-routes" || f.action != req.Action || f.loop != req.Loop || f.studioRoutes == nil || !c.now().Before(f.expires) {
		return studioRouteReviewAgain("This review expired, was already used, or does not match this route action. Review again; nothing was changed."), http.StatusOK
	}
	review := f.studioRoutes
	now := c.now().UTC()
	switch review.action {
	case panelSendAllowanceAction:
		if review.allowance == nil {
			return studioRouteReviewAgain("This review is incomplete. Review again; nothing was changed."), http.StatusOK
		}
		if _, err := c.sendAllowanceChange(review.loopKey, review.allowance.proposed, review.allowance); err != nil {
			return studioRouteReviewAgain("The loop changed or its records are unavailable. Nothing was changed; review again."), http.StatusOK
		}
		c.reader.forget()
		return panelChangeReply{Result: &panelResult{Outcome: "done", Text: "Send allowance saved. Existing holds and counted attempts are unchanged."}}, http.StatusOK

	case panelTimingOff, panelTimingOn:
		if review.timing == nil || review.timing.sw == nil {
			return studioRouteReviewAgain("This review is incomplete. Review again; nothing was changed."), http.StatusOK
		}
		if _, ref := review.timing.sw.apply(review.timing.who, now, true); ref != nil {
			return studioRouteReviewAgain("The timing switch changed since the review or could not be saved. Nothing was changed; review again."), http.StatusOK
		}
		c.reader.forget()
		if review.timing.sw.off {
			return panelChangeReply{Result: &panelResult{Outcome: "done", Text: "Timing is off on this device from each loop's next check. Each loop's own setting is kept."}}, http.StatusOK
		}
		return panelChangeReply{Result: &panelResult{Outcome: "done", Text: "Timing is on on this device from each loop's next check."}}, http.StatusOK

	case panelTimingReserve:
		if review.timing == nil || review.timing.reserve == nil {
			return studioRouteReviewAgain("This review is incomplete. Review again; nothing was changed."), http.StatusOK
		}
		fresh, _, _, ok := panelEntry(c.registry, review.loopKey)
		if !ok || fresh.ID != review.timing.entry.ID || fresh.ConfigPath != review.timing.entry.ConfigPath || fresh.StateDir != review.timing.entry.StateDir || fresh.Loop != review.timing.entry.Loop {
			return studioRouteReviewAgain("The loop's registration changed. Nothing was changed; review again."), http.StatusOK
		}
		out, recorded, ref := review.timing.reserve.apply(review.timing.who, c.caller, now)
		if ref != nil {
			return studioRouteReviewAgain("The loop changed, a check is running, or it cannot be saved now. Nothing was changed; review again."), http.StatusOK
		}
		c.reader.forget()
		text := "Reserve saved: " + config.ReservePercent(out.Before) + " → " + config.ReservePercent(out.After) + ". A running daemon uses it after its next configuration reload."
		if !recorded {
			text += " The change could not be added to its record, so the record is incomplete."
		}
		return panelChangeReply{Result: &panelResult{Outcome: "done", Text: text}}, http.StatusOK

	case "add":
		return c.confirmStudioRouteAdd(review, now)

	default:
		return c.confirmStudioRouteEdit(review, now)
	}
}

func (c *panelChanges) confirmStudioRouteEdit(review *panelStudioRouteReview, now time.Time) (panelChangeReply, int) {
	if review.route == nil || len(review.route.requests) != 1 {
		return studioRouteReviewAgain("This review is incomplete. Review again; nothing was changed."), http.StatusOK
	}
	rr := review.route
	if rr.entry != nil {
		dir, err := registryDirectory(c.registry)
		if err != nil {
			return studioRouteRefused("The registry is unavailable; nothing was changed."), http.StatusOK
		}
		held, err := lock.AcquireNamed(dir, registry.LockName)
		if err != nil {
			return studioRouteRefused("The registry is changing; nothing was changed. Review again."), http.StatusOK
		}
		defer held.Release()
		current, exists := panelRouteEntry(c.registry, rr.loopKey)
		if !exists || current != *rr.entry {
			return studioRouteReviewAgain("The selected registration changed. Nothing was changed. Review again."), http.StatusOK
		}
	}
	if review.action == "ladder" && review.expectedRevision != "" {
		if curRev, revOK := c.currentRouteRevision(review.loopKey); !revOK || curRev != review.expectedRevision {
			return panelChangeReply{Result: &panelResult{
				Outcome: "conflict",
				Text:    "Routes changed elsewhere. Reload and review again; nothing was changed.",
				Retry:   true,
			}}, http.StatusConflict
		}
	}
	changeReq := rr.requests[0]
	changeReq.now = now
	previewOut, _ := panelRouteChange(changeReq, false)
	if (previewOut.Outcome != "preview" && previewOut.Outcome != "unchanged") || previewOut.Expect != changeReq.expect {
		if review.action == "ladder" && review.expectedRevision != "" {
			return panelChangeReply{Result: &panelResult{
				Outcome: "conflict",
				Text:    "Routes changed elsewhere. Reload and review again; nothing was changed.",
				Retry:   true,
			}}, http.StatusConflict
		}
		return studioRouteReviewAgain("The route list or loop changed since this review. Nothing was changed; review again."), http.StatusOK
	}
	applied, _ := panelRouteChange(changeReq, true)
	c.reader.forget()
	if applied.Outcome != "changed" && applied.Outcome != "unchanged" {
		if applied.Outcome == "review_again" {
			return studioRouteReviewAgain("The route list or loop changed during save. Nothing was changed; review again."), http.StatusOK
		}
		reason := "The route change could not be saved. Nothing was changed."
		if applied.Refusal != nil && applied.Refusal.Code != "" {
			reason = "The route change was refused (" + applied.Refusal.Code + "). Review the current list before trying again."
		}
		return studioRouteRefused(reason), http.StatusOK
	}
	return panelChangeReply{Result: &panelResult{Outcome: "done", Text: "Saved the reviewed route change. No model or probe was run."}}, http.StatusOK
}
